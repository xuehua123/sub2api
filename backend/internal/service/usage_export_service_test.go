//go:build unit

package service

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/stretchr/testify/require"
)

type stubExportFileStore struct {
	dir    string
	driver string
	quota  error
	saved  map[string][]byte
	mu     sync.Mutex
}

func newStubExportFileStore(t *testing.T) *stubExportFileStore {
	t.Helper()
	return &stubExportFileStore{
		dir:    t.TempDir(),
		driver: UsageExportStorageLocal,
		saved:  map[string][]byte{},
	}
}

func (s *stubExportFileStore) Driver() string                   { return s.driver }
func (s *stubExportFileStore) CheckQuota(context.Context) error { return s.quota }
func (s *stubExportFileStore) CreateTempFile(prefix string) (string, error) {
	f, err := os.CreateTemp(s.dir, prefix+"-*.tmp")
	if err != nil {
		return "", err
	}
	name := f.Name()
	_ = f.Close()
	return name, nil
}
func (s *stubExportFileStore) SaveFromTempFile(_ context.Context, key, tempPath, _ string) (int64, error) {
	data, err := os.ReadFile(tempPath)
	if err != nil {
		return 0, err
	}
	_ = os.Remove(tempPath)
	s.mu.Lock()
	s.saved[key] = data
	s.mu.Unlock()
	return int64(len(data)), nil
}
func (s *stubExportFileStore) Open(_ context.Context, key string) (io.ReadCloser, int64, error) {
	s.mu.Lock()
	data, ok := s.saved[key]
	s.mu.Unlock()
	if !ok {
		return nil, 0, ErrUsageExportExpired
	}
	return io.NopCloser(bytes.NewReader(data)), int64(len(data)), nil
}
func (s *stubExportFileStore) PresignDownloadURL(context.Context, string, string, time.Duration) (string, bool, error) {
	return "", false, nil
}
func (s *stubExportFileStore) Delete(_ context.Context, key string) error {
	s.mu.Lock()
	delete(s.saved, key)
	s.mu.Unlock()
	return nil
}
func (s *stubExportFileStore) CleanupStaleTempFiles(context.Context, time.Duration) error {
	return nil
}

type stubExportRepo struct {
	mu           sync.Mutex
	nextID       int64
	tasks        map[int64]*UsageExportTask
	pendingQueue []*UsageExportTask
	recentCount  int64
	createErr    error
	heartbeats   int
	onMarkSucc   func(taskID int64) bool
}

func newStubExportRepo() *stubExportRepo {
	return &stubExportRepo{
		nextID: 1,
		tasks:  map[int64]*UsageExportTask{},
	}
}

func (r *stubExportRepo) CreateTask(_ context.Context, task *UsageExportTask) error {
	if r.createErr != nil {
		return r.createErr
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	task.ID = r.nextID
	r.nextID++
	cp := *task
	r.tasks[task.ID] = &cp
	return nil
}
func (r *stubExportRepo) GetTaskByID(_ context.Context, id int64) (*UsageExportTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[id]
	if !ok {
		return nil, ErrUsageExportNotFound
	}
	cp := *t
	return &cp, nil
}
func (r *stubExportRepo) ListTasks(_ context.Context, _ string, _ *int64, params pagination.PaginationParams) ([]UsageExportTask, *pagination.PaginationResult, error) {
	return []UsageExportTask{}, &pagination.PaginationResult{Total: 0, Page: params.Page, PageSize: params.Limit()}, nil
}
func (r *stubExportRepo) CountRecentTasksByCreator(context.Context, int64, string, time.Time) (int64, error) {
	return r.recentCount, nil
}
func (r *stubExportRepo) ClaimNextPendingTask(_ context.Context, lane string, _ int64) (*UsageExportTask, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, t := range r.pendingQueue {
		if t.Lane == lane && t.Status == UsageExportStatusPending {
			r.pendingQueue = append(r.pendingQueue[:i], r.pendingQueue[i+1:]...)
			t.Status = UsageExportStatusRunning
			cp := *t
			return &cp, nil
		}
	}
	return nil, nil
}
func (r *stubExportRepo) GetTaskStatus(_ context.Context, taskID int64) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	t, ok := r.tasks[taskID]
	if !ok {
		return "", ErrUsageExportNotFound
	}
	return t.Status, nil
}
func (r *stubExportRepo) UpdateTaskProgress(_ context.Context, taskID int64, exportedRows int64, progressPct int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.tasks[taskID]; ok {
		t.ExportedRows = exportedRows
		t.ProgressPct = progressPct
	}
	return nil
}
func (r *stubExportRepo) TouchTaskHeartbeat(_ context.Context, _ int64) error {
	r.mu.Lock()
	r.heartbeats++
	r.mu.Unlock()
	return nil
}
func (r *stubExportRepo) CancelTask(_ context.Context, taskID int64, _ string, _ *int64, _ int64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.tasks[taskID]; ok && (t.Status == UsageExportStatusPending || t.Status == UsageExportStatusRunning) {
		t.Status = UsageExportStatusCanceled
		return true, nil
	}
	return false, nil
}
func (r *stubExportRepo) MarkTaskSucceeded(_ context.Context, taskID int64, exportedRows int64, storageDriver, format, fileKey, fileName string, fileSizeBytes int64, partCount int, expiresAt time.Time) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.onMarkSucc != nil && !r.onMarkSucc(taskID) {
		return false, nil
	}
	if t, ok := r.tasks[taskID]; ok && t.Status == UsageExportStatusRunning {
		t.Status = UsageExportStatusSucceeded
		t.ExportedRows = exportedRows
		t.ProgressPct = 100
		t.StorageDriver = storageDriver
		t.Format = format
		t.FileKey = &fileKey
		t.FileName = &fileName
		t.FileSizeBytes = fileSizeBytes
		t.PartCount = partCount
		t.ExpiresAt = &expiresAt
		return true, nil
	}
	return false, nil
}
func (r *stubExportRepo) MarkTaskFailed(_ context.Context, taskID int64, exportedRows int64, errorMsg string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if t, ok := r.tasks[taskID]; ok {
		t.Status = UsageExportStatusFailed
		t.ExportedRows = exportedRows
		t.ErrorMsg = &errorMsg
	}
	return nil
}
func (r *stubExportRepo) RequeueRunningTask(context.Context, int64) error { return nil }
func (r *stubExportRepo) ListExpiredSucceededTasks(context.Context, time.Time, int) ([]UsageExportTask, error) {
	return nil, nil
}
func (r *stubExportRepo) MarkTaskExpired(context.Context, int64) error { return nil }

