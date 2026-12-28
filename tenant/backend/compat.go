package tenant

import (
	"encoding/json"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"nexadmin/pkg/idgen"
)

func idgenOf(v any) idgen.ID {
	switch x := v.(type) {
	case int64:
		return idgen.ID(x)
	case uint64:
		return idgen.ID(x)
	case float64:
		return idgen.ID(int64(x))
	case int:
		return idgen.ID(x)
	default:
		return 0
	}
}

func timeOf(v any) time.Time {
	switch x := v.(type) {
	case time.Time:
		return x
	case *time.Time:
		if x != nil {
			return *x
		}
	case string:
		for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05.999", "2006-01-02 15:04:05"} {
			if t, err := time.Parse(layout, x); err == nil {
				return t
			}
		}
	case []byte:
		return timeOf(string(x))
	}
	return time.Time{}
}

func boolVal(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case int64:
		return x != 0
	case int:
		return x != 0
	case float64:
		return x != 0
	case string:
		return x == "1" || strings.EqualFold(x, "true") || strings.EqualFold(x, "t")
	case []byte:
		return boolVal(string(x))
	default:
		return false
	}
}

// remapLegacyPerm 把旧内置租户模块的权限码映射到 tenant 插件权限码。
// 菜单行 ID 不变，sys_role_menu 的授权关系因此自动保留。
func remapLegacyPerm(perm string) string {
	switch perm {
	case "tenantPkg:list":
		return "tenant:pkgList"
	case "tenantPkg:create":
		return "tenant:pkgCreate"
	case "tenantPkg:update":
		return "tenant:pkgUpdate"
	case "tenantPkg:delete":
		return "tenant:pkgDelete"
	case "tenantSelf:view":
		return "tenant:selfView"
	case "tenantSelf:update":
		return "tenant:selfUpdate"
	default:
		return perm
	}
}

// remapLegacyTitle 把旧内置租户菜单的 i18n key 迁到插件命名空间。
func remapLegacyTitle(title string) string {
	for _, prefix := range []string{"tenant.", "tenantPkg.", "tenantSelf."} {
		if strings.HasPrefix(title, prefix) {
			return "plugin_tenant." + title
		}
	}
	return title
}

func strVal(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []byte:
		return string(x)
	default:
		return ""
	}
}

func intVal(v any) int {
	switch x := v.(type) {
	case int64:
		return int(x)
	case int:
		return x
	case int32:
		return int(x)
	case float64:
		return int(x)
	case uint64:
		return int(x)
	default:
		return 0
	}
}

func int64Val(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	case uint64:
		return int64(x)
	default:
		return 0
	}
}

// legacyTableExists 忽略表不存在错误，其余数据库错误照常上抛。
func legacyTableExists(db *gorm.DB, table string) (bool, error) {
	var n int64
	err := db.Table(table).Count(&n).Error
	if err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "doesn't exist") || strings.Contains(msg, "does not exist") || strings.Contains(msg, "no such table") || strings.Contains(msg, "1146") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// migrateLegacy 在全新插件表为空、且旧 sys_tenant* 表存在时，一次性搬运存量数据并收敛菜单权限码。
