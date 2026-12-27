package service

// accountConnectionReuseSetter 由 HTTPUpstream 实现（repository.httpUpstreamService）：
// 记录账号级「连接不复用」开关，供上游 Transport 按账号禁用 keep-alive。
type accountConnectionReuseSetter interface {
	SetAccountConnectionReuseDisabled(accountID int64, disabled bool)
}

// registerAccountConnectionPolicy 把账号的连接复用策略同步给上游客户端。
// HTTPUpstream 实现未提供该能力（测试桩）时静默跳过。
func registerAccountConnectionPolicy(upstream HTTPUpstream, account *Account) {
	if upstream == nil || account == nil || account.ID <= 0 {
		return
	}
	setter, ok := upstream.(accountConnectionReuseSetter)
	if !ok {
		return
	}
	setter.SetAccountConnectionReuseDisabled(account.ID, account.ConnectionReuseDisabled())
}