type stubExportReader struct {
	readSource    string
	readSourceErr error
	estimatedRows int64
	detailSliceFn func(sliceStart, sliceEnd time.Time, maxRows int) ([]UsageExportDetailRow, bool, error)
	detailBatches [][]UsageExportDetailRow
	detailCalls   int
	summaryFn     func(sliceStart, sliceEnd time.Time) ([]UsageExportSummaryRow, error)
	dicts         *UsageExportDictionaries
}

func (r *stubExportReader) ResolveReadSource(context.Context) (string, error) {
	if r.readSourceErr != nil {
		return "", r.readSourceErr
	}
	if r.readSource == "" {
		return UsageExportReadSourceReplica, nil
	}
	return r.readSource, nil
}
func (r *stubExportReader) EstimateDetailRows(context.Context, UsageExportFilters, time.Time) (int64, error) {
	return r.estimatedRows, nil
}
func (r *stubExportReader) FetchDetailSlice(_ context.Context, _ UsageExportFilters, sliceStart, sliceEnd time.Time, maxRows int, _ bool) ([]UsageExportDetailRow, bool, error) {
	if r.detailSliceFn != nil {
		return r.detailSliceFn(sliceStart, sliceEnd, maxRows)
	}
	return nil, false, nil
}
func (r *stubExportReader) FetchDetailBatch(context.Context, UsageExportFilters, time.Time, *time.Time, int64, int, bool) ([]UsageExportDetailRow, error) {
	if r.detailCalls >= len(r.detailBatches) {
		return nil, nil
	}
	out := r.detailBatches[r.detailCalls]
	r.detailCalls++
	return out, nil
}
func (r *stubExportReader) FetchSummarySlice(_ context.Context, _ UsageExportFilters, _ []string, sliceStart, sliceEnd time.Time, _ string, _ bool) ([]UsageExportSummaryRow, error) {
	if r.summaryFn != nil {
		return r.summaryFn(sliceStart, sliceEnd)
	}
	return nil, nil
}
func (r *stubExportReader) LoadUserAPIKeysAndGroups(context.Context, int64) (*UsageExportDictionaries, error) {
	if r.dicts != nil {
		return r.dicts, nil
	}
	return &UsageExportDictionaries{
		Users:    map[int64]UsageExportUserLabel{},
		APIKeys:  map[int64]string{},
		Groups:   map[int64]string{},
		Accounts: map[int64]string{},
	}, nil
}
func (r *stubExportReader) LoadMissingDictionaries(context.Context, []int64, []int64, []int64, []int64) (*UsageExportDictionaries, error) {
	return r.LoadUserAPIKeysAndGroups(context.Background(), 0)
}
func (r *stubExportReader) Close() error { return nil }

func TestSanitizeCSVCell(t *testing.T) {
	require.Equal(t, "'=SUM(A1:A2)", SanitizeCSVCell("=SUM(A1:A2)"))
	require.Equal(t, "'+1+1", SanitizeCSVCell("+1+1"))
	require.Equal(t, "'-cmd", SanitizeCSVCell("-cmd"))
	require.Equal(t, "'@import", SanitizeCSVCell("@import"))
	require.Equal(t, "gpt-6.3-astra", SanitizeCSVCell("gpt-6.3-astra"))
	require.Equal(t, "", SanitizeCSVCell(""))
}

func TestStreamingExportWriter_SmallCSVAndAutoSplitZIP(t *testing.T) {
	store := newStubExportFileStore(t)

	// Case 1: 小文件（<= autoZipThreshold）直接输出带 UTF-8 BOM 的单 CSV
	wSmall, err := newStreamingExportWriter(store, "usage_test", []string{"ColA", "ColB"}, 5, 8)
	require.NoError(t, err)
	for i := 0; i < 4; i++ {
		require.NoError(t, wSmall.WriteRow([]string{"=danger", "ok"}))
	}
	csvPath, format, parts, err := wSmall.Finish()
	require.NoError(t, err)
	require.Equal(t, UsageExportFormatCSV, format)
	require.Equal(t, 1, parts)
	rawCSV, err := os.ReadFile(csvPath)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(rawCSV, utf8BOM))
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(rawCSV, utf8BOM))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 5) // 1 header + 4 rows
	require.Equal(t, "'=danger", records[1][0])

	// Case 2: 超过 autoZipThreshold（5 行）且超过 zipSplitRows（8 行），共 19 行 -> 3 卷 ZIP（8 + 8 + 3）
	wZip, err := newStreamingExportWriter(store, "usage_big", []string{"RowNo", "Val"}, 5, 8)
	require.NoError(t, err)
	for i := 1; i <= 19; i++ {
		require.NoError(t, wZip.WriteRow([]string{string(rune('0' + (i % 10))), "v"}))
	}
	zipPath, format, parts, err := wZip.Finish()
	require.NoError(t, err)
	require.Equal(t, UsageExportFormatZIP, format)
	require.Equal(t, 3, parts)

	zr, err := zip.OpenReader(zipPath)
	require.NoError(t, err)
	defer func() { _ = zr.Close() }()
	require.Len(t, zr.File, 3)

	expectedCounts := []int{9, 9, 4} // header + 8, header + 8, header + 3
	for idx, f := range zr.File {
		require.True(t, strings.HasSuffix(filepath.Base(f.Name), ".csv"))
		rc, err := f.Open()
		require.NoError(t, err)
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		require.NoError(t, err)
		require.True(t, bytes.HasPrefix(data, utf8BOM), "every split csv part must carry UTF-8 BOM for Excel")
		rows, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
		require.NoError(t, err)
		require.Len(t, rows, expectedCounts[idx])
	}
}

