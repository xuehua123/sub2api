package service

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"go.uber.org/zap"
)

const (
	usageExportWorkerName  = "usage_export_worker"
	usageExportCleanupName = "usage_export_file_cleanup"
)

// UsageExportService 负责使用记录异步导出任务的全生命周期管理：
//   - 控制面（任务元信息、创建/取消/进度）写入主库
//   - 数据面（Keyset 游标明细 + 按天切片自适应汇总）读独立只读池（生产指向法国从库）
//   - 快慢双车道并发隔离（快车道 3 槽 + 慢车道 1 槽）
//   - 流式写盘 + 超 10 万行自动压缩 / 每 50 万行自动分卷 ZIP + 24 小时自动清盘
type UsageExportService struct {
	repo        UsageExportRepository
	reader      UsageExportReader
	store       UsageExportFileStore
	timingWheel *TimingWheelService
	channelSvc  *ChannelService
	cfg         *config.Config

	startOnce sync.Once
	stopOnce  sync.Once

	lifecycleMu sync.Mutex
	stopping    bool

	workerCtx    context.Context
	workerCancel context.CancelFunc
	wg           sync.WaitGroup

	fastSem     chan struct{}
	slowSem     chan struct{}
	downloadSem chan struct{}

	nowFunc func() time.Time
}

const defaultUsageExportMaxConcurrentDownloads = 8

func NewUsageExportService(
	repo UsageExportRepository,
	reader UsageExportReader,
	store UsageExportFileStore,
	timingWheel *TimingWheelService,
	channelSvc *ChannelService,
	cfg *config.Config,
) *UsageExportService {
	workerCtx, workerCancel := context.WithCancel(context.Background())
	svc := &UsageExportService{
		repo:         repo,
		reader:       reader,
		store:        store,
		timingWheel:  timingWheel,
		channelSvc:   channelSvc,
		cfg:          cfg,
		workerCtx:    workerCtx,
		workerCancel: workerCancel,
		nowFunc:      time.Now,
	}
	svc.fastSem = make(chan struct{}, svc.fastLaneConcurrency())
	svc.slowSem = make(chan struct{}, svc.slowLaneConcurrency())
	svc.downloadSem = make(chan struct{}, defaultUsageExportMaxConcurrentDownloads)
	return svc
}

// AcquireDownloadSlot 限制本地流式下载并发数（默认全局最多 8 个并发，配合单路 10 MB/s 封顶出口带宽 <= 80 MB/s）。
// S3/R2 预签名直链不走服务器带宽，无需占用此槽位。
func (s *UsageExportService) AcquireDownloadSlot() (func(), bool) {
	if s == nil || s.downloadSem == nil {
		return func() {}, true
	}
	select {
	case s.downloadSem <- struct{}{}:
		var once sync.Once
		return func() {
			once.Do(func() { <-s.downloadSem })
		}, true
	default:
		return nil, false
	}
}

func (s *UsageExportService) now() time.Time {
	if s != nil && s.nowFunc != nil {
		return s.nowFunc()
	}
	return time.Now()
}

func (s *UsageExportService) enabled() bool {
	return s != nil && (s.cfg == nil || s.cfg.UsageExport.Enabled)
}

func (s *UsageExportService) fastLaneConcurrency() int {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.FastLaneConcurrency > 0 {
		return s.cfg.UsageExport.FastLaneConcurrency
	}
	return 3
}

func (s *UsageExportService) slowLaneConcurrency() int {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.SlowLaneConcurrency > 0 {
		return s.cfg.UsageExport.SlowLaneConcurrency
	}
	return 1
}

func (s *UsageExportService) slowLaneRowThreshold() int64 {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.SlowLaneRowThreshold > 0 {
		return s.cfg.UsageExport.SlowLaneRowThreshold
	}
	return 100000
}

func (s *UsageExportService) autoZipRowThreshold() int64 {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.AutoZipRowThreshold > 0 {
		return s.cfg.UsageExport.AutoZipRowThreshold
	}
	return 100000
}

func (s *UsageExportService) zipSplitRows() int64 {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.ZipSplitRows > 0 {
		return s.cfg.UsageExport.ZipSplitRows
	}
	return 500000
}

func (s *UsageExportService) batchSize() int {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.BatchSize > 0 {
		return s.cfg.UsageExport.BatchSize
	}
	return 10000
}

func (s *UsageExportService) batchSleep() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.BatchSleepMs > 0 {
		return time.Duration(s.cfg.UsageExport.BatchSleepMs) * time.Millisecond
	}
	return 20 * time.Millisecond
}

func (s *UsageExportService) workerInterval() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.WorkerIntervalSeconds > 0 {
		return time.Duration(s.cfg.UsageExport.WorkerIntervalSeconds) * time.Second
	}
	return 2 * time.Second
}

func (s *UsageExportService) taskTimeout() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.TaskTimeoutSeconds > 0 {
		return time.Duration(s.cfg.UsageExport.TaskTimeoutSeconds) * time.Second
	}
	return 30 * time.Minute
}

func (s *UsageExportService) staleRunningSeconds() int64 {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.StaleRunningSeconds > 0 {
		return s.cfg.UsageExport.StaleRunningSeconds
	}
	return 120
}

func (s *UsageExportService) fileTTL() time.Duration {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.FileTTLHours > 0 {
		return time.Duration(s.cfg.UsageExport.FileTTLHours) * time.Hour
	}
	return 24 * time.Hour
}

func (s *UsageExportService) maxRangeDays(scope, exportType string) int {
	if s != nil && s.cfg != nil {
		if scope == UsageExportScopeAdmin {
			if exportType == UsageExportTypeSummary && s.cfg.UsageExport.AdminSummaryMaxRangeDays > 0 {
				return s.cfg.UsageExport.AdminSummaryMaxRangeDays
			}
			if s.cfg.UsageExport.AdminDetailMaxRangeDays > 0 {
				return s.cfg.UsageExport.AdminDetailMaxRangeDays
			}
		} else {
			if exportType == UsageExportTypeSummary && s.cfg.UsageExport.UserSummaryMaxRangeDays > 0 {
				return s.cfg.UsageExport.UserSummaryMaxRangeDays
			}
			if s.cfg.UsageExport.UserDetailMaxRangeDays > 0 {
				return s.cfg.UsageExport.UserDetailMaxRangeDays
			}
		}
	}
	if exportType == UsageExportTypeSummary {
		if scope == UsageExportScopeAdmin {
			return 180
		}
		return 90
	}
	return 31
}

func (s *UsageExportService) maxRows(scope string) int64 {
	if s != nil && s.cfg != nil {
		if scope == UsageExportScopeAdmin && s.cfg.UsageExport.AdminMaxRows > 0 {
			return s.cfg.UsageExport.AdminMaxRows
		}
		if scope == UsageExportScopeUser && s.cfg.UsageExport.UserMaxRows > 0 {
			return s.cfg.UsageExport.UserMaxRows
		}
	}
	return 5000000
}

func (s *UsageExportService) userHourlyLimit() int {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.UserHourlyLimit > 0 {
		return s.cfg.UsageExport.UserHourlyLimit
	}
	return 6
}

// DownloadRateLimitBytesPerSec 返回单下载连接的限速（字节/秒；0 表示不限速）。
func (s *UsageExportService) DownloadRateLimitBytesPerSec() int64 {
	if s != nil && s.cfg != nil && s.cfg.UsageExport.DownloadRateLimitMBps > 0 {
		return int64(s.cfg.UsageExport.DownloadRateLimitMBps) * 1024 * 1024
	}
	return 10 * 1024 * 1024
}

func (s *UsageExportService) Start() {
	if s == nil {
		return
	}
	if !s.enabled() {
		logger.LegacyPrintf("service.usage_export", "[UsageExport] not started (disabled)")
		return
	}
	if s.repo == nil || s.reader == nil || s.store == nil || s.timingWheel == nil {
		logger.LegacyPrintf("service.usage_export", "[UsageExport] not started (missing deps)")
		return
	}
	s.startOnce.Do(func() {
		s.timingWheel.ScheduleRecurring(usageExportWorkerName, s.workerInterval(), s.dispatchAllLanes)
		s.timingWheel.ScheduleRecurring(usageExportCleanupName, 30*time.Minute, s.cleanupExpiredFiles)
		logger.LegacyPrintf(
			"service.usage_export",
			"[UsageExport] started (fast_slots=%d slow_slots=%d batch=%d split_rows=%d storage=%s)",
			s.fastLaneConcurrency(), s.slowLaneConcurrency(), s.batchSize(), s.zipSplitRows(), s.store.Driver(),
		)
	})
}

func (s *UsageExportService) Stop() {
	if s == nil {
		return
	}
	s.stopOnce.Do(func() {
		s.lifecycleMu.Lock()
		s.stopping = true
		if s.workerCancel != nil {
			s.workerCancel()
		}
		s.lifecycleMu.Unlock()

		if s.timingWheel != nil {
			s.timingWheel.Cancel(usageExportWorkerName)
			s.timingWheel.Cancel(usageExportCleanupName)
		}
		done := make(chan struct{})
		go func() {
			s.wg.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			logger.L().Warn("usage_export: timed out waiting for workers to drain on shutdown")
		}
		if s.reader != nil {
			_ = s.reader.Close()
		}
		logger.LegacyPrintf("service.usage_export", "[UsageExport] stopped")
	})
}

