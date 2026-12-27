-- 256_add_user_usage_export_enabled.sql
-- 为 users 表增加用户级「允许异步导出使用记录」开关（默认 false）。
-- 与系统全局开关配合：系统全局开启或该用户单独开启均可使用异步导出。
-- PostgreSQL 11+ ADD COLUMN ... NOT NULL DEFAULT FALSE 仅更新元数据（毫秒级无重写），与运行中的旧蓝绿槽 100% 向后兼容。

ALTER TABLE users
    ADD COLUMN IF NOT EXISTS usage_export_enabled BOOLEAN NOT NULL DEFAULT FALSE;
