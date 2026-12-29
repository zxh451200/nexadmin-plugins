package tenant

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"

	ctenant "nexadmin/core/tenant"
	"nexadmin/pkg/idgen"
)

// 参数键（sys_config）与默认值。
const (
	cfgGraceDays = "tenant.grace_days"       // 过期后的宽限天数
	cfgWarnDays  = "tenant.expire_warn_days" // 到期前几天开始提醒，0 = 不提醒

	defaultGraceDays = 0
	defaultWarnDays  = 15
)

// configInt 读取 sys_config 里的非负整数参数；缺失、非法、为负或表不存在都返回默认值。
func (s *Service) configInt(ctx context.Context, key string, def int) int {
	var v string
	if err := s.db.WithContext(ctx).Table("sys_config").Select("config_value").Where("config_key = ?", key).Limit(1).Scan(&v).Error; err != nil {
		return def
	}
	if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 {
		return n
	}
	return def
}

// TenantInfo 实现 core/tenant.Source：返回租户的有效额度（租户覆盖优先，其次套餐）、套餐菜单、过期信息。
// 租户记录不存在（如默认租户）返回 (nil, nil)。
func (s *Service) TenantInfo(ctx context.Context, id idgen.ID) (*ctenant.Info, error) {
	var t Tenant
	if err := s.db.WithContext(ctx).Where("id = ?", int64(id)).Take(&t).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	info := &ctenant.Info{
		ID: t.ID, Name: t.Name, Status: t.Status, ExpireAt: t.ExpireAt,
		GraceDays: s.configInt(ctx, cfgGraceDays, defaultGraceDays),
		WarnDays:  s.configInt(ctx, cfgWarnDays, defaultWarnDays),
	}
	var p Package
	if t.PackageID != 0 {
		err := s.db.WithContext(ctx).Where("id = ?", int64(t.PackageID)).Take(&p).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}
	}
	info.MaxUsers, info.MaxRoles, info.MaxStorageMB = effectiveLimits(&t, &p)
	info.AIDisabled, info.AIDailyQuota = !t.AiEnabled, p.AiDailyQuota
	info.MenuUnrestricted = p.MenuUnrestricted
	info.MenuIDs = []idgen.ID(p.MenuIDs)
	if t.AiDailyQuota != nil {
		info.AIDailyQuota = *t.AiDailyQuota
	}
	return info, nil
}

// effectiveLimits 计算租户有效额度：租户覆盖优先，其次套餐；0 表示不限制。
// 供 TenantInfo 与套餐降级校验共用，保证两处额度口径一致。
func effectiveLimits(t *Tenant, p *Package) (maxUsers int, maxRoles int, maxStorageMB int64) {
	maxUsers, maxRoles, maxStorageMB = p.MaxUsers, p.MaxRoles, p.MaxStorageMb
	if t.MaxUsers != nil {
		maxUsers = *t.MaxUsers
	}
	if t.MaxRoles != nil {
		maxRoles = *t.MaxRoles
	}
	if t.MaxStorageMb != nil {
		maxStorageMB = *t.MaxStorageMb
	}
	return
}

// TenantByDomain 实现 core/tenant.Source：按域名（大小写不敏感）找租户 ID。
func (s *Service) TenantByDomain(ctx context.Context, host string) (idgen.ID, bool, error) {
	var ids []int64
	err := s.db.WithContext(ctx).Model(&Tenant{}).Where("LOWER(domain) = ?", strings.ToLower(host)).Limit(1).Pluck("id", &ids).Error
	if err != nil || len(ids) == 0 {
		return 0, false, err
	}
	return idgen.ID(ids[0]), true, nil
}

// Usage 返回租户当前用量与有效额度。已用存储走 core/tenant.StorageMeter（与文件模块共用，缓存约 30 秒）。
func (s *Service) Usage(ctx context.Context, id idgen.ID) (*Usage, error) {
	info, err := s.TenantInfo(ctx, id)
	if err != nil {
		return nil, err
	}
	if info == nil {
		return nil, notFound()
	}
	users, roles, bytes, err := s.usageCounts(ctx, id)
	if err != nil {
		return nil, err
	}
	cached, err := ctenant.StorageMeter.Get(id, func() (int64, error) { return bytes, nil })
	if err != nil {
		return nil, err
	}
	out := &Usage{
		Users: users, Roles: roles, MaxUsers: info.MaxUsers, MaxRoles: info.MaxRoles,
		MaxStorageMB: info.MaxStorageMB, ExpireAt: info.ExpireAt,
		StorageMB: (cached + 1<<20 - 1) >> 20, // 向上取整：有文件就不显示 0
	}
	out.DaysLeft, _ = info.DaysLeft(time.Now())
	out.AiUsedToday = s.aiUsedToday(ctx, id)
	return out, nil
}