func TestUsageExportService_DualLaneRoutingAndValidation(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:                  true,
			FastLaneConcurrency:      3,
			SlowLaneConcurrency:      1,
			SlowLaneRowThreshold:     100000,
			UserDetailMaxRangeDays:   31,
			UserSummaryMaxRangeDays:  90,
			AdminDetailMaxRangeDays:  31,
			AdminSummaryMaxRangeDays: 180,
			UserMaxRows:              5000000,
			AdminMaxRows:             5000000,
			UserHourlyLimit:          6,
			FileTTLHours:             24,
		},
	}

	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	repo := newStubExportRepo()
	reader := &stubExportReader{estimatedRows: 3841525}
	store := newStubExportFileStore(t)

	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	svc.nowFunc = func() time.Time { return now }

	// 1. 超过 10 万行估算的明细任务自动路由到慢车道
	taskSlow, err := svc.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeDetail,
		CreatedBy:  1416,
		Filters: UsageExportFilters{
			StartTime: now.Add(-30 * 24 * time.Hour),
			EndTime:   now,
		},
		Timezone: "Asia/Shanghai",
	})
	require.NoError(t, err)
	require.Equal(t, UsageExportLaneSlow, taskSlow.Lane)
	require.Equal(t, int64(3841525), taskSlow.EstimatedRows)
	require.Equal(t, now.Add(-5*time.Second), taskSlow.SnapshotEndAt)

	// 2. 小于等于 10 万行估算的明细任务自动路由到快车道
	reader.estimatedRows = 12000
	taskFast, err := svc.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeDetail,
		CreatedBy:  592,
		Filters: UsageExportFilters{
			StartTime: now.Add(-7 * 24 * time.Hour),
			EndTime:   now,
		},
	})
	require.NoError(t, err)
	require.Equal(t, UsageExportLaneFast, taskFast.Lane)

	// 3. 用户端明细超 31 天拒绝
	_, err = svc.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeDetail,
		CreatedBy:  592,
		Filters: UsageExportFilters{
			StartTime: now.Add(-40 * 24 * time.Hour),
			EndTime:   now,
		},
	})
	require.Error(t, err)

	// 4. 用户端汇总允许 90 天且默认走快车道
	taskSum, err := svc.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeSummary,
		CreatedBy:  592,
		Filters: UsageExportFilters{
			StartTime: now.Add(-89 * 24 * time.Hour),
			EndTime:   now,
		},
	})
	require.NoError(t, err)
	require.Equal(t, UsageExportLaneFast, taskSum.Lane)
	require.Equal(t, []string{UsageExportDimDay, UsageExportDimAPIKey, UsageExportDimModel}, taskSum.SummaryGroupBy)

	// 5. 法国只读从库不可用且不回退主库时直接拒绝
	reader.readSourceErr = ErrUsageExportReadDBUnavailable
	_, err = svc.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeSummary,
		CreatedBy:  592,
		Filters: UsageExportFilters{
			StartTime: now.Add(-24 * time.Hour),
			EndTime:   now,
		},
	})
	require.ErrorIs(t, err, ErrUsageExportReadDBUnavailable)
}

func TestUsageExportService_SummaryAdaptiveSliceSplitOnRecoveryConflict(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:      true,
			BatchSleepMs: 1,
		},
	}
	repo := newStubExportRepo()
	store := newStubExportFileStore(t)

	// 模拟法国从库：超过 6 小时的切片一律报 conflict with recovery，<= 6 小时成功返回 1 条聚合数据
	var sliceCalls int
	reader := &stubExportReader{
		dicts: &UsageExportDictionaries{
			Users:    map[int64]UsageExportUserLabel{},
			APIKeys:  map[int64]string{10: "prod-key"},
			Groups:   map[int64]string{},
			Accounts: map[int64]string{},
		},
		summaryFn: func(sliceStart, sliceEnd time.Time) ([]UsageExportSummaryRow, error) {
			sliceCalls++
			if sliceEnd.Sub(sliceStart) > 6*time.Hour {
				return nil, ErrUsageExportRecoveryConflict
			}
			return []UsageExportSummaryRow{
				{
					Day:          "2026-12-24",
					APIKeyID:     10,
					Model:        "gpt-6.3-astra",
					Requests:     100,
					InputTokens:  1000,
					OutputTokens: 200,
					OriginalCost: 1.5,
					BilledCost:   2.0,
				},
			}, nil
		},
	}

	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, loc)
	end := time.Date(2026, 12, 25, 0, 0, 0, 0, loc)

	uid := int64(1416)
	task := &UsageExportTask{
		ID:             99,
		Scope:          UsageExportScopeUser,
		ExportType:     UsageExportTypeSummary,
		Status:         UsageExportStatusRunning,
		CreatedBy:      uid,
		Filters:        UsageExportFilters{StartTime: start, EndTime: end, UserID: &uid},
		SummaryGroupBy: []string{UsageExportDimDay, UsageExportDimAPIKey, UsageExportDimModel},
		Timezone:       "Asia/Shanghai",
		SnapshotEndAt:  end,
	}
	repo.tasks[task.ID] = task

	rowsCount, tempPath, format, parts, err := svc.executeSummaryTask(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, int64(1), rowsCount)
	require.Equal(t, UsageExportFormatCSV, format)
	require.Equal(t, 1, parts)
	// 24h -> 失败 -> 2x12h 失败 -> 4x6h 成功 = 共 7 次调用，且 4 个 6h 切片被合并成 1 行（400 requests, $8.00）
	require.Equal(t, 7, sliceCalls)

	data, err := os.ReadFile(tempPath)
	require.NoError(t, err)
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, "2026-12-24", records[1][0])
	require.Equal(t, "prod-key", records[1][1])
	require.Equal(t, "gpt-6.3-astra", records[1][2])
	require.Equal(t, "400", records[1][3])
	require.Equal(t, "8.000000", records[1][10])
}