// CreateTask 校验参数、检测只读库与磁盘配额、通过 EXPLAIN 做零 I/O 快慢车道分流并创建异步任务。
func (s *UsageExportService) CreateTask(ctx context.Context, input CreateUsageExportTaskInput) (*UsageExportTask, error) {
	if !s.enabled() {
		return nil, ErrUsageExportDisabled
	}
	if s.repo == nil || s.reader == nil || s.store == nil {
		return nil, ErrUsageExportDisabled
	}

	scope := strings.ToLower(strings.TrimSpace(input.Scope))
	if scope != UsageExportScopeUser && scope != UsageExportScopeAdmin {
		return nil, infraerrors.BadRequest("USAGE_EXPORT_INVALID_INPUT", "invalid scope")
	}
	exportType := strings.ToLower(strings.TrimSpace(input.ExportType))
	if exportType != UsageExportTypeSummary && exportType != UsageExportTypeDetail {
		return nil, infraerrors.BadRequest("USAGE_EXPORT_INVALID_INPUT", "export_type must be summary or detail")
	}
	if input.CreatedBy <= 0 {
		return nil, infraerrors.BadRequest("USAGE_EXPORT_INVALID_INPUT", "created_by is required")
	}
	if input.Filters.StartTime.IsZero() || input.Filters.EndTime.IsZero() || !input.Filters.EndTime.After(input.Filters.StartTime) {
		return nil, infraerrors.BadRequest("USAGE_EXPORT_INVALID_INPUT", "end_time must be after start_time")
	}

	maxDays := s.maxRangeDays(scope, exportType)
	// 预留 2 小时夏令时（DST）回拨余量，避免跨秋季夏令时的合法 31 天区间被误拒
	maxDur := time.Duration(maxDays)*24*time.Hour + 2*time.Hour
	if input.Filters.EndTime.Sub(input.Filters.StartTime) > maxDur {
		return nil, infraerrors.BadRequest("USAGE_EXPORT_RANGE_TOO_LARGE", fmt.Sprintf("date range cannot exceed %d days for %s export", maxDays, exportType))
	}

	tzName := strings.TrimSpace(input.Timezone)
	if tzName == "" {
		tzName = timezone.Name()
	}
	if _, err := time.LoadLocation(tzName); err != nil {
		tzName = timezone.Name()
	}

	var groupBy []string
	if exportType == UsageExportTypeSummary {
		normalized, err := NormalizeSummaryGroupBy(scope, input.SummaryGroupBy)
		if err != nil {
			return nil, err
		}
		groupBy = normalized
	}

	if scope == UsageExportScopeUser {
		// 纵深隐私防御：强制锁定本人 user_id 与客户端请求模型口径，
		// 清空所有管理端/上游专属筛选字段，杜绝任何路径下的跨用户或上游信息暴露。
		uid := input.CreatedBy
		input.Filters.UserID = &uid
		input.Filters.AccountID = nil
		input.Filters.EntitlementID = nil
		input.Filters.ModelFilterSource = usagestats.ModelSourceRequested
		input.Filters.UpstreamModelMismatch = nil
		input.Filters.RequestID = ""

		recentCount, err := s.repo.CountRecentTasksByCreator(ctx, input.CreatedBy, scope, s.now().Add(-time.Hour))
		if err != nil {
			return nil, err
		}
		if int(recentCount) >= s.userHourlyLimit() {
			return nil, ErrUsageExportRateLimited
		}
	}

	if err := s.store.CheckQuota(ctx); err != nil {
		return nil, err
	}

	readSource, err := s.reader.ResolveReadSource(ctx)
	if err != nil {
		return nil, err
	}

	// 锁定导出时间上限，避开毫秒级主从同步边界并防止导出期间新写入引发重复/漏行。
	now := s.now()
	snapshotEnd := input.Filters.EndTime
	safeCutoff := now.Add(-5 * time.Second)
	if snapshotEnd.After(safeCutoff) {
		if safeCutoff.After(input.Filters.StartTime) {
			snapshotEnd = safeCutoff
		} else {
			snapshotEnd = now
		}
	}

	// 零 I/O 快慢双车道分流 + 行数预估：
	// - 明细与汇总均用只读库 EXPLAIN 做零数据行扫描预估，辅助自适应切片大小；
	// - 汇总报表默认走快车道（仅超大管理端跨月全站无用户筛选走慢车道）
	// - 明细导出预估 > 10 万行进慢车道，<= 10 万行走快车道
	lane := UsageExportLaneFast
	var estimatedRows int64
	est, estErr := s.reader.EstimateDetailRows(ctx, input.Filters, snapshotEnd)
	if estErr == nil && est > 0 {
		estimatedRows = est
	}
	if exportType == UsageExportTypeDetail {
		if estErr == nil {
			if est > s.slowLaneRowThreshold() {
				lane = UsageExportLaneSlow
			}
		} else {
			// EXPLAIN 失败时按时间跨度保守降级：> 7 天进慢车道。
			if snapshotEnd.Sub(input.Filters.StartTime) > 7*24*time.Hour {
				lane = UsageExportLaneSlow
			}
		}
	} else if scope == UsageExportScopeAdmin && (input.Filters.UserID == nil || *input.Filters.UserID <= 0) && snapshotEnd.Sub(input.Filters.StartTime) > 31*24*time.Hour {
		lane = UsageExportLaneSlow
	}

	task := &UsageExportTask{
		Scope:          scope,
		ExportType:     exportType,
		Lane:           lane,
		Format:         UsageExportFormatCSV,
		Status:         UsageExportStatusPending,
		CreatedBy:      input.CreatedBy,
		Filters:        input.Filters,
		SummaryGroupBy: groupBy,
		Timezone:       tzName,
		SnapshotEndAt:  snapshotEnd,
		EstimatedRows:  estimatedRows,
		StorageDriver:  s.store.Driver(),
		ReadSource:     readSource,
	}
	if err := s.repo.CreateTask(ctx, task); err != nil {
		return nil, err
	}

	// 立刻唤醒对应车道，无需等待下一个轮询周期。
	go s.dispatchLane(task.Lane)
	return task, nil
}

func (s *UsageExportService) ListTasks(ctx context.Context, scope string, createdBy *int64, params pagination.PaginationParams) ([]UsageExportTask, *pagination.PaginationResult, error) {
	if s.repo == nil {
		return []UsageExportTask{}, &pagination.PaginationResult{
			Total:    0,
			Page:     max(params.Page, 1),
			PageSize: params.Limit(),
			Pages:    0,
		}, nil
	}
	return s.repo.ListTasks(ctx, scope, createdBy, params)
}

func (s *UsageExportService) CancelTask(ctx context.Context, taskID int64, scope string, ownerUserID *int64, canceledBy int64) (bool, error) {
	if s.repo == nil {
		return false, ErrUsageExportDisabled
	}
	return s.repo.CancelTask(ctx, taskID, scope, ownerUserID, canceledBy)
}

func (s *UsageExportService) PrepareDownload(ctx context.Context, taskID int64, scope string, requesterUserID int64) (*UsageExportDownloadResult, error) {
	if s.repo == nil || s.store == nil {
		return nil, ErrUsageExportDisabled
	}
	task, err := s.repo.GetTaskByID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	if task.Scope != scope {
		return nil, ErrUsageExportNotFound
	}
	if scope == UsageExportScopeUser && task.CreatedBy != requesterUserID {
		return nil, ErrUsageExportNotFound
	}
	switch task.Status {
	case UsageExportStatusExpired:
		return nil, ErrUsageExportExpired
	case UsageExportStatusSucceeded:
	default:
		return nil, ErrUsageExportNotReady
	}
	if task.ExpiresAt != nil && s.now().After(*task.ExpiresAt) {
		return nil, ErrUsageExportExpired
	}
	if task.FileKey == nil || strings.TrimSpace(*task.FileKey) == "" {
		return nil, ErrUsageExportExpired
	}

	fileName := "usage_export.csv"
	if task.FileName != nil && strings.TrimSpace(*task.FileName) != "" {
		fileName = *task.FileName
	}
	contentType := "text/csv; charset=utf-8"
	if task.Format == UsageExportFormatZIP {
		contentType = "application/zip"
	}

	if url, ok, err := s.store.PresignDownloadURL(ctx, *task.FileKey, fileName, 10*time.Minute); err != nil {
		return nil, err
	} else if ok {
		return &UsageExportDownloadResult{
			Task:        task,
			RedirectURL: url,
			SizeBytes:   task.FileSizeBytes,
			ContentType: contentType,
			FileName:    fileName,
		}, nil
	}

	rc, size, err := s.store.Open(ctx, *task.FileKey)
	if err != nil {
		return nil, err
	}
	return &UsageExportDownloadResult{
		Task:        task,
		Reader:      rc,
		SizeBytes:   size,
		ContentType: contentType,
		FileName:    fileName,
	}, nil
}

