package tenant

import (
	"context"
	"embed"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"nexadmin/core"
	"nexadmin/core/i18n"
	"nexadmin/core/middleware"
	"nexadmin/core/plugin"
	ctenant "nexadmin/core/tenant"
	"nexadmin/pkg/idgen"
	"nexadmin/pkg/session"
)

//go:embed locales/*.yaml
var backendLocales embed.FS

func init() { plugin.Register(plugin.Plugin{Module: &module{}}) }

type module struct{}

func (*module) Name() string { return "tenant" }

func (m *module) Start(ctx context.Context, d *core.Deps) error {
	for _, lang := range []string{"zh-CN", "en-US"} {
		raw, err := backendLocales.ReadFile("locales/" + lang + ".yaml")
		if err != nil {
			return err
		}
		if err := i18n.Default().Merge(lang, raw); err != nil {
			return err
		}
	}
	ctenant.SetTableName("plg_tenant")
	svc := newService(d)
	ctenant.SetSource(svc)
	if err := migrateLegacy(d.DB); err != nil {
		return err
	}
	if err := seedPackages(d.DB); err != nil {
		return err
	}
	// 每日后台运维（用量快照/到期同步/历史清理）；Start 的 ctx 在插件停止时取消。
	go svc.MaintenanceLoop(ctx)
	return nil
}

func newService(d *core.Deps) *Service {
	providers := make([]ctenant.Provider, 0, len(d.Modules))
	for _, m := range d.Modules {
		if p, ok := core.UnwrapModule(m).(ctenant.Provider); ok {
			providers = append(providers, p)
		}
	}
	tables, err := ctenant.Validate(append(ctenant.BaselineTables(), ctenant.Tables(providers)...))
	if err != nil {
		panic("tenant: invalid deletion table registry: " + err.Error())
	}
	svc := NewServiceWithIsolation(d.DB, tables, d.Config.Database.Isolation)
	svc.auth = d.Auth
	svc.cache = d.Cache
	if loc, err := time.LoadLocation(d.Config.App.Timezone); err == nil && loc != nil {
		svc.aiLoc = loc // 与 AI 网关的站点时区一致
	}
	svc.sessions = session.Shared(d.Cache, d.Config.Auth.RefreshTTL)
	return svc
}

// Register 注册 /api/v1/plugins/tenant/*。
// 租户与套餐是平台级数据，两组路由都要求超管（RequireSuper）；权限码 tenant:*。
func (m *module) Register(r *gin.RouterGroup, d *core.Deps) {
	h := &Handler{svc: newService(d)}

	p := r.Group("/plugins/tenant/tenant-packages", middleware.RequireSuper())
	p.GET("/options", core.Perm("tenant:list"), h.PackageOptions)
	p.GET("", core.Perm("tenant:pkgList"), h.ListPackages)
	p.GET("/:id", core.Perm("tenant:pkgList"), h.GetPackage)
	p.GET("/:id/tenants", core.Perm("tenant:list"), h.PackageTenants) // 套餐下已绑定租户
	p.POST("", core.Perm("tenant:pkgCreate"), d.OperLogMiddleware("tenant", "create"), h.CreatePackage)
	p.PUT("/:id", core.Perm("tenant:pkgUpdate"), d.OperLogMiddleware("tenant", "update"), h.UpdatePackage)
	p.DELETE("/:id", core.Perm("tenant:pkgDelete"), d.OperLogMiddleware("tenant", "delete"), h.DeletePackage)
	p.DELETE("", core.Perm("tenant:pkgDelete"), d.OperLogMiddleware("tenant", "delete"), h.DeletePackages)

	t := r.Group("/plugins/tenant/tenants", middleware.RequireSuper())
	t.GET("", core.Perm("tenant:list"), h.ListTenants)
	t.GET("/usage", core.Perm("tenant:list"), h.Usages) // 固定路径先于 /:id/usage
	t.GET("/:id/usage", core.Perm("tenant:list"), h.Usage)
	t.GET("/:id", core.Perm("tenant:list"), h.GetTenant)
	t.POST("", core.Perm("tenant:create"), d.OperLogMiddleware("tenant", "create"), h.CreateTenant)
	t.POST("/:id/admin/reset-password", core.Perm("tenant:update"), d.OperLogMiddleware("tenant", "reset-admin"), h.ResetAdminPassword)
	t.PUT("/:id/renew", core.Perm("tenant:update"), d.OperLogMiddleware("tenant", "renew"), h.Renew)
	t.PUT("/:id/status", core.Perm("tenant:update"), d.OperLogMiddleware("tenant", "update"), h.SetStatus)
	t.PUT("/:id", core.Perm("tenant:update"), d.OperLogMiddleware("tenant", "update"), h.UpdateTenant)
	t.DELETE("/:id", core.Perm("tenant:delete"), d.OperLogMiddleware("tenant", "delete"), h.DeleteTenant)
	t.DELETE("", core.Perm("tenant:delete"), d.OperLogMiddleware("tenant", "delete"), h.DeleteTenants)

	self := r.Group("/plugins/tenant/tenant-self")
	self.GET("", core.Perm("tenant:selfView"), h.Self)
	self.PUT("", core.Perm("tenant:selfUpdate"), d.OperLogMiddleware("tenant", "update"), h.UpdateSelf)
}

