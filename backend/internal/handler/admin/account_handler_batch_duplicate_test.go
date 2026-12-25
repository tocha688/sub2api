package admin

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func duplicateKeyConflict() *infraerrors.ApplicationError {
	return infraerrors.Newf(http.StatusConflict, service.DuplicateAPIKeyReason,
		"API key already exists in account %q (#%d) on platform %q", "OpenRouter-1", 643, "openrouter").
		WithMetadata(map[string]string{
			"duplicate_account_id":   "643",
			"duplicate_account_name": "OpenRouter-1",
		})
}

// duplicateAwareBatchService 对名字以 "dup-" 开头的账号返回「API Key 已存在」冲突，
// 其余走 stubAdminService 的正常创建。
type duplicateAwareBatchService struct {
	*stubAdminService
	duplicateCalls int
}

func (s *duplicateAwareBatchService) CreateAccount(_ context.Context, input *service.CreateAccountInput) (*service.Account, error) {
	if strings.HasPrefix(input.Name, "dup-") {
		s.duplicateCalls++
		return nil, duplicateKeyConflict()
	}
	return s.stubAdminService.CreateAccount(context.Background(), input)
}

func TestBatchCreateCountsDuplicateAPIKeysAsSkipped(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &duplicateAwareBatchService{stubAdminService: newStubAdminService()}
	h := NewAccountHandler(svc, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil, nil)
	r := gin.New()
	r.POST("/accounts/batch", h.BatchCreate)

	body := `{"accounts":[` +
		`{"name":"new-key","platform":"nvidia","type":"apikey","credentials":{"api_key":"nvapi-new"}},` +
		`{"name":"dup-key","platform":"nvidia","type":"apikey","credentials":{"api_key":"nvapi-dup"}}` +
		`]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/accounts/batch", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(rec, req)

	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var envelope struct {
		Code int `json:"code"`
		Data struct {
			Success int `json:"success"`
			Skipped int `json:"skipped"`
			Failed  int `json:"failed"`
			Results []struct {
				Name        string `json:"name"`
				Success     bool   `json:"success"`
				Skipped     bool   `json:"skipped"`
				Error       string `json:"error"`
				DuplicateOf *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"duplicate_of"`
			} `json:"results"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &envelope))
	require.Equal(t, 0, envelope.Code)
	require.Equal(t, 1, envelope.Data.Success)
	require.Equal(t, 1, envelope.Data.Skipped)
	require.Equal(t, 0, envelope.Data.Failed)
	require.Len(t, envelope.Data.Results, 2)
	require.Equal(t, 1, svc.duplicateCalls)

	dup := envelope.Data.Results[1]
	require.Equal(t, "dup-key", dup.Name)
	require.False(t, dup.Success)
	require.True(t, dup.Skipped)
	require.Contains(t, dup.Error, "API key already exists")
	require.NotNil(t, dup.DuplicateOf)
	require.Equal(t, "643", dup.DuplicateOf.ID)
	require.Equal(t, "OpenRouter-1", dup.DuplicateOf.Name)
}
