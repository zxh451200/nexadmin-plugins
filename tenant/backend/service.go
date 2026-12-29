package tenant

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"

	"nexadmin/core"
	"nexadmin/core/auth"
	"nexadmin/core/cache"
	"nexadmin/core/config"
	"nexadmin/core/response"
	ctenant "nexadmin/core/tenant"
	"nexadmin/pkg/idgen"
	"nexadmin/pkg/session"
)

// Service 封装租户与套餐的数据访问与业务规则。
type Service struct {
	db             *gorm.DB
	deletionTables []ctenant.Table
	isolationOn    bool
	isolatedIDs    map[idgen.ID]struct{}
	auth           *auth.Service
	sessions       *session.Store
	// cache 与 aiLoc 只用于读取 AI 今日调用计数（与 core/ai/quota.go 的 key 和站点时区一致）。
	cache cache.Cache
	aiLoc *time.Location
	// maintMu / maintDay 做本实例每日维护的 UTC 日期去重。
	maintMu  sync.Mutex
	maintDay string
}

// NewService 创建服务。
func NewService(db *gorm.DB) *Service {
	return NewServiceWithTables(db, ctenant.BaselineTables())
}

// NewServiceWithTables creates a service with an immutable deletion-table snapshot.
func NewServiceWithTables(db *gorm.DB, tables []ctenant.Table) *Service {
	normalized, err := ctenant.Validate(tables)
	if err != nil {
		panic("tenant: invalid deletion table registry: " + err.Error())
	}
	return &Service{db: db, deletionTables: normalized}
}

// NewServiceWithIsolation adds the configured tenant-database deletion guard.
func NewServiceWithIsolation(db *gorm.DB, tables []ctenant.Table, isolation config.Isolation) *Service {
	s := NewServiceWithTables(db, tables)
	s.isolationOn = isolation.Enabled
	if !isolation.Enabled {
		return s
	}
	s.isolatedIDs = make(map[idgen.ID]struct{}, len(isolation.Tenants))
	for raw := range isolation.Tenants {
		id, err := idgen.Parse(raw)
		if err != nil || id <= 0 || id.String() != raw {
			panic(fmt.Sprintf("tenant: invalid database isolation tenant ID %q", raw))
		}
		s.isolatedIDs[id] = struct{}{}
	}
	return s
}

func bad(key string, args ...any) error      { return response.BadRequest(key, args...) }
func conflict(key string, args ...any) error { return response.Conflict(key, args...) }
func notFound() error                        { return response.NotFound("error.not_found") }

func statusOr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func like(kw string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(strings.TrimSpace(kw))) + "%"
}

func toInt64(ids []idgen.ID) []int64 {
	out := make([]int64, len(ids))
	for i, id := range ids {
		out[i] = int64(id)
	}
	return out
}

// parseExpire 解析到期时间：yyyy-MM-dd 取当天正午 UTC，否则按 RFC3339。
func parseExpire(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.Add(12 * time.Hour), nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, bad("tenant.expire_invalid")
	}
	return t.UTC(), nil
}

// ---- 套餐 ----

