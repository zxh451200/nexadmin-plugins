-- 多租户插件表（平台级）：套餐、租户、用量日切片。
CREATE TABLE plg_tenant_pkg (
  id BIGINT NOT NULL,
  name VARCHAR(100) NOT NULL,
  menu_ids TEXT NOT NULL,
  menu_unrestricted BOOLEAN NOT NULL DEFAULT FALSE,
  max_users INT NOT NULL,
  max_roles INT NOT NULL DEFAULT 0,
  max_storage_mb BIGINT NOT NULL,
  ai_daily_quota INT NOT NULL DEFAULT 0,
  status VARCHAR(1) NOT NULL,
  remark VARCHAR(500) NOT NULL,
  created_at DATETIME(3) NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id)
);

CREATE TABLE plg_tenant (
  id BIGINT NOT NULL,
  name VARCHAR(100) NOT NULL,
  domain VARCHAR(255) NOT NULL,
  package_id BIGINT NOT NULL,
  expire_at DATETIME(3) NOT NULL,
  status VARCHAR(16) NOT NULL,
  admin_username VARCHAR(64) NOT NULL,
  max_users INT NULL,
  max_roles INT NULL,
  max_storage_mb BIGINT NULL,
  ai_enabled BOOLEAN NOT NULL DEFAULT TRUE,
  ai_daily_quota INT NULL,
  company_name VARCHAR(200) NOT NULL DEFAULT '',
  contact_name VARCHAR(100) NOT NULL DEFAULT '',
  contact_phone VARCHAR(40) NOT NULL DEFAULT '',
  contact_email VARCHAR(200) NOT NULL DEFAULT '',
  logo_url VARCHAR(500) NOT NULL DEFAULT '',
  created_at DATETIME(3) NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id)
);
CREATE UNIQUE INDEX uk_plg_tenant_domain ON plg_tenant (domain);
CREATE INDEX idx_plg_tenant_package ON plg_tenant (package_id);

CREATE TABLE plg_tenant_usage_daily (
  id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  day VARCHAR(10) NOT NULL,
  users BIGINT NOT NULL,
  roles BIGINT NOT NULL,
  storage_mb BIGINT NOT NULL,
  created_at DATETIME(3) NOT NULL,
  updated_at DATETIME(3) NOT NULL,
  PRIMARY KEY (id)
);
CREATE UNIQUE INDEX uk_plg_tenant_usage_daily ON plg_tenant_usage_daily (tenant_id, day);