func (s *UsageExportService) dispatchAllLanes() {
	s.dispatchLane(UsageExportLaneFast)
	s.dispatchLane(UsageExportLaneSlow)
}

func (s *UsageExportService) dispatchLane(lane string) {
	if s == nil || !s.enabled() {
		return
	}
	if s.workerCtx.Err() != nil {
		return
	}
	sem := s.fastSem
	if lane == UsageExportLaneSlow {
		sem = s.slowSem
	}

	for {
		select {
		case <-s.workerCtx.Done():
			return
		case sem <- struct{}{}:
		default:
			// 该车道槽位已满
			return
		}

		claimCtx, cancel := context.WithTimeout(s.workerCtx, 10*time.Second)
		task, err := s.repo.ClaimNextPendingTask(claimCtx, lane, s.staleRunningSeconds())
		cancel()
		if err != nil {
			<-sem
			if !errors.Is(err, context.Canceled) {
				logger.L().Warn("usage_export: claim task failed", zap.String("lane", lane), zap.Error(err))
			}
			return
		}
		if task == nil {
			<-sem
			return
		}

		// 在锁内原子判定 stopping 与 wg.Add(1)，彻底消除与 Stop() 中 wg.Wait() 的并发竞态 panic。
		s.lifecycleMu.Lock()
		if s.stopping {
			s.lifecycleMu.Unlock()
			<-sem
			requeueCtx, rCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.repo.RequeueRunningTask(requeueCtx, task.ID)
			rCancel()
			return
		}
		s.wg.Add(1)
		s.lifecycleMu.Unlock()

		go func(t *UsageExportTask) {
			defer s.wg.Done()
			released := false
			releaseSem := func() {
				if !released {
					released = true
					<-sem
				}
			}
			defer releaseSem()
			s.runTask(t)
			// 必须先释放当前车道槽位，再触发下一轮派发；否则慢车道（容量=1）无法立即续跑下一条排队任务。
			releaseSem()
			s.dispatchLane(t.Lane)
		}(task)
	}
}

func (s *UsageExportService) runTask(task *UsageExportTask) {
	taskCtx, cancel := context.WithTimeout(s.workerCtx, s.taskTimeout())
	defer cancel()

	var (
		exportedRows int64
		tempPath     string
		finalFormat  string
		partCount    int
		err          error
	)

	if task.ExportType == UsageExportTypeSummary {
		exportedRows, tempPath, finalFormat, partCount, err = s.executeSummaryTask(taskCtx, task)
	} else {
		exportedRows, tempPath, finalFormat, partCount, err = s.executeDetailTask(taskCtx, task)
	}

	if err != nil {
		// 优雅停机导致的取消：将任务放回 pending，由新蓝绿槽无损续跑
		if s.workerCtx.Err() != nil {
			requeueCtx, rCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.repo.RequeueRunningTask(requeueCtx, task.ID)
			rCancel()
			return
		}
		if errors.Is(err, errExportTaskCanceled) {
			return
		}
		failCtx, fCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.repo.MarkTaskFailed(failCtx, task.ID, exportedRows, formatTaskFailureMessage(task.Scope, err))
		fCancel()
		logger.L().Warn("usage_export: task failed",
			zap.Int64("task_id", task.ID),
			zap.String("scope", task.Scope),
			zap.String("type", task.ExportType),
			zap.Int64("exported_rows", exportedRows),
			zap.Error(err),
		)
		return
	}

	ext := "csv"
	contentType := "text/csv; charset=utf-8"
	if finalFormat == UsageExportFormatZIP {
		ext = "zip"
		contentType = "application/zip"
	}
	fileStem := buildExportFileStem(task)
	fileName := fmt.Sprintf("%s.%s", fileStem, ext)
	fileKey := fmt.Sprintf("%s/u%d/task_%d_%s.%s", task.Scope, task.CreatedBy, task.ID, s.now().UTC().Format("20060102T150405"), ext)

	// 落盘/上传前刷新一次心跳，避免大体积 S3 上传期间租约过期
	_ = s.repo.TouchTaskHeartbeat(taskCtx, task.ID)

	sizeBytes, saveErr := s.store.SaveFromTempFile(taskCtx, fileKey, tempPath, contentType)
	if saveErr != nil {
		if tempPath != "" {
			_ = os.Remove(tempPath)
		}
		if s.workerCtx.Err() != nil {
			requeueCtx, rCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.repo.RequeueRunningTask(requeueCtx, task.ID)
			rCancel()
			return
		}
		failCtx, fCancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = s.repo.MarkTaskFailed(failCtx, task.ID, exportedRows, formatTaskFailureMessage(task.Scope, fmt.Errorf("save export file: %w", saveErr)))
		fCancel()
		return
	}

	// 落盘前再检查一次是否刚被用户取消
	status, stErr := s.repo.GetTaskStatus(taskCtx, task.ID)
	if stErr == nil && status == UsageExportStatusCanceled {
		_ = s.store.Delete(context.Background(), fileKey)
		return
	}

	expiresAt := s.now().Add(s.fileTTL())
	markCtx, mCancel := context.WithTimeout(context.Background(), 5*time.Second)
	updated, err := s.repo.MarkTaskSucceeded(markCtx, task.ID, exportedRows, s.store.Driver(), finalFormat, fileKey, fileName, sizeBytes, partCount, expiresAt)
	mCancel()
	if err != nil {
		_ = s.store.Delete(context.Background(), fileKey)
		logger.L().Warn("usage_export: mark succeeded failed", zap.Int64("task_id", task.ID), zap.Error(err))
		return
	}
	if !updated {
		// 并发取消导致未更新为 succeeded：立即删除孤儿导出文件，避免永久占用磁盘水位
		_ = s.store.Delete(context.Background(), fileKey)
		return
	}

	logger.L().Info("usage_export: task succeeded",
		zap.Int64("task_id", task.ID),
		zap.String("scope", task.Scope),
		zap.String("type", task.ExportType),
		zap.String("lane", task.Lane),
		zap.String("format", finalFormat),
		zap.Int64("rows", exportedRows),
		zap.Int64("bytes", sizeBytes),
		zap.Int("parts", partCount),
	)
}

var errExportTaskCanceled = errors.New("usage export task canceled")

func (s *UsageExportService) checkCanceled(ctx context.Context, taskID int64) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	status, err := s.repo.GetTaskStatus(ctx, taskID)
	if err != nil {
		return err
	}
	if status == UsageExportStatusCanceled {
		return errExportTaskCanceled
	}
	return nil
}