// 种子 ID 与前端 mock 一致：套餐 7400000000010000000+序号，租户 7500000000010000000+序号。
func pkgSeedID(n int) idgen.ID    { return idgen.ID(7400000000010000000 + int64(n)) }
func tenantSeedID(n int) idgen.ID { return idgen.ID(7500000000010000000 + int64(n)) }

// 旧兜底：菜单种子表尚未初始化时按前端 mock 的连续 ID 补齐，避免空库启动失败。
func menuSeedIDs(count int) IDList {
	out := make(IDList, count)
	for i := range out {
		out[i] = idgen.ID(1850000000000000001 + int64(i))
	}
	return out
}

// 出厂套餐的菜单权限集合：按 sys_menu.perm（目录用 code）解析，绝不按连续 ID 截取。
var (
	seedPlatformPerms = []string{"dashboard:view", "profile:view", "about:view", "message:list"}
	seedTrialPerms    = []string{"user:list", "notice:list"}
	seedBasicPerms    = []string{"user:list", "role:list", "dept:list", "notice:list", "file:list"}
	seedStandardPerms = []string{"user:list", "role:list", "dept:list", "dict:list", "notice:list", "file:list", "settings:list", "recycle:list"}
	seedSystemDirs    = []string{"dir:/system"}
	seedFullDirs      = []string{"dir:/system", "dir:/monitor", "dir:/io", "dir:/dev"}
	seedUltimateDirs  = []string{"dir:/system", "dir:/monitor", "dir:/io", "dir:/dev", "dir:/tenant"}
)

func seedPerms(extra ...string) []string {
	return append(append([]string{}, seedPlatformPerms...), extra...)
}

// resolveMenuIDs 按权限码与目录业务键解析 sys_menu 的 ID；表不存在或查不到时回退旧出厂 ID。
func resolveMenuIDs(db *gorm.DB, perms, dirs []string, fallback IDList) (IDList, error) {
	q := db.Table("sys_menu").Select("id").Where("status = ?", "1")
	switch {
	case len(perms) > 0 && len(dirs) > 0:
		q = q.Where("perm IN ? OR code IN ?", perms, dirs)
	case len(perms) > 0:
		q = q.Where("perm IN ?", perms)
	case len(dirs) > 0:
		q = q.Where("code IN ?", dirs)
	default:
		return fallback, nil
	}
	var ids []int64
	if err := q.Order("id").Pluck("id", &ids).Error; err != nil {
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "doesn't exist") || strings.Contains(msg, "does not exist") || strings.Contains(msg, "no such table") {
			return fallback, nil
		}
		return nil, err
	}
	if len(ids) == 0 {
		return fallback, nil
	}
	slices.Sort(ids)
	out := make(IDList, 0, len(ids))
	for _, id := range ids {
		out = append(out, idgen.ID(id))
	}
	return out, nil
}