// ListPackages 分页查询套餐。
func (s *Service) ListPackages(ctx context.Context, q ListQuery, page, size int) ([]Package, int64, error) {
	db := s.db.WithContext(ctx).Model(&Package{})
	if strings.TrimSpace(q.Keyword) != "" {
		db = db.Where("LOWER(name) LIKE ? OR LOWER(remark) LIKE ?", like(q.Keyword), like(q.Keyword))
	}
	if q.Status != "" {
		db = db.Where("status IN ?", strings.Split(q.Status, ","))
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []Package{}
	// 排序白名单：名称/状态/创建时间/用户上限/存储上限，白名单外回退 created_at。
	err := db.Order(core.OrderBy(q.Sort, q.Desc, map[string]string{
		"name":           "name",
		"status":         "status",
		"created_at":     "created_at",
		"max_users":      "max_users",
		"max_storage_mb": "max_storage_mb",
	}, "created_at")).Offset((page - 1) * size).Limit(size).Find(&list).Error
	if err != nil {
		return nil, 0, err
	}
	if err := s.fillPackageTenantCounts(ctx, list); err != nil {
		return nil, 0, err
	}
	return list, total, nil
}

// fillPackageTenantCounts 按套餐 ID 一次性分组统计 plg_tenant 中的绑定租户数并回填。
// list 为空或 IDs 为空时不发 SQL；计数为 0 的套餐对应 map 缺失，回填零值即可。
func (s *Service) fillPackageTenantCounts(ctx context.Context, list []Package) error {
	if len(list) == 0 {
		return nil
	}
	ids := make([]int64, 0, len(list))
	for _, p := range list {
		ids = append(ids, int64(p.ID))
	}
	var rows []struct {
		PackageID int64 `gorm:"column:package_id"`
		Count     int64 `gorm:"column:cnt"`
	}
	err := s.db.WithContext(ctx).Model(&Tenant{}).
		Select("package_id, COUNT(*) AS cnt").
		Where("package_id IN ?", ids).
		Group("package_id").Scan(&rows).Error
	if err != nil {
		return err
	}
	counts := make(map[int64]int64, len(rows))
	for _, r := range rows {
		counts[r.PackageID] = r.Count
	}
	for i := range list {
		list[i].TenantCount = counts[int64(list[i].ID)]
	}
	return nil
}

// PackageOptions 返回套餐下拉项（可按名称搜索）。
// includeDisabled=true 时返回含停用套餐的全部套餐，每条带 status；默认只返回启用套餐。
func (s *Service) PackageOptions(ctx context.Context, keyword string, includeDisabled bool) ([]Option, error) {
	db := s.db.WithContext(ctx).Model(&Package{})
	if !includeDisabled {
		db = db.Where("status = ?", "1")
	}
	if strings.TrimSpace(keyword) != "" {
		db = db.Where("LOWER(name) LIKE ?", like(keyword))
	}
	var rows []Package
	if err := db.Order("created_at, id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Option, 0, len(rows))
	for _, r := range rows {
		out = append(out, Option{ID: r.ID, Name: r.Name, Status: r.Status})
	}
	return out, nil
}

// GetPackage 读取单个套餐。
func (s *Service) GetPackage(ctx context.Context, id idgen.ID) (*Package, error) {
	var p Package
	if err := s.db.WithContext(ctx).Where("id = ?", int64(id)).First(&p).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFound()
		}
		return nil, err
	}
	list := []Package{p}
	if err := s.fillPackageTenantCounts(ctx, list); err != nil {
		return nil, err
	}
	return &list[0], nil
}

// checkPackageMenus 校验套餐菜单约束：非“不限制菜单”时必须至少勾选一个菜单，避免误清空导致全量放行。
func checkPackageMenus(in PackageInput) error {
	if !in.MenuUnrestricted && len(in.MenuIDs) == 0 {
		return bad("tenant.package_menus_required")
	}
	return nil
}

// CreatePackage 新增套餐。
func (s *Service) CreatePackage(ctx context.Context, in PackageInput) (*Package, error) {
	if err := checkPackageMenus(in); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	var count int64
	if err := s.db.WithContext(ctx).Model(&Package{}).Where("LOWER(name) = ?", strings.ToLower(name)).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, conflict("tenant.package_name_taken")
	}
	p := &Package{Name: name, MenuIDs: IDList(in.MenuIDs), MenuUnrestricted: in.MenuUnrestricted,
		MaxUsers: in.MaxUsers, MaxRoles: in.MaxRoles, MaxStorageMb: in.MaxStorageMb,
		AiDailyQuota: in.AiDailyQuota, Status: statusOr(in.Status, "1"), Remark: in.Remark}
	if p.MenuIDs == nil {
		p.MenuIDs = IDList{}
	}
	return p, s.db.WithContext(ctx).Create(p).Error
}

// limitTightened 报告有效额度是否从 before 收紧到 after（0 = 不限，最大）。
func limitTightened(before, after int) bool {
	return after > 0 && (before == 0 || after < before)
}

func limitTightened64(before, after int64) bool {
	return after > 0 && (before == 0 || after < before)
}

type effectiveQuota struct {
	maxUsers     int
	maxRoles     int
	maxStorageMB int64
}

