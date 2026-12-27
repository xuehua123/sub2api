package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"go.uber.org/zap"
)

// ExportReadDB 包装导出专用的只读数据库连接池，与主库 *sql.DB 完全解耦。
// 生产环境指向法国只读从库（10.77.0.3:5432 + sub2api_export_ro），
// 启动建连失败绝不阻塞主服务启动。
type ExportReadDB struct {
	replicaDB         *sql.DB
	primaryDB         *sql.DB
	replicaConfigured bool
	fallbackToPrimary bool
	statementTimeout  time.Duration
}

// ProvideExportReadDB 初始化导出只读池。
func ProvideExportReadDB(cfg *config.Config, primaryDB *sql.DB) *ExportReadDB {
	res := &ExportReadDB{
		primaryDB:        primaryDB,
		statementTimeout: 15 * time.Second,
	}
	if cfg == nil {
		return res
	}
	rc := cfg.UsageExport.ReadDB
	if rc.StatementTimeoutSeconds > 0 {
		res.statementTimeout = time.Duration(rc.StatementTimeoutSeconds) * time.Second
	}
	res.fallbackToPrimary = rc.FallbackToPrimary
	if !rc.IsConfigured() {
		return res
	}
	res.replicaConfigured = true
	db, err := sql.Open("postgres", rc.DSN())
	if err != nil {
		logger.L().Warn("usage_export: failed to open read replica pool; will remain decoupled from primary startup", zap.Error(err))
		return res
	}
	maxOpen := rc.MaxOpenConns
	if maxOpen <= 0 {
		maxOpen = 4
	}
	maxIdle := rc.MaxIdleConns
	if maxIdle <= 0 {
		maxIdle = 2
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	db.SetConnMaxLifetime(30 * time.Minute)
	db.SetConnMaxIdleTime(5 * time.Minute)

	pingCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := db.PingContext(pingCtx); err != nil {
		logger.L().Warn("usage_export: initial ping to read replica failed (non-fatal; will retry on export)", zap.Error(err))
	} else {
		logger.L().Info("usage_export: read replica pool ready",
			zap.String("host", rc.Host),
			zap.Int("max_open_conns", maxOpen),
			zap.Bool("fallback_to_primary", rc.FallbackToPrimary),
		)
	}
	res.replicaDB = db
	return res
}

type usageExportReader struct {
	pool *ExportReadDB
}

// NewUsageExportReader 创建导出只读查询器。
func NewUsageExportReader(pool *ExportReadDB) service.UsageExportReader {
	return &usageExportReader{pool: pool}
}

func (r *usageExportReader) Close() error {
	if r == nil || r.pool == nil || r.pool.replicaDB == nil {
		return nil
	}
	return r.pool.replicaDB.Close()
}

func (r *usageExportReader) pickDB(ctx context.Context, verifyPing bool) (*sql.DB, string, error) {
	if r == nil || r.pool == nil {
		return nil, "", service.ErrUsageExportReadDBUnavailable
	}
	if r.pool.replicaConfigured {
		if r.pool.replicaDB != nil {
			if !verifyPing {
				return r.pool.replicaDB, service.UsageExportReadSourceReplica, nil
			}
			pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			err := r.pool.replicaDB.PingContext(pingCtx)
			cancel()
			if err == nil {
				return r.pool.replicaDB, service.UsageExportReadSourceReplica, nil
			}
			logger.L().Warn("usage_export: read replica ping failed", zap.Error(err))
		}
		if !r.pool.fallbackToPrimary {
			return nil, "", service.ErrUsageExportReadDBUnavailable
		}
	}
	if r.pool.primaryDB == nil {
		return nil, "", service.ErrUsageExportReadDBUnavailable
	}
	return r.pool.primaryDB, service.UsageExportReadSourcePrimary, nil
}

func (r *usageExportReader) ResolveReadSource(ctx context.Context) (string, error) {
	_, source, err := r.pickDB(ctx, true)
	return source, err
}

func (r *usageExportReader) queryTimeout() time.Duration {
	if r != nil && r.pool != nil && r.pool.statementTimeout > 0 {
		return r.pool.statementTimeout
	}
	return 15 * time.Second
}

func classifyExportPGError(err error) error {
	if err == nil {
		return nil
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		switch string(pqErr.Code) {
		case "40001":
			// PostgreSQL canceling statement due to conflict with recovery
			return fmt.Errorf("%w: %v", service.ErrUsageExportRecoveryConflict, err)
		case "57014":
			// statement_timeout / query_canceled
			return fmt.Errorf("%w: %v", service.ErrUsageExportQueryTimeout, err)
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %v", service.ErrUsageExportQueryTimeout, err)
	}
	return err
}

func buildUsageExportFilterConditions(filters service.UsageExportFilters) ([]string, []any) {
	conditions := make([]string, 0, 12)
	args := make([]any, 0, 12)

	if filters.UserID != nil && *filters.UserID > 0 {
		conditions = append(conditions, fmt.Sprintf("user_id = $%d", len(args)+1))
		args = append(args, *filters.UserID)
	}
	if filters.APIKeyID != nil && *filters.APIKeyID > 0 {
		conditions = append(conditions, fmt.Sprintf("api_key_id = $%d", len(args)+1))
		args = append(args, *filters.APIKeyID)
	}
	if filters.AccountID != nil && *filters.AccountID > 0 {
		conditions = append(conditions, fmt.Sprintf("account_id = $%d", len(args)+1))
		args = append(args, *filters.AccountID)
	}
	if filters.GroupID != nil && *filters.GroupID > 0 {
		conditions = append(conditions, fmt.Sprintf("group_id = $%d", len(args)+1))
		args = append(args, *filters.GroupID)
	}
	if filters.EntitlementID != nil && *filters.EntitlementID > 0 {
		conditions = append(conditions, fmt.Sprintf("entitlement_id = $%d", len(args)+1))
		args = append(args, *filters.EntitlementID)
	}
	if reqID := strings.TrimSpace(filters.RequestID); reqID != "" {
		conditions = append(conditions, fmt.Sprintf("request_id = $%d", len(args)+1))
		args = append(args, reqID)
	}
	conditions, args = appendUsageLogModelWhereCondition(conditions, args, filters.Model, filters.ModelFilterSource)
	conditions, args = appendRequestTypeOrStreamWhereCondition(conditions, args, filters.RequestType, filters.Stream)
	conditions, args = appendNativeCompactionV2WhereCondition(conditions, args, filters.NativeCompactionV2, "")
	if filters.BillingType != nil {
		conditions = append(conditions, fmt.Sprintf("billing_type = $%d", len(args)+1))
		args = append(args, int16(*filters.BillingType))
	}
	conditions, args = appendUsageLogBillingModeWhereCondition(conditions, args, filters.BillingMode)
	if filters.UpstreamModelMismatch != nil {
		conditions = append(conditions, upstreamModelMismatchCondition("upstream_model_mismatch", *filters.UpstreamModelMismatch))
	}
	return conditions, args
}

// EstimateDetailRows 使用 PostgreSQL EXPLAIN (FORMAT JSON) 做零数据行扫描的毫秒级行数预估，
// 用于把普通任务与百万行大任务智能分流到快车道 / 慢车道。
func (r *usageExportReader) EstimateDetailRows(ctx context.Context, filters service.UsageExportFilters, snapshotEnd time.Time) (int64, error) {
	db, _, err := r.pickDB(ctx, false)
	if err != nil {
		return 0, err
	}
	conditions, args := buildUsageExportFilterConditions(filters)
	conditions = append(conditions, fmt.Sprintf("created_at >= $%d", len(args)+1))
	args = append(args, filters.StartTime)
	conditions = append(conditions, fmt.Sprintf("created_at < $%d", len(args)+1))
	args = append(args, snapshotEnd)

	query := "EXPLAIN (FORMAT JSON) SELECT 1 FROM usage_logs " + buildWhere(conditions)
	qCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var raw string
	if err := db.QueryRowContext(qCtx, query, args...).Scan(&raw); err != nil {
		return 0, classifyExportPGError(err)
	}
	var parsed []struct {
		Plan struct {
			PlanRows float64 `json:"Plan Rows"`
		} `json:"Plan"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil || len(parsed) == 0 {
		return 0, nil
	}
	rows := int64(math.Round(parsed[0].Plan.PlanRows))
	if rows < 0 {
		rows = 0
	}
	return rows, nil
}

const (
	exportUserDetailColumns = `
		id, created_at, user_id, api_key_id, group_id, channel_id,
		model, COALESCE(requested_model, ''), COALESCE(upstream_response_model, ''),
		COALESCE(reasoning_effort, ''), COALESCE(requested_reasoning_effort, ''),
		COALESCE(inbound_endpoint, ''), COALESCE(ip_address, ''),
		request_type, stream, openai_ws_mode, billing_type, COALESCE(billing_source, ''),
		COALESCE(billing_mode, ''), COALESCE(image_count, 0),
		input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens,
		rate_multiplier, actual_cost, total_cost,
		first_client_flush_ms, first_sse_event_ms, first_token_ms, COALESCE(duration_ms, 0)
	`
	exportAdminDetailColumns = `
		id, created_at, user_id, api_key_id, account_id, group_id, channel_id, subscription_id, entitlement_id,
		model, COALESCE(requested_model, ''), COALESCE(upstream_model, ''), COALESCE(upstream_response_model, ''),
		upstream_model_mismatch,
		COALESCE(reasoning_effort, ''), COALESCE(requested_reasoning_effort, ''),
		COALESCE(inbound_endpoint, ''), COALESCE(upstream_endpoint, ''),
		COALESCE(ip_address, ''), COALESCE(user_agent, ''), COALESCE(request_id, ''),
		request_type, stream, openai_ws_mode, billing_type, COALESCE(billing_source, ''),
		COALESCE(billing_mode, ''), COALESCE(image_count, 0),
		input_tokens, output_tokens, cache_read_tokens, cache_creation_tokens,
		COALESCE(input_cost, 0), COALESCE(output_cost, 0),
		COALESCE(image_input_cost, 0), COALESCE(image_output_cost, 0),
		COALESCE(cache_read_cost, 0), COALESCE(cache_creation_cost, 0),
		rate_multiplier, account_rate_multiplier, total_cost, actual_cost, account_stats_cost,
		first_client_flush_ms, first_sse_event_ms, first_token_ms, COALESCE(duration_ms, 0)
	`
)

const (
	// exportReadBitmapSessionTuning 在单个只读事务内启用物理有序 Bitmap Heap Scan + 200 路异步预读 + 32MB 内存排序/聚合，
	// 并关闭不必要的 LLVM JIT 编译开销：法国冷盘从库实测较单页随机 Index Scan 提速 40 倍以上，
	// 且 SET LOCAL 随事务回滚自动复原，不污染连接池。
	exportReadBitmapSessionTuning = "SET LOCAL enable_indexscan = off; SET LOCAL effective_io_concurrency = 200; SET LOCAL work_mem = '32MB'; SET LOCAL jit = off"
)

func beginExportReadOnlyBitmapTx(ctx context.Context, db *sql.DB) (*sql.Tx, error) {
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, classifyExportPGError(err)
	}
	if _, err := tx.ExecContext(ctx, exportReadBitmapSessionTuning); err != nil {
		_ = tx.Rollback()
		return nil, classifyExportPGError(err)
	}
	return tx, nil
}

// FetchDetailSlice 在单个半开时间窗 [sliceStart, sliceEnd) 内执行物理有序 Bitmap Heap Scan + 异步预读，
// 避免跨月长区间 Index Scan Backward 触发冷盘单页随机 I/O 瓶颈。
// 当窗口内命中行数超过 maxRows 时立刻返回 (nil, true, nil)，交由上层二分拆窗。
func (r *usageExportReader) FetchDetailSlice(
	ctx context.Context,
	filters service.UsageExportFilters,
	sliceStart, sliceEnd time.Time,
	maxRows int,
	isAdmin bool,
) ([]service.UsageExportDetailRow, bool, error) {
	db, _, err := r.pickDB(ctx, false)
	if err != nil {
		return nil, false, err
	}
	if maxRows <= 0 {
		maxRows = 20000
	}

	conditions, args := buildUsageExportFilterConditions(filters)
	conditions = append(conditions, fmt.Sprintf("created_at >= $%d", len(args)+1))
	args = append(args, sliceStart)
	conditions = append(conditions, fmt.Sprintf("created_at < $%d", len(args)+1))
	args = append(args, sliceEnd)

	limitPos := len(args) + 1
	args = append(args, maxRows+1)

	cols := exportUserDetailColumns
	if isAdmin {
		cols = exportAdminDetailColumns
	}
	query := fmt.Sprintf(
		"SELECT %s FROM usage_logs %s ORDER BY created_at DESC, id DESC LIMIT $%d",
		cols,
		buildWhere(conditions),
		limitPos,
	)

	qCtx, cancel := context.WithTimeout(ctx, r.queryTimeout())
	defer cancel()

	tx, err := beginExportReadOnlyBitmapTx(qCtx, db)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(qCtx, query, args...)
	if err != nil {
		return nil, false, classifyExportPGError(err)
	}
	defer func() { _ = rows.Close() }()

	return scanDetailRows(rows, isAdmin, maxRows, true)
}

// FetchDetailBatch 使用 Keyset 游标分页拉取单批明细（作为极端高密 1 分钟时间窗超限时的精确兜底）。
func (r *usageExportReader) FetchDetailBatch(
	ctx context.Context,
	filters service.UsageExportFilters,
	snapshotEnd time.Time,
	cursorTS *time.Time,
	cursorID int64,
	limit int,
	isAdmin bool,
) ([]service.UsageExportDetailRow, error) {
	db, _, err := r.pickDB(ctx, false)
	if err != nil {
		return nil, err
	}
	conditions, args := buildUsageExportFilterConditions(filters)
	conditions = append(conditions, fmt.Sprintf("created_at >= $%d", len(args)+1))
	args = append(args, filters.StartTime)

	if cursorTS == nil || cursorID <= 0 {
		conditions = append(conditions, fmt.Sprintf("created_at < $%d", len(args)+1))
		args = append(args, snapshotEnd)
	} else {
		tsPos := len(args) + 1
		idPos := len(args) + 2
		// 显式带上 created_at <= $cursorTS 让 PostgreSQL 走现有 (user_id, created_at) 倒序索引范围扫描，
		// 再按同微秒 id < $cursorID 精确去重续接。
		conditions = append(conditions, fmt.Sprintf("created_at <= $%d AND (created_at < $%d OR id < $%d)", tsPos, tsPos, idPos))
		args = append(args, *cursorTS, cursorID)
	}

	limitPos := len(args) + 1
	args = append(args, limit)

	cols := exportUserDetailColumns
	if isAdmin {
		cols = exportAdminDetailColumns
	}
	query := fmt.Sprintf(
		"SELECT %s FROM usage_logs %s ORDER BY created_at DESC, id DESC LIMIT $%d",
		cols,
		buildWhere(conditions),
		limitPos,
	)

	qCtx, cancel := context.WithTimeout(ctx, r.queryTimeout())
	defer cancel()

	rows, err := db.QueryContext(qCtx, query, args...)
	if err != nil {
		return nil, classifyExportPGError(err)
	}
	defer func() { _ = rows.Close() }()

	out, _, err := scanDetailRows(rows, isAdmin, limit, false)
	return out, err
}

func scanDetailRows(rows *sql.Rows, isAdmin bool, maxRows int, detectOverflow bool) ([]service.UsageExportDetailRow, bool, error) {
	initCap := min(maxRows, 1024)
	if initCap < 0 {
		initCap = 0
	}
	out := make([]service.UsageExportDetailRow, 0, initCap)
	for rows.Next() {
		if detectOverflow && len(out) >= maxRows {
			return nil, true, nil
		}
		var row service.UsageExportDetailRow
		if isAdmin {
			var (
				groupID               sql.NullInt64
				channelID             sql.NullInt64
				subscriptionID        sql.NullInt64
				entitlementID         sql.NullInt64
				mismatch              sql.NullBool
				reqType               sql.NullInt16
				accountRateMultiplier sql.NullFloat64
				accountStatsCost      sql.NullFloat64
				firstClientFlushMs    sql.NullInt64
				firstSSEEventMs       sql.NullInt64
				firstTokenMs          sql.NullInt64
			)
			if err := rows.Scan(
				&row.ID, &row.CreatedAt, &row.UserID, &row.APIKeyID, &row.AccountID,
				&groupID, &channelID, &subscriptionID, &entitlementID,
				&row.Model, &row.RequestedModel, &row.UpstreamModel, &row.UpstreamResponseModel,
				&mismatch,
				&row.ReasoningEffort, &row.RequestedReasoning,
				&row.InboundEndpoint, &row.UpstreamEndpoint,
				&row.IPAddress, &row.UserAgent, &row.RequestID,
				&reqType, &row.Stream, &row.OpenAIWSMode, &row.BillingType, &row.BillingSource,
				&row.BillingMode, &row.ImageCount,
				&row.InputTokens, &row.OutputTokens, &row.CacheReadTokens, &row.CacheCreationTokens,
				&row.InputCost, &row.OutputCost,
				&row.ImageInputCost, &row.ImageOutputCost,
				&row.CacheReadCost, &row.CacheCreationCost,
				&row.RateMultiplier, &accountRateMultiplier, &row.TotalCost, &row.ActualCost, &accountStatsCost,
				&firstClientFlushMs, &firstSSEEventMs, &firstTokenMs, &row.DurationMs,
			); err != nil {
				return nil, false, classifyExportPGError(err)
			}
			row.GroupID = exportNullInt64Ptr(groupID)
			row.ChannelID = exportNullInt64Ptr(channelID)
			row.SubscriptionID = exportNullInt64Ptr(subscriptionID)
			row.EntitlementID = exportNullInt64Ptr(entitlementID)
			row.UpstreamModelMismatch = exportNullBoolPtr(mismatch)
			row.RequestType = exportNullInt16Ptr(reqType)
			row.AccountRateMultiplier = exportNullFloat64Ptr(accountRateMultiplier)
			row.AccountStatsCost = exportNullFloat64Ptr(accountStatsCost)
			row.FirstClientFlushMs = exportNullIntPtr(firstClientFlushMs)
			row.FirstSSEEventMs = exportNullIntPtr(firstSSEEventMs)
			row.FirstTokenMs = exportNullIntPtr(firstTokenMs)
		} else {
			var (
				groupID            sql.NullInt64
				channelID          sql.NullInt64
				reqType            sql.NullInt16
				firstClientFlushMs sql.NullInt64
				firstSSEEventMs    sql.NullInt64
				firstTokenMs       sql.NullInt64
			)
			if err := rows.Scan(
				&row.ID, &row.CreatedAt, &row.UserID, &row.APIKeyID, &groupID, &channelID,
				&row.Model, &row.RequestedModel, &row.UpstreamResponseModel,
				&row.ReasoningEffort, &row.RequestedReasoning,
				&row.InboundEndpoint, &row.IPAddress,
				&reqType, &row.Stream, &row.OpenAIWSMode, &row.BillingType, &row.BillingSource,
				&row.BillingMode, &row.ImageCount,
				&row.InputTokens, &row.OutputTokens, &row.CacheReadTokens, &row.CacheCreationTokens,
				&row.RateMultiplier, &row.ActualCost, &row.TotalCost,
				&firstClientFlushMs, &firstSSEEventMs, &firstTokenMs, &row.DurationMs,
			); err != nil {
				return nil, false, classifyExportPGError(err)
			}
			row.GroupID = exportNullInt64Ptr(groupID)
			row.ChannelID = exportNullInt64Ptr(channelID)
			row.RequestType = exportNullInt16Ptr(reqType)
			row.FirstClientFlushMs = exportNullIntPtr(firstClientFlushMs)
			row.FirstSSEEventMs = exportNullIntPtr(firstSSEEventMs)
			row.FirstTokenMs = exportNullIntPtr(firstTokenMs)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, false, classifyExportPGError(err)
	}
	return out, false, nil
}

// FetchSummarySlice 在单个时间切片（默认 1 天，冲突时自适应拆细为 6h/1h）内执行轻量化 GROUP BY 聚合。
func (r *usageExportReader) FetchSummarySlice(
	ctx context.Context,
	filters service.UsageExportFilters,
	groupBy []string,
	sliceStart, sliceEnd time.Time,
	tzName string,
	isAdmin bool,
) ([]service.UsageExportSummaryRow, error) {
	db, _, err := r.pickDB(ctx, false)
	if err != nil {
		return nil, err
	}
	conditions, args := buildUsageExportFilterConditions(filters)
	conditions = append(conditions, fmt.Sprintf("created_at >= $%d", len(args)+1))
	args = append(args, sliceStart)
	conditions = append(conditions, fmt.Sprintf("created_at < $%d", len(args)+1))
	args = append(args, sliceEnd)

	selectExprs := make([]string, 0, len(groupBy)+8)
	groupExprs := make([]string, 0, len(groupBy))
	dimOrder := make([]string, 0, len(groupBy))

	for _, dim := range groupBy {
		switch dim {
		case service.UsageExportDimDay:
			tzPos := len(args) + 1
			args = append(args, tzName)
			expr := fmt.Sprintf("TO_CHAR(created_at AT TIME ZONE $%d, 'YYYY-MM-DD')", tzPos)
			selectExprs = append(selectExprs, expr)
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimUser:
			selectExprs = append(selectExprs, "user_id")
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimAPIKey:
			selectExprs = append(selectExprs, "api_key_id")
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimGroup:
			selectExprs = append(selectExprs, "COALESCE(group_id, 0)")
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimAccount:
			selectExprs = append(selectExprs, "account_id")
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimEntitlement:
			selectExprs = append(selectExprs, "COALESCE(entitlement_id, 0)")
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimModel:
			modelExpr := resolveModelDimensionExpression(filters.ModelFilterSource)
			selectExprs = append(selectExprs, modelExpr)
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		case service.UsageExportDimBillingMode:
			expr := "CASE WHEN billing_mode IS NOT NULL AND billing_mode <> '' THEN billing_mode WHEN COALESCE(image_count, 0) > 0 THEN 'image' ELSE 'token' END"
			selectExprs = append(selectExprs, expr)
			groupExprs = append(groupExprs, fmt.Sprintf("%d", len(selectExprs)))
			dimOrder = append(dimOrder, dim)
		}
	}

	accountBilledExpr := "0::double precision"
	if isAdmin {
		accountBilledExpr = "COALESCE(SUM(COALESCE(account_stats_cost, total_cost) * COALESCE(account_rate_multiplier, 1)), 0)"
	}

	selectExprs = append(selectExprs,
		"COUNT(*)",
		"COALESCE(SUM(input_tokens), 0)",
		"COALESCE(SUM(output_tokens), 0)",
		"COALESCE(SUM(cache_read_tokens), 0)",
		"COALESCE(SUM(cache_creation_tokens), 0)",
		"COALESCE(SUM(total_cost), 0)",
		"COALESCE(SUM(actual_cost), 0)",
		accountBilledExpr,
	)

	groupClause := ""
	if len(groupExprs) > 0 {
		groupClause = "GROUP BY " + strings.Join(groupExprs, ", ")
	}
	query := fmt.Sprintf("SELECT %s FROM usage_logs %s %s", strings.Join(selectExprs, ", "), buildWhere(conditions), groupClause)

	qCtx, cancel := context.WithTimeout(ctx, r.queryTimeout())
	defer cancel()

	tx, err := beginExportReadOnlyBitmapTx(qCtx, db)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	rows, err := tx.QueryContext(qCtx, query, args...)
	if err != nil {
		return nil, classifyExportPGError(err)
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.UsageExportSummaryRow, 0)
	for rows.Next() {
		var row service.UsageExportSummaryRow
		dest := make([]any, 0, len(dimOrder)+8)
		for _, dim := range dimOrder {
			switch dim {
			case service.UsageExportDimDay:
				dest = append(dest, &row.Day)
			case service.UsageExportDimUser:
				dest = append(dest, &row.UserID)
			case service.UsageExportDimAPIKey:
				dest = append(dest, &row.APIKeyID)
			case service.UsageExportDimGroup:
				dest = append(dest, &row.GroupID)
			case service.UsageExportDimAccount:
				dest = append(dest, &row.AccountID)
			case service.UsageExportDimEntitlement:
				dest = append(dest, &row.EntitlementID)
			case service.UsageExportDimModel:
				dest = append(dest, &row.Model)
			case service.UsageExportDimBillingMode:
				dest = append(dest, &row.BillingMode)
			}
		}
		dest = append(dest,
			&row.Requests,
			&row.InputTokens,
			&row.OutputTokens,
			&row.CacheReadTokens,
			&row.CacheCreationTokens,
			&row.OriginalCost,
			&row.BilledCost,
			&row.AccountBilledCost,
		)
		if err := rows.Scan(dest...); err != nil {
			return nil, classifyExportPGError(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, classifyExportPGError(err)
	}
	return out, nil
}

// LoadUserAPIKeysAndGroups 为普通用户一次性预加载其全部 API Key 名称与分组名称。
func (r *usageExportReader) LoadUserAPIKeysAndGroups(ctx context.Context, userID int64) (*service.UsageExportDictionaries, error) {
	db, _, err := r.pickDB(ctx, false)
	if err != nil {
		return nil, err
	}
	dicts := &service.UsageExportDictionaries{
		Users:    map[int64]service.UsageExportUserLabel{},
		APIKeys:  map[int64]string{},
		Groups:   map[int64]string{},
		Accounts: map[int64]string{},
	}

	qCtx, cancel := context.WithTimeout(ctx, r.queryTimeout())
	defer cancel()

	keyRows, err := db.QueryContext(qCtx, "SELECT id, COALESCE(name, '') FROM api_keys WHERE user_id = $1", userID)
	if err != nil {
		return nil, classifyExportPGError(err)
	}
	defer func() { _ = keyRows.Close() }()
	for keyRows.Next() {
		var id int64
		var name string
		if err := keyRows.Scan(&id, &name); err != nil {
			return nil, classifyExportPGError(err)
		}
		dicts.APIKeys[id] = name
	}
	if err := keyRows.Err(); err != nil {
		return nil, classifyExportPGError(err)
	}

	groupRows, err := db.QueryContext(qCtx, "SELECT id, COALESCE(name, '') FROM groups")
	if err != nil {
		return nil, classifyExportPGError(err)
	}
	defer func() { _ = groupRows.Close() }()
	for groupRows.Next() {
		var id int64
		var name string
		if err := groupRows.Scan(&id, &name); err != nil {
			return nil, classifyExportPGError(err)
		}
		dicts.Groups[id] = name
	}
	if err := groupRows.Err(); err != nil {
		return nil, classifyExportPGError(err)
	}
	return dicts, nil
}

// LoadMissingDictionaries 按需批量加载管理端尚未缓存的用户/Key/分组/账号名称（含软删记录，保证历史日志可展示）。
func (r *usageExportReader) LoadMissingDictionaries(
	ctx context.Context,
	userIDs, apiKeyIDs, groupIDs, accountIDs []int64,
) (*service.UsageExportDictionaries, error) {
	db, _, err := r.pickDB(ctx, false)
	if err != nil {
		return nil, err
	}
	dicts := &service.UsageExportDictionaries{
		Users:    map[int64]service.UsageExportUserLabel{},
		APIKeys:  map[int64]string{},
		Groups:   map[int64]string{},
		Accounts: map[int64]string{},
	}
	qCtx, cancel := context.WithTimeout(ctx, r.queryTimeout())
	defer cancel()

	if len(userIDs) > 0 {
		rows, err := db.QueryContext(qCtx, "SELECT id, COALESCE(email, ''), COALESCE(username, '') FROM users WHERE id = ANY($1)", pq.Array(userIDs))
		if err != nil {
			return nil, classifyExportPGError(err)
		}
		for rows.Next() {
			var id int64
			var email, username string
			if err := rows.Scan(&id, &email, &username); err != nil {
				_ = rows.Close()
				return nil, classifyExportPGError(err)
			}
			dicts.Users[id] = service.UsageExportUserLabel{Email: email, Username: strings.TrimSpace(username)}
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, classifyExportPGError(err)
		}
	}
	if len(apiKeyIDs) > 0 {
		rows, err := db.QueryContext(qCtx, "SELECT id, COALESCE(name, '') FROM api_keys WHERE id = ANY($1)", pq.Array(apiKeyIDs))
		if err != nil {
			return nil, classifyExportPGError(err)
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				_ = rows.Close()
				return nil, classifyExportPGError(err)
			}
			dicts.APIKeys[id] = name
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, classifyExportPGError(err)
		}
	}
	if len(groupIDs) > 0 {
		rows, err := db.QueryContext(qCtx, "SELECT id, COALESCE(name, '') FROM groups WHERE id = ANY($1)", pq.Array(groupIDs))
		if err != nil {
			return nil, classifyExportPGError(err)
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				_ = rows.Close()
				return nil, classifyExportPGError(err)
			}
			dicts.Groups[id] = name
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, classifyExportPGError(err)
		}
	}
	if len(accountIDs) > 0 {
		rows, err := db.QueryContext(qCtx, "SELECT id, COALESCE(name, '') FROM accounts WHERE id = ANY($1)", pq.Array(accountIDs))
		if err != nil {
			return nil, classifyExportPGError(err)
		}
		for rows.Next() {
			var id int64
			var name string
			if err := rows.Scan(&id, &name); err != nil {
				_ = rows.Close()
				return nil, classifyExportPGError(err)
			}
			dicts.Accounts[id] = name
		}
		_ = rows.Close()
		if err := rows.Err(); err != nil {
			return nil, classifyExportPGError(err)
		}
	}
	return dicts, nil
}

func exportNullInt64Ptr(v sql.NullInt64) *int64 {
	if !v.Valid {
		return nil
	}
	x := v.Int64
	return &x
}

func exportNullIntPtr(v sql.NullInt64) *int {
	if !v.Valid {
		return nil
	}
	x := int(v.Int64)
	return &x
}

func exportNullInt16Ptr(v sql.NullInt16) *int16 {
	if !v.Valid {
		return nil
	}
	x := v.Int16
	return &x
}

func exportNullBoolPtr(v sql.NullBool) *bool {
	if !v.Valid {
		return nil
	}
	x := v.Bool
	return &x
}

func exportNullFloat64Ptr(v sql.NullFloat64) *float64 {
	if !v.Valid {
		return nil
	}
	x := v.Float64
	return &x
}
