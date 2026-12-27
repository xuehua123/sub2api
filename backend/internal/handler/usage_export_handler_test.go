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
func (handlerTestExportReader) FetchDetailSlice(context.Context, service.UsageExportFilters, time.Time, time.Time, int, bool) ([]service.UsageExportDetailRow, bool, error) {
	return nil, false, nil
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

func (s handlerTestExportStore) Driver() string                   { return service.UsageExportStorageLocal }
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

type handlerTestSettingRepo struct {
	values map[string]string
}

func (r *handlerTestSettingRepo) Get(_ context.Context, key string) (*service.Setting, error) {
	if v, ok := r.values[key]; ok {
		return &service.Setting{Key: key, Value: v}, nil
	}
	return nil, service.ErrSettingNotFound
}
func (r *handlerTestSettingRepo) GetValue(_ context.Context, key string) (string, error) {
	if v, ok := r.values[key]; ok {
		return v, nil
	}
	return "", service.ErrSettingNotFound
}
func (r *handlerTestSettingRepo) Set(_ context.Context, key, value string) error {
	r.values[key] = value
	return nil
}
func (r *handlerTestSettingRepo) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	out := make(map[string]string, len(keys))
	for _, k := range keys {
		if v, ok := r.values[k]; ok {
			out[k] = v
		}
	}
	return out, nil
}
func (r *handlerTestSettingRepo) SetMultiple(_ context.Context, settings map[string]string) error {
	for k, v := range settings {
		r.values[k] = v
	}
	return nil
}
func (r *handlerTestSettingRepo) GetAll(_ context.Context) (map[string]string, error) {
	out := make(map[string]string, len(r.values))
	for k, v := range r.values {
		out[k] = v
	}
	return out, nil
}
func (r *handlerTestSettingRepo) Delete(_ context.Context, key string) error {
	delete(r.values, key)
	return nil
}

type handlerTestUserRepo struct {
	service.UserRepository
	users map[int64]*service.User
}

