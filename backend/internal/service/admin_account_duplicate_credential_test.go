//go:build unit

package service

import (
	"context"
	"strings"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

// duplicateCredentialLookupRepo 在 upstreamBillingProbeAccountRepo 基础上实现
// 按凭证查重，记录每次查询参数并返回预设命中。
type duplicateCredentialLookupRepo struct {
	*upstreamBillingProbeAccountRepo
	queries []duplicateCredentialQuery
	matches []Account
}

type duplicateCredentialQuery struct {
	platform string
	apiKeys  []string
}

func newDuplicateCredentialLookupRepo() *duplicateCredentialLookupRepo {
	return &duplicateCredentialLookupRepo{
		upstreamBillingProbeAccountRepo: &upstreamBillingProbeAccountRepo{accounts: make(map[int64]*Account)},
	}
}

func (r *duplicateCredentialLookupRepo) FindAPIKeyAccountsByCredentials(_ context.Context, platform string, apiKeys []string) ([]Account, error) {
	r.queries = append(r.queries, duplicateCredentialQuery{platform: platform, apiKeys: append([]string(nil), apiKeys...)})
	return append([]Account(nil), r.matches...), nil
}

func TestCreateAccountRejectsDuplicateAPIKeyOnSamePlatform(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateCredentialLookupRepo()
	repo.matches = []Account{{
		ID:       42,
		Name:     "nvidia-existing",
		Platform: "nvidia",
		Type:     AccountTypeAPIKey,
	}}
	svc := &adminServiceImpl{accountRepo: repo, accountCredentialLookupRepo: repo}

	created, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name:        "nvidia-dup",
		Platform:    "nvidia",
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "nvapi-same-key"},
	})

	require.Nil(t, created)
	require.Error(t, err)
	require.True(t, IsDuplicateAPIKeyError(err), "expected duplicate-key conflict, got %v", err)
	require.Equal(t, 409, infraerrors.Code(err))
	require.Equal(t, DuplicateAPIKeyReason, infraerrors.Reason(err))
	require.Contains(t, err.Error(), "nvidia-existing")
	appErr := infraerrors.FromError(err)
	require.Equal(t, "42", appErr.Metadata["duplicate_account_id"])
	require.Equal(t, "nvidia-existing", appErr.Metadata["duplicate_account_name"])

	// 查询必须带平台与去掉首尾空白的 key。
	require.Len(t, repo.queries, 1)
	require.Equal(t, "nvidia", repo.queries[0].platform)
	require.Equal(t, []string{"nvapi-same-key"}, repo.queries[0].apiKeys)

	// 没有落库。
	require.Empty(t, repo.accounts)
}

func TestCreateAccountTrimsCredentialBeforeDuplicateLookup(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateCredentialLookupRepo()
	svc := &adminServiceImpl{accountRepo: repo, accountCredentialLookupRepo: repo}

	_, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name:        "nvidia-padded",
		Platform:    "nvidia",
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "  nvapi-padded  "},
	})

	require.NoError(t, err)
	require.Len(t, repo.queries, 1)
	require.Equal(t, []string{"nvapi-padded"}, repo.queries[0].apiKeys)
}

func TestCreateAccountAllowsNewAPIKey(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateCredentialLookupRepo()
	svc := &adminServiceImpl{accountRepo: repo, accountCredentialLookupRepo: repo}

	created, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name:        "nvidia-new",
		Platform:    "nvidia",
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "nvapi-brand-new"},
	})

	require.NoError(t, err)
	require.NotNil(t, created)
	require.Len(t, repo.queries, 1)
	require.Equal(t, []string{"nvapi-brand-new"}, repo.queries[0].apiKeys)
}

func TestCreateAccountSkipsDuplicateLookupForNonAPIKeyType(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateCredentialLookupRepo()
	svc := &adminServiceImpl{accountRepo: repo, accountCredentialLookupRepo: repo}

	_, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name:        "oauth-account",
		Platform:    PlatformOpenAI,
		Type:        AccountTypeOAuth,
		Credentials: map[string]any{"access_token": "oauth-token"},
	})

	require.NoError(t, err)
	require.Empty(t, repo.queries, "OAuth credentials must not go through API-key dedup")
}

func TestCreateAccountSkipsDuplicateLookupForEmptyAPIKey(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateCredentialLookupRepo()
	svc := &adminServiceImpl{accountRepo: repo, accountCredentialLookupRepo: repo}

	_, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name:        "empty-key",
		Platform:    "nvidia",
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "   "},
	})

	require.NoError(t, err)
	require.Empty(t, repo.queries, "blank api_key must not trigger a lookup")
}

func TestCreateAccountSkipsDuplicateLookupWhenLookupRepoMissing(t *testing.T) {
	ctx := context.Background()
	repo := newDuplicateCredentialLookupRepo()
	// 只有 accountRepo（测试装配常见），没有凭证查重能力时不应拦截创建。
	svc := &adminServiceImpl{accountRepo: repo}

	_, err := svc.CreateAccount(ctx, &CreateAccountInput{
		Name:        "legacy-wiring",
		Platform:    "nvidia",
		Type:        AccountTypeAPIKey,
		Credentials: map[string]any{"api_key": "nvapi-any"},
	})

	require.NoError(t, err)
}

func TestDuplicateAPIKeyErrorMetadataIsStable(t *testing.T) {
	err := duplicateAPIKeyError(&Account{ID: 7, Name: "OpenRouter-1", Platform: "openrouter"})
	require.Equal(t, 409, infraerrors.Code(err))
	require.Equal(t, DuplicateAPIKeyReason, infraerrors.Reason(err))
	require.True(t, IsDuplicateAPIKeyError(err))
	require.False(t, IsDuplicateAPIKeyError(infraerrors.New(409, "OTHER", "other conflict")))
	require.False(t, IsDuplicateAPIKeyError(nil))
	require.True(t, strings.Contains(err.Error(), "OpenRouter-1"))
	require.True(t, strings.Contains(err.Error(), "#7"))
}
