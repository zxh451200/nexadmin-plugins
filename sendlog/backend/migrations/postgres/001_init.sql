-- 发送日志：短信 / 邮件 / 机器人的投递结果。收件人脱敏存储；不存验证码、正文和密钥；错误信息已截断到 500 字
CREATE TABLE plg_sendlog (
  id BIGINT NOT NULL,
  tenant_id BIGINT NOT NULL,
  channel VARCHAR(16) NOT NULL,
  scene VARCHAR(32) NOT NULL,
  recipient VARCHAR(128) NOT NULL DEFAULT '',
  subject VARCHAR(200) NOT NULL DEFAULT '',
  status VARCHAR(16) NOT NULL,
  error VARCHAR(500) NOT NULL DEFAULT '',
  duration_ms INT NOT NULL DEFAULT 0,
  created_at TIMESTAMP(3) NOT NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id)
);
CREATE INDEX idx_plg_sendlog_tenant ON plg_sendlog (tenant_id, created_at);
CREATE INDEX idx_plg_sendlog_status ON plg_sendlog (tenant_id, status, created_at);
