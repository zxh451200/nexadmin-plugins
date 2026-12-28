package sso

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/spf13/viper"
	"go.uber.org/zap"

	"nexadmin/core"
	"nexadmin/core/auth"
	"nexadmin/core/config"
	"nexadmin/core/middleware"
	"nexadmin/core/plugin"
	"nexadmin/core/tenant"
)

// configuredIssuer 读取 sso.issuer（default.yaml / config.yaml / 环境变量 NEXADMIN_SSO_ISSUER）。
func configuredIssuer(cfg *config.Config) string {
	v := viper.New()
	v.SetConfigType("yaml")
	for _, p := range []string{cfg.DefaultConfigPath, cfg.UserConfigPath} {
		if p == "" {
			continue
		}
		if _, err := os.Stat(p); err == nil {
			v.SetConfigFile(p)
			_ = v.MergeInConfig()
		}
	}
	v.SetEnvPrefix("NEXADMIN")
	v.SetEnvKeyReplacer(strings.NewReplacer(".", "_"))
	v.AutomaticEnv()
	return strings.TrimRight(strings.TrimSpace(v.GetString("sso.issuer")), "/")
}

// tokenLimiter 创建 /oauth/token 的失败计数器：ratelimit.token（默认每分钟 10 次，同 IP 或 IP+client）。
func tokenLimiter(d *core.Deps) *middleware.Limiter {
	r := d.Config.RateLimit.Rule("token")
	return middleware.NewLimiter(d.Cache, d.Log, "sso-token", r.Limit, r.Window)
}

func init() { plugin.Register(plugin.Plugin{Module: &module{}}) }

type module struct{}

func (*module) Name() string { return "sso" }

func (*module) TenantTables() []tenant.Table {
	return []tenant.Table{
		{Name: "plg_sso_app", Column: "tenant_id"},
		{Name: "plg_sso_refresh", Column: "tenant_id"},
	}
}

// Register 注册管理路由（/api/v1/plugins/sso/*）与 OIDC 协议端点（保持标准路径不变）。
// 管理接口要 sso:list / sso:edit；应用中心与授权确认只需登录；
// 协议端点（jwks / token / userinfo / logout / discovery）是公开的，靠 client 凭据或 Bearer 保护。
func (module) Register(r *gin.RouterGroup, d *core.Deps) {
	st := &gormStore{db: d.DB}
	p := &provider{st: st, cache: d.Cache, accessTTL: d.Config.Auth.AccessTTL, refreshTTL: d.Config.Auth.RefreshTTL, now: time.Now}
	if ks, err := loadKeyStore(filepath.Join(d.Config.DataDir, "sso-keys")); err != nil {
		d.Log.Error("sso: signing keys unavailable, protocol endpoints disabled", zap.Error(err))
	} else {
		p.keys = ks
	}
	h := &handler{p: p, db: d.DB, log: d.Log, issuer: configuredIssuer(d.Config), lim: tokenLimiter(d), org: &orgGorm{db: d.DB}}
	if err := ensureOrgColumn(d.DB); err != nil {
		d.Log.Error("sso: add allow_org_read column failed, org sync stays unavailable", zap.Error(err))
	}
	auth.RegisterPerm("sso:portal")

	g := r.Group("/plugins/sso")
	g.GET("/keys", core.Perm("sso:list"), h.keysList)
	g.POST("/keys/rotate", core.Perm("sso:edit"), d.OperLogMiddleware("sso", "rotate"), h.keysRotate)
	g.GET("/apps", core.Perm("sso:list"), h.list)
	g.GET("/apps/export", core.Perm("sso:list"), h.exportApps)
	g.POST("/apps", core.Perm("sso:edit"), h.create)
	g.PUT("/apps/:id", core.Perm("sso:edit"), d.OperLogMiddleware("sso", "update"), h.update)
	g.DELETE("/apps/:id", core.Perm("sso:edit"), d.OperLogMiddleware("sso", "delete"), h.remove)
	g.DELETE("/apps", core.Perm("sso:edit"), d.OperLogMiddleware("sso", "delete"), h.removeMany)
	g.PUT("/apps/:id/enabled", core.Perm("sso:edit"), d.OperLogMiddleware("sso", "update"), h.setEnabled)
	g.POST("/apps/:id/reset-secret", core.Perm("sso:edit"), h.resetSecret)
	g.GET("/portal", h.portal)

	r.GET("/oauth/authorize/info", h.authorizeInfo)
	r.POST("/oauth/authorize", h.authorize)

	pub := d.Public.Group("/oauth")
	pub.GET("/.well-known/openid-configuration", h.discovery)
	pub.GET("/jwks", h.jwks)
	pub.POST("/token", h.token)
	pub.GET("/userinfo", h.userinfo)
	pub.POST("/userinfo", h.userinfo)
	pub.GET("/logout", h.logout)
	pub.GET("/org/users", h.orgUsersHandler)
	pub.GET("/org/depts", h.orgDeptsHandler)
	// 根路径 discovery 需要重启生效（RootGroup 带插件授权闸门）。
	if d.RootGroup != nil {
		d.RootGroup.GET("/.well-known/openid-configuration", h.discovery)
	}
}