// 幂等：插件表已有数据时直接跳过；损坏的旧数据不会覆盖新表。
func migrateLegacy(db *gorm.DB) error {
	ok, err := legacyTableExists(db, "sys_tenant_pkg")
	if err != nil || !ok {
		return err
	}
	var pkgCount int64
	if err := db.Table("plg_tenant_pkg").Count(&pkgCount).Error; err != nil {
		return err
	}
	if pkgCount > 0 {
		return nil
	}

	// 套餐：旧库可能缺少 002/003/006 的列，读取 map 后按缺省值补齐。
	var pkgRows []map[string]any
	if err := db.Table("sys_tenant_pkg").Find(&pkgRows).Error; err != nil {
		return err
	}
	pkgs := make([]Package, 0, len(pkgRows))
	for _, r := range pkgRows {
		menuIDs := strVal(r["menu_ids"])
		unrestricted := false
		if v, exists := r["menu_unrestricted"]; exists {
			unrestricted = boolVal(v)
		} else if menuIDs == "" || menuIDs == "[]" {
			// 旧版空 menu_ids 历来按不限制处理，迁移后保持等价语义。
			unrestricted = true
		}
		var ids IDList
		_ = json.Unmarshal([]byte(menuIDs), &ids)
		pkgs = append(pkgs, Package{
			Name: strVal(r["name"]), MenuIDs: ids,
			MenuUnrestricted: unrestricted,
			MaxUsers: intVal(r["max_users"]), MaxRoles: intVal(r["max_roles"]),
			MaxStorageMb: int64Val(r["max_storage_mb"]), AiDailyQuota: intVal(r["ai_daily_quota"]),
			Status: strVal(r["status"]), Remark: strVal(r["remark"]),
		})
		pkgs[len(pkgs)-1].ID = idgenOf(r["id"])
		pkgs[len(pkgs)-1].CreatedAt = timeOf(r["created_at"])
		pkgs[len(pkgs)-1].UpdatedAt = timeOf(r["updated_at"])
	}
	if len(pkgs) > 0 {
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&pkgs, 100).Error; err != nil {
			return err
		}
	}

	exists, err := legacyTableExists(db, "sys_tenant")
	if err != nil || !exists {
		return err
	}
	var tenantRows []map[string]any
	if err := db.Table("sys_tenant").Find(&tenantRows).Error; err != nil {
		return err
	}
	tenants := make([]Tenant, 0, len(tenantRows))
	for _, r := range tenantRows {
		t := Tenant{
			Name: strVal(r["name"]), Domain: strVal(r["domain"]),
			PackageID: idgenOf(r["package_id"]), ExpireAt: timeOf(r["expire_at"]),
			Status: strVal(r["status"]), AdminUsername: strVal(r["admin_username"]),
			CompanyName: strVal(r["company_name"]), ContactName: strVal(r["contact_name"]),
			ContactPhone: strVal(r["contact_phone"]), ContactEmail: strVal(r["contact_email"]),
			LogoURL: strVal(r["logo_url"]),
		}
		t.ID = idgenOf(r["id"])
		t.CreatedAt = timeOf(r["created_at"])
		t.UpdatedAt = timeOf(r["updated_at"])
		if maxUsers, ok := r["max_users"]; ok && maxUsers != nil {
			v := intVal(maxUsers)
			t.MaxUsers = &v
		}
		if maxRoles, ok := r["max_roles"]; ok && maxRoles != nil {
			v := intVal(maxRoles)
			t.MaxRoles = &v
		}
		if maxStorage, ok := r["max_storage_mb"]; ok && maxStorage != nil {
			v := int64Val(maxStorage)
			t.MaxStorageMb = &v
		}
		if aiDaily, ok := r["ai_daily_quota"]; ok && aiDaily != nil {
			v := intVal(aiDaily)
			t.AiDailyQuota = &v
		}
		if aiEnabled, ok := r["ai_enabled"]; ok {
			t.AiEnabled = boolVal(aiEnabled)
		} else {
			t.AiEnabled = true
		}
		tenants = append(tenants, t)
	}
	if len(tenants) > 0 {
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&tenants, 100).Error; err != nil {
			return err
		}
	}

	exists, err = legacyTableExists(db, "sys_tenant_usage_daily")
	if err != nil || !exists {
		return err
	}
	var usageRows []map[string]any
	if err := db.Table("sys_tenant_usage_daily").Find(&usageRows).Error; err != nil {
		return err
	}
	usages := make([]UsageDaily, 0, len(usageRows))
	for _, r := range usageRows {
		u := UsageDaily{
			TenantID: idgenOf(r["tenant_id"]), Day: strVal(r["day"]),
			Users: int64Val(r["users"]), Roles: int64Val(r["roles"]), StorageMB: int64Val(r["storage_mb"]),
		}
		u.ID = idgenOf(r["id"])
		u.CreatedAt = timeOf(r["created_at"])
		u.UpdatedAt = timeOf(r["updated_at"])
		usages = append(usages, u)
	}
	if len(usages) > 0 {
		if err := db.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&usages, 100).Error; err != nil {
			return err
		}
	}

	// 菜单权限码与标题就地收敛，保留菜单 ID 与原角色授权。
	var menus []struct {
		ID    int64  `gorm:"column:id"`
		Perm  string `gorm:"column:perm"`
		Title string `gorm:"column:title"`
	}
	if err := db.Table("sys_menu").Select("id", "perm", "title").Where("perm LIKE ? OR perm LIKE ? OR title LIKE ? OR title LIKE ? OR title LIKE ?",
		"tenantPkg:%", "tenantSelf:%", "tenant.%", "tenantPkg.%", "tenantSelf.%").Find(&menus).Error; err != nil {
		// 空库或菜单表尚未创建时跳过，不影响插件启动。
		return nil
	}
	for _, m := range menus {
		perm := remapLegacyPerm(m.Perm)
		title := remapLegacyTitle(m.Title)
		if perm == m.Perm && title == m.Title {
			continue
		}
		if err := db.Table("sys_menu").Where("id = ?", m.ID).Update("perm", perm).Error; err != nil {
			return err
		}
		if err := db.Table("sys_menu").Where("id = ?", m.ID).Update("title", title).Error; err != nil {
			return err
		}
	}
	return nil
}
