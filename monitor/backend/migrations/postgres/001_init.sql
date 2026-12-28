-- 监控历史快照：服务/缓存/接口监控按固定周期各落一行扁平指标（payload 是 JSON 对象），
-- 保留 7 天由后台清理任务删除；查询按 (kind, ts) 走索引。
CREATE TABLE plg_monitor_snapshot (
  id BIGINT NOT NULL,
  kind VARCHAR(16) NOT NULL,
  ts TIMESTAMP(3) NOT NULL,
  payload TEXT NOT NULL,
  created_at TIMESTAMP(3) NOT NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id)
);
CREATE INDEX idx_plg_monitor_snapshot_kind_ts ON plg_monitor_snapshot (kind, ts);
CREATE INDEX idx_plg_monitor_snapshot_purge ON plg_monitor_snapshot (ts);

-- 前端错误上报：同一租户下相同指纹聚合为一行并累计次数（hit_count），保留 14 天由后台任务清理
CREATE TABLE plg_monitor_client_error (
  id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  user_id BIGINT NOT NULL DEFAULT 0,
  username VARCHAR(64),
  route VARCHAR(255),
  message VARCHAR(500) NOT NULL,
  stack TEXT,
  ua VARCHAR(255),
  version VARCHAR(32),
  fingerprint VARCHAR(64) NOT NULL,
  hit_count INT NOT NULL DEFAULT 1,
  last_seen_at TIMESTAMP(3) NOT NULL,
  created_at TIMESTAMP(3) NOT NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id)
);
CREATE UNIQUE INDEX uk_plg_monitor_client_error_fp ON plg_monitor_client_error (tenant_id, fingerprint);
CREATE INDEX idx_plg_monitor_client_error_seen ON plg_monitor_client_error (tenant_id, last_seen_at);
CREATE INDEX idx_plg_monitor_client_error_purge ON plg_monitor_client_error (last_seen_at);