func (r *handlerTestUserRepo) GetByID(_ context.Context, id int64) (*service.User, error) {
	if u, ok := r.users[id]; ok {
		cp := *u
		return &cp, nil
	}
	return nil, service.ErrUserNotFound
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
	settingRepo := &handlerTestSettingRepo{values: map[string]string{}}
	settingSvc := service.NewSettingService(settingRepo, cfg)
	userRepo := &handlerTestUserRepo{
		users: map[int64]*service.User{
			1416: {ID: 1416, Email: "vip@example.com", Role: service.RoleUser, Status: service.StatusActive, UsageExportEnabled: false},
		},
	}
	userSvc := service.NewUserService(userRepo, settingRepo, nil, nil)
	h := NewUsageExportHandler(svc, nil, settingSvc, userSvc)

	r := gin.New()
	r.GET("/api/v1/usage-export-files/:id", h.DownloadSignedFile)
	authGroup := r.Group("/api/v1/usage/export-tasks", func(c *gin.Context) {
		c.Set(string(middleware2.ContextKeyUser), middleware2.AuthSubject{UserID: 1416})
		c.Next()
	})
	authGroup.GET("", h.ListTasks)
	authGroup.POST("/:id/download-url", h.CreateDownloadURL)

	// 0. 默认关闭普通用户开关时：用户侧列表/下载接口全部返回 403，但管理员直链不受影响（便于后台先自测）
	recDisabled := httptest.NewRecorder()
	r.ServeHTTP(recDisabled, httptest.NewRequest(http.MethodGet, "/api/v1/usage/export-tasks", nil))
	require.Equal(t, http.StatusForbidden, recDisabled.Code)

	recURLDisabled := httptest.NewRecorder()
	r.ServeHTTP(recURLDisabled, httptest.NewRequest(http.MethodPost, "/api/v1/usage/export-tasks/77/download-url", nil))
	require.Equal(t, http.StatusForbidden, recURLDisabled.Code)

	// 管理员 scope 的签名直链在普通用户开关关闭时依然可用（返回 200 且带 X-Accel-Buffering: no）
	repo.task.Scope = service.UsageExportScopeAdmin
	adminURL, _, err := svc.CreateDownloadTicket(context.Background(), 77, service.UsageExportScopeAdmin, 1)
	require.NoError(t, err)
	recAdminDL := httptest.NewRecorder()
	r.ServeHTTP(recAdminDL, httptest.NewRequest(http.MethodGet, adminURL, nil))
	require.Equal(t, http.StatusOK, recAdminDL.Code)
	require.Equal(t, "no", recAdminDL.Header().Get("X-Accel-Buffering"))
	require.Equal(t, "\xef\xbb\xbfDay,Cost\n", recAdminDL.Body.String())

	// 恢复为用户任务：全局关闭且该用户未开单独开关时，签名直链返回 403
	repo.task.Scope = service.UsageExportScopeUser
	userSignedWhileDisabled, _, err := svc.CreateDownloadTicket(context.Background(), 77, service.UsageExportScopeUser, 1416)
	require.NoError(t, err)
	recUserSignedBlocked := httptest.NewRecorder()
	r.ServeHTTP(recUserSignedBlocked, httptest.NewRequest(http.MethodGet, userSignedWhileDisabled, nil))
	require.Equal(t, http.StatusForbidden, recUserSignedBlocked.Code)

	// 0.5 全局开关仍关闭，但管理员在用户编辑中单独为 1416 开启 usage_export_enabled：列表、签发链接与签名直链全部放行
	userRepo.users[1416].UsageExportEnabled = true
	recPerUserList := httptest.NewRecorder()
	r.ServeHTTP(recPerUserList, httptest.NewRequest(http.MethodGet, "/api/v1/usage/export-tasks", nil))
	require.Equal(t, http.StatusOK, recPerUserList.Code)

	recPerUserSigned := httptest.NewRecorder()
	r.ServeHTTP(recPerUserSigned, httptest.NewRequest(http.MethodGet, userSignedWhileDisabled, nil))
	require.Equal(t, http.StatusOK, recPerUserSigned.Code)

	// 关闭单用户开关并开启全局开关，同样应放行
	userRepo.users[1416].UsageExportEnabled = false
	settingRepo.values[service.SettingKeyUsageExportUserEnabled] = "true"

	// 1. 开启后正常签发短时下载链接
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

	// 2. 携带有效短时 token 流式下载成功，并禁止 Nginx 落盘缓冲
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, body.Data.URL, nil)
	r.ServeHTTP(rec2, req2)
	require.Equal(t, http.StatusOK, rec2.Code)
	require.Contains(t, rec2.Header().Get("Content-Disposition"), "attachment")
	require.Equal(t, "no", rec2.Header().Get("X-Accel-Buffering"))
	require.Equal(t, "\xef\xbb\xbfDay,Cost\n", rec2.Body.String())

	// 3. 篡改 token 必须返回 401
	rec3 := httptest.NewRecorder()
	req3 := httptest.NewRequest(http.MethodGet, body.Data.URL+"tampered", nil)
	r.ServeHTTP(rec3, req3)
	require.Equal(t, http.StatusUnauthorized, rec3.Code)

	// 3.5 即便全局开关开启，若用户被禁用，未过期的 2 分钟签名直链也必须立即返回 403
	userRepo.users[1416].Status = service.StatusDisabled
	recDisabledUserSigned := httptest.NewRecorder()
	r.ServeHTTP(recDisabledUserSigned, httptest.NewRequest(http.MethodGet, body.Data.URL, nil))
	require.Equal(t, http.StatusForbidden, recDisabledUserSigned.Code)
	userRepo.users[1416].Status = service.StatusActive

	// 4. 普通用户列表接口脱敏：不泄露 read_source / storage_driver / estimated_rows / canceled_by / account_id / model_filter_source
	accID := int64(88)
	canceler := int64(1)
	repo.task.ReadSource = service.UsageExportReadSourceReplica
	repo.task.StorageDriver = service.UsageExportStorageLocal
	repo.task.EstimatedRows = 99999
	repo.task.CanceledBy = &canceler
	repo.task.Filters.AccountID = &accID
	repo.task.Filters.ModelFilterSource = "requested"
	recList := httptest.NewRecorder()
	r.ServeHTTP(recList, httptest.NewRequest(http.MethodGet, "/api/v1/usage/export-tasks", nil))
	require.Equal(t, http.StatusOK, recList.Code)
	listRaw := recList.Body.String()
	for _, forbiddenKey := range []string{
		"read_source",
		"storage_driver",
		"estimated_rows",
		"canceled_by",
		"account_id",
		"model_filter_source",
		"\"replica\"",
	} {
		require.NotContains(t, listRaw, forbiddenKey, "user list response leaked internal field %q", forbiddenKey)
	}
}
