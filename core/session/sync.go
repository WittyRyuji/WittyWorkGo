/*
    WITTYCODE APPLICATION

	Optional SyncDriver runtime contract for Phase 8 core/cloud Tier 0-2 integration

    File    : core/session/sync.go
	Author	: Ryuji
	GitHub	: ryuji@wittyloong.com
	Version	: 0.0.1 alpha
	Update	: 2026/12/14 - 12:30
	Note	: Phases 2-7 run with NopSyncDriver; Phase 8 injects core/cloud with zero changes to core/session.
*/

package session

import (
	"context"

	"wittycode/core"
)

// region Interfaces & Default Local Implementation -------------------------

// SyncDriver receives lifecycle notifications from Session so Phase 8 core/cloud can drive
// Tier 0 catalog sync, Tier 1 instant open, and Tier 2 reverse-order lazy downloads with QoS preemption.
// SyncDriver 接收会话状态机发出的同步触发钩子，供 Phase 8 core/cloud 驱动 Tier 0-2 分级同步与 QoS 抢占。
type SyncDriver interface {
	// OnSessionOpen notifies cloud sync that sid was opened (pull Tier 1 & trickle Tier 2 newest-first).
	// OnSessionOpen 在打开会话时触发，通知云端拉取 Tier 1 并启动 Tier 2 逆序后台慢同步。
	OnSessionOpen(ctx context.Context, sid core.SessionID)

	// OnTurnCommitted notifies cloud sync that a new turn committed to latestShard.
	// OnTurnCommitted 在回合可靠落盘后触发，通知云端增量上传最新上下文与分片。
	OnTurnCommitted(ctx context.Context, sid core.SessionID, latestShard uint32)

	// OnScrollMiss requests Priority QoS burst download of shardNo when scrolling hits a missing local shard.
	// OnScrollMiss 在用户上滑翻页命中本地缺失分片时触发，请求高优 QoS 突发下载该分片。
	OnScrollMiss(ctx context.Context, sid core.SessionID, shardNo uint32) error

	// OnHistoryMiss requests Priority QoS burst download of shardNo when cold-shard history search hits a missing shard.
	// OnHistoryMiss 在历史原文检索命中本地缺失分片时触发，请求高优 QoS 突发下载该分片。
	OnHistoryMiss(ctx context.Context, sid core.SessionID, shardNo uint32) error

	// OnCatalogChanged notifies Tier 0 sidebar metadata sync that sid metadata changed.
	// OnCatalogChanged 在标题/置顶/归档/删除等侧栏元数据变更时触发 Tier 0 同步。
	OnCatalogChanged(ctx context.Context, sid core.SessionID)
}

// NopSyncDriver is the zero-overhead local-only SyncDriver used throughout Phases 2-7.
// NopSyncDriver 是 Phase 2-7 纯本地阶段默认使用的零开销空同步驱动。
type NopSyncDriver struct{}

// OnSessionOpen is a no-op in local-only mode.
// OnSessionOpen 在纯本地模式下为空操作。
func (NopSyncDriver) OnSessionOpen(context.Context, core.SessionID) {}

// OnTurnCommitted is a no-op in local-only mode.
// OnTurnCommitted 在纯本地模式下为空操作。
func (NopSyncDriver) OnTurnCommitted(context.Context, core.SessionID, uint32) {}

// OnScrollMiss returns nil without network I/O in local-only mode.
// OnScrollMiss 在纯本地模式下直接返回 nil。
func (NopSyncDriver) OnScrollMiss(context.Context, core.SessionID, uint32) error { return nil }

// OnHistoryMiss returns nil without network I/O in local-only mode.
// OnHistoryMiss 在纯本地模式下直接返回 nil。
func (NopSyncDriver) OnHistoryMiss(context.Context, core.SessionID, uint32) error { return nil }

// OnCatalogChanged is a no-op in local-only mode.
// OnCatalogChanged 在纯本地模式下为空操作。
func (NopSyncDriver) OnCatalogChanged(context.Context, core.SessionID) {}

//endregion -----------------------------------------------------------------
