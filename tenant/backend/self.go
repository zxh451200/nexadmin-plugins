package tenant

import (
	"context"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm/clause"

	"nexadmin/core/cache"
	"nexadmin/core/response"
	ctenant "nexadmin/core/tenant"
	"nexadmin/pkg/idgen"
)

const (
	trendDays = 30
	dayLayout = "2006-01-02"
)

// Self 返回调用者所在租户的资料、有效额度/用量与近 30 天用量切片。
// 平台账号（超管）和不受管的默认租户没有租户记录，返回 404。
func (s *Service) Self(ctx context.Context) (*Self, error) {
	id, ok := ctenant.From(ctx)
	if !ok {
		return nil, notFound()
	}
	t, err := s.GetTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	info, err := s.TenantInfo(ctx, id)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, notFound()
	}
	usage, err := s.Usage(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := s.snapshot(ctx, id, usage); err != nil {
		return nil, err
	}
	trend, err := s.trend(ctx, id)
	if err != nil {
		return nil, err
	}
	name := ""
	if t.PackageID != 0 {
		if p, err := s.GetPackage(ctx, t.PackageID); err == nil {
			name = p.Name
		}
	}
	days, _ := info.DaysLeft(time.Now())
	return &Self{
		Name: t.Name, Domain: t.Domain, Status: t.Status, PackageName: name,
		ExpireAt: t.ExpireAt, DaysLeft: days,
		CompanyName: t.CompanyName, ContactName: t.ContactName, ContactPhone: t.ContactPhone,
		ContactEmail: t.ContactEmail, LogoURL: t.LogoURL,
		AiEnabled: t.AiEnabled, AiDailyQuota: info.AIDailyQuota, AiUsedToday: usage.AiUsedToday,
		Usage: *usage, Trend: trend,
	}, nil
}

// UpdateSelf 只允许租户修改企业资料、联系人与 logo；名称/域名/套餐/额度/到期归平台管理。
func (s *Service) UpdateSelf(ctx context.Context, in SelfInput) (*Self, error) {
	id, ok := ctenant.From(ctx)
	if !ok {
		return nil, notFound()
	}
	if _, err := s.GetTenant(ctx, id); err != nil {
		return nil, err
	}
	if err := validateTenantProfile(in.CompanyName, in.ContactEmail, in.LogoURL); err != nil {
		return nil, err
	}
	email := strings.TrimSpace(in.ContactEmail)
	logo := strings.TrimSpace(in.LogoURL)
	err := s.db.WithContext(ctx).Model(&Tenant{}).Where("id = ?", int64(id)).Updates(map[string]any{
		"company_name": strings.TrimSpace(in.CompanyName), "contact_name": strings.TrimSpace(in.ContactName),
		"contact_phone": strings.TrimSpace(in.ContactPhone), "contact_email": email, "logo_url": logo,
	}).Error
	if err != nil {
		return nil, err
	}
	ctenant.Invalidate(id)
	return s.Self(ctx)
}

// validateTenantProfile 校验租户可维护的企业资料字段（新建与自助修改共用）。
func validateTenantProfile(_ string, email, logo string) error {
	email = strings.TrimSpace(email)
	if email != "" && (len(email) > 200 || !adminEmailRe.MatchString(email)) {
		return response.BadRequest("tenant.contact_email_invalid")
	}
	if !validLogoURL(strings.TrimSpace(logo)) {
		return response.BadRequest("tenant.logo_invalid")
	}
	return nil
}

// validLogoURL 只接受站内绝对路径或 http(s) 绝对地址，拒绝协议相对与 data:/javascript:。
func validLogoURL(raw string) bool {
	if raw == "" {
		return true
	}
	if strings.HasPrefix(raw, "//") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "":
		return strings.HasPrefix(raw, "/")
	case "http", "https":
		return u.Host != ""
	default:
		return false
	}
}

// snapshot 幂等写入当天用量切片（Self 实时兜底）；唯一键 (tenant_id, day) 保证并发重复读也只留一行。
func (s *Service) snapshot(ctx context.Context, id idgen.ID, u *Usage) error {
	return s.snapshotAt(ctx, id, time.Now().UTC().Format(dayLayout), u.Users, u.Roles, u.StorageMB)
}

// snapshotAt 是 snapshot 与每日维护共用的幂等 upsert，允许显式指定 UTC 日期。
func (s *Service) snapshotAt(ctx context.Context, id idgen.ID, day string, users, roles, storageMB int64) error {
	row := &UsageDaily{
		TenantID: id, Day: day, Users: users, Roles: roles, StorageMB: storageMB,
	}
	return s.db.WithContext(ctenant.Skip(ctx)).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "tenant_id"}, {Name: "day"}},
			DoUpdates: clause.AssignmentColumns([]string{"users", "roles", "storage_mb", "updated_at"}),
		}).
		Create(row).Error
}

// aiQuotaKey 与 core/ai/quota.go 的 quotaKey 保持完全一致的格式：
// cache.GlobalKey("ai", "quota", tenantID, day.Format("20060102"))。
// core/ai.quotaKey 未导出，这里按相同规则拼接；日期按站点时区（与 AI 网关 Now 一致），
// 所以“今日”的切分点与 AI 网关配额重置点相同。
func aiQuotaKey(tenantID idgen.ID, now time.Time) string {
	return cache.GlobalKey("ai", "quota", tenantID.String(), now.Format("20060102"))
}

// aiUsedToday 读取缓存里的当天 AI 调用次数（十进制字符串）；
// 缓存未命中、不可用或值非法一律按 0 处理，不影响主流程。
func (s *Service) aiUsedToday(ctx context.Context, tenantID idgen.ID) int {
	if s.cache == nil {
		return 0
	}
	now := time.Now()
	if s.aiLoc != nil {
		now = now.In(s.aiLoc)
	}
	v, err := s.cache.Get(ctx, aiQuotaKey(tenantID, now))
	if err != nil {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	if err != nil || n < 0 || n > math.MaxInt32 {
		return 0
	}
	return int(n)
}

func (s *Service) trend(ctx context.Context, id idgen.ID) ([]Point, error) {
	from := time.Now().UTC().AddDate(0, 0, -trendDays+1).Format(dayLayout)
	rows := []UsageDaily{}
	err := s.db.WithContext(ctenant.Skip(ctx)).
		Where("tenant_id = ? AND day >= ?", int64(id), from).
		Order("day ASC").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	out := make([]Point, 0, len(rows))
	for _, r := range rows {
		out = append(out, Point{Day: r.Day, Users: r.Users, Roles: r.Roles, StorageMB: r.StorageMB})
	}
	return out, nil
}