func TestUsageExportService_DownloadTokenSecurity(t *testing.T) {
	cfg := &config.Config{JWT: config.JWTConfig{Secret: "super-secret-jwt-key"}}
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	svc := NewUsageExportService(nil, nil, nil, nil, nil, cfg)
	svc.nowFunc = func() time.Time { return now }

	token := svc.SignDownloadToken(42, UsageExportScopeUser, 1416)
	scope, uid, ok := svc.VerifyDownloadToken(42, token)
	require.True(t, ok)
	require.Equal(t, UsageExportScopeUser, scope)
	require.Equal(t, int64(1416), uid)

	// 错误的 taskID 必须拒绝
	_, _, ok = svc.VerifyDownloadToken(43, token)
	require.False(t, ok)

	// 篡改签名必须拒绝
	_, _, ok = svc.VerifyDownloadToken(42, token+"x")
	require.False(t, ok)

	// 过期后必须拒绝
	svc.nowFunc = func() time.Time { return now.Add(3 * time.Minute) }
	_, _, ok = svc.VerifyDownloadToken(42, token)
	require.False(t, ok)
}

func TestUsageExportRowFormatting_UserAndAdminParity(t *testing.T) {
	loc := time.UTC
	groupID := int64(33)
	channelID := int64(7)
	entitlementID := int64(4810)
	mismatch := true
	accMult := 1.25
	firstToken := 12
	dicts := &UsageExportDictionaries{
		Users:    map[int64]UsageExportUserLabel{1416: {Email: "alice@test.com", Username: "Alice"}},
		APIKeys:  map[int64]string{10: "demo-key"},
		Groups:   map[int64]string{33: "gpt-plus"},
		Accounts: map[int64]string{20: "upstream-acc"},
	}

	// 1. User row: derives "image" billing mode from legacy image_count > 0, respects exposed channel response model,
	//    shows requested_reasoning_effort (never leaking clamped upstream reasoning_effort), and falls back FirstSSEEventMs to FirstTokenMs.
	userRow := &UsageExportDetailRow{
		ID:                    1,
		CreatedAt:             time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		UserID:                1416,
		APIKeyID:              10,
		GroupID:               &groupID,
		ChannelID:             &channelID,
		Model:                 "gpt-image-2",
		UpstreamResponseModel: "gpt-image-2-2026",
		ReasoningEffort:       "medium",
		RequestedReasoning:    "xhigh",
		ImageCount:            1,
		RateMultiplier:        1.5,
		ActualCost:            0.3,
		TotalCost:             0.2,
		FirstTokenMs:          &firstToken,
		DurationMs:            345,
	}
	uCells := formatUserDetailRow(userRow, dicts, map[int64]bool{7: true}, loc)
	require.Equal(t, "demo-key", uCells[1])
	require.Equal(t, "gpt-plus", uCells[2])
	require.Equal(t, "gpt-image-2-2026", uCells[3])
	require.Equal(t, "xhigh", uCells[4])
	require.Equal(t, "image", uCells[8])
	require.Equal(t, "0.30000000", uCells[14])
	require.Equal(t, "0.20000000", uCells[15])
	require.Equal(t, "12", uCells[17])
	require.Equal(t, "12", uCells[18])

	// 2. Admin row: keeps requested/sent/response/mismatch and numeric cost breakdown
	adminRow := &UsageExportDetailRow{
		ID:                    2,
		CreatedAt:             time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC),
		UserID:                1416,
		APIKeyID:              10,
		AccountID:             20,
		GroupID:               &groupID,
		EntitlementID:         &entitlementID,
		Model:                 "gpt-6.3-astra",
		RequestedModel:        "gpt-6.3-astra",
		UpstreamModel:         "gpt-6.3-astra-preview",
		UpstreamResponseModel: "gpt-6.3-astra-2026",
		UpstreamModelMismatch: &mismatch,
		InputCost:             0.001,
		ImageInputCost:        0.02,
		ImageOutputCost:       0.12,
		RateMultiplier:        1.88,
		AccountRateMultiplier: &accMult,
		TotalCost:             0.141,
		ActualCost:            0.26508,
	}
	aCells := formatAdminDetailRow(adminRow, dicts, loc)
	require.Equal(t, []string{"alice@test.com", "Alice"}, aCells[1:3])
	require.Equal(t, []string{"gpt-6.3-astra", "gpt-6.3-astra-preview", "gpt-6.3-astra-2026", "yes"}, aCells[5:9])
	require.Equal(t, "4810", aCells[12])
	require.Equal(t, []string{"0.001000", "0.000000", "0.020000", "0.120000"}, aCells[21:25])

	// 3. Rate-limited reader delivers exact payload without corruption
	src := bytes.Repeat([]byte("abc12345"), 1024)
	out, err := io.ReadAll(NewRateLimitedReader(context.Background(), bytes.NewReader(src), 100*1024*1024))
	require.NoError(t, err)
	require.Equal(t, src, out)
}

func TestUsageExportService_EmptyDetailExportProducesValidHeaderCSV(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:             true,
			AutoZipRowThreshold: 100,
			ZipSplitRows:        500,
			BatchSize:           100,
			BatchSleepMs:        1,
		},
	}
	repo := newStubExportRepo()
	store := newStubExportFileStore(t)
	reader := &stubExportReader{
		dicts: &UsageExportDictionaries{
			Users:    map[int64]UsageExportUserLabel{},
			APIKeys:  map[int64]string{},
			Groups:   map[int64]string{},
			Accounts: map[int64]string{},
		},
	}
	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	uid := int64(42)
	start := time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	task := &UsageExportTask{
		ID:            108,
		Scope:         UsageExportScopeUser,
		ExportType:    UsageExportTypeDetail,
		Status:        UsageExportStatusRunning,
		CreatedBy:     uid,
		Filters:       UsageExportFilters{StartTime: start, EndTime: end, UserID: &uid},
		Timezone:      "UTC",
		SnapshotEndAt: end,
	}
	repo.tasks[task.ID] = task

	rowsCount, tempPath, format, parts, err := svc.executeDetailTask(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, int64(0), rowsCount)
	require.Equal(t, UsageExportFormatCSV, format)
	require.Equal(t, 1, parts)

	data, err := os.ReadFile(tempPath)
	require.NoError(t, err)
	require.True(t, bytes.HasPrefix(data, utf8BOM))
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.Equal(t, userDetailCSVHeaders(), records[0])
}