// quotaDowngradeExceeded 报告有效额度被收紧后，当前用量是否超过新额度。
// before/after 已由 effectiveLimits 计入租户级覆盖，因此有覆盖的维度前后一致、自动不受套餐下调影响。
func quotaDowngradeExceeded(before, after effectiveQuota, users, roles, bytes int64) bool {
	return (limitTightened(before.maxUsers, after.maxUsers) && users > int64(after.maxUsers)) ||
		(limitTightened(before.maxRoles, after.maxRoles) && roles > int64(after.maxRoles)) ||
		(limitTightened64(before.maxStorageMB, after.maxStorageMB) &&
			after.maxStorageMB <= math.MaxInt64/(1024*1024) && bytes > after.maxStorageMB*1024*1024)
}

// checkPackageTenantLimits 校验套餐额度下调不会让绑定租户当前用量超过新的有效额度。
// 复用 effectiveLimits（租户覆盖优先）与 usageCounts（与 UpdateTenant 同口径）；
// 菜单收窄只影响权限，不涉及用量校验。
func (s *Service) checkPackageTenantLimits(ctx context.Context, oldPkg, newPkg *Package) error {
	var tenants []Tenant
	err := s.db.WithContext(ctx).Select("id", "max_users", "max_roles", "max_storage_mb").
		Where("package_id = ?", int64(newPkg.ID)).Find(&tenants).Error
	if err != nil {
		return err
	}
	for _, t := range tenants {
		bu, br, bs := effectiveLimits(&t, oldPkg)
		au, ar, as := effectiveLimits(&t, newPkg)
		before := effectiveQuota{bu, br, bs}
		after := effectiveQuota{au, ar, as}
		if !limitTightened(bu, au) && !limitTightened(br, ar) && !limitTightened64(bs, as) {
			continue // 无有效额度收紧，省掉用量查询
		}
		users, roles, bytes, err := s.usageCounts(ctx, t.ID)
		if err != nil {
			return err
		}
		if quotaDowngradeExceeded(before, after, users, roles, bytes) {
			return conflict("tenant.package_downgrade_exceeded")
		}
	}
	return nil
}

// UpdatePackage 修改套餐。
func (s *Service) UpdatePackage(ctx context.Context, id idgen.ID, in PackageInput) (*Package, error) {
	if err := checkPackageMenus(in); err != nil {
		return nil, err
	}
	oldPkg, err := s.GetPackage(ctx, id)
	if err != nil {
		return nil, err
	}
	name := strings.TrimSpace(in.Name)
	var count int64
	if err := s.db.WithContext(ctx).Model(&Package{}).Where("LOWER(name) = ? AND id <> ?", strings.ToLower(name), int64(id)).Count(&count).Error; err != nil {
		return nil, err
	}
	if count > 0 {
		return nil, conflict("tenant.package_name_taken")
	}
	menus := IDList(in.MenuIDs)
	if menus == nil {
		menus = IDList{}
	}
	// 校验额度下调前先构造候选套餐，失败时保持原状且不失效缓存。
	candidate := *oldPkg
	candidate.Name = name
	candidate.MenuIDs = menus
	candidate.MenuUnrestricted = in.MenuUnrestricted
	candidate.MaxUsers, candidate.MaxRoles, candidate.MaxStorageMb = in.MaxUsers, in.MaxRoles, in.MaxStorageMb
	candidate.AiDailyQuota = in.AiDailyQuota
	candidate.Status = statusOr(in.Status, "1")
	candidate.Remark = in.Remark
	if err := s.checkPackageTenantLimits(ctx, oldPkg, &candidate); err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Model(&Package{}).Where("id = ?", int64(id)).Updates(map[string]any{
		"name": name, "menu_ids": menus, "menu_unrestricted": in.MenuUnrestricted,
		"max_users": in.MaxUsers, "max_roles": in.MaxRoles, "max_storage_mb": in.MaxStorageMb,
		"ai_daily_quota": in.AiDailyQuota, "status": statusOr(in.Status, "1"), "remark": in.Remark,
	}).Error
	if err != nil {
		return nil, err
	}
	ctenant.InvalidateAll() // 套餐额度与菜单影响该套餐下所有租户（并通知其它实例）
	return s.GetPackage(ctx, id)
}

