package tenant

import (
	"context"
	"time"

	"go.uber.org/zap"

	ctenant "nexadmin/core/tenant"
	"nexadmin/pkg/idgen"
)

const (
	maintenanceCheckInterval = 30 * time.Second
	// usageRetentionDays 是日用量切片保留天数：覆盖 30 天趋势并留出余量。
	usageRetentionDays = 90
)

// MaintenanceLoop 每日后台运维循环：全量用量快照、自然到期状态同步、过期切片清理。
// 30 秒轮询 + UTC 日期去重；由插件 Start 启动，ctx 取消（插件停止）时退出。
func (s *Service) MaintenanceLoop(ctx context.Context) {
	t := time.NewTicker(maintenanceCheckInterval)
	defer t.Stop()
	for {
		if err := s.MaintenanceTick(ctx); err != nil {
			zap.L().Warn("tenant: maintenance tick failed", zap.Error(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// MaintenanceTick 执行一次每日维护，返回 error 便于后台记录与单测。
//
// 并发安全性（多实例部署下无排他锁，靠幂等保证正确）：
//  1. 单实例内用 maintMu + maintDay 做 UTC 日期去重，避免 30 秒 tick 反复扫全表；
//  2. 用量快照按 (tenant_id, day) 唯一键 ON CONFLICT upsert，重复写只保留最新一行；
//  3. 到期状态更新带 WHERE status='active' AND expire_at < cutoff 条件，只有首个
//     真正改到行的实例会执行会话吊销（幂等），其余实例影响 0 行；
//  4. 历史清理是 day < cutoff 的 DELETE，重复执行无副作用。
func (s *Service) MaintenanceTick(ctx context.Context) error {
	now := time.Now().UTC()
	day := now.Format(dayLayout)
	s.maintMu.Lock()
	defer s.maintMu.Unlock()
	if s.maintDay == day {
		return nil
	}
	ctx = ctenant.Skip(ctx) // 平台级全量维护，不受调用方租户隔离条件影响
	graceDays := s.configInt(ctx, cfgGraceDays, defaultGraceDays)
	if err := s.syncExpired(ctx, now, graceDays); err != nil {
		return err
	}
	if err := s.snapshotAll(ctx, day); err != nil {
		return err
	}
	if err := s.pruneUsageDaily(ctx, now); err != nil {
		return err
	}
	s.maintDay = day
	return nil
}

// expiredCutoff 返回自然到期同步的时间阈值。与 ctenant.Info.StateAt 的
// now > expire_at + graceDays*24h 判定等价：expire_at < now - graceDays*24h。
func expiredCutoff(now time.Time, graceDays int) time.Time {
	return now.Add(-time.Duration(graceDays) * 24 * time.Hour)
}

// expiredBy 按 StateAt 语义判断租户在 now 是否已超出宽限期（包含状态本身为 expired/suspended 的情况）。
// 宽限期内 StateAt 返回 StateGrace（Allowed=true），这里返回 false，不改库状态。
func expiredBy(now time.Time, t Tenant, graceDays int) bool {
	info := &ctenant.Info{ID: t.ID, Status: t.Status, ExpireAt: t.ExpireAt, GraceDays: graceDays}
	return !info.StateAt(now).Allowed()
}

// syncExpired 把超出宽限期的 active 租户置为 expired，并吊销其令牌与在线会话。
func (s *Service) syncExpired(ctx context.Context, now time.Time, graceDays int) error {
	cutoff := expiredCutoff(now, graceDays)
	// 过滤未设置到期时间（零值时间落库）的租户，避免被误判为已过期。
	minReal := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	var rows []Tenant
	err := s.db.WithContext(ctx).Select("id", "status", "expire_at").
		Where("status = ? AND expire_at < ? AND expire_at > ?", StatusActive, cutoff, minReal).
		Find(&rows).Error
	if err != nil {
		return err
	}
	for _, t := range rows {
		if !expiredBy(now, t, graceDays) {
			continue
		}
		// 先于落库处理允许状态切换（缓存写失败则本轮失败并下轮重试，不留令牌窗口）。
		if err := s.prepareAccessRevocation(ctx, t.ID, StatusExpired, t.ExpireAt); err != nil {
			return err
		}
		res := s.db.WithContext(ctx).Model(&Tenant{}).
			Where("id = ? AND status = ? AND expire_at < ?", int64(t.ID), StatusActive, cutoff).
			Update("status", StatusExpired)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected > 0 {
			// 宽限期内签发的令牌也要失效：无条件吊销并失效本/其它实例缓存（幂等）。
			if err := s.revokeTenant(ctx, t.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// snapshotAll 不依赖租户管理员访问，为每个租户写入当天的用量切片。
// 直接复用 usageCounts（与 Usage 同口径）避免逐租户额外查询套餐信息。
func (s *Service) snapshotAll(ctx context.Context, day string) error {
	var ids []int64
	if err := s.db.WithContext(ctx).Model(&Tenant{}).Pluck("id", &ids).Error; err != nil {
		return err
	}
	for _, raw := range ids {
		id := idgen.ID(raw)
		users, roles, bytes, err := s.usageCounts(ctx, id)
		if err != nil {
			return err
		}
		cached, err := ctenant.StorageMeter.Get(id, func() (int64, error) { return bytes, nil })
		if err != nil {
			return err
		}
		storageMB := (cached + 1<<20 - 1) >> 20 // 与 Usage 一致：向上取整
		if err := s.snapshotAt(ctx, id, day, users, roles, storageMB); err != nil {
			return err
		}
	}
	return nil
}

// usageRetentionDay 返回日用量切片的保留起始日（早于该日的切片会被清理）。
func usageRetentionDay(now time.Time) string {
	return now.UTC().AddDate(0, 0, -usageRetentionDays).Format(dayLayout)
}

// pruneUsageDaily 删除超过保留期的历史切片，防止 plg_tenant_usage_daily 无限增长。
func (s *Service) pruneUsageDaily(ctx context.Context, now time.Time) error {
	cutoff := usageRetentionDay(now)
	return s.db.WithContext(ctx).Where("day < ?", cutoff).Delete(&UsageDaily{}).Error
}
