package service

// isCustomPlatformAccount 判断该平台是否由平台级配置管理（自定义平台注册表命中）。
// 内置平台没有 CustomPlatform 默认值，账号级配置保持现状。
func isCustomPlatformAccount(platform string) bool {
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return false
	}
	p, ok := registry.Lookup(platform)
	return ok && p != nil
}

// applyPlatformAccountSettings 把平台配置的账号默认值应用到账号的有效配置上。
//
// 账号级配置已删除：并发 / 优先级 / 倍率 / 负载系数 / base_rpm / 池模式重试次数
// 全部由 CustomPlatform.Default* 决定（未配置时回退系统默认）。平台配置修改后，
// 已存在账号在下一次请求 hydrate 时立即按新配置生效。
//
// 只作用于自定义平台（registry 命中）；内置平台不受影响。
func applyPlatformAccountSettings(account *Account) {
	if account == nil {
		return
	}
	registry := currentCustomPlatformRegistry()
	if registry == nil {
		return
	}
	platform, ok := registry.Lookup(account.Platform)
	if !ok || platform == nil {
		return
	}
	account.Concurrency = platform.DefaultConcurrency
	if platform.DefaultPriority != nil {
		account.Priority = *platform.DefaultPriority
	} else {
		account.Priority = 0
	}
	if platform.DefaultRateMultiplier != nil {
		value := *platform.DefaultRateMultiplier
		account.RateMultiplier = &value
	} else {
		account.RateMultiplier = nil
	}
	if platform.DefaultLoadFactor != nil {
		value := *platform.DefaultLoadFactor
		account.LoadFactor = &value
	} else {
		account.LoadFactor = nil
	}
	if account.Extra != nil {
		if platform.DefaultBaseRPM > 0 {
			account.Extra["base_rpm"] = platform.DefaultBaseRPM
		} else {
			delete(account.Extra, "base_rpm")
		}
		if platform.DefaultProbeEnabled != nil {
			if *platform.DefaultProbeEnabled {
				account.Extra[UpstreamBillingProbeEnabledExtraKey] = true
			} else {
				delete(account.Extra, UpstreamBillingProbeEnabledExtraKey)
			}
		}
	}
	if account.Credentials != nil {
		if platform.DefaultPoolModeRetryCount > 0 {
			account.Credentials["pool_mode_retry_count"] = platform.DefaultPoolModeRetryCount
		} else {
			delete(account.Credentials, "pool_mode_retry_count")
		}
	}
}