// DeletePackages 批量删除套餐；仍被租户使用的套餐不允许删除。
func (s *Service) DeletePackages(ctx context.Context, ids []idgen.ID) error {
	raw := toInt64(ids)
	var used int64
	if err := s.db.WithContext(ctx).Model(&Tenant{}).Where("package_id IN ?", raw).Count(&used).Error; err != nil {
		return err
	}
	if used > 0 {
		return conflict("tenant.package_in_use")
	}
	return s.db.WithContext(ctx).Where("id IN ?", raw).Delete(&Package{}).Error
}

// ---- 租户 ----

// ListTenants 分页查询租户。
func (s *Service) ListTenants(ctx context.Context, q ListQuery, page, size int) ([]Tenant, int64, error) {
	db := s.db.WithContext(ctx).Model(&Tenant{})
	if strings.TrimSpace(q.Keyword) != "" {
		l := like(q.Keyword)
		db = db.Where("LOWER(name) LIKE ? OR LOWER(domain) LIKE ? OR LOWER(admin_username) LIKE ? OR LOWER(company_name) LIKE ? OR LOWER(contact_email) LIKE ?",
			l, l, l, l, l)
	}
	if q.Status != "" {
		db = db.Where("status IN ?", strings.Split(q.Status, ","))
	}
	if q.PackageID != "" {
		// 套餐多选（CSV）：非法项忽略（与全局筛选宽容语义一致）
		var pids []int64
		for _, part := range strings.Split(q.PackageID, ",") {
			if pid, err := idgen.Parse(strings.TrimSpace(part)); err == nil && pid > 0 {
				pids = append(pids, int64(pid))
			}
		}
		if len(pids) > 0 {
			db = db.Where("package_id IN ?", pids)
		}
	}
	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	list := []Tenant{}
	// 排序白名单：名称/域名/状态/到期/时间，白名单外回退 created_at
	err := db.Order(core.OrderBy(q.Sort, q.Desc, map[string]string{
		"name":       "name",
		"domain":     "domain",
		"status":     "status",
		"expire_at":  "expire_at",
		"created_at": "created_at",
	}, "created_at")).Offset((page - 1) * size).Limit(size).Find(&list).Error
	return list, total, err
}

// ListTenantsByPackage 分页查询绑定指定套餐的租户；复用 ListTenants 的 packageId 过滤与排序白名单。
func (s *Service) ListTenantsByPackage(ctx context.Context, id idgen.ID, page, size int) ([]Tenant, int64, error) {
	if id <= 0 {
		return []Tenant{}, 0, nil
	}
	return s.ListTenants(ctx, ListQuery{PackageID: id.String()}, page, size)
}

// GetTenant 读取单个租户。
func (s *Service) GetTenant(ctx context.Context, id idgen.ID) (*Tenant, error) {
	var t Tenant
	if err := s.db.WithContext(ctx).Where("id = ?", int64(id)).First(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, notFound()
		}
		return nil, err
	}
	return &t, nil
}

// check 校验套餐存在，规整并校验域名（大小写不敏感、格式、保留域名），并确保域名未被其他租户占用。
func (s *Service) check(ctx context.Context, in *TenantInput, exclude idgen.ID) error {
	p, err := s.GetPackage(ctx, in.PackageID)
	if err != nil {
		return bad("tenant.package_not_found")
	}
	if p.Status != "1" && exclude == 0 {
		return bad("tenant.package_disabled")
	}
	if p.Status != "1" && exclude != 0 {
		cur, err := s.GetTenant(ctx, exclude)
		if err != nil {
			return err
		}
		if cur.PackageID != in.PackageID {
			return bad("tenant.package_disabled")
		}
	}
	d, err := NormalizeDomain(in.Domain)
	if err != nil {
		return err
	}
	in.Domain = d
	var n int64
	err = s.db.WithContext(ctx).Model(&Tenant{}).Where("LOWER(domain) = ? AND id <> ?", d, int64(exclude)).Count(&n).Error
	if err != nil {
		return err
	}
	if n > 0 {
		return response.Conflict("tenant.domain_taken")
	}
	return nil
}