func (s *UsageExportService) sleepPacing(ctx context.Context) error {
	d := s.batchSleep()
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

const (
	detailSliceTargetRows        = 6000
	detailSliceMinMaxRows        = 20000
	detailSliceMinDuration       = 1 * time.Minute
	detailSliceMinInitialWindow  = 5 * time.Minute
	detailSliceMaxDuration       = 24 * time.Hour
	detailSliceSparseMaxDuration = 7 * 24 * time.Hour
	detailSliceMaxSplitDepth     = 14 // 7d / 2^14 ≈ 36s，保证任意初窗均可完整细拆至 1 分钟
	detailKeysetFallbackLimit    = 2000
)

func clampDuration(d, lo, hi time.Duration) time.Duration {
	if d < lo {
		return lo
	}
	if d > hi {
		return hi
	}
	return d
}

func computeInitialDetailWindow(totalSpan time.Duration, estimatedRows int64) time.Duration {
	if totalSpan <= 0 {
		return detailSliceMinDuration
	}
	if estimatedRows > 0 {
		if estimatedRows <= detailSliceTargetRows {
			if totalSpan < detailSliceSparseMaxDuration {
				return totalSpan
			}
			return detailSliceSparseMaxDuration
		}
		rowsPerSec := float64(estimatedRows) / totalSpan.Seconds()
		if rowsPerSec > 0 {
			dur := time.Duration(float64(detailSliceTargetRows) / rowsPerSec * float64(time.Second))
			dur = clampDuration(dur, detailSliceMinInitialWindow, detailSliceMaxDuration)
			if dur > totalSpan {
				return totalSpan
			}
			return dur
		}
	}
	if totalSpan < detailSliceMaxDuration {
		return totalSpan
	}
	return detailSliceMaxDuration
}

func bisectTimeWindowMicros(start, end time.Time) (time.Time, bool) {
	dur := end.Sub(start)
	if dur <= 2*time.Microsecond {
		return time.Time{}, false
	}
	mid := start.Add(dur / 2).Truncate(time.Microsecond)
	if !mid.After(start) || !mid.Before(end) {
		return time.Time{}, false
	}
	return mid, true
}

func (s *UsageExportService) executeDetailTask(ctx context.Context, task *UsageExportTask) (int64, string, string, int, error) {
	isAdmin := task.Scope == UsageExportScopeAdmin
	loc, err := time.LoadLocation(task.Timezone)
	if err != nil {
		loc = time.UTC
	}

	dicts := &UsageExportDictionaries{
		Users:    map[int64]UsageExportUserLabel{},
		APIKeys:  map[int64]string{},
		Groups:   map[int64]string{},
		Accounts: map[int64]string{},
	}
	if !isAdmin && task.Filters.UserID != nil && *task.Filters.UserID > 0 {
		loaded, err := s.reader.LoadUserAPIKeysAndGroups(ctx, *task.Filters.UserID)
		if err != nil {
			return 0, "", "", 0, err
		}
		dicts = loaded
	}

	headers := userDetailCSVHeaders()
	if isAdmin {
		headers = adminDetailCSVHeaders()
	}
	writer, err := newStreamingExportWriter(
		s.store,
		buildExportFileStem(task),
		headers,
		s.autoZipRowThreshold(),
		s.zipSplitRows(),
	)
	if err != nil {
		return 0, "", "", 0, err
	}

	var (
		exportedRows int64
		maxRows      = s.maxRows(task.Scope)
		sliceMaxRows = max(s.batchSize()*2, detailSliceMinMaxRows)
		exposedCache = map[int64]bool{}
		totalSpan    = task.SnapshotEndAt.Sub(task.Filters.StartTime)
	)

	writeRows := func(rows []UsageExportDetailRow) error {
		if len(rows) == 0 {
			return nil
		}
		if isAdmin {
			if err := s.hydrateMissingAdminDicts(ctx, dicts, rows); err != nil {
				return err
			}
		} else {
			s.resolveExposedChannels(ctx, exposedCache, rows)
		}
		for i := range rows {
			if exportedRows >= maxRows {
				return fmt.Errorf("%w (limit=%d)", ErrUsageExportMaxRowsExceeded, maxRows)
			}
			var cells []string
			if isAdmin {
				cells = formatAdminDetailRow(&rows[i], dicts, loc)
			} else {
				cells = formatUserDetailRow(&rows[i], dicts, exposedCache, loc)
			}
			if err := writer.WriteRow(cells); err != nil {
				return err
			}
			exportedRows++
		}
		return nil
	}

	updateProgressAt := func(coveredStart time.Time) {
		progress := 1
		if totalSpan > 0 {
			covered := task.SnapshotEndAt.Sub(coveredStart).Seconds()
			progress = int(math.Round(covered / totalSpan.Seconds() * 99))
			if progress < 1 {
				progress = 1
			}
			if progress > 99 {
				progress = 99
			}
		}
		_ = s.repo.UpdateTaskProgress(ctx, task.ID, exportedRows, progress)
	}

	// 倒序按自适应时间窗遍历 [startTime, snapshotEndAt)，每个窗口走物理有序 Bitmap Heap Scan + 200 路异步预读，
	// 遇到峰值超限 / 超时 / 从库恢复冲突时自动二分拆窗，彻底消除冷盘 Index Scan 单页随机读瓶颈。
	windowDur := computeInitialDetailWindow(totalSpan, task.EstimatedRows)
	winEnd := task.SnapshotEndAt

	for winEnd.After(task.Filters.StartTime) {
		if err := s.checkCanceled(ctx, task.ID); err != nil {
			writer.Abort()
			return exportedRows, "", "", 0, err
		}

		winStart := winEnd.Add(-windowDur).Truncate(time.Microsecond)
		if !winStart.After(task.Filters.StartTime) {
			winStart = task.Filters.StartTime
		} else if !winStart.Before(winEnd) {
			winStart = task.Filters.StartTime
		}

		started := time.Now()
		windowRows, didSplit, err := s.exportDetailWindowAdaptive(
			ctx, task, winStart, winEnd, 0, sliceMaxRows, isAdmin, writeRows, updateProgressAt,
		)
		if err != nil {
			writer.Abort()
			return exportedRows, "", "", 0, err
		}
		elapsed := time.Since(started)

		// AIMD 自适应窗长调整：发生拆分或行数偏高时收缩，避免相邻高峰窗反复拆；
		// 稀疏/空窗倍增提速，偶发冲突拆小后若负载偏轻则平滑恢复至最佳甜点窗长。
		if didSplit {
			windowDur = clampDuration(windowDur/2, detailSliceMinInitialWindow, detailSliceSparseMaxDuration)
		} else if windowRows > detailSliceTargetRows*2 {
			windowDur = clampDuration(windowDur*3/4, detailSliceMinInitialWindow, detailSliceSparseMaxDuration)
		} else if windowRows < detailSliceTargetRows/4 && elapsed < 3*time.Second {
			maxGrow := detailSliceMaxDuration
			if windowRows == 0 {
				maxGrow = detailSliceSparseMaxDuration
			}
			windowDur = clampDuration(windowDur*2, detailSliceMinInitialWindow, maxGrow)
		} else if windowRows < detailSliceTargetRows*2/3 && elapsed < 2*time.Second {
			windowDur = clampDuration(windowDur*3/2, detailSliceMinInitialWindow, detailSliceMaxDuration)
		}

		winEnd = winStart
		if winEnd.After(task.Filters.StartTime) {
			if err := s.sleepPacing(ctx); err != nil {
				writer.Abort()
				return exportedRows, "", "", 0, err
			}
		}
	}

	tempPath, format, partCount, err := writer.Finish()
	if err != nil {
		return exportedRows, "", "", 0, err
	}
	return exportedRows, tempPath, format, partCount, nil
}

func (s *UsageExportService) exportDetailWindowAdaptive(
	ctx context.Context,
	task *UsageExportTask,
	sliceStart, sliceEnd time.Time,
	depth int,
	sliceMaxRows int,
	isAdmin bool,
	writeRows func([]UsageExportDetailRow) error,
	updateProgressAt func(time.Time),
) (int64, bool, error) {
	if err := s.checkCanceled(ctx, task.ID); err != nil {
		return 0, false, err
	}

	rows, truncated, err := s.reader.FetchDetailSlice(ctx, task.Filters, sliceStart, sliceEnd, sliceMaxRows, isAdmin)
	if err == nil && !truncated {
		if err := writeRows(rows); err != nil {
			return 0, false, err
		}
		updateProgressAt(sliceStart)
		return int64(len(rows)), false, nil
	}

	retryableErr := err != nil && (errors.Is(err, ErrUsageExportRecoveryConflict) || errors.Is(err, ErrUsageExportQueryTimeout))
	if err != nil && !retryableErr {
		return 0, false, err
	}

	// 发生拆窗或重试前先刷新心跳，避免递归拆细期间超过 staleRunningSeconds 被误抢占
	_ = s.repo.TouchTaskHeartbeat(ctx, task.ID)

	dur := sliceEnd.Sub(sliceStart)
	if dur > detailSliceMinDuration && depth < detailSliceMaxSplitDepth {
		if mid, ok := bisectTimeWindowMicros(sliceStart, sliceEnd); ok {
			reason := "overflow"
			if err != nil {
				reason = "standby_conflict_or_timeout"
			}
			logger.L().Info("usage_export: splitting detail time window",
				zap.Int64("task_id", task.ID),
				zap.String("reason", reason),
				zap.Int("depth", depth),
				zap.Duration("window_duration", dur),
				zap.Error(err),
			)
			// 严格倒序：先导出较新右半段 [mid, sliceEnd)，再导出较旧左半段 [sliceStart, mid)
			rightCount, _, rightErr := s.exportDetailWindowAdaptive(ctx, task, mid, sliceEnd, depth+1, sliceMaxRows, isAdmin, writeRows, updateProgressAt)
			if rightErr != nil {
				return rightCount, true, rightErr
			}
			leftCount, _, leftErr := s.exportDetailWindowAdaptive(ctx, task, sliceStart, mid, depth+1, sliceMaxRows, isAdmin, writeRows, updateProgressAt)
			return rightCount + leftCount, true, leftErr
		}
	}

	// 已到达最小时间窗（<= 1 分钟）：
	// - 若因单分钟行数仍超 sliceMaxRows（truncated=true），无缝退回该 1 分钟窗口内的 Keyset 游标分页；
	// - 若因从库瞬时冲突/超时，短退避重试最多 3 次。
	if truncated {
		logger.L().Info("usage_export: dense minimal window falling back to bounded keyset",
			zap.Int64("task_id", task.ID),
			zap.Duration("window_duration", dur),
		)
		count, fbErr := s.exportDetailWindowByKeyset(ctx, task, sliceStart, sliceEnd, isAdmin, writeRows, updateProgressAt)
		return count, true, fbErr
	}

	backoffs := []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}
	for attempt, wait := range backoffs {
		if cancelErr := s.checkCanceled(ctx, task.ID); cancelErr != nil {
			return 0, false, cancelErr
		}
		_ = s.repo.TouchTaskHeartbeat(ctx, task.ID)
		logger.L().Warn("usage_export: retrying minimal detail window after standby conflict/timeout",
			zap.Int64("task_id", task.ID),
			zap.Int("attempt", attempt+1),
			zap.Duration("window_duration", dur),
			zap.Error(err),
		)
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return 0, false, ctx.Err()
		case <-timer.C:
		}
		rows, truncated, err = s.reader.FetchDetailSlice(ctx, task.Filters, sliceStart, sliceEnd, sliceMaxRows, isAdmin)
		if err == nil && !truncated {
			if err := writeRows(rows); err != nil {
				return 0, false, err
			}
			updateProgressAt(sliceStart)
			return int64(len(rows)), false, nil
		}
		if truncated {
			count, fbErr := s.exportDetailWindowByKeyset(ctx, task, sliceStart, sliceEnd, isAdmin, writeRows, updateProgressAt)
			return count, true, fbErr
		}
		if err != nil && !errors.Is(err, ErrUsageExportRecoveryConflict) && !errors.Is(err, ErrUsageExportQueryTimeout) {
			return 0, false, err
		}
	}
	return 0, false, err
}

