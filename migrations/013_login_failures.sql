-- 013: 登录失败限流持久化（v0.4.4）
--
-- 背景：登录限流（IP/账号双维度，5 分钟窗口）此前只存进程内存，
-- 服务重启即清零，攻击者可借重启窗口继续暴力尝试（且运维重启
-- 本身不该成为解锁手段）。本迁移建 login_failures 表，限流记录
-- 落 SQLite，重启后仍在窗口内生效；过期行由既有 5 分钟清理
-- ticker 删除，行数另有硬上限淘汰最旧行（见 internal/auth）。
--
-- key 为 "ip:"+IP 或 "acct:"+用户名；failed_at 为 Unix 毫秒。
-- 只建表、只加索引，不改现有表、不删数据；IF NOT EXISTS 保证幂等。

CREATE TABLE IF NOT EXISTS login_failures (
    key       TEXT NOT NULL,
    failed_at INTEGER NOT NULL
);

-- 按 key 查窗口内失败次数（限流判定热路径）。
CREATE INDEX IF NOT EXISTS idx_login_failures_key_failed_at
    ON login_failures(key, failed_at);

-- 按时间删过期行 / 容量超限时淘汰最旧行。
CREATE INDEX IF NOT EXISTS idx_login_failures_failed_at
    ON login_failures(failed_at);