func TestUsageExportService_DeepReviewFixes_SlowLaneChainingCancelOrphanAndDownloadCap(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:                true,
			FastLaneConcurrency:    3,
			SlowLaneConcurrency:    1,
			UserDetailMaxRangeDays: 31,
			UserHourlyLimit:        10,
			BatchSize:              100,
			BatchSleepMs:           1,
			FileTTLHours:           24,
		},
	}

	// 1. 慢车道（cap=1）释放槽位后立刻续跑下一条排队任务（不依赖定时器）
	repo := newStubExportRepo()
	store := newStubExportFileStore(t)
	reader := &stubExportReader{
		dicts: &UsageExportDictionaries{
			Users:    map[int64]UsageExportUserLabel{},
			APIKeys:  map[int64]string{},
			Groups:   map[int64]string{},
			Accounts: map[int64]string{},
		},
	}
	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	now := time.Date(2026, 12, 25, 16, 0, 0, 0, time.UTC)
	svc.nowFunc = func() time.Time { return now }

	for _, id := range []int64{1, 2} {
		uid := id
		task := &UsageExportTask{
			ID:            id,
			Scope:         UsageExportScopeUser,
			ExportType:    UsageExportTypeDetail,
			Lane:          UsageExportLaneSlow,
			Status:        UsageExportStatusPending,
			CreatedBy:     uid,
			Filters:       UsageExportFilters{StartTime: now.Add(-24 * time.Hour), EndTime: now, UserID: &uid},
			Timezone:      "UTC",
			SnapshotEndAt: now,
		}
		repo.tasks[id] = task
		repo.pendingQueue = append(repo.pendingQueue, task)
	}

	svc.dispatchLane(UsageExportLaneSlow)
	require.Eventually(t, func() bool {
		repo.mu.Lock()
		defer repo.mu.Unlock()
		return repo.tasks[1].Status == UsageExportStatusSucceeded && repo.tasks[2].Status == UsageExportStatusSucceeded
	}, 2*time.Second, 20*time.Millisecond)
	svc.Stop()

	// 2. 并发取消发生在 MarkTaskSucceeded 时，必须清理孤儿文件不留垃圾
	repo2 := newStubExportRepo()
	store2 := newStubExportFileStore(t)
	repo2.onMarkSucc = func(taskID int64) bool {
		repo2.tasks[taskID].Status = UsageExportStatusCanceled
		return false
	}
	svc2 := NewUsageExportService(repo2, reader, store2, nil, nil, cfg)
	uid := int64(9)
	tCancel := &UsageExportTask{
		ID:            55,
		Scope:         UsageExportScopeUser,
		ExportType:    UsageExportTypeDetail,
		Lane:          UsageExportLaneFast,
		Status:        UsageExportStatusRunning,
		CreatedBy:     uid,
		Filters:       UsageExportFilters{StartTime: now.Add(-24 * time.Hour), EndTime: now, UserID: &uid},
		Timezone:      "UTC",
		SnapshotEndAt: now,
	}
	repo2.tasks[55] = tCancel
	svc2.runTask(tCancel)
	store2.mu.Lock()
	require.Empty(t, store2.saved, "orphan file must be deleted when MarkTaskSucceeded loses cancel race")
	store2.mu.Unlock()

	// 3. 秋季夏令时（DST）31 天 + 1 小时合法范围不被误拒；32 天仍被拒绝
	dstTask, err := svc2.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeDetail,
		CreatedBy:  100,
		Filters: UsageExportFilters{
			StartTime: now.Add(-(31*24*time.Hour + time.Hour)),
			EndTime:   now,
		},
	})
	require.NoError(t, err)
	require.NotNil(t, dstTask)

	_, err = svc2.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeDetail,
		CreatedBy:  101,
		Filters: UsageExportFilters{
			StartTime: now.Add(-32 * 24 * time.Hour),
			EndTime:   now,
		},
	})
	require.Error(t, err)
	svc2.Stop()

	// 4. 本地并发下载槽位限流保护（满 8 并发后第 9 个返回 false，释放后恢复）
	releases := make([]func(), 0, defaultUsageExportMaxConcurrentDownloads)
	for i := 0; i < defaultUsageExportMaxConcurrentDownloads; i++ {
		rel, ok := svc2.AcquireDownloadSlot()
		require.True(t, ok)
		releases = append(releases, rel)
	}
	_, ok := svc2.AcquireDownloadSlot()
	require.False(t, ok)
	releases[0]()
	relExtra, ok := svc2.AcquireDownloadSlot()
	require.True(t, ok)
	relExtra()
	for _, r := range releases[1:] {
		r()
	}

	// 5. 普通用户侧失败文案脱敏，绝不泄露内部从库 IP/路径/SQL；管理员保留诊断细节
	rawInfraErr := io.ErrUnexpectedEOF
	userMsg := formatTaskFailureMessage(UsageExportScopeUser, rawInfraErr)
	require.NotContains(t, userMsg, "EOF")
	require.Contains(t, userMsg, "temporary server error")
	require.Equal(t, ErrUsageExportMaxRowsExceeded.Message, formatTaskFailureMessage(UsageExportScopeUser, ErrUsageExportMaxRowsExceeded))
	require.Contains(t, formatTaskFailureMessage(UsageExportScopeAdmin, rawInfraErr), "EOF")

	// 6. UsageExportUserEnabled 写入系统设置时正确落库
	bmRepo := &bmUpdateRepoStub{}
	settingSvc := NewSettingService(bmRepo, cfg)
	require.NoError(t, settingSvc.UpdateSettings(context.Background(), &SystemSettings{
		UsageExportUserEnabled:       true,
		ReferralCreditConversionRate: 1,
	}))
	require.Equal(t, "true", bmRepo.updates[SettingKeyUsageExportUserEnabled])
}

