package monitor

import (
	"context"

	"github.com/gin-gonic/gin"

	"nexadmin/core"
	"nexadmin/core/metrics"
	"nexadmin/core/plugin"
	"nexadmin/plugins/monitor/apimonitor"
	"nexadmin/plugins/monitor/cachemonitor"
	"nexadmin/plugins/monitor/clienterror"
	"nexadmin/plugins/monitor/servermonitor"
)

func init() { plugin.Register(plugin.Plugin{Module: &module{}}) }

type module struct{}

func (*module) Name() string { return "monitor" }

func (*module) Register(r *gin.RouterGroup, d *core.Deps) {
	servermonitor.RegisterModule(r, d)
	cachemonitor.RegisterModule(r, d)
	apimonitor.RegisterModule(r, d)
	clienterror.RegisterModule(r, d)
	metrics.SetPluginSource(func() []metrics.PluginState {
		list := plugin.Default().List(context.Background())
		out := make([]metrics.PluginState, 0, len(list))
		for _, p := range list {
			out = append(out, metrics.PluginState{ID: p.ID, Active: p.Status == plugin.StatusActive})
		}
		return out
	})
}
