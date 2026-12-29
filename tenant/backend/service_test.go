package tenant

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"nexadmin/core/cache"
	"nexadmin/core/response"
	"nexadmin/pkg/idgen"
)

type menuQueryDriverFactory func(string) (driver.Conn, error)

func (f menuQueryDriverFactory) Open(name string) (driver.Conn, error) { return f(name) }

var (
	menuQueryDriverName     = "menuquery_test"
	menuQueryDriverInstance *menuQueryDriver
)

func init() {
	sql.Register(menuQueryDriverName, menuQueryDriverFactory(func(string) (driver.Conn, error) {
		return menuQueryDriverInstance, nil
	}))
}

func TestCheckPackageMenus(t *testing.T) {
	if err := checkPackageMenus(PackageInput{}); err == nil {
		t.Error("未勾选菜单且未开启不限制应拒绝")
	} else {
		var e *response.Error
		if !errors.As(err, &e) || e.Key != "tenant.package_menus_required" {
			t.Errorf("错误 key 不符: %v", err)
		}
	}
	if err := checkPackageMenus(PackageInput{MenuUnrestricted: true}); err != nil {
		t.Errorf("显式不限制菜单应放行: %v", err)
	}
	if err := checkPackageMenus(PackageInput{MenuIDs: []idgen.ID{1}}); err != nil {
		t.Errorf("勾选至少一个菜单应放行: %v", err)
	}
}

func TestEffectiveLimits(t *testing.T) {
	p := &Package{MaxUsers: 10, MaxRoles: 3, MaxStorageMb: 100}
	mu, mr, ms := effectiveLimits(&Tenant{}, p)
	if mu != 10 || mr != 3 || ms != 100 {
		t.Fatalf("无覆盖应沿用套餐: %d %d %d", mu, mr, ms)
	}
	zero, three, big := 0, 3, int64(500)
	mu, mr, ms = effectiveLimits(&Tenant{MaxUsers: &zero, MaxRoles: &three, MaxStorageMb: &big}, p)
	if mu != 0 || mr != 3 || ms != 500 {
		t.Fatalf("租户覆盖应优先（0=不限）: %d %d %d", mu, mr, ms)
	}
}

// 以下为 resolveMenuIDs 的最小 SQL 驱动桩，验证按权限码/目录键查询与空库兜底。
type menuQueryDriver struct {
	err    error
	ids    []int64
	query  string
	params []driver.NamedValue
}

func (d *menuQueryDriver) Open(string) (driver.Conn, error) { return d, nil }
func (d *menuQueryDriver) Prepare(query string) (driver.Stmt, error) {
	d.query = query
	return &menuQueryStmt{d: d}, nil
}
func (d *menuQueryDriver) Close() error              { return nil }
func (d *menuQueryDriver) Begin() (driver.Tx, error) { return nil, errors.New("unused") }

type menuQueryStmt struct{ d *menuQueryDriver }

func (s *menuQueryStmt) Close() error  { return nil }
func (s *menuQueryStmt) NumInput() int { return -1 }
func (s *menuQueryStmt) Exec([]driver.Value) (driver.Result, error) {
	return nil, errors.New("unused")
}
func (s *menuQueryStmt) Query(args []driver.Value) (driver.Rows, error) {
	s.d.params = make([]driver.NamedValue, len(args))
	for i, v := range args {
		s.d.params[i] = driver.NamedValue{Ordinal: i + 1, Value: v}
	}
	if s.d.err != nil {
		return nil, s.d.err
	}
	return &menuQueryRows{ids: s.d.ids}, nil
}

type menuQueryRows struct{ ids []int64 }

func (*menuQueryRows) Columns() []string { return []string{"id"} }
func (*menuQueryRows) Close() error      { return nil }
func (r *menuQueryRows) Next(dest []driver.Value) error {
	if len(r.ids) == 0 {
		return io.EOF
	}
	dest[0] = r.ids[0]
	r.ids = r.ids[1:]
	return nil
}