// Usages 批量返回一组租户的用量与有效额度，供列表页一次请求换取整页用量，避免逐行 N+1。
// 返回 map 只包含实际存在的租户；已用存储仍走 StorageMeter 与单条 Usage 保持同口径。
func (s *Service) Usages(ctx context.Context, ids []idgen.ID) (map[idgen.ID]Usage, error) {
	out := map[idgen.ID]Usage{}
	if len(ids) == 0 {
		return out, nil
	}
	raw := toInt64(ids)
	db := s.db.WithContext(ctx)

	var tenants []Tenant
	if err := db.Where("id IN ?", raw).Find(&tenants).Error; err != nil {
		return nil, err
	}
	if len(tenants) == 0 {
		return out, nil
	}
	pkgIDs := make([]int64, 0, len(tenants))
	tenantIDs := make([]int64, 0, len(tenants))
	for _, t := range tenants {
		tenantIDs = append(tenantIDs, int64(t.ID))
		if t.PackageID != 0 {
			pkgIDs = append(pkgIDs, int64(t.PackageID))
		}
	}
	pkgs := map[idgen.ID]Package{}
	if len(pkgIDs) > 0 {
		var rows []Package
		if err := db.Where("id IN ?", pkgIDs).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, p := range rows {
			pkgs[p.ID] = p
		}
	}
	cfgs := map[string]int{}
	var cfgRows []struct {
		Key   string `gorm:"column:config_key"`
		Value string `gorm:"column:config_value"`
	}
	if err := db.Table("sys_config").Select("config_key, config_value").
		Where("config_key IN ?", []string{cfgGraceDays, cfgWarnDays}).Scan(&cfgRows).Error; err == nil {
		for _, r := range cfgRows {
			if n, err := strconv.Atoi(strings.TrimSpace(r.Value)); err == nil && n >= 0 {
				cfgs[r.Key] = n
			}
		}
	}

	users, roles, err := s.bulkCounts(ctx, tenantIDs)
	if err != nil {
		return nil, err
	}
	bytes, err := s.bulkStorageBytes(ctx, tenantIDs)
	if err != nil {
		return nil, err
	}
	grace, warn := defaultGraceDays, defaultWarnDays
	if v, ok := cfgs[cfgGraceDays]; ok {
		grace = v
	}
	if v, ok := cfgs[cfgWarnDays]; ok {
		warn = v
	}
	now := time.Now()
	for i := range tenants {
		t := &tenants[i]
		p := pkgs[t.PackageID]
		info := &ctenant.Info{
			ID: t.ID, Name: t.Name, Status: t.Status, ExpireAt: t.ExpireAt,
			GraceDays: grace, WarnDays: warn,
		}
		info.MaxUsers, info.MaxRoles, info.MaxStorageMB = effectiveLimits(t, &p)
		cached, err := ctenant.StorageMeter.Get(t.ID, func() (int64, error) { return bytes[t.ID], nil })
		if err != nil {
			return nil, err
		}
		u := Usage{
			Users: users[t.ID], Roles: roles[t.ID],
			MaxUsers: info.MaxUsers, MaxRoles: info.MaxRoles, MaxStorageMB: info.MaxStorageMB,
			StorageMB: (cached + 1<<20 - 1) >> 20, ExpireAt: info.ExpireAt,
			AiUsedToday: s.aiUsedToday(ctx, t.ID),
		}
		u.DaysLeft, _ = info.DaysLeft(now)
		out[t.ID] = u
	}
	return out, nil
}

// bulkCounts 一次聚合查询多个租户的用户数与角色数，替代逐租户 Count。
func (s *Service) bulkCounts(ctx context.Context, tenantIDs []int64) (map[idgen.ID]int64, map[idgen.ID]int64, error) {
	db := s.db.WithContext(ctx)
	var userRows []struct {
		TenantID int64 `gorm:"column:tenant_id"`
		N        int64 `gorm:"column:n"`
	}
	if err := db.Table("sys_user").Select("tenant_id, COUNT(*) AS n").
		Where("tenant_id IN ? AND deleted_at IS NULL", tenantIDs).Group("tenant_id").Scan(&userRows).Error; err != nil {
		return nil, nil, err
	}
	users := make(map[idgen.ID]int64, len(userRows))
	for _, r := range userRows {
		users[idgen.ID(r.TenantID)] = r.N
	}
	var roleRows []struct {
		TenantID int64 `gorm:"column:tenant_id"`
		N        int64 `gorm:"column:n"`
	}
	if err := db.Table("sys_role").Select("tenant_id, COUNT(*) AS n").
		Where("tenant_id IN ?", tenantIDs).Group("tenant_id").Scan(&roleRows).Error; err != nil {
		return nil, nil, err
	}
	roles := make(map[idgen.ID]int64, len(roleRows))
	for _, r := range roleRows {
		roles[idgen.ID(r.TenantID)] = r.N
	}
	return users, roles, nil
}