func (s *UsageExportService) exportDetailWindowByKeyset(
	ctx context.Context,
	task *UsageExportTask,
	sliceStart, sliceEnd time.Time,
	isAdmin bool,
	writeRows func([]UsageExportDetailRow) error,
	updateProgressAt func(time.Time),
) (int64, error) {
	windowFilters := task.Filters
	windowFilters.StartTime = sliceStart

	batchLimit := min(s.batchSize(), detailKeysetFallbackLimit)
	if batchLimit <= 0 {
		batchLimit = detailKeysetFallbackLimit
	}

	var (
		windowRows int64
		cursorTS   *time.Time
		cursorID   int64
	)
	for {
		if err := s.checkCanceled(ctx, task.ID); err != nil {
			return windowRows, err
		}
		rows, err := s.fetchDetailBatchWithRetry(ctx, task.ID, windowFilters, sliceEnd, cursorTS, cursorID, batchLimit, isAdmin)
		if err != nil {
			return windowRows, err
		}
		if len(rows) == 0 {
			break
		}
		if err := writeRows(rows); err != nil {
			return windowRows, err
		}
		windowRows += int64(len(rows))
		last := rows[len(rows)-1]
		tsCopy := last.CreatedAt
		cursorTS = &tsCopy
		cursorID = last.ID
		updateProgressAt(last.CreatedAt)

		if len(rows) < batchLimit {
			break
		}
		if err := s.sleepPacing(ctx); err != nil {
			return windowRows, err
		}
	}
	updateProgressAt(sliceStart)
	return windowRows, nil
}

func (s *UsageExportService) fetchDetailBatchWithRetry(
	ctx context.Context,
	taskID int64,
	filters UsageExportFilters,
	snapshotEnd time.Time,
	cursorTS *time.Time,
	cursorID int64,
	limit int,
	isAdmin bool,
) ([]UsageExportDetailRow, error) {
	backoffs := []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 3 * time.Second}
	for attempt := 0; ; attempt++ {
		rows, err := s.reader.FetchDetailBatch(ctx, filters, snapshotEnd, cursorTS, cursorID, limit, isAdmin)
		if err == nil {
			return rows, nil
		}
		retryable := errors.Is(err, ErrUsageExportRecoveryConflict) || errors.Is(err, ErrUsageExportQueryTimeout)
		if !retryable || attempt >= len(backoffs) {
			return nil, err
		}
		if cancelErr := s.checkCanceled(ctx, taskID); cancelErr != nil {
			return nil, cancelErr
		}
		// 仅刷新心跳 updated_at，避免重置已推进的 progress_pct
		_ = s.repo.TouchTaskHeartbeat(ctx, taskID)
		logger.L().Warn("usage_export: retrying detail batch after standby conflict/timeout",
			zap.Int64("task_id", taskID),
			zap.Int("attempt", attempt+1),
			zap.Error(err),
		)
		timer := time.NewTimer(backoffs[attempt])
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

type summaryAggKey struct {
	day           string
	userID        int64
	apiKeyID      int64
	groupID       int64
	accountID     int64
	entitlementID int64
	model         string
	billingMode   string
}

const (
	summarySliceTargetRows    = 25000
	summarySliceMaxDays       = 14
	summarySliceDenseDayRows  = 80000
	summarySliceMaxSubPerDay  = 6
	summarySliceMaxSplitDepth = 10 // 14d / 2^10 ≈ 19.6m，保证任意多天合片均可拆细至 <= 15m 级别
	summarySliceConcurrency   = 2  // 单汇总任务最多 2 路并发，共享法国只读池 max_open_conns=4 硬上限
)

func (s *UsageExportService) executeSummaryTask(ctx context.Context, task *UsageExportTask) (int64, string, string, int, error) {
	isAdmin := task.Scope == UsageExportScopeAdmin
	loc, err := time.LoadLocation(task.Timezone)
	if err != nil {
		loc = time.UTC
	}

	slices := buildSummarySlices(task.Filters.StartTime, task.SnapshotEndAt, loc, task.EstimatedRows)
	agg := make(map[summaryAggKey]*UsageExportSummaryRow)

	mergeRows := func(sliceRows []UsageExportSummaryRow) {
		for i := range sliceRows {
			r := sliceRows[i]
			key := summaryAggKey{
				day:           r.Day,
				userID:        r.UserID,
				apiKeyID:      r.APIKeyID,
				groupID:       r.GroupID,
				accountID:     r.AccountID,
				entitlementID: r.EntitlementID,
				model:         r.Model,
				billingMode:   r.BillingMode,
			}
			if existing, ok := agg[key]; ok {
				existing.Requests += r.Requests
				existing.InputTokens += r.InputTokens
				existing.OutputTokens += r.OutputTokens
				existing.CacheReadTokens += r.CacheReadTokens
				existing.CacheCreationTokens += r.CacheCreationTokens
				existing.OriginalCost += r.OriginalCost
				existing.BilledCost += r.BilledCost
				existing.AccountBilledCost += r.AccountBilledCost
			} else {
				cp := r
				agg[key] = &cp
			}
		}
	}

	if len(slices) > 0 {
		workers := summarySliceConcurrency
		if workers > len(slices) {
			workers = len(slices)
		}
		if workers <= 1 {
			for idx, sl := range slices {
				if err := s.checkCanceled(ctx, task.ID); err != nil {
					return 0, "", "", 0, err
				}
				sliceRows, err := s.fetchSummarySliceAdaptive(ctx, task, sl.start, sl.end, 0, isAdmin)
				if err != nil {
					return 0, "", "", 0, err
				}
				mergeRows(sliceRows)
				progress := int(math.Round(float64(idx+1) / float64(len(slices)) * 95))
				if progress < 1 {
					progress = 1
				}
				if progress > 95 {
					progress = 95
				}
				_ = s.repo.UpdateTaskProgress(ctx, task.ID, int64(len(agg)), progress)
				if idx+1 < len(slices) {
					if err := s.sleepPacing(ctx); err != nil {
						return 0, "", "", 0, err
					}
				}
			}
		} else {
			runCtx, cancelRun := context.WithCancel(ctx)
			defer cancelRun()

			jobs := make(chan timeSlice, len(slices))
			for _, sl := range slices {
				jobs <- sl
			}
			close(jobs)

			var (
				aggMu           sync.Mutex
				progressMu      sync.Mutex
				completedSlices int
				lastDone        int
				firstErr        error
				wg              sync.WaitGroup
			)

			recordErr := func(err error) {
				aggMu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				aggMu.Unlock()
				cancelRun()
			}

			for w := 0; w < workers; w++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for sl := range jobs {
						if runCtx.Err() != nil {
							return
						}
						sliceRows, err := s.fetchSummarySliceAdaptive(runCtx, task, sl.start, sl.end, 0, isAdmin)
						if err != nil {
							recordErr(err)
							return
						}

						aggMu.Lock()
						mergeRows(sliceRows)
						completedSlices++
						curDone := completedSlices
						curAggLen := int64(len(agg))
						aggMu.Unlock()

						progress := int(math.Round(float64(curDone) / float64(len(slices)) * 95))
						if progress < 1 {
							progress = 1
						}
						if progress > 95 {
							progress = 95
						}
						progressMu.Lock()
						if curDone > lastDone {
							lastDone = curDone
							_ = s.repo.UpdateTaskProgress(runCtx, task.ID, curAggLen, progress)
						}
						progressMu.Unlock()

						if err := s.sleepPacing(runCtx); err != nil {
							return
						}
					}
				}()
			}
			wg.Wait()
			if firstErr != nil {
				return 0, "", "", 0, firstErr
			}
			if err := ctx.Err(); err != nil {
				return 0, "", "", 0, err
			}
		}
	}

	merged := make([]UsageExportSummaryRow, 0, len(agg))
	userIDSet := map[int64]struct{}{}
	keyIDSet := map[int64]struct{}{}
	groupIDSet := map[int64]struct{}{}
	accountIDSet := map[int64]struct{}{}
	for _, r := range agg {
		merged = append(merged, *r)
		if r.UserID > 0 {
			userIDSet[r.UserID] = struct{}{}
		}
		if r.APIKeyID > 0 {
			keyIDSet[r.APIKeyID] = struct{}{}
		}
		if r.GroupID > 0 {
			groupIDSet[r.GroupID] = struct{}{}
		}
		if r.AccountID > 0 {
			accountIDSet[r.AccountID] = struct{}{}
		}
	}

	sort.Slice(merged, func(i, j int) bool {
		if merged[i].Day != merged[j].Day {
			return merged[i].Day > merged[j].Day
		}
		if merged[i].BilledCost != merged[j].BilledCost {
			return merged[i].BilledCost > merged[j].BilledCost
		}
		if merged[i].Model != merged[j].Model {
			return merged[i].Model < merged[j].Model
		}
		if merged[i].UserID != merged[j].UserID {
			return merged[i].UserID < merged[j].UserID
		}
		if merged[i].APIKeyID != merged[j].APIKeyID {
			return merged[i].APIKeyID < merged[j].APIKeyID
		}
		if merged[i].AccountID != merged[j].AccountID {
			return merged[i].AccountID < merged[j].AccountID
		}
		if merged[i].GroupID != merged[j].GroupID {
			return merged[i].GroupID < merged[j].GroupID
		}
		if merged[i].EntitlementID != merged[j].EntitlementID {
			return merged[i].EntitlementID < merged[j].EntitlementID
		}
		return merged[i].BillingMode < merged[j].BillingMode
	})

	var userIDs, accountIDs []int64
	if isAdmin {
		userIDs = int64SetKeys(userIDSet)
		accountIDs = int64SetKeys(accountIDSet)
	}
	dicts, err := s.reader.LoadMissingDictionaries(
		ctx,
		userIDs,
		int64SetKeys(keyIDSet),
		int64SetKeys(groupIDSet),
		accountIDs,
	)
	if err != nil {
		return 0, "", "", 0, err
	}

	headers := summaryCSVHeaders(task.SummaryGroupBy, isAdmin)
	// 汇总报表通常几十到几千行，不自动打 zip，直接输出单个 UTF-8 BOM CSV。
	writer, err := newStreamingExportWriter(s.store, buildExportFileStem(task), headers, 0, s.zipSplitRows())
	if err != nil {
		return 0, "", "", 0, err
	}

	for i := range merged {
		cells := formatSummaryRow(&merged[i], task.SummaryGroupBy, dicts, isAdmin)
		if err := writer.WriteRow(cells); err != nil {
			writer.Abort()
			return int64(i), "", "", 0, err
		}
	}

	tempPath, format, partCount, err := writer.Finish()
	if err != nil {
		return int64(len(merged)), "", "", 0, err
	}
	return int64(len(merged)), tempPath, format, partCount, nil
}