func TestUsageExportPrivacy_NeverLeaksUpstreamAccountsCostsOrInfraToUsers(t *testing.T) {
	// 1. 普通用户明细表头严禁包含任何上游账号、上游模型、上游端点、成本倍率/成本价、套餐 ID 或请求 ID
	uDetailHeaders := strings.ToLower(strings.Join(userDetailCSVHeaders(), "|"))
	for _, forbidden := range []string{
		"account", "upstream", "entitlement", "billing source", "request id", "user agent",
	} {
		require.NotContains(t, uDetailHeaders, forbidden, "user detail header leaked forbidden term %q", forbidden)
	}

	// 2. 普通用户汇总表头严禁包含上游账号、账号成本或用户邮箱
	uSummaryHeaders := strings.ToLower(strings.Join(
		summaryCSVHeaders([]string{UsageExportDimDay, UsageExportDimAPIKey, UsageExportDimModel, UsageExportDimGroup, UsageExportDimBillingMode}, false),
		"|",
	))
	for _, forbidden := range []string{"account", "upstream", "entitlement", "user email"} {
		require.NotContains(t, uSummaryHeaders, forbidden, "user summary header leaked forbidden term %q", forbidden)
	}

	// 3. 普通用户汇总维度严禁传入 account / user / entitlement
	for _, dim := range []string{UsageExportDimAccount, UsageExportDimUser, UsageExportDimEntitlement} {
		_, err := NormalizeSummaryGroupBy(UsageExportScopeUser, []string{UsageExportDimDay, dim})
		require.Error(t, err)
	}

	// 4. 普通用户明细行即使底层 row 带有上游账号/上游模型/上游端点/上游成本，也绝不能出现在输出单元格中
	accMult := 0.35
	accCost := 0.012345
	mismatch := true
	userRow := &UsageExportDetailRow{
		ID:                    9,
		CreatedAt:             time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
		UserID:                1416,
		APIKeyID:              10,
		AccountID:             88,
		Model:                 "gpt-6.3-astra",
		RequestedModel:        "gpt-6.3-astra",
		UpstreamModel:         "secret-upstream-alias",
		UpstreamResponseModel: "secret-upstream-response",
		UpstreamModelMismatch: &mismatch,
		UpstreamEndpoint:      "https://secret-upstream.internal/v1/responses",
		ReasoningEffort:       "low",
		RequestedReasoning:    "high",
		RequestID:             "req_secret_internal_999",
		RateMultiplier:        1.8,
		AccountRateMultiplier: &accMult,
		AccountStatsCost:      &accCost,
		TotalCost:             0.10,
		ActualCost:            0.18,
	}
	dicts := &UsageExportDictionaries{
		Users:    map[int64]UsageExportUserLabel{1416: {Email: "secret@user.com"}},
		APIKeys:  map[int64]string{10: "client-key"},
		Groups:   map[int64]string{},
		Accounts: map[int64]string{88: "secret-flux-account"},
	}
	joinedRow := strings.Join(formatUserDetailRow(userRow, dicts, map[int64]bool{}, time.UTC), "|")
	for _, secret := range []string{
		"secret-flux-account",
		"secret-upstream-alias",
		"secret-upstream-response",
		"secret-upstream.internal",
		"req_secret_internal_999",
		"0.012345",
		"0.35",
		"low",
	} {
		require.NotContains(t, joinedRow, secret, "user detail row leaked %q", secret)
	}
	require.Contains(t, joinedRow, "gpt-6.3-astra")
	require.Contains(t, joinedRow, "high")

	// 5. Service CreateTask 纵深防御：scope=user 强制清空上游/管理端筛选字段并锁定 requested 口径
	repo := newStubExportRepo()
	reader := &stubExportReader{}
	store := newStubExportFileStore(t)
	cfg := &config.Config{UsageExport: config.UsageExportConfig{Enabled: true, UserDetailMaxRangeDays: 31, UserHourlyLimit: 6}}
	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	svc.nowFunc = func() time.Time { return now }
	accID := int64(88)
	entID := int64(55)
	task, err := svc.CreateTask(context.Background(), CreateUsageExportTaskInput{
		Scope:      UsageExportScopeUser,
		ExportType: UsageExportTypeDetail,
		CreatedBy:  1416,
		Filters: UsageExportFilters{
			StartTime:             now.Add(-24 * time.Hour),
			EndTime:               now,
			AccountID:             &accID,
			EntitlementID:         &entID,
			ModelFilterSource:     "upstream",
			UpstreamModelMismatch: &mismatch,
			RequestID:             "req_secret",
		},
	})
	require.NoError(t, err)
	require.Nil(t, task.Filters.AccountID)
	require.Nil(t, task.Filters.EntitlementID)
	require.Nil(t, task.Filters.UpstreamModelMismatch)
	require.Empty(t, task.Filters.RequestID)
	require.Equal(t, "requested", task.Filters.ModelFilterSource)
	svc.Stop()

	// 6. 普通用户失败文案绝不提及 standby / replica / read-only database 等底层拓扑词
	for _, infraErr := range []error{ErrUsageExportReadDBUnavailable, ErrUsageExportRecoveryConflict} {
		msg := strings.ToLower(formatTaskFailureMessage(UsageExportScopeUser, infraErr))
		require.NotContains(t, msg, "standby")
		require.NotContains(t, msg, "replica")
		require.NotContains(t, msg, "read-only")
	}
}

func TestUsageExportService_ComputeInitialDetailWindow(t *testing.T) {
	// 小任务（<= 6000 行）：30 天内最多 7 天一窗，7 天内 1 窗搞定
	require.Equal(t, 7*24*time.Hour, computeInitialDetailWindow(30*24*time.Hour, 2000))
	require.Equal(t, 3*24*time.Hour, computeInitialDetailWindow(3*24*time.Hour, 2000))

	// 中等任务（205k 行 / 30 天 ≈ 6833 行/天）：约 21 小时一窗
	wMed := computeInitialDetailWindow(30*24*time.Hour, 205665)
	require.GreaterOrEqual(t, wMed, 20*time.Hour)
	require.LessOrEqual(t, wMed, 22*time.Hour)

	// 超大户（3.84M 行 / 30 天 ≈ 128k 行/天）：约 1 小时出头一窗
	wMega := computeInitialDetailWindow(30*24*time.Hour, 3840000)
	require.GreaterOrEqual(t, wMega, 60*time.Minute)
	require.LessOrEqual(t, wMega, 75*time.Minute)

	// 未知估算（0）：保守按 24 小时起步，不超过总跨度
	require.Equal(t, 24*time.Hour, computeInitialDetailWindow(30*24*time.Hour, 0))
	require.Equal(t, 6*time.Hour, computeInitialDetailWindow(6*time.Hour, 0))
}

