-- 同一平台下同一把 API Key 只能对应一个未删除的 API Key 账号：
-- 1. 先清理历史重复数据（同 platform + credentials->>'api_key'，保留 id 最小的一条，
--    其余软删除）；
-- 2. 再用部分唯一索引兜底，防止再次导入 / 批量添加时写入重复账号。
WITH ranked AS (
    SELECT id,
           ROW_NUMBER() OVER (
               PARTITION BY platform, credentials->>'api_key'
               ORDER BY id
           ) AS rn
    FROM accounts
    WHERE deleted_at IS NULL
      AND type = 'apikey'
      AND COALESCE(credentials->>'api_key', '') <> ''
)
UPDATE accounts a
SET deleted_at = NOW()
FROM ranked r
WHERE a.id = r.id
  AND r.rn > 1;

CREATE UNIQUE INDEX IF NOT EXISTS idx_accounts_unique_platform_api_key
    ON accounts (platform, (credentials->>'api_key'))
    WHERE deleted_at IS NULL
      AND type = 'apikey'
      AND COALESCE(credentials->>'api_key', '') <> '';