// fetchSummarySliceAdaptive 在法国从库触发 conflict with recovery（40001）或超时（57014）时，
// 自动把单天切片二分拆细（24h -> 12h -> 6h -> 3h -> 1.5h -> 45m -> 22m），彻底杜绝超级大户汇总失败。
func (s *UsageExportService) fetchSummarySliceAdaptive(
	ctx context.Context,
	task *UsageExportTask,
	sliceStart, sliceEnd time.Time,
	depth int,
	isAdmin bool,
) ([]UsageExportSummaryRow, error) {
	if err := s.checkCanceled(ctx, task.ID); err != nil {
		return nil, err
	}
	rows, err := s.reader.FetchSummarySlice(ctx, task.Filters, task.SummaryGroupBy, sliceStart, sliceEnd, task.Timezone, isAdmin)
	if err == nil {
		return rows, nil
	}
	isSplitRetryable := errors.Is(err, ErrUsageExportRecoveryConflict) || errors.Is(err, ErrUsageExportQueryTimeout)
	if !isSplitRetryable {
		return nil, err
	}
	// 发生从库冲突/超时拆分时立刻刷新心跳，防止递归细拆总耗时超过 stale_running_seconds 被误抢占
	_ = s.repo.TouchTaskHeartbeat(ctx, task.ID)
	dur := sliceEnd.Sub(sliceStart)
	if dur > 15*time.Minute && depth < summarySliceMaxSplitDepth {
		if mid, ok := bisectTimeWindowMicros(sliceStart, sliceEnd); ok {
			logger.L().Info("usage_export: splitting summary slice after standby conflict/timeout",
				zap.Int64("task_id", task.ID),
				zap.Int("depth", depth),
				zap.Duration("slice_duration", dur),
				zap.Error(err),
			)
			left, err := s.fetchSummarySliceAdaptive(ctx, task, sliceStart, mid, depth+1, isAdmin)
			if err != nil {
				return nil, err
			}
			right, err := s.fetchSummarySliceAdaptive(ctx, task, mid, sliceEnd, depth+1, isAdmin)
			if err != nil {
				return nil, err
			}
			return append(left, right...), nil
		}
	}
	// 最小切片粒度仍冲突时退避重试 2 次
	for attempt := 1; attempt <= 2; attempt++ {
		if cancelErr := s.checkCanceled(ctx, task.ID); cancelErr != nil {
			return nil, cancelErr
		}
		_ = s.repo.TouchTaskHeartbeat(ctx, task.ID)
		timer := time.NewTimer(time.Duration(attempt) * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
		rows, err = s.reader.FetchSummarySlice(ctx, task.Filters, task.SummaryGroupBy, sliceStart, sliceEnd, task.Timezone, isAdmin)
		if err == nil {
			return rows, nil
		}
	}
	return nil, err
}

type timeSlice struct {
	start time.Time
	end   time.Time
}

func buildSummarySlices(start, end time.Time, loc *time.Location, estimatedRows int64) []timeSlice {
	days := buildDailySlices(start, end, loc)
	if len(days) == 0 || estimatedRows <= 0 {
		return days
	}

	avgRowsPerDay := float64(estimatedRows) / float64(len(days))
	// 极高密度（> 8 万行/天，如全站汇总或超级大户）：先在单天内按 4~6 小时预切分，避免单片直接撞 15s 超时。
	if avgRowsPerDay > summarySliceDenseDayRows {
		subPerDay := int(math.Ceil(avgRowsPerDay / 40000.0))
		if subPerDay < 2 {
			subPerDay = 2
		}
		if subPerDay > summarySliceMaxSubPerDay {
			subPerDay = summarySliceMaxSubPerDay
		}
		out := make([]timeSlice, 0, len(days)*subPerDay)
		for _, d := range days {
			dur := d.end.Sub(d.start)
			if dur <= 30*time.Minute {
				out = append(out, d)
				continue
			}
			step := (dur / time.Duration(subPerDay)).Truncate(time.Microsecond)
			if step <= 0 {
				out = append(out, d)
				continue
			}
			cur := d.start
			for i := 0; i < subPerDay && cur.Before(d.end); i++ {
				next := cur.Add(step).Truncate(time.Microsecond)
				if i == subPerDay-1 || !next.Before(d.end) || !next.After(cur) {
					next = d.end
				}
				out = append(out, timeSlice{start: cur, end: next})
				cur = next
			}
		}
		return out
	}

	// 常规与中等密度：将连续多天合并成目标 ~2.5 万原始行的合片（上限 14 天），大幅削减跨洋 RTT 往返次数。
	daysPerSlice := summarySliceMaxDays
	if avgRowsPerDay > 0 {
		daysPerSlice = int(math.Floor(float64(summarySliceTargetRows) / avgRowsPerDay))
	}
	if daysPerSlice < 1 {
		daysPerSlice = 1
	}
	if daysPerSlice > summarySliceMaxDays {
		daysPerSlice = summarySliceMaxDays
	}
	if daysPerSlice <= 1 || len(days) <= 1 {
		return days
	}

	merged := make([]timeSlice, 0, (len(days)+daysPerSlice-1)/daysPerSlice)
	for i := 0; i < len(days); i += daysPerSlice {
		endIdx := i + daysPerSlice - 1
		if endIdx >= len(days) {
			endIdx = len(days) - 1
		}
		merged = append(merged, timeSlice{
			start: days[i].start,
			end:   days[endIdx].end,
		})
	}
	return merged
}

func buildDailySlices(start, end time.Time, loc *time.Location) []timeSlice {
	if !end.After(start) {
		return nil
	}
	slices := make([]timeSlice, 0, int(end.Sub(start)/(24*time.Hour))+2)
	cur := start
	for cur.Before(end) {
		curLocal := cur.In(loc)
		nextDay := time.Date(curLocal.Year(), curLocal.Month(), curLocal.Day()+1, 0, 0, 0, 0, loc)
		if !nextDay.After(cur) {
			nextDay = cur.Add(24 * time.Hour)
		}
		if nextDay.After(end) {
			nextDay = end
		}
		slices = append(slices, timeSlice{start: cur, end: nextDay})
		cur = nextDay
	}
	return slices
}

func (s *UsageExportService) hydrateMissingAdminDicts(ctx context.Context, dicts *UsageExportDictionaries, rows []UsageExportDetailRow) error {
	missingUsers := map[int64]struct{}{}
	missingKeys := map[int64]struct{}{}
	missingGroups := map[int64]struct{}{}
	missingAccounts := map[int64]struct{}{}
	for i := range rows {
		r := &rows[i]
		if r.UserID > 0 {
			if _, ok := dicts.Users[r.UserID]; !ok {
				missingUsers[r.UserID] = struct{}{}
			}
		}
		if r.APIKeyID > 0 {
			if _, ok := dicts.APIKeys[r.APIKeyID]; !ok {
				missingKeys[r.APIKeyID] = struct{}{}
			}
		}
		if r.GroupID != nil && *r.GroupID > 0 {
			if _, ok := dicts.Groups[*r.GroupID]; !ok {
				missingGroups[*r.GroupID] = struct{}{}
			}
		}
		if r.AccountID > 0 {
			if _, ok := dicts.Accounts[r.AccountID]; !ok {
				missingAccounts[r.AccountID] = struct{}{}
			}
		}
	}
	if len(missingUsers) == 0 && len(missingKeys) == 0 && len(missingGroups) == 0 && len(missingAccounts) == 0 {
		return nil
	}
	loaded, err := s.reader.LoadMissingDictionaries(
		ctx,
		int64SetKeys(missingUsers),
		int64SetKeys(missingKeys),
		int64SetKeys(missingGroups),
		int64SetKeys(missingAccounts),
	)
	if err != nil {
		return err
	}
	for id, v := range loaded.Users {
		dicts.Users[id] = v
	}
	for id, v := range loaded.APIKeys {
		dicts.APIKeys[id] = v
	}
	for id, v := range loaded.Groups {
		dicts.Groups[id] = v
	}
	for id, v := range loaded.Accounts {
		dicts.Accounts[id] = v
	}
	return nil
}

func (s *UsageExportService) resolveExposedChannels(ctx context.Context, cache map[int64]bool, rows []UsageExportDetailRow) {
	if s.channelSvc == nil {
		return
	}
	missing := make([]int64, 0)
	seen := make(map[int64]struct{})
	for i := range rows {
		if rows[i].ChannelID == nil || *rows[i].ChannelID <= 0 {
			continue
		}
		id := *rows[i].ChannelID
		if _, cached := cache[id]; cached {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		missing = append(missing, id)
	}
	if len(missing) == 0 {
		return
	}
	exposed := s.channelSvc.ResponseModelExposedChannels(ctx, missing)
	for _, id := range missing {
		cache[id] = exposed[id]
	}
}

func (s *UsageExportService) cleanupExpiredFiles() {
	if s == nil || s.repo == nil || s.store == nil {
		return
	}
	ctx, cancel := context.WithTimeout(s.workerCtx, 2*time.Minute)
	defer cancel()

	// 清理因进程异常强杀（SIGKILL/OOM）残留的超期 .tmp 半成品文件，防止长期侵蚀磁盘水位
	staleTempAge := s.taskTimeout() + time.Hour
	if staleTempAge < 2*time.Hour {
		staleTempAge = 2 * time.Hour
	}
	if err := s.store.CleanupStaleTempFiles(ctx, staleTempAge); err != nil {
		logger.L().Warn("usage_export: cleanup stale temp files failed", zap.Error(err))
	}

	const batchLimit = 100
	for round := 0; round < 5; round++ {
		tasks, err := s.repo.ListExpiredSucceededTasks(ctx, s.now(), batchLimit)
		if err != nil {
			logger.L().Warn("usage_export: list expired tasks failed", zap.Error(err))
			return
		}
		for i := range tasks {
			t := &tasks[i]
			if t.FileKey != nil && strings.TrimSpace(*t.FileKey) != "" {
				if delErr := s.store.Delete(ctx, *t.FileKey); delErr != nil {
					logger.L().Warn("usage_export: delete expired file failed", zap.Int64("task_id", t.ID), zap.Error(delErr))
				}
			}
			if markErr := s.repo.MarkTaskExpired(ctx, t.ID); markErr != nil {
				logger.L().Warn("usage_export: mark task expired failed", zap.Int64("task_id", t.ID), zap.Error(markErr))
			}
		}
		if len(tasks) < batchLimit {
			break
		}
	}
}

func buildExportFileStem(task *UsageExportTask) string {
	loc, err := time.LoadLocation(task.Timezone)
	if err != nil {
		loc = time.UTC
	}
	startStr := task.Filters.StartTime.In(loc).Format("2006-01-02")
	endDisplay := task.Filters.EndTime.Add(-time.Second).In(loc).Format("2006-01-02")
	return fmt.Sprintf("usage_%s_%s_to_%s", task.ExportType, startStr, endDisplay)
}

func int64SetKeys(m map[int64]struct{}) []int64 {
	if len(m) == 0 {
		return nil
	}
	out := make([]int64, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func userDetailCSVHeaders() []string {
	return []string{
		"Time",
		"API Key Name",
		"Group",
		"Model",
		"Reasoning Effort",
		"Inbound Endpoint",
		"IP Address",
		"Type",
		"Billing Mode",
		"Input Tokens",
		"Output Tokens",
		"Cache Read Tokens",
		"Cache Creation Tokens",
		"Rate Multiplier",
		"Billed Cost",
		"Original Cost",
		"First Response (ms)",
		"First Event (ms)",
		"First Token (ms)",
		"Duration (ms)",
	}
}

func adminDetailCSVHeaders() []string {
	return []string{
		"Time",
		"User Email",
		"Username",
		"API Key",
		"Account",
		"Requested Model",
		"Sent Upstream Model",
		"Upstream Response Model",
		"Upstream Model Mismatch",
		"Requested Reasoning Effort",
		"Reasoning Effort",
		"Group",
		"Entitlement ID",
		"Billing Source",
		"Inbound Endpoint",
		"Upstream Endpoint",
		"Type",
		"Input Tokens",
		"Output Tokens",
		"Cache Read Tokens",
		"Cache Creation Tokens",
		"Input Cost",
		"Output Cost",
		"Image Input Cost",
		"Image Output Cost",
		"Cache Read Cost",
		"Cache Creation Cost",
		"Rate Multiplier",
		"Account Multiplier",
		"Original Cost",
		"User Billed Cost",
		"Account Billed Cost",
		"First Response (ms)",
		"Upstream First Event (ms)",
		"First Token (ms)",
		"Duration (ms)",
		"Request ID",
		"User Agent",
		"IP Address",
	}
}

func summaryCSVHeaders(groupBy []string, isAdmin bool) []string {
	headers := make([]string, 0, len(groupBy)+10)
	for _, dim := range groupBy {
		switch dim {
		case UsageExportDimDay:
			headers = append(headers, "Date")
		case UsageExportDimUser:
			headers = append(headers, "User Email", "Username")
		case UsageExportDimAPIKey:
			headers = append(headers, "API Key")
		case UsageExportDimGroup:
			headers = append(headers, "Group")
		case UsageExportDimAccount:
			headers = append(headers, "Account")
		case UsageExportDimEntitlement:
			headers = append(headers, "Entitlement ID")
		case UsageExportDimModel:
			headers = append(headers, "Model")
		case UsageExportDimBillingMode:
			headers = append(headers, "Billing Mode")
		}
	}
	headers = append(headers,
		"Requests",
		"Input Tokens",
		"Output Tokens",
		"Cache Read Tokens",
		"Cache Creation Tokens",
		"Total Tokens",
		"Original Cost (USD)",
		"Billed Cost (USD)",
	)
	if isAdmin {
		headers = append(headers, "Account Billed Cost (USD)")
	}
	return headers
}

func formatUserDetailRow(r *UsageExportDetailRow, dicts *UsageExportDictionaries, exposed map[int64]bool, loc *time.Location) []string {
	displayModel := strings.TrimSpace(r.RequestedModel)
	if displayModel == "" {
		displayModel = r.Model
	}
	if r.ChannelID != nil && exposed[*r.ChannelID] && strings.TrimSpace(r.UpstreamResponseModel) != "" {
		displayModel = r.UpstreamResponseModel
	}
	// 用户侧隐私边界：必须优先展示客户端请求的 requested_reasoning_effort，绝不向普通用户泄露分组限档/重映射后的上游 reasoning_effort。
	userEffort := strings.TrimSpace(r.RequestedReasoning)
	if userEffort == "" {
		userEffort = r.ReasoningEffort
	}
	firstSSEEventMs := FirstSSEEventMsOrFallback(r.FirstSSEEventMs, r.FirstTokenMs)
	groupName := ""
	if r.GroupID != nil {
		groupName = dicts.Groups[*r.GroupID]
	}
	return []string{
		r.CreatedAt.In(loc).Format("2006-01-02 15:04:05"),
		dicts.APIKeys[r.APIKeyID],
		groupName,
		displayModel,
		userEffort,
		r.InboundEndpoint,
		r.IPAddress,
		exportRequestTypeLabel(r.RequestType, r.Stream, r.OpenAIWSMode),
		exportBillingModeLabel(r.BillingMode, r.ImageCount),
		strconv.FormatInt(r.InputTokens, 10),
		strconv.FormatInt(r.OutputTokens, 10),
		strconv.FormatInt(r.CacheReadTokens, 10),
		strconv.FormatInt(r.CacheCreationTokens, 10),
		strconv.FormatFloat(r.RateMultiplier, 'f', -1, 64),
		strconv.FormatFloat(r.ActualCost, 'f', 8, 64),
		strconv.FormatFloat(r.TotalCost, 'f', 8, 64),
		optIntString(r.FirstClientFlushMs),
		optIntString(firstSSEEventMs),
		optIntString(r.FirstTokenMs),
		strconv.Itoa(r.DurationMs),
	}
}

func formatAdminDetailRow(r *UsageExportDetailRow, dicts *UsageExportDictionaries, loc *time.Location) []string {
	userLabel := dicts.Users[r.UserID]
	groupName := ""
	if r.GroupID != nil {
		groupName = dicts.Groups[*r.GroupID]
	}
	entitlementStr := ""
	if r.EntitlementID != nil && *r.EntitlementID > 0 {
		entitlementStr = strconv.FormatInt(*r.EntitlementID, 10)
	}
	reqModel := strings.TrimSpace(r.RequestedModel)
	if reqModel == "" {
		reqModel = r.Model
	}
	upModel := strings.TrimSpace(r.UpstreamModel)
	if upModel == "" {
		upModel = r.Model
	}
	mismatchStr := ""
	if r.UpstreamModelMismatch != nil {
		if *r.UpstreamModelMismatch {
			mismatchStr = "yes"
		} else {
			mismatchStr = "no"
		}
	}
	reqEffort := r.RequestedReasoning
	if reqEffort == "" {
		reqEffort = r.ReasoningEffort
	}
	accMult := 1.0
	if r.AccountRateMultiplier != nil {
		accMult = *r.AccountRateMultiplier
	}
	baseStatsCost := r.TotalCost
	if r.AccountStatsCost != nil {
		baseStatsCost = *r.AccountStatsCost
	}
	accountBilled := baseStatsCost * accMult

	var billingSrcPtr *string
	if bs := strings.TrimSpace(r.BillingSource); bs != "" {
		billingSrcPtr = &bs
	}
	billingSource := (&UsageLog{
		BillingType:    r.BillingType,
		SubscriptionID: r.SubscriptionID,
		EntitlementID:  r.EntitlementID,
		BillingSource:  billingSrcPtr,
	}).EffectiveBillingSource()
	firstSSEEventMs := FirstSSEEventMsOrFallback(r.FirstSSEEventMs, r.FirstTokenMs)

	return []string{
		r.CreatedAt.In(loc).Format("2006-01-02 15:04:05"),
		userLabel.Email,
		userLabel.Username,
		dicts.APIKeys[r.APIKeyID],
		dicts.Accounts[r.AccountID],
		reqModel,
		upModel,
		r.UpstreamResponseModel,
		mismatchStr,
		reqEffort,
		r.ReasoningEffort,
		groupName,
		entitlementStr,
		billingSource,
		r.InboundEndpoint,
		r.UpstreamEndpoint,
		exportRequestTypeLabel(r.RequestType, r.Stream, r.OpenAIWSMode),
		strconv.FormatInt(r.InputTokens, 10),
		strconv.FormatInt(r.OutputTokens, 10),
		strconv.FormatInt(r.CacheReadTokens, 10),
		strconv.FormatInt(r.CacheCreationTokens, 10),
		strconv.FormatFloat(r.InputCost, 'f', 6, 64),
		strconv.FormatFloat(r.OutputCost, 'f', 6, 64),
		strconv.FormatFloat(r.ImageInputCost, 'f', 6, 64),
		strconv.FormatFloat(r.ImageOutputCost, 'f', 6, 64),
		strconv.FormatFloat(r.CacheReadCost, 'f', 6, 64),
		strconv.FormatFloat(r.CacheCreationCost, 'f', 6, 64),
		strconv.FormatFloat(r.RateMultiplier, 'f', 4, 64),
		strconv.FormatFloat(accMult, 'f', 4, 64),
		strconv.FormatFloat(r.TotalCost, 'f', 6, 64),
		strconv.FormatFloat(r.ActualCost, 'f', 6, 64),
		strconv.FormatFloat(accountBilled, 'f', 6, 64),
		optIntString(r.FirstClientFlushMs),
		optIntString(firstSSEEventMs),
		optIntString(r.FirstTokenMs),
		strconv.Itoa(r.DurationMs),
		r.RequestID,
		r.UserAgent,
		r.IPAddress,
	}
}

func formatSummaryRow(r *UsageExportSummaryRow, groupBy []string, dicts *UsageExportDictionaries, isAdmin bool) []string {
	cells := make([]string, 0, len(groupBy)+10)
	for _, dim := range groupBy {
		switch dim {
		case UsageExportDimDay:
			cells = append(cells, r.Day)
		case UsageExportDimUser:
			ul := dicts.Users[r.UserID]
			cells = append(cells, ul.Email, ul.Username)
		case UsageExportDimAPIKey:
			name := dicts.APIKeys[r.APIKeyID]
			if name == "" && r.APIKeyID > 0 {
				name = fmt.Sprintf("#%d", r.APIKeyID)
			}
			cells = append(cells, name)
		case UsageExportDimGroup:
			name := dicts.Groups[r.GroupID]
			if name == "" && r.GroupID > 0 {
				name = fmt.Sprintf("#%d", r.GroupID)
			}
			cells = append(cells, name)
		case UsageExportDimAccount:
			name := dicts.Accounts[r.AccountID]
			if name == "" && r.AccountID > 0 {
				name = fmt.Sprintf("#%d", r.AccountID)
			}
			cells = append(cells, name)
		case UsageExportDimEntitlement:
			if r.EntitlementID > 0 {
				cells = append(cells, strconv.FormatInt(r.EntitlementID, 10))
			} else {
				cells = append(cells, "")
			}
		case UsageExportDimModel:
			cells = append(cells, r.Model)
		case UsageExportDimBillingMode:
			cells = append(cells, r.BillingMode)
		}
	}
	totalTokens := r.InputTokens + r.OutputTokens + r.CacheReadTokens + r.CacheCreationTokens
	cells = append(cells,
		strconv.FormatInt(r.Requests, 10),
		strconv.FormatInt(r.InputTokens, 10),
		strconv.FormatInt(r.OutputTokens, 10),
		strconv.FormatInt(r.CacheReadTokens, 10),
		strconv.FormatInt(r.CacheCreationTokens, 10),
		strconv.FormatInt(totalTokens, 10),
		strconv.FormatFloat(r.OriginalCost, 'f', 6, 64),
		strconv.FormatFloat(r.BilledCost, 'f', 6, 64),
	)
	if isAdmin {
		cells = append(cells, strconv.FormatFloat(r.AccountBilledCost, 'f', 6, 64))
	}
	return cells
}

func exportRequestTypeLabel(reqType *int16, stream bool, wsMode bool) string {
	if reqType != nil {
		switch RequestTypeFromInt16(*reqType) {
		case RequestTypeSync:
			return "Sync"
		case RequestTypeStream:
			return "Stream"
		case RequestTypeWSV2:
			return "WS"
		case RequestTypeLive:
			return "Live"
		case RequestTypeCyberBlocked:
			return "Cyber"
		}
	}
	if wsMode {
		return "WS"
	}
	if stream {
		return "Stream"
	}
	return "Sync"
}

func exportBillingModeLabel(mode string, imageCount int) string {
	m := strings.TrimSpace(mode)
	if m != "" {
		return m
	}
	if imageCount > 0 {
		return string(BillingModeImage)
	}
	return string(BillingModeToken)
}

func optIntString(v *int) string {
	if v == nil {
		return ""
	}
	return strconv.Itoa(*v)
}

// formatTaskFailureMessage 对普通用户侧的错误文案脱敏，避免泄露内部从库 IP、SQL 细节或服务器文件路径；
// 完整原始错误始终记录在服务端日志中，管理员任务可保留诊断摘要。
func formatTaskFailureMessage(scope string, err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, ErrUsageExportMaxRowsExceeded):
		return ErrUsageExportMaxRowsExceeded.Message
	case errors.Is(err, ErrUsageExportReadDBUnavailable):
		if scope != UsageExportScopeAdmin {
			return "export service is temporarily unavailable; please retry later"
		}
		return ErrUsageExportReadDBUnavailable.Message
	case errors.Is(err, ErrUsageExportDiskQuotaExceeded):
		return ErrUsageExportDiskQuotaExceeded.Message
	case errors.Is(err, ErrUsageExportRecoveryConflict):
		if scope != UsageExportScopeAdmin {
			return "export service is temporarily busy; please retry or narrow the date range"
		}
		return "export query conflicted with standby sync; please retry or narrow the date range"
	case errors.Is(err, ErrUsageExportQueryTimeout), errors.Is(err, context.DeadlineExceeded):
		return "export timed out; please narrow the date range or use summary export"
	}
	if scope != UsageExportScopeAdmin {
		return "export failed due to a temporary server error; please retry later"
	}
	msg := strings.TrimSpace(err.Error())
	if len(msg) > 500 {
		msg = msg[:500] + "..."
	}
	return msg
}
