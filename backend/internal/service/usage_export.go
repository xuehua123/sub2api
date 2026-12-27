package service

import (
	"context"
	"io"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
)

const (
	UsageExportScopeUser  = "user"
	UsageExportScopeAdmin = "admin"

	UsageExportTypeSummary = "summary"
	UsageExportTypeDetail  = "detail"

	UsageExportLaneFast = "fast"
	UsageExportLaneSlow = "slow"

	UsageExportFormatCSV = "csv"
	UsageExportFormatZIP = "zip"

	UsageExportStatusPending   = "pending"
	UsageExportStatusRunning   = "running"
	UsageExportStatusSucceeded = "succeeded"
	UsageExportStatusFailed    = "failed"
	UsageExportStatusCanceled  = "canceled"
	UsageExportStatusExpired   = "expired"

	UsageExportReadSourceReplica = "replica"
	UsageExportReadSourcePrimary = "primary"

	UsageExportStorageLocal = "local"
	UsageExportStorageS3    = "s3"

	UsageExportDimDay         = "day"
	UsageExportDimUser        = "user"
	UsageExportDimAPIKey      = "api_key"
	UsageExportDimGroup       = "group"
	UsageExportDimAccount     = "account"
	UsageExportDimEntitlement = "entitlement"
	UsageExportDimModel       = "model"
	UsageExportDimBillingMode = "billing_mode"
)

var (
	ErrUsageExportDisabled = infraerrors.ServiceUnavailable(
		"USAGE_EXPORT_DISABLED",
		"usage export service is currently disabled",
	)
	ErrUsageExportUserDisabled = infraerrors.Forbidden(
		"USAGE_EXPORT_USER_DISABLED",
		"usage export is not yet enabled for regular users",
	)
	ErrUsageExportReadDBUnavailable = infraerrors.ServiceUnavailable(
		"USAGE_EXPORT_READ_DB_UNAVAILABLE",
		"export read-only database is temporarily unavailable; please retry later",
	)
	ErrUsageExportActiveTaskExists = infraerrors.Conflict(
		"USAGE_EXPORT_ACTIVE_TASK_EXISTS",
		"you already have an active export task in progress; please wait for it to finish or cancel it first",
	)
	ErrUsageExportRateLimited = infraerrors.TooManyRequests(
		"USAGE_EXPORT_RATE_LIMITED",
		"too many export tasks created in the last hour; please try again later",
	)
	ErrUsageExportRangeTooLarge = infraerrors.BadRequest(
		"USAGE_EXPORT_RANGE_TOO_LARGE",
		"selected date range exceeds the maximum allowed export window",
	)
	ErrUsageExportInvalidInput = infraerrors.BadRequest(
		"USAGE_EXPORT_INVALID_INPUT",
		"invalid usage export request parameters",
	)
	ErrUsageExportNotFound = infraerrors.NotFound(
		"USAGE_EXPORT_NOT_FOUND",
		"export task not found",
	)
	ErrUsageExportNotReady = infraerrors.Conflict(
		"USAGE_EXPORT_NOT_READY",
		"export file is not ready for download yet",
	)
	ErrUsageExportExpired = infraerrors.NotFound(
		"USAGE_EXPORT_EXPIRED",
		"export file has expired and been removed",
	)
	ErrUsageExportDiskQuotaExceeded = infraerrors.ServiceUnavailable(
		"USAGE_EXPORT_STORAGE_FULL",
		"export temporary storage is temporarily full; please try again later",
	)
	ErrUsageExportMaxRowsExceeded = infraerrors.BadRequest(
		"USAGE_EXPORT_MAX_ROWS_EXCEEDED",
		"export exceeded maximum allowed row limit; please narrow the date range or use summary export",
	)
	// Internal sentinel errors for standby recovery conflict & timeout adaptive retry.
	ErrUsageExportRecoveryConflict = infraerrors.ServiceUnavailable(
		"USAGE_EXPORT_RECOVERY_CONFLICT",
		"standby query conflicted with recovery",
	)
	ErrUsageExportQueryTimeout = infraerrors.ServiceUnavailable(
		"USAGE_EXPORT_QUERY_TIMEOUT",
		"export query slice timed out",
	)
	ErrUsageExportTooManyDownloads = infraerrors.TooManyRequests(
		"USAGE_EXPORT_TOO_MANY_DOWNLOADS",
		"too many concurrent export downloads in progress; please retry shortly",
	)
)

// UsageExportFilters 定义异步导出任务的过滤条件（序列化存入 JSONB）。
type UsageExportFilters struct {
	StartTime             time.Time `json:"start_time"` // inclusive
	EndTime               time.Time `json:"end_time"`   // exclusive
	UserID                *int64    `json:"user_id,omitempty"`
	APIKeyID              *int64    `json:"api_key_id,omitempty"`
	AccountID             *int64    `json:"account_id,omitempty"`
	GroupID               *int64    `json:"group_id,omitempty"`
	EntitlementID         *int64    `json:"entitlement_id,omitempty"`
	Model                 string    `json:"model,omitempty"`
	ModelFilterSource     string    `json:"model_filter_source,omitempty"`
	RequestID             string    `json:"request_id,omitempty"`
	RequestType           *int16    `json:"request_type,omitempty"`
	Stream                *bool     `json:"stream,omitempty"`
	NativeCompactionV2    *bool     `json:"native_compaction_v2,omitempty"`
	BillingType           *int8     `json:"billing_type,omitempty"`
	BillingMode           string    `json:"billing_mode,omitempty"`
	UpstreamModelMismatch *bool     `json:"upstream_model_mismatch,omitempty"`
}