func TestUsageExportService_DetailAdaptiveWindowSplitAndOrdering(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:             true,
			AutoZipRowThreshold: 1000,
			ZipSplitRows:        5000,
			BatchSize:           100,
			BatchSleepMs:        1,
		},
	}
	repo := newStubExportRepo()
	store := newStubExportFileStore(t)

	start := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC) // 48h

	// 准备 4 条分布在不同半天内的记录，确保拆分后严格保持时间倒序、不重不漏
	allRows := []UsageExportDetailRow{
		{ID: 40, CreatedAt: time.Date(2026, 12, 21, 20, 0, 0, 0, time.UTC), UserID: 1, APIKeyID: 10, Model: "m4"},
		{ID: 30, CreatedAt: time.Date(2026, 12, 21, 6, 0, 0, 0, time.UTC), UserID: 1, APIKeyID: 10, Model: "m3"},
		{ID: 20, CreatedAt: time.Date(2026, 12, 20, 18, 0, 0, 0, time.UTC), UserID: 1, APIKeyID: 10, Model: "m2"},
		{ID: 10, CreatedAt: time.Date(2026, 12, 20, 4, 0, 0, 0, time.UTC), UserID: 1, APIKeyID: 10, Model: "m1"},
	}

	var leafWindows [][2]time.Time
	conflictOnce := false
	reader := &stubExportReader{
		dicts: &UsageExportDictionaries{
			Users:    map[int64]UsageExportUserLabel{},
			APIKeys:  map[int64]string{10: "key-10"},
			Groups:   map[int64]string{},
			Accounts: map[int64]string{},
		},
		detailSliceFn: func(sliceStart, sliceEnd time.Time, _ int) ([]UsageExportDetailRow, bool, error) {
			dur := sliceEnd.Sub(sliceStart)
			// 第一个 24h 窗口模拟行数超限 truncated=true -> 必须先导出 [12h, 24h) 再导出 [0h, 12h)
			if sliceStart.Equal(start.Add(24*time.Hour)) && dur > 12*time.Hour {
				return nil, true, nil
			}
			// 较旧的 12h 窗口首次模拟从库冲突 -> 必须触发拆窗并刷新心跳
			if sliceEnd.Equal(start.Add(24*time.Hour)) && dur > 6*time.Hour && !conflictOnce {
				conflictOnce = true
				return nil, false, ErrUsageExportRecoveryConflict
			}
			leafWindows = append(leafWindows, [2]time.Time{sliceStart, sliceEnd})
			var matched []UsageExportDetailRow
			for _, r := range allRows {
				if !r.CreatedAt.Before(sliceStart) && r.CreatedAt.Before(sliceEnd) {
					matched = append(matched, r)
				}
			}
			return matched, false, nil
		},
	}

	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	uid := int64(1)
	task := &UsageExportTask{
		ID:            201,
		Scope:         UsageExportScopeUser,
		ExportType:    UsageExportTypeDetail,
		Status:        UsageExportStatusRunning,
		CreatedBy:     uid,
		EstimatedRows: 0, // 按 24h 初始窗测试拆窗与 AIMD 收缩
		Filters:       UsageExportFilters{StartTime: start, EndTime: end, UserID: &uid},
		Timezone:      "UTC",
		SnapshotEndAt: end,
	}
	repo.tasks[task.ID] = task

	rowsCount, tempPath, format, parts, err := svc.executeDetailTask(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, int64(4), rowsCount)
	require.Equal(t, UsageExportFormatCSV, format)
	require.Equal(t, 1, parts)
	require.GreaterOrEqual(t, repo.heartbeats, 2, "must refresh heartbeat on overflow & conflict splits")

	// 验证所有叶子时间窗首尾严密衔接、严格倒序、无交叠无遗漏
	require.NotEmpty(t, leafWindows)
	require.Equal(t, end, leafWindows[0][1])
	for i := 1; i < len(leafWindows); i++ {
		require.Equal(t, leafWindows[i-1][0], leafWindows[i][1], "adjacent leaf windows must meet seamlessly")
	}
	require.Equal(t, start, leafWindows[len(leafWindows)-1][0])

	// 验证 CSV 输出严格保持时间倒序（m4 -> m3 -> m2 -> m1）
	data, err := os.ReadFile(tempPath)
	require.NoError(t, err)
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 5) // 1 header + 4 rows
	require.Equal(t, "m4", records[1][3])
	require.Equal(t, "m3", records[2][3])
	require.Equal(t, "m2", records[3][3])
	require.Equal(t, "m1", records[4][3])
}

func TestUsageExportService_DetailMinWindowFallsBackToKeyset(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:             true,
			AutoZipRowThreshold: 1000,
			ZipSplitRows:        5000,
			BatchSize:           2,
			BatchSleepMs:        1,
		},
	}
	repo := newStubExportRepo()
	store := newStubExportFileStore(t)

	start := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	end := start.Add(45 * time.Second) // <= 1m 最小时间窗

	reader := &stubExportReader{
		dicts: &UsageExportDictionaries{
			Users:    map[int64]UsageExportUserLabel{},
			APIKeys:  map[int64]string{10: "key-10"},
			Groups:   map[int64]string{},
			Accounts: map[int64]string{},
		},
		detailSliceFn: func(time.Time, time.Time, int) ([]UsageExportDetailRow, bool, error) {
			// 模拟极高密度单分钟仍超限 -> 触发 Keyset 分页兜底
			return nil, true, nil
		},
		detailBatches: [][]UsageExportDetailRow{
			{
				{ID: 103, CreatedAt: start.Add(40 * time.Second), UserID: 1, APIKeyID: 10, Model: "m3"},
				{ID: 102, CreatedAt: start.Add(20 * time.Second), UserID: 1, APIKeyID: 10, Model: "m2"},
			},
			{
				{ID: 101, CreatedAt: start.Add(5 * time.Second), UserID: 1, APIKeyID: 10, Model: "m1"},
			},
		},
	}

	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	uid := int64(1)
	task := &UsageExportTask{
		ID:            202,
		Scope:         UsageExportScopeUser,
		ExportType:    UsageExportTypeDetail,
		Status:        UsageExportStatusRunning,
		CreatedBy:     uid,
		Filters:       UsageExportFilters{StartTime: start, EndTime: end, UserID: &uid},
		Timezone:      "UTC",
		SnapshotEndAt: end,
	}
	repo.tasks[task.ID] = task

	rowsCount, tempPath, _, _, err := svc.executeDetailTask(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, int64(3), rowsCount)
	require.Equal(t, 2, reader.detailCalls)

	data, err := os.ReadFile(tempPath)
	require.NoError(t, err)
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 4)
	require.Equal(t, "m3", records[1][3])
	require.Equal(t, "m2", records[2][3])
	require.Equal(t, "m1", records[3][3])
}

