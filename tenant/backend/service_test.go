package tenant

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"testing"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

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
