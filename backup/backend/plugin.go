package backup

import (
	"context"

	"github.com/gin-gonic/gin"

	"nexadmin/core"
	"nexadmin/core/plugin"
	"runtime/debug"
)


func init() { plugin.Register(plugin.Plugin{Module: &module{}}) }

type module struct{}

func (module) Name() string { return "backup" }

// Register 注册路由并启动定时检查。恢复不提供网页入口，见 `nexadmin-server restore`。
func (m *module) Register(r *gin.RouterGroup, d *core.Deps) {
	svc := NewService(d.DB, d.Log, d.Config, buildVersion())
	routes(r, NewHandler(svc))
	// 与 recycle/message 的清理循环同口径：OnClose 关闭 stop，优雅退出定时检查。
	stop := make(chan struct{})
	if d.OnClose != nil {
		d.OnClose(func() { close(stop) })
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-stop
		cancel()
	}()
	go svc.Loop(ctx)
}

// routes 注册接口：都要求超管 + 对应权限点；写操作进操作日志，下载单独记录。
func routes(r gin.IRoutes, h *Handler) {
	guard := superOnly()
	r.GET("/plugins/backup/backups", core.Perm("backup:list"), guard, h.List)
	r.GET("/plugins/backup/backups/status", core.Perm("backup:list"), guard, h.Status)
	r.GET("/plugins/backup/backups/config", core.Perm("backup:list"), guard, h.GetConfig)
	r.PUT("/plugins/backup/backups/config", core.Perm("backup:edit"), guard, audit("update"), h.PutConfig)
	r.POST("/plugins/backup/backups", core.Perm("backup:edit"), guard, audit("create"), h.Create)
	r.GET("/plugins/backup/backups/:id/download", core.Perm("backup:download"), guard, h.Download)
	r.DELETE("/plugins/backup/backups/:id", core.Perm("backup:edit"), guard, audit("delete"), h.Delete)
	// 批量删：权限码复用单条删除的 backup:edit（不新增权限点），审计与超管校验同单条。
	r.DELETE("/plugins/backup/backups", core.Perm("backup:edit"), guard, audit("delete"), h.DeleteMany)
}

// buildVersion 返回构建版本；不依赖内置 about 模块。
func buildVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}
