-- 数据库备份：plg_backup（备份记录，平台级）、plg_backup_setting（保留策略与定时，只有 id=1 一行）
CREATE TABLE plg_backup (
  id BIGINT NOT NULL,
  file_name VARCHAR(200) NOT NULL,
  engine VARCHAR(16) NOT NULL,
  version VARCHAR(32) NOT NULL,
  size BIGINT NOT NULL DEFAULT 0,
  sha256 VARCHAR(64) NOT NULL DEFAULT '',
  source VARCHAR(16) NOT NULL,
  duration_ms BIGINT NOT NULL DEFAULT 0,
  status VARCHAR(16) NOT NULL,
  error VARCHAR(1000) NOT NULL DEFAULT '',
  created_by BIGINT NOT NULL DEFAULT 0,
  created_at TIMESTAMP(3) NOT NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id)
);
CREATE INDEX idx_plg_backup_created ON plg_backup (created_at);
CREATE INDEX idx_plg_backup_status ON plg_backup (status);

CREATE TABLE plg_backup_setting (
  id BIGINT NOT NULL,
  schedule VARCHAR(5) NOT NULL DEFAULT '',
  keep_days INT NOT NULL DEFAULT 0,
  keep_count INT NOT NULL DEFAULT 0,
  last_run_date VARCHAR(10) NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id)
);

-- 异地备份：备份成功后按设置上传对象存储（与文件模块同一套 storage.*，local/S3 兼容）。
-- remote_status：off（未开启或未上传）/ ok / failed；失败原因进 remote_error，本地文件仍是主副本。
ALTER TABLE plg_backup ADD COLUMN remote_status VARCHAR(16) NOT NULL DEFAULT 'off';
ALTER TABLE plg_backup ADD COLUMN remote_error VARCHAR(500) NOT NULL DEFAULT '';
ALTER TABLE plg_backup_setting ADD COLUMN remote BOOLEAN NOT NULL DEFAULT FALSE;