// CreateTenant 新增租户。createAdmin=true 时在同一事务里创建租户管理员，任一步失败整体回滚。
func (s *Service) CreateTenant(ctx context.Context, in TenantInput) (*Tenant, error) {
	exp, err := parseExpire(in.ExpireAt)
	if err != nil {
		return nil, err
	}
	if err := s.check(ctx, &in, 0); err != nil {
		return nil, err
	}
	if err := validateTenantProfile(in.CompanyName, in.ContactEmail, in.LogoURL); err != nil {
		return nil, err
	}
	var plan *adminPlan
	if in.CreateAdmin {
		if plan, err = newAdminPlan(in); err != nil {
			return nil, err
		}
		in.AdminUsername = plan.username
	} else {
		in.AdminUsername = strings.TrimSpace(in.AdminUsername)
	}
	t := &Tenant{Name: in.Name, Domain: in.Domain, PackageID: in.PackageID, ExpireAt: exp,
		Status: statusOr(in.Status, StatusActive), AdminUsername: in.AdminUsername,
		MaxUsers: in.MaxUsers, MaxRoles: in.MaxRoles, MaxStorageMb: in.MaxStorageMb,
		AiEnabled: in.AiEnabled == nil || *in.AiEnabled, AiDailyQuota: in.AiDailyQuota,
		CompanyName: strings.TrimSpace(in.CompanyName), ContactName: strings.TrimSpace(in.ContactName),
		ContactPhone: strings.TrimSpace(in.ContactPhone), ContactEmail: strings.TrimSpace(in.ContactEmail),
		LogoURL: strings.TrimSpace(in.LogoURL)}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(t).Error; err != nil {
			return err
		}
		if plan != nil {
			if err := createTenantAdmin(ctx, tx, t.ID, plan); err != nil {
				return err
			}
		}
		return seedTenantBase(tx, t.ID)
	})
	if err != nil {
		return nil, err
	}
	ctenant.Invalidate(t.ID)
	return t, nil
}

func (s *Service) revokeTenant(ctx context.Context, id idgen.ID) error {
	target := ctenant.With(ctenant.Unskip(ctx), id)
	var stampErr error
	if s.auth != nil {
		stampErr = s.auth.InvalidateTenant(target, id)
	}
	var sessionErr error
	if s.sessions != nil {
		sessionErr = s.sessions.KickTenant(target, id)
	}
	ctenant.Invalidate(id)
	return errors.Join(stampErr, sessionErr)
}

// prepareAccessRevocation 在租户状态落库前处理允许状态的切换；缓存写失败时写操作直接失败。
// 自然到期不经过写接口，因此这里同时比较“当前真实状态”和“本次修改后的状态”。
func (s *Service) prepareAccessRevocation(ctx context.Context, id idgen.ID, status string, expireAt time.Time) error {
	info, err := ctenant.Lookup(ctenant.With(ctenant.Unskip(ctx), id), id)
	if err != nil {
		return err
	}
	next := ctenant.Info{ID: id, Status: status, ExpireAt: expireAt}
	if info != nil {
		next = *info
		next.Status, next.ExpireAt = status, expireAt
	}
	now := time.Now()
	if info.StateAt(now).Allowed() != next.StateAt(now).Allowed() {
		return s.revokeTenant(ctx, id)
	}
	return nil
}

// UpdateTenant 修改租户。
func (s *Service) UpdateTenant(ctx context.Context, id idgen.ID, in TenantInput) (*Tenant, error) {
	cur, err := s.GetTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	exp, err := parseExpire(in.ExpireAt)
	if err != nil {
		return nil, err
	}
	if err := s.check(ctx, &in, id); err != nil {
		return nil, err
	}
	admin := strings.TrimSpace(in.AdminUsername)
	if admin == "" {
		admin = cur.AdminUsername
	}
	aiEnabled := cur.AiEnabled // 请求没带 aiEnabled 时保持现状，旧客户端的整单提交不会意外改动开关
	if in.AiEnabled != nil {
		aiEnabled = *in.AiEnabled
	}
	status := statusOr(in.Status, cur.Status)
	// 套餐降级或收紧租户覆盖额度时，当前用量不能超过新有效额度（租户覆盖优先）。
	p, err := s.GetPackage(ctx, in.PackageID)
	if err != nil {
		return nil, err
	}
	if err := s.checkPackageLimits(ctx, id, cur, p, in); err != nil {
		return nil, err
	}
	if err := s.prepareAccessRevocation(ctx, id, status, exp); err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Model(&Tenant{}).Where("id = ?", int64(id)).Updates(map[string]any{
		"name": in.Name, "domain": in.Domain, "package_id": int64(in.PackageID), "expire_at": exp,
		"status": status, "admin_username": admin,
		"max_users": in.MaxUsers, "max_roles": in.MaxRoles, "max_storage_mb": in.MaxStorageMb,
		"ai_enabled": aiEnabled, "ai_daily_quota": in.AiDailyQuota,
		"company_name": strings.TrimSpace(in.CompanyName), "contact_name": strings.TrimSpace(in.ContactName),
		"contact_phone": strings.TrimSpace(in.ContactPhone), "contact_email": strings.TrimSpace(in.ContactEmail),
		"logo_url": strings.TrimSpace(in.LogoURL),
	}).Error
	if err != nil {
		return nil, err
	}
	ctenant.Invalidate(id)
	return s.GetTenant(ctx, id)
}

