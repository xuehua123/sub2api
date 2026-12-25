-- 255_add_usage_export_tasks.sql
-- 使用记录异步导出任务表（支持汇总报表与流式分卷明细导出、快慢双车道隔离）
-- 纯新增表，不改动 usage_logs 结构或索引，与运行中的旧蓝绿槽 100% 向后兼容。

CREATE TABLE IF NOT EXISTS usage_export_tasks (
    id                BIGSERIAL PRIMARY KEY,
    scope             VARCHAR(16) NOT NULL,                 -- 'user' | 'admin'
    export_type       VARCHAR(16) NOT NULL,                 -- 'summary' | 'detail'
    lane              VARCHAR(16) NOT NULL DEFAULT 'fast',  -- 'fast' | 'slow'
    format            VARCHAR(16) NOT NULL DEFAULT 'csv',   -- 'csv' | 'zip'
    status            VARCHAR(20) NOT NULL DEFAULT 'pending', -- 'pending' | 'running' | 'succeeded' | 'failed' | 'canceled' | 'expired'
    created_by        BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    filters           JSONB NOT NULL DEFAULT '{}'::jsonb,
    summary_group_by  JSONB NOT NULL DEFAULT '[]'::jsonb,
    timezone          VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
    snapshot_end_at   TIMESTAMPTZ NOT NULL,
    estimated_rows    BIGINT NOT NULL DEFAULT 0,
    exported_rows     BIGINT NOT NULL DEFAULT 0,
    progress_pct      SMALLINT NOT NULL DEFAULT 0,
    storage_driver    VARCHAR(16) NOT NULL DEFAULT 'local', -- 'local' | 's3'
    file_key          TEXT,
    file_name         VARCHAR(255),
    file_size_bytes   BIGINT NOT NULL DEFAULT 0,
    part_count        INT NOT NULL DEFAULT 0,
    read_source       VARCHAR(16) NOT NULL DEFAULT 'replica', -- 'replica' | 'primary'
    error_message     TEXT,
    canceled_by       BIGINT REFERENCES users(id) ON DELETE SET NULL,
    canceled_at       TIMESTAMPTZ,
    started_at        TIMESTAMPTZ,
    finished_at       TIMESTAMPTZ,
    expires_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 本人/管理端导出任务列表（倒序分页）
CREATE INDEX IF NOT EXISTS idx_usage_export_tasks_creator_created
    ON usage_export_tasks (created_by, scope, created_at DESC, id DESC);

-- 管理端全量任务列表（倒序分页）
CREATE INDEX IF NOT EXISTS idx_usage_export_tasks_scope_created
    ON usage_export_tasks (scope, created_at DESC, id DESC);

-- Worker 按车道抢占待执行任务与租约恢复
CREATE INDEX IF NOT EXISTS idx_usage_export_tasks_lane_status_updated
    ON usage_export_tasks (lane, status, updated_at, id);

-- 数据库级强制保护：同一用户在同一 scope 下同时仅允许 1 个活跃（pending/running）导出任务
CREATE UNIQUE INDEX IF NOT EXISTS idx_usage_export_tasks_active_per_user
    ON usage_export_tasks (created_by, scope)
    WHERE status IN ('pending', 'running');

-- 过期导出文件定期清理扫描
CREATE INDEX IF NOT EXISTS idx_usage_export_tasks_expires_at
    ON usage_export_tasks (expires_at)
    WHERE status = 'succeeded' AND expires_at IS NOT NULL;
