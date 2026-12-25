//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type cleanupFailedAuthRepo struct {
	*duplicateCredentialLookupRepo
	errorAccounts []Account
	deleted       []int64
}

func (r *cleanupFailedAuthRepo) ListAllWithFilters(_ context.Context, _, _, _, _ string, _ int64, _ string) ([]Account, error) {
	return append([]Account(nil), r.errorAccounts...), nil
}

func (r *cleanupFailedAuthRepo) Delete(_ context.Context, id int64) error {
	r.deleted = append(r.deleted, id)
	return nil
}

func (r *cleanupFailedAuthRepo) ListShadowsByParent(_ context.Context, _ int64) ([]*Account, error) {
	return nil, nil
}

func TestCleanupFailedAuthAccountsDeletesOnly401Errors(t *testing.T) {
	repo := &cleanupFailedAuthRepo{
		duplicateCredentialLookupRepo: newDuplicateCredentialLookupRepo(),
		errorAccounts: []Account{
			{ID: 1, Status: StatusError, ErrorMessage: "Authentication failed (401): Invalid JWT serialization: Missing dot delimiter(s)"},
			{ID: 2, Status: StatusError, ErrorMessage: "Authentication failed (401): Invalid API key"},
			{ID: 3, Status: StatusError, ErrorMessage: "Payment required (402): insufficient balance"},
			{ID: 4, Status: StatusError, ErrorMessage: "Workspace deactivated (402): workspace has been deactivated"},
		},
	}
	svc := &adminServiceImpl{accountRepo: repo}

	deleted, err := svc.CleanupFailedAuthAccounts(context.Background())

	require.NoError(t, err)
	require.Equal(t, int64(2), deleted)
	require.Equal(t, []int64{1, 2}, repo.deleted, "只清理 401 认证失败的账号")
}

func TestCleanupFailedAuthAccountsNoMatches(t *testing.T) {
	repo := &cleanupFailedAuthRepo{
		duplicateCredentialLookupRepo: newDuplicateCredentialLookupRepo(),
		errorAccounts: []Account{
			{ID: 9, Status: StatusError, ErrorMessage: "Upstream overloaded (529): overloaded"},
		},
	}
	svc := &adminServiceImpl{accountRepo: repo}

	deleted, err := svc.CleanupFailedAuthAccounts(context.Background())

	require.NoError(t, err)
	require.Zero(t, deleted)
	require.Empty(t, repo.deleted)
}
