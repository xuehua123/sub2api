//go:build unit

package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type handlerTestExportRepo struct {
	task *service.UsageExportTask
}

func (r *handlerTestExportRepo) CreateTask(_ context.Context, task *service.UsageExportTask) error {
	task.ID = 77
	cp := *task
	r.task = &cp
	return nil
}
func (r *handlerTestExportRepo) GetTaskByID(_ context.Context, id int64) (*service.UsageExportTask, error) {
	if r.task != nil && r.task.ID == id {
		cp := *r.task
		return &cp, nil
	}
	return nil, service.ErrUsageExportNotFound
}
func (r *handlerTestExportRepo) ListTasks(_ context.Context, _ string, _ *int64, params pagination.PaginationParams) ([]service.UsageExportTask, *pagination.PaginationResult, error) {
	if r.task == nil {
		return []service.UsageExportTask{}, &pagination.PaginationResult{Total: 0, Page: params.Page, PageSize: params.Limit()}, nil
	}
	return []service.UsageExportTask{*r.task}, &pagination.PaginationResult{Total: 1, Page: params.Page, PageSize: params.Limit(), Pages: 1}, nil
}
func (r *handlerTestExportRepo) CountRecentTasksByCreator(context.Context, int64, string, time.Time) (int64, error) {
	return 0, nil
}
func (r *handlerTestExportRepo) ClaimNextPendingTask(context.Context, string, int64) (*service.UsageExportTask, error) {
	return nil, nil
}
func (r *handlerTestExportRepo) GetTaskStatus(context.Context, int64) (string, error) { return "", nil }
func (r *handlerTestExportRepo) UpdateTaskProgress(context.Context, int64, int64, int) error {
	return nil
}
func (r *handlerTestExportRepo) TouchTaskHeartbeat(context.Context, int64) error { return nil }
func (r *handlerTestExportRepo) CancelTask(context.Context, int64, string, *int64, int64) (bool, error) {
	return true, nil
}
func (r *handlerTestExportRepo) MarkTaskSucceeded(context.Context, int64, int64, string, string, string, string, int64, int, time.Time) (bool, error) {
	return true, nil
}
func (r *handlerTestExportRepo) MarkTaskFailed(context.Context, int64, int64, string) error {
	return nil
}
func (r *handlerTestExportRepo) RequeueRunningTask(context.Context, int64) error { return nil }
func (r *handlerTestExportRepo) ListExpiredSucceededTasks(context.Context, time.Time, int) ([]service.UsageExportTask, error) {
	return nil, nil
}
func (r *handlerTestExportRepo) MarkTaskExpired(context.Context, int64) error { return nil }

type handlerTestExportReader struct{}

func (handlerTestExportReader) ResolveReadSource(context.Context) (string, error) {
	return service.UsageExportReadSourceReplica, nil
}
func (handlerTestExportReader) EstimateDetailRows(context.Context, service.UsageExportFilters, time.Time) (int64, error) {
	return 500, nil
}
func (handlerTestExportReader) FetchDetailBatch(context.Context, service.UsageExportFilters, time.Time, *time.Time, int64, int, bool) ([]service.UsageExportDetailRow, error) {
	return nil, nil
}
func (handlerTestExportReader) FetchSummarySlice(context.Context, service.UsageExportFilters, []string, time.Time, time.Time, string, bool) ([]service.UsageExportSummaryRow, error) {
	return nil, nil
}
func (handlerTestExportReader) LoadUserAPIKeysAndGroups(context.Context, int64) (*service.UsageExportDictionaries, error) {
	return &service.UsageExportDictionaries{}, nil
}
func (handlerTestExportReader) LoadMissingDictionaries(context.Context, []int64, []int64, []int64, []int64) (*service.UsageExportDictionaries, error) {
	return &service.UsageExportDictionaries{}, nil
}
func (handlerTestExportReader) Close() error { return nil }

type handlerTestExportStore struct {
	content []byte
}

func (s handlerTestExportStore) Driver() string               { return service.UsageExportStorageLocal }
func (s handlerTestExportStore) CheckQuota(context.Context) error { return nil }
func (s handlerTestExportStore) CreateTempFile(string) (string, error) {
	return "", nil
}
func (s handlerTestExportStore) SaveFromTempFile(context.Context, string, string, string) (int64, error) {
	return int64(len(s.content)), nil
}
func (s handlerTestExportStore) Open(context.Context, string) (io.ReadCloser, int64, error) {
	return io.NopCloser(bytes.NewReader(s.content)), int64(len(s.content)), nil
}
func (s handlerTestExportStore) PresignDownloadURL(context.Context, string, string, time.Duration) (string, bool, error) {
	return "", false, nil
}
func (s handlerTestExportStore) Delete(context.Context, string) error { return nil }
func (s handlerTestExportStore) CleanupStaleTempFiles(context.Context, time.Duration) error {
	return nil
}

func TestUsageExportHandler_SignedDownloadAndOwnership(t *testing.T) {
	gin.SetMode(gin.TestMode)
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "handler-test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:                 true,
			UserDetailMaxRangeDays:  31,
			UserSummaryMaxRangeDays: 90,
			UserHourlyLimit:         6,
			DownloadRateLimitMBps:   50,
		},
	}

	key := "user/u1416/task_77.csv"
	name := "usage_summary_2026-12-01_to_2026-12-25.csv"
	exp := time.Now().Add(time.Hour)
	repo := &handlerTestExportRepo{
		task: &service.UsageExportTask{
			ID:            77,
			Scope:         service.UsageExportScopeUser,
			ExportType:    service.UsageExportTypeSummary,
			Lane:          service.UsageExportLaneFast,
			Format:        service.UsageExportFormatCSV,
			Status:        service.UsageExportStatusSucceeded,
			CreatedBy:     1416,
			FileKey:       &key,
			FileName:      &name,
			FileSizeBytes: 12,
			ExpiresAt:     &exp,
		},
	}
	svc := service.NewUsageExportService(repo, handlerTestExportReader{}, handlerTestExportStore{content: []byte("\xef\xbb\xbfDay,Cost\n")}, nil, nil, cfg)
	h := NewUsageExportHandler(svc, nil)

	r := gin.New()
	r.GET("/api/v1/usage-export-files/:id", h.DownloadSignedFile)
	authGroup := r.Group("/api/v1/usage/export-tasks", func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 1416})
		c.Next()
	})
	authGroup.POST("/:id/download-url", h.CreateDownloadURL)

	// 1. 正常签发短时下载链接
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/usage/export-tasks/77/download-url", nil)
	r.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Data struct {
			URL      string `json:"url"`
			FileName string `json:"file_name"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	require.Contains(t, body.Data.URL, "/api/v1/usage-export-files/77?token=")

	// 2. 携带有效短时 token 流式下载成功
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, body.Data.URL, nil)
	r.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)
	require.Contains(t, rec2.Header().Get("Content-Disposition"), "attachment")
	require.Equal(t, "\xef\xbb\xbfDay,Cost\n", rec2.Body.String())

	// 3. 篡改 token 必须返回 401
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, body.Data.URL+"tampered", nil)
	r.ServeHTTP(rec3, req3)
	require.Equal(t, http.StatusUnauthorized, rec3.Code)
}