// Renew 续期；已过期的租户续期后恢复为正常。
func (s *Service) Renew(ctx context.Context, id idgen.ID, expireAt string) (*Tenant, error) {
	t, err := s.GetTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	exp, err := parseExpire(expireAt)
	if err != nil {
		return nil, err
	}
	status := t.Status
	if status == StatusExpired {
		status = StatusActive
	}
	if err := s.prepareAccessRevocation(ctx, id, status, exp); err != nil {
		return nil, err
	}
	err = s.db.WithContext(ctx).Model(&Tenant{}).Where("id = ?", int64(id)).
		Updates(map[string]any{"expire_at": exp, "status": status}).Error
	if err != nil {
		return nil, err
	}
	ctenant.Invalidate(id)
	return s.GetTenant(ctx, id)
}

// SetStatus 启停租户。
func (s *Service) SetStatus(ctx context.Context, id idgen.ID, status string) (*Tenant, error) {
	t, err := s.GetTenant(ctx, id)
	if err != nil {
		return nil, err
	}
	if status != StatusActive && status != StatusSuspended && status != StatusExpired {
		return nil, bad("tenant.status_invalid")
	}
	if err := s.prepareAccessRevocation(ctx, id, status, t.ExpireAt); err != nil {
		return nil, err
	}
	if err := s.db.WithContext(ctx).Model(&Tenant{}).Where("id = ?", int64(id)).Update("status", status).Error; err != nil {
		return nil, err
	}
	ctenant.Invalidate(id)
	return s.GetTenant(ctx, id)
}

// DeleteTenants refuses deletion while registered tenant-owned data or an isolated tenant database exists.
// Checks and SQL deletion share one transaction; security stamps, cache invalidation, and socket revocation
// happen before deletion and are intentionally not rolled back with the SQL transaction.
func (s *Service) DeleteTenants(ctx context.Context, ids []idgen.ID) error {
	if s.isolationOn {
		for _, id := range ids {
			if _, ok := s.isolatedIDs[id]; ok {
				return conflict("tenant.tenant_in_use", "database.isolation.tenants="+id.String())
			}
		}
	}
	raw := toInt64(ids)
	err := s.db.WithContext(ctenant.Skip(ctx)).Transaction(func(tx *gorm.DB) error {
		for _, table := range s.deletionTables {
			var n int64
			if err := tx.Table(table.Name).
				Where(table.Column+" IN ?", raw).Limit(1).Count(&n).Error; err != nil {
				return err
			}
			if n == 0 {
				continue
			}
			var blockingID int64
			if err := tx.Table(table.Name).
				Where(table.Column+" IN ?", raw).Limit(1).Pluck(table.Column, &blockingID).Error; err != nil {
				return err
			}
			return conflict("tenant.tenant_in_use", fmt.Sprintf("%s.%s=%d", table.Name, table.Column, blockingID))
		}
		// 删除后 TenantInfo 会把该 ID 视为不受管，必须先推进版本，避免旧令牌在删除完成后重新放行。
		for _, id := range ids {
			if err := s.revokeTenant(ctx, id); err != nil {
				return err
			}
		}
		return tx.Where("id IN ?", raw).Delete(&Tenant{}).Error
	})
	if err != nil {
		return err
	}
	ctenant.Invalidate(ids...)
	return nil
}
