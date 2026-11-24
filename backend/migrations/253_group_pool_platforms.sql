-- 分组成员模型重构（分组-平台-账户）：
-- 分组声明包含哪些平台（主平台 + pool_platforms），成员 = 这些平台的全部账号，
-- 由调度按平台集合直接查询；account_groups 不再是成员事实源（保留作回滚备份）。
ALTER TABLE groups
ADD COLUMN IF NOT EXISTS pool_platforms JSONB;

COMMENT ON COLUMN groups.pool_platforms IS '并入分组的其他同网关平台；成员 = 主平台 + 这些平台的全部账号（派生，不落 account_groups）';

-- 一次性回填由服务启动时的迁移完成（从 account_groups 绑定反推），
-- 用 settings 表的 group_pool_platforms_migrated 标记，不在此处做。