func seedPackages(db *gorm.DB) error {
	now := time.Now().UTC()
	day := 24 * time.Hour

	legacyNames := map[string]string{
		"体验版 Trial": "体验版", "基础版 Basic": "基础版", "标准版 Standard": "标准版",
		"专业版 Professional": "专业版", "企业版 Enterprise": "企业版", "旗舰版 Ultimate": "旗舰版",
		"教育版 Education": "教育版", "非营利 NGO": "非营利版", "合作伙伴 Partner": "合作伙伴",
		"定制版 Custom": "定制版", "旧版 Legacy 2024": "旧版2024", "内测版 Beta": "内测版",
	}
	for old, new := range legacyNames {
		if err := db.Model(&Package{}).Where("name = ?", old).Update("name", new).Error; err != nil {
			return err
		}
	}

	pkgs := []struct {
		n            int
		name         string
		menus, users int
		storageMb    int64
		status       string
		remark       string
		perms, dirs  []string
	}{
		{1, "体验版", 2, 5, 512, "1", "14 天试用，功能受限", seedPerms(seedTrialPerms...), nil},
		{2, "基础版", 3, 20, 2048, "1", "小团队入门", seedPerms(seedBasicPerms...), nil},
		{3, "标准版", 4, 50, 10240, "1", "", seedPerms(seedStandardPerms...), nil},
		{4, "专业版", 5, 200, 51200, "1", "含全部系统管理功能", seedPerms(), seedSystemDirs},
		{5, "企业版", 6, 1000, 204800, "1", "含全部功能与优先支持", seedPerms(), seedFullDirs},
		{6, "旗舰版", 6, 0, 0, "1", "用户数与存储不限", seedPerms(), seedUltimateDirs},
		{7, "教育版", 4, 500, 20480, "1", "面向学校与培训机构", seedPerms(append(append([]string{}, seedStandardPerms...), "operLog:list")...), nil},
		{8, "非营利版", 3, 30, 5120, "1", "", seedPerms(seedBasicPerms...), nil},
		{9, "合作伙伴", 5, 100, 30720, "1", "渠道合作伙伴专用", seedPerms(), seedSystemDirs},
		{10, "定制版", 6, 300, 102400, "1", "按合同单独配置", seedPerms(), seedFullDirs},
		{11, "旧版2024", 3, 10, 1024, "0", "已下架，仅存量租户使用", seedPerms(seedBasicPerms...), nil},
		{12, "内测版", 4, 15, 2048, "0", "内部测试", seedPerms(seedStandardPerms...), nil},
	}
	for _, s := range pkgs {
		var cnt int64
		if err := db.Model(&Package{}).Where("name = ?", s.name).Count(&cnt).Error; err != nil {
			return err
		}
		if cnt > 0 {
			continue
		}
		menus, err := resolveMenuIDs(db, s.perms, s.dirs, menuSeedIDs(s.menus))
		if err != nil {
			return err
		}
		roles := 0
		if s.users > 0 {
			roles = max(3, (s.users+4)/5)
		}
		p := &Package{Name: s.name, MenuIDs: menus, MenuUnrestricted: false,
			MaxUsers: s.users, MaxRoles: roles, MaxStorageMb: s.storageMb,
			Status: s.status, Remark: s.remark}
		p.ID = pkgSeedID(s.n)
		p.CreatedAt = now.Add(-time.Duration(200-s.n*12) * day)
		p.UpdatedAt = p.CreatedAt
		if err := db.Create(p).Error; err != nil {
			return err
		}
	}
	return nil
}