// bulkStorageBytes 一次聚合查询多个租户的文件字节数；文件模块未启用时按 0 处理。
func (s *Service) bulkStorageBytes(ctx context.Context, tenantIDs []int64) (map[idgen.ID]int64, error) {
	var rows []struct {
		TenantID int64 `gorm:"column:tenant_id"`
		N        int64 `gorm:"column:n"`
	}
	err := s.db.WithContext(ctx).Table("sys_file").Select("tenant_id, COALESCE(SUM(size), 0) AS n").
		Where("tenant_id IN ? AND storage_path <> ''", tenantIDs).Group("tenant_id").Scan(&rows).Error
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "doesn't exist") || strings.Contains(msg, "does not exist") || strings.Contains(msg, "no such table") {
			return map[idgen.ID]int64{}, nil
		}
		return nil, err
	}
	out := make(map[idgen.ID]int64, len(rows))
	for _, r := range rows {
		out[idgen.ID(r.TenantID)] = r.N
	}
	return out, nil
}

// usageCounts 统计租户当前用户数、角色数与文件字节数，供用量展示与降级校验共用。
// 降级校验直接取实时字节数，不走 StorageMeter 的 30 秒缓存，避免刚上传的文件绕过额度检查。
func (s *Service) usageCounts(ctx context.Context, id idgen.ID) (users, roles, bytes int64, err error) {
	db := s.db.WithContext(ctx)
	if err := db.Table("sys_user").Where("tenant_id = ? AND deleted_at IS NULL", int64(id)).Count(&users).Error; err != nil {
		return 0, 0, 0, err
	}
	if err := db.Table("sys_role").Where("tenant_id = ?", int64(id)).Count(&roles).Error; err != nil {
		return 0, 0, 0, err
	}
	bytes, err = s.storageBytes(ctx, id)
	return users, roles, bytes, err
}

// checkPackageLimits 校验租户当前用量是否超过候选套餐/覆盖组合后的有效额度（租户覆盖优先）。
// 用于 UpdateTenant 套餐降级（及收紧租户覆盖额度）时的拦截，超额返回 409 tenant.package_downgrade_exceeded。
func (s *Service) checkPackageLimits(ctx context.Context, id idgen.ID, t *Tenant, p *Package, in TenantInput) error {
	candidate := *t
	candidate.MaxUsers, candidate.MaxRoles, candidate.MaxStorageMb = in.MaxUsers, in.MaxRoles, in.MaxStorageMb
	maxUsers, maxRoles, maxStorageMB := effectiveLimits(&candidate, p)
	if maxUsers <= 0 && maxRoles <= 0 && maxStorageMB <= 0 {
		return nil // 全不限，省掉用量查询
	}
	users, roles, bytes, err := s.usageCounts(ctx, id)
	if err != nil {
		return err
	}
	if (maxUsers > 0 && users > int64(maxUsers)) ||
		(maxRoles > 0 && roles > int64(maxRoles)) ||
		(maxStorageMB > 0 && maxStorageMB <= math.MaxInt64/(1024*1024) && bytes > maxStorageMB*1024*1024) {
		return conflict("tenant.package_downgrade_exceeded")
	}
	return nil
}

// storageBytes 汇总租户已存储字节数（仅本地/对象存储里的文件，外链不计）；文件模块未启用（没有 sys_file 表）按 0 处理。
func (s *Service) storageBytes(ctx context.Context, id idgen.ID) (int64, error) {
	var n int64
	err := s.db.WithContext(ctx).Table("sys_file").Select("COALESCE(SUM(size), 0)").
		Where("tenant_id = ? AND storage_path <> ''", int64(id)).Scan(&n).Error
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "doesn't exist") || strings.Contains(msg, "does not exist") || strings.Contains(msg, "no such table") {
			return 0, nil
		}
		return 0, err
	}
	return n, nil
}
