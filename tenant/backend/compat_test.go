package tenant

import (
	"testing"
	"time"
)

func TestRemapLegacyPerm(t *testing.T) {
	cases := map[string]string{
		"tenantPkg:list":    "tenant:pkgList",
		"tenantPkg:create":  "tenant:pkgCreate",
		"tenantPkg:update":  "tenant:pkgUpdate",
		"tenantPkg:delete":  "tenant:pkgDelete",
		"tenantSelf:view":   "tenant:selfView",
		"tenantSelf:update": "tenant:selfUpdate",
		"tenant:list":       "tenant:list",
		"other:list":        "other:list",
	}
	for old, want := range cases {
		if got := remapLegacyPerm(old); got != want {
			t.Errorf("remapLegacyPerm(%q) = %q, want %q", old, got, want)
		}
	}
}

func TestRemapLegacyTitle(t *testing.T) {
	cases := map[string]string{
		"tenant.menu":         "plugin_tenant.tenant.menu",
		"tenantPkg.menu":      "plugin_tenant.tenantPkg.menu",
		"tenantSelf.status":   "plugin_tenant.tenantSelf.status",
		"plugin_tenant.menu":  "plugin_tenant.menu",
		"sysMenu.dir.tenant":  "sysMenu.dir.tenant",
	}
	for old, want := range cases {
		if got := remapLegacyTitle(old); got != want {
			t.Errorf("remapLegacyTitle(%q) = %q, want %q", old, got, want)
		}
	}
}

func TestCompatValueHelpers(t *testing.T) {
	if got := idgenOf(int64(7500000000010000001)); got != 7500000000010000001 {
		t.Errorf("idgenOf = %d", got)
	}
	want := time.Date(2026, 12, 28, 10, 20, 30, 123000000, time.UTC)
	if got := timeOf("2026-12-28 10:20:30.123"); !got.Equal(want) {
		t.Errorf("timeOf = %v, want %v", got, want)
	}
	if !boolVal([]byte("1")) || boolVal("0") || !boolVal(true) {
		t.Error("boolVal mismatch")
	}
	if intVal(float64(42)) != 42 || int64Val("bad") != 0 || strVal([]byte("ok")) != "ok" {
		t.Error("scalar helpers mismatch")
	}
}