// UsageExportTask 表示一条异步导出任务记录。
type UsageExportTask struct {
	ID             int64
	Scope          string
	ExportType     string
	Lane           string
	Format         string
	Status         string
	CreatedBy      int64
	Filters        UsageExportFilters
	SummaryGroupBy []string
	Timezone       string
	SnapshotEndAt  time.Time
	EstimatedRows  int64
	ExportedRows   int64
	ProgressPct    int
	StorageDriver  string
	FileKey        *string
	FileName       *string
	FileSizeBytes  int64
	PartCount      int
	ReadSource     string
	ErrorMsg       *string
	CanceledBy     *int64
	CanceledAt     *time.Time
	StartedAt      *time.Time
	FinishedAt     *time.Time
	ExpiresAt      *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// UsageExportDetailRow 是导出明细流式扫描时的轻量行结构，避免每批做重 ORM hydration。
type UsageExportDetailRow struct {
	ID                    int64
	CreatedAt             time.Time
	UserID                int64
	APIKeyID              int64
	AccountID             int64
	GroupID               *int64
	ChannelID             *int64
	SubscriptionID        *int64
	EntitlementID         *int64
	Model                 string
	RequestedModel        string
	UpstreamModel         string
	UpstreamResponseModel string
	UpstreamModelMismatch *bool
	ReasoningEffort       string
	RequestedReasoning    string
	InboundEndpoint       string
	UpstreamEndpoint      string
	IPAddress             string
	UserAgent             string
	RequestID             string
	RequestType           *int16
	Stream                bool
	OpenAIWSMode          bool
	BillingType           int8
	BillingSource         string
	BillingMode           string
	ImageCount            int
	InputTokens           int64
	OutputTokens          int64
	CacheReadTokens       int64
	CacheCreationTokens   int64
	InputCost             float64
	OutputCost            float64
	ImageInputCost        float64
	ImageOutputCost       float64
	CacheReadCost         float64
	CacheCreationCost     float64
	RateMultiplier        float64
	AccountRateMultiplier *float64
	TotalCost             float64
	ActualCost            float64
	AccountStatsCost      *float64
	FirstClientFlushMs    *int
	FirstSSEEventMs       *int
	FirstTokenMs          *int
	DurationMs            int
}

// UsageExportSummaryRow 是汇总报表按切片聚合后的行结构。
type UsageExportSummaryRow struct {
	Day                 string
	UserID              int64
	APIKeyID            int64
	GroupID             int64
	AccountID           int64
	EntitlementID       int64
	Model               string
	BillingMode         string
	Requests            int64
	InputTokens         int64
	OutputTokens        int64
	CacheReadTokens     int64
	CacheCreationTokens int64
	OriginalCost        float64
	BilledCost          float64
	AccountBilledCost   float64
}

// UsageExportUserLabel 保存导出字典中的用户展示信息。
type UsageExportUserLabel struct {
	Email    string
	Username string
}

// UsageExportDictionaries 预加载或增量补齐的关联名称字典，避免每批多次回表。
type UsageExportDictionaries struct {
	Users    map[int64]UsageExportUserLabel
	APIKeys  map[int64]string
	Groups   map[int64]string
	Accounts map[int64]string
}

// CreateUsageExportTaskInput 描述创建导出任务的入参。
type CreateUsageExportTaskInput struct {
	Scope          string
	ExportType     string
	CreatedBy      int64
	Filters        UsageExportFilters
	SummaryGroupBy []string
	Timezone       string
}

// UsageExportDownloadResult 描述下载导出文件的结果（流式本地文件或对象存储预签名直链）。
type UsageExportDownloadResult struct {
	Task        *UsageExportTask
	RedirectURL string
	Reader      io.ReadCloser
	SizeBytes   int64
	ContentType string
	FileName    string
}

// UsageExportRepository 定义导出任务表的持久层接口（走主库）。
type UsageExportRepository interface {
	CreateTask(ctx context.Context, task *UsageExportTask) error
	GetTaskByID(ctx context.Context, id int64) (*UsageExportTask, error)
	ListTasks(ctx context.Context, scope string, createdBy *int64, params pagination.PaginationParams) ([]UsageExportTask, *pagination.PaginationResult, error)
	CountRecentTasksByCreator(ctx context.Context, createdBy int64, scope string, since time.Time) (int64, error)
	ClaimNextPendingTask(ctx context.Context, lane string, staleRunningAfterSeconds int64) (*UsageExportTask, error)
	GetTaskStatus(ctx context.Context, taskID int64) (string, error)
	UpdateTaskProgress(ctx context.Context, taskID int64, exportedRows int64, progressPct int) error
	TouchTaskHeartbeat(ctx context.Context, taskID int64) error
	CancelTask(ctx context.Context, taskID int64, scope string, ownerUserID *int64, canceledBy int64) (bool, error)
	MarkTaskSucceeded(ctx context.Context, taskID int64, exportedRows int64, storageDriver, format, fileKey, fileName string, fileSizeBytes int64, partCount int, expiresAt time.Time) (bool, error)
	MarkTaskFailed(ctx context.Context, taskID int64, exportedRows int64, errorMsg string) error
	RequeueRunningTask(ctx context.Context, taskID int64) error
	ListExpiredSucceededTasks(ctx context.Context, now time.Time, limit int) ([]UsageExportTask, error)
	MarkTaskExpired(ctx context.Context, taskID int64) error
}

// UsageExportReader 定义导出只读数据面接口（优先法国只读从库，绝不写库）。
type UsageExportReader interface {
	ResolveReadSource(ctx context.Context) (string, error)
	EstimateDetailRows(ctx context.Context, filters UsageExportFilters, snapshotEnd time.Time) (int64, error)
	FetchDetailSlice(ctx context.Context, filters UsageExportFilters, sliceStart, sliceEnd time.Time, maxRows int, isAdmin bool) ([]UsageExportDetailRow, bool, error)
	FetchDetailBatch(ctx context.Context, filters UsageExportFilters, snapshotEnd time.Time, cursorTS *time.Time, cursorID int64, limit int, isAdmin bool) ([]UsageExportDetailRow, error)
	FetchSummarySlice(ctx context.Context, filters UsageExportFilters, groupBy []string, sliceStart, sliceEnd time.Time, tzName string, isAdmin bool) ([]UsageExportSummaryRow, error)
	LoadUserAPIKeysAndGroups(ctx context.Context, userID int64) (*UsageExportDictionaries, error)
	LoadMissingDictionaries(ctx context.Context, userIDs, apiKeyIDs, groupIDs, accountIDs []int64) (*UsageExportDictionaries, error)
	Close() error
}

// UsageExportFileStore 定义导出文件存储接口（本地共享卷或 S3/R2）。
type UsageExportFileStore interface {
	Driver() string
	CheckQuota(ctx context.Context) error
	CreateTempFile(prefix string) (string, error)
	SaveFromTempFile(ctx context.Context, key, tempPath, contentType string) (int64, error)
	Open(ctx context.Context, key string) (io.ReadCloser, int64, error)
	PresignDownloadURL(ctx context.Context, key, fileName string, expiry time.Duration) (string, bool, error)
	Delete(ctx context.Context, key string) error
	CleanupStaleTempFiles(ctx context.Context, olderThan time.Duration) error
}

// SanitizeCSVCell 防范 Excel/LibreOffice 公式注入（与前端 escapeCSVValue 保持一致）。
func SanitizeCSVCell(raw string) string {
	if raw == "" {
		return ""
	}
	switch raw[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + raw
	default:
		return raw
	}
}

// NormalizeSummaryGroupBy 校验并规范化汇总报表维度顺序。
func NormalizeSummaryGroupBy(scope string, dims []string) ([]string, error) {
	allowed := map[string]bool{
		UsageExportDimDay:         true,
		UsageExportDimAPIKey:      true,
		UsageExportDimGroup:       true,
		UsageExportDimModel:       true,
		UsageExportDimBillingMode: true,
	}
	if scope == UsageExportScopeAdmin {
		allowed[UsageExportDimUser] = true
		allowed[UsageExportDimAccount] = true
		allowed[UsageExportDimEntitlement] = true
	}

	if len(dims) == 0 {
		if scope == UsageExportScopeAdmin {
			return []string{UsageExportDimDay, UsageExportDimUser, UsageExportDimModel}, nil
		}
		return []string{UsageExportDimDay, UsageExportDimAPIKey, UsageExportDimModel}, nil
	}

	seen := make(map[string]bool, len(dims))
	for _, raw := range dims {
		d := strings.ToLower(strings.TrimSpace(raw))
		if d == "" {
			continue
		}
		if !allowed[d] {
			return nil, infraerrors.BadRequest("USAGE_EXPORT_INVALID_INPUT", "unsupported summary dimension: "+d)
		}
		seen[d] = true
	}
	if len(seen) == 0 {
		return nil, infraerrors.BadRequest("USAGE_EXPORT_INVALID_INPUT", "at least one summary dimension is required")
	}

	// 按固定稳定顺序输出，确保 CSV 表头和分组键完全确定。
	order := []string{
		UsageExportDimDay,
		UsageExportDimUser,
		UsageExportDimAPIKey,
		UsageExportDimGroup,
		UsageExportDimAccount,
		UsageExportDimEntitlement,
		UsageExportDimModel,
		UsageExportDimBillingMode,
	}
	out := make([]string, 0, len(seen))
	for _, d := range order {
		if seen[d] {
			out = append(out, d)
		}
	}
	return out, nil
}