func TestUsageExportService_BuildSummarySlices(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	start := time.Date(2026, 9, 30, 0, 0, 0, 0, loc)
	end := time.Date(2026, 12, 29, 0, 0, 0, 0, loc) // 90 days

	// 1. 中等用户（90 天 54 万行 = 6000 行/天）：每 4 天合一片 -> 23 片，严密衔接
	med := buildSummarySlices(start, end, loc, 540000)
	require.Equal(t, 23, len(med))
	require.Equal(t, start, med[0].start)
	for i := 1; i < len(med); i++ {
		require.Equal(t, med[i-1].end, med[i].start)
	}
	require.Equal(t, end, med[len(med)-1].end)

	// 2. 轻量用户（90 天 3000 行）：封顶每 14 天一片 -> 7 片
	small := buildSummarySlices(start, end, loc, 3000)
	require.Equal(t, 7, len(small))
	require.Equal(t, start, small[0].start)
	require.Equal(t, end, small[len(small)-1].end)

	// 3. 超高密度全站（2 天 32 万行 = 16 万行/天）：每天预拆 4 片（6h）-> 8 片
	denseStart := time.Date(2026, 12, 20, 0, 0, 0, 0, loc)
	denseEnd := time.Date(2026, 12, 22, 0, 0, 0, 0, loc)
	dense := buildSummarySlices(denseStart, denseEnd, loc, 320000)
	require.Equal(t, 8, len(dense))
	require.Equal(t, denseStart, dense[0].start)
	for i := 1; i < len(dense); i++ {
		require.Equal(t, dense[i-1].end, dense[i].start)
	}
	require.Equal(t, denseEnd, dense[len(dense)-1].end)

	// 4. 未知行数（0）：保守按天切分（90 天 = 90 片）
	fallback := buildSummarySlices(start, end, loc, 0)
	require.Equal(t, 90, len(fallback))
}

func TestUsageExportService_SummaryConcurrentMultiDayAggregationAndSplit(t *testing.T) {
	cfg := &config.Config{
		JWT: config.JWTConfig{Secret: "test-secret"},
		UsageExport: config.UsageExportConfig{
			Enabled:      true,
			BatchSleepMs: 1,
		},
	}
	repo := newStubExportRepo()
	store := newStubExportFileStore(t)

	loc, err := time.LoadLocation("Asia/Shanghai")
	require.NoError(t, err)
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, loc)
	end := time.Date(2026, 12, 17, 0, 0, 0, 0, loc) // 16 days

	var (
		mu             sync.Mutex
		inFlight       int
		maxInFlight    int
		conflictInject bool
	)
	reader := &stubExportReader{
		dicts: &UsageExportDictionaries{
			Users:    map[int64]UsageExportUserLabel{},
			APIKeys:  map[int64]string{10: "prod-key"},
			Groups:   map[int64]string{},
			Accounts: map[int64]string{},
		},
		summaryFn: func(sliceStart, sliceEnd time.Time) ([]UsageExportSummaryRow, error) {
			mu.Lock()
			inFlight++
			if inFlight > maxInFlight {
				maxInFlight = inFlight
			}
			doConflict := false
			if !conflictInject && sliceEnd.Sub(sliceStart) > 2*24*time.Hour {
				conflictInject = true
				doConflict = true
			}
			mu.Unlock()

			time.Sleep(15 * time.Millisecond)

			mu.Lock()
			inFlight--
			mu.Unlock()

			if doConflict {
				return nil, ErrUsageExportRecoveryConflict
			}

			// 按该片覆盖的小时数线性返回聚合量，验证无论是否拆片、并发合并后总量完全守恒
			hours := int64(math.Round(sliceEnd.Sub(sliceStart).Hours()))
			return []UsageExportSummaryRow{
				{
					Day:          "2026-12-01",
					APIKeyID:     10,
					Model:        "gpt-6.3-astra",
					Requests:     hours,
					InputTokens:  hours * 100,
					OutputTokens: hours * 20,
					OriginalCost: float64(hours) * 0.5,
					BilledCost:   float64(hours) * 1.0,
				},
			}, nil
		},
	}

	svc := NewUsageExportService(repo, reader, store, nil, nil, cfg)
	uid := int64(1)
	task := &UsageExportTask{
		ID:             301,
		Scope:          UsageExportScopeUser,
		ExportType:     UsageExportTypeSummary,
		Status:         UsageExportStatusRunning,
		CreatedBy:      uid,
		EstimatedRows:  96000, // 16 天 * 6000 行/天 -> 每 4 天 1 片，共 4 片并发跑 2 路
		Filters:        UsageExportFilters{StartTime: start, EndTime: end, UserID: &uid},
		SummaryGroupBy: []string{UsageExportDimDay, UsageExportDimAPIKey, UsageExportDimModel},
		Timezone:       "Asia/Shanghai",
		SnapshotEndAt:  end,
	}
	repo.tasks[task.ID] = task

	rowsCount, tempPath, format, parts, err := svc.executeSummaryTask(context.Background(), task)
	require.NoError(t, err)
	require.Equal(t, int64(1), rowsCount)
	require.Equal(t, UsageExportFormatCSV, format)
	require.Equal(t, 1, parts)
	require.Equal(t, 2, maxInFlight, "must utilize 2-way bounded concurrency without exceeding limit")
	require.GreaterOrEqual(t, repo.heartbeats, 1, "must refresh heartbeat on multi-day conflict split")

	// 16 天 * 24 小时 = 384 requests, $384.000000 精确守恒
	data, err := os.ReadFile(tempPath)
	require.NoError(t, err)
	records, err := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, utf8BOM))).ReadAll()
	require.NoError(t, err)
	require.Len(t, records, 2)
	require.Equal(t, "384", records[1][3])
	require.Equal(t, "384.000000", records[1][10])
}