func testMenuDB(t *testing.T, d *menuQueryDriver) *gorm.DB {
	t.Helper()
	menuQueryDriverInstance = d
	raw, err := sql.Open(menuQueryDriverName, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	db, err := gorm.Open(mysql.New(mysql.Config{Conn: raw, SkipInitializeWithVersion: true}),
		&gorm.Config{Logger: logger.Default.LogMode(logger.Silent), DisableAutomaticPing: true})
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestResolveMenuIDs(t *testing.T) {
	d := &menuQueryDriver{ids: []int64{1850000000000000002, 1850000000000000001}}
	got, err := resolveMenuIDs(testMenuDB(t, d), []string{"user:list"}, []string{"dir:/system"}, IDList{1})
	if err != nil {
		t.Fatalf("resolveMenuIDs: %v", err)
	}
	if len(got) != 2 || got[0] != 1850000000000000001 || got[1] != 1850000000000000002 {
		t.Errorf("结果应按 ID 升序: %v", got)
	}
	if !strings.Contains(d.query, "perm IN") || !strings.Contains(d.query, "code IN") {
		t.Errorf("应按权限码与目录业务键过滤: %s", d.query)
	}
	// 查不到权限码：兜底旧 ID，保证空库初始化不失败。
	empty := &menuQueryDriver{}
	got, err = resolveMenuIDs(testMenuDB(t, empty), []string{"user:list"}, nil, IDList{9})
	if err != nil || len(got) != 1 || got[0] != 9 {
		t.Errorf("空结果应回退旧出厂 ID: %v %v", got, err)
	}
	// 表尚未创建：同样兜底。
	missing := &menuQueryDriver{err: errors.New("Error 1146: Table 'nexadmin.sys_menu' doesn't exist")}
	got, err = resolveMenuIDs(testMenuDB(t, missing), []string{"user:list"}, nil, IDList{7})
	if err != nil || len(got) != 1 || got[0] != 7 {
		t.Errorf("表不存在应回退旧出厂 ID: %v %v", got, err)
	}
}

func TestQuotaDowngradeExceeded(t *testing.T) {
	oldPkg := &Package{MaxUsers: 20, MaxRoles: 5, MaxStorageMb: 100}
	newPkg := &Package{MaxUsers: 5, MaxRoles: 3, MaxStorageMb: 50}
	quotaOf := func(tenant *Tenant, pkg *Package) effectiveQuota {
		u, r, s := effectiveLimits(tenant, pkg)
		return effectiveQuota{u, r, s}
	}
	// 无覆盖：当前 8 用户超过下调后的 5，应拒绝。
	plain := &Tenant{}
	if !quotaDowngradeExceeded(quotaOf(plain, oldPkg), quotaOf(plain, newPkg), 8, 2, 10<<20) {
		t.Error("无覆盖且用量超过新套餐上限应拒绝")
	}
	if quotaDowngradeExceeded(quotaOf(plain, oldPkg), quotaOf(plain, newPkg), 4, 2, 10<<20) {
		t.Error("用量未超新套餐上限应放行")
	}
	// 有租户级覆盖：覆盖维度不受套餐下调影响（8 用户 > 新套餐 5，但覆盖为 20）。
	override := 20
	withOverride := &Tenant{MaxUsers: &override}
	if quotaDowngradeExceeded(quotaOf(withOverride, oldPkg), quotaOf(withOverride, newPkg), 8, 2, 10<<20) {
		t.Error("有租户级覆盖的维度不应受套餐下调影响")
	}
	// 有覆盖的维度豁免，但另一未覆盖维度超额仍应拒绝（角色 4 > 新套餐 3）。
	withOverride.MaxRoles = nil
	if !quotaDowngradeExceeded(quotaOf(withOverride, oldPkg), quotaOf(withOverride, newPkg), 8, 4, 10<<20) {
		t.Error("未覆盖维度超额仍应拒绝")
	}
	// 放宽套餐（新额度 0 = 不限）不算降级。
	if quotaDowngradeExceeded(quotaOf(plain, newPkg), quotaOf(plain, &Package{MaxUsers: 0, MaxRoles: 0, MaxStorageMb: 0}), 99, 99, 999<<20) {
		t.Error("放宽到不限不应拒绝")
	}
}

// M-1 回归：adminUser 必须带 DeletedAt，使 Take 自动生成 deleted_at IS NULL，
// 软删除的同名账号走补建分支而不是仅改密码。
func TestAdminUserSoftDeleteSQL(t *testing.T) {
	db := testMenuDB(t, &menuQueryDriver{})
	var u adminUser
	tx := db.Session(&gorm.Session{DryRun: true}).Where("tenant_id = ? AND username = ?", 1, "admin").Take(&u)
	if tx.Error != nil {
		t.Fatalf("DryRun Take: %v", tx.Error)
	}
	sql := tx.Statement.SQL.String()
	lower := strings.ToLower(strings.ReplaceAll(sql, "`", ""))
	if !strings.Contains(lower, "deleted_at is null") {
		t.Errorf("adminUser 查询应自动过滤软删除行: %s", sql)
	}
}

func TestExpiredCutoffAndGrace(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, grace := range []int{0, 3, 7} {
		cutoff := expiredCutoff(now, grace)
		if !cutoff.Equal(now.Add(-time.Duration(grace) * day)) {
			t.Fatalf("grace=%d cutoff=%v", grace, cutoff)
		}
		cases := []struct {
			name     string
			expireAt time.Time
			want     bool
		}{
			{"宽限期内", now.Add(-time.Duration(grace) * day).Add(time.Hour), false},
			{"恰好到宽限边界", now.Add(-time.Duration(grace) * day), false},
			{"刚超宽限期", now.Add(-time.Duration(grace) * day).Add(-time.Second), true},
			{"远超宽限期", now.Add(-30 * day), true},
			{"未到期", now.Add(day), false},
			{"零值不限制", time.Time{}, false},
		}
		for _, c := range cases {
			ten := Tenant{Status: StatusActive, ExpireAt: c.expireAt}
			if got := expiredBy(now, ten, grace); got != c.want {
				t.Errorf("grace=%d %s: expiredBy=%v want %v", grace, c.name, got, c.want)
			}
			sqlMatches := !c.expireAt.IsZero() && c.expireAt.After(time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)) && c.expireAt.Before(cutoff)
			if sqlMatches != c.want {
				t.Errorf("grace=%d %s: SQL 条件与 StateAt 语义不一致", grace, c.name)
			}
		}
	}
	if !expiredBy(now, Tenant{Status: StatusExpired, ExpireAt: now.Add(day)}, 0) {
		t.Error("库状态已是 expired 的租户应保持不可放行")
	}
}

func TestUsageRetentionDay(t *testing.T) {
	now := time.Date(2026, 6, 10, 23, 30, 0, 0, time.FixedZone("CST", 8*3600))
	got := usageRetentionDay(now)
	want := time.Date(2026, 3, 12, 0, 0, 0, 0, time.UTC).Format(dayLayout)
	if got != want {
		t.Errorf("保留起始日 = %s, want %s", got, want)
	}
}

type stubCache struct {
	vals map[string]string
	err  error
}

func (c *stubCache) Get(_ context.Context, key string) (string, error) {
	if c.err != nil {
		return "", c.err
	}
	v, ok := c.vals[key]
	if !ok {
		return "", errors.New("miss")
	}
	return v, nil
}
func (*stubCache) Set(context.Context, string, string, time.Duration) error { return nil }
func (*stubCache) Del(context.Context, ...string) error                     { return nil }
func (*stubCache) Exists(context.Context, string) (bool, error)             { return false, nil }
func (*stubCache) Close() error                                             { return nil }

func TestAiQuotaKeyAndParse(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	day := time.Date(2026, 6, 10, 1, 0, 0, 0, loc) // UTC 仍是 6 月 9 日
	want := cache.GlobalKey("ai", "quota", "12345", "20260610")
	if got := aiQuotaKey(idgen.ID(12345), day); got != want {
		t.Errorf("aiQuotaKey = %s, want %s", got, want)
	}

	svc := NewService(nil)
	svc.aiLoc = loc
	now := time.Now().In(loc)
	key := aiQuotaKey(idgen.ID(12345), now)
	c := &stubCache{vals: map[string]string{key: " 17 "}}
	svc.cache = c
	if got := svc.aiUsedToday(context.Background(), idgen.ID(12345)); got != 17 {
		t.Errorf("有效计数应解析为 17, got %d", got)
	}
	for _, bad := range []string{"", "abc", "-1", "99999999999999999999"} {
		c.vals[key] = bad
		if got := svc.aiUsedToday(context.Background(), idgen.ID(12345)); got != 0 {
			t.Errorf("非法值 %q 应按 0 处理, got %d", bad, got)
		}
	}
	delete(c.vals, key)
	if got := svc.aiUsedToday(context.Background(), idgen.ID(12345)); got != 0 {
		t.Errorf("未命中应按 0 处理, got %d", got)
	}
	c.err = errors.New("cache down")
	if got := svc.aiUsedToday(context.Background(), idgen.ID(12345)); got != 0 {
		t.Errorf("缓存故障应按 0 处理, got %d", got)
	}
	svc.cache = nil
	if got := svc.aiUsedToday(context.Background(), idgen.ID(12345)); got != 0 {
		t.Errorf("未注入缓存应按 0 处理, got %d", got)
	}
}
