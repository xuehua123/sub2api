package repository

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

type usageExportRepository struct {
	sql sqlExecutor
}

// NewUsageExportRepository 创建导出任务持久层（始终操作主库 usage_export_tasks 表）。
func NewUsageExportRepository(sqlDB *sql.DB) service.UsageExportRepository {
	return &usageExportRepository{sql: sqlDB}
}

func (r *usageExportRepository) CreateTask(ctx context.Context, task *service.UsageExportTask) error {
	if task == nil {
		return nil
	}
	filtersJSON, err := json.Marshal(task.Filters)
	if err != nil {
		return fmt.Errorf("marshal export filters: %w", err)
	}
	groupByJSON, err := json.Marshal(task.SummaryGroupBy)
	if err != nil {
		return fmt.Errorf("marshal summary_group_by: %w", err)
	}

	const query = `
		INSERT INTO usage_export_tasks (
			scope, export_type, lane, format, status, created_by,
			filters, summary_group_by, timezone, snapshot_end_at,
			estimated_rows, storage_driver, read_source,
			created_at, updated_at
		) VALUES (
			$1, $2, $3, $4, $5, $6,
			$7::jsonb, $8::jsonb, $9, $10,
			$11, $12, $13,
			NOW(), NOW()
		)
		RETURNING id, created_at, updated_at
	`
	err = scanSingleRow(
		ctx,
		r.sql,
		query,
		[]any{
			task.Scope,
			task.ExportType,
			task.Lane,
			task.Format,
			task.Status,
			task.CreatedBy,
			string(filtersJSON),
			string(groupByJSON),
			task.Timezone,
			task.SnapshotEndAt,
			task.EstimatedRows,
			task.StorageDriver,
			task.ReadSource,
		},
		&task.ID,
		&task.CreatedAt,
		&task.UpdatedAt,
	)
	if err != nil {
		var pqErr *pq.Error
		if errors.As(err, &pqErr) && pqErr.Code == "23505" {
			return service.ErrUsageExportActiveTaskExists
		}
		return err
	}
	return nil
}

const usageExportTaskSelectColumns = `
	id, scope, export_type, lane, format, status, created_by,
	filters, summary_group_by, timezone, snapshot_end_at,
	estimated_rows, exported_rows, progress_pct,
	storage_driver, file_key, file_name, file_size_bytes, part_count,
	read_source, error_message,
	canceled_by, canceled_at, started_at, finished_at, expires_at,
	created_at, updated_at
`

const usageExportTaskAliasedSelectColumns = `
	t.id, t.scope, t.export_type, t.lane, t.format, t.status, t.created_by,
	t.filters, t.summary_group_by, t.timezone, t.snapshot_end_at,
	t.estimated_rows, t.exported_rows, t.progress_pct,
	t.storage_driver, t.file_key, t.file_name, t.file_size_bytes, t.part_count,
	t.read_source, t.error_message,
	t.canceled_by, t.canceled_at, t.started_at, t.finished_at, t.expires_at,
	t.created_at, t.updated_at
`

func scanUsageExportTask(scanner interface{ Scan(dest ...any) error }) (*service.UsageExportTask, error) {
	var (
		task          service.UsageExportTask
		filtersJSON   []byte
		groupByJSON   []byte
		fileKey       sql.NullString
		fileName      sql.NullString
		errMsg        sql.NullString
		canceledBy    sql.NullInt64
		canceledAt    sql.NullTime
		startedAt     sql.NullTime
		finishedAt    sql.NullTime
		expiresAt     sql.NullTime
	)
	if err := scanner.Scan(
		&task.ID,
		&task.Scope,
		&task.ExportType,
		&task.Lane,
		&task.Format,
		&task.Status,
		&task.CreatedBy,
		&filtersJSON,
		&groupByJSON,
		&task.Timezone,
		&task.SnapshotEndAt,
		&task.EstimatedRows,
		&task.ExportedRows,
		&task.ProgressPct,
		&task.StorageDriver,
		&fileKey,
		&fileName,
		&task.FileSizeBytes,
		&task.PartCount,
		&task.ReadSource,
		&errMsg,
		&canceledBy,
		&canceledAt,
		&startedAt,
		&finishedAt,
		&expiresAt,
		&task.CreatedAt,
		&task.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if len(filtersJSON) > 0 {
		if err := json.Unmarshal(filtersJSON, &task.Filters); err != nil {
			return nil, fmt.Errorf("unmarshal export filters: %w", err)
		}
	}
	if len(groupByJSON) > 0 {
		if err := json.Unmarshal(groupByJSON, &task.SummaryGroupBy); err != nil {
			return nil, fmt.Errorf("unmarshal summary_group_by: %w", err)
		}
	}
	if fileKey.Valid {
		v := fileKey.String
		task.FileKey = &v
	}
	if fileName.Valid {
		v := fileName.String
		task.FileName = &v
	}
	if errMsg.Valid {
		v := errMsg.String
		task.ErrorMsg = &v
	}
	if canceledBy.Valid {
		v := canceledBy.Int64
		task.CanceledBy = &v
	}
	if canceledAt.Valid {
		v := canceledAt.Time
		task.CanceledAt = &v
	}
	if startedAt.Valid {
		v := startedAt.Time
		task.StartedAt = &v
	}
	if finishedAt.Valid {
		v := finishedAt.Time
		task.FinishedAt = &v
	}
	if expiresAt.Valid {
		v := expiresAt.Time
		task.ExpiresAt = &v
	}
	return &task, nil
}

func (r *usageExportRepository) GetTaskByID(ctx context.Context, id int64) (*service.UsageExportTask, error) {
	query := "SELECT " + usageExportTaskSelectColumns + " FROM usage_export_tasks WHERE id = $1"
	rows, err := r.sql.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, service.ErrUsageExportNotFound
	}
	task, err := scanUsageExportTask(rows)
	if err != nil {
		return nil, err
	}
	return task, rows.Err()
}

func (r *usageExportRepository) ListTasks(ctx context.Context, scope string, createdBy *int64, params pagination.PaginationParams) ([]service.UsageExportTask, *pagination.PaginationResult, error) {
	where := "WHERE scope = $1"
	args := []any{scope}
	if createdBy != nil {
		where += " AND created_by = $2"
		args = append(args, *createdBy)
	}

	var total int64
	if err := scanSingleRow(ctx, r.sql, "SELECT COUNT(*) FROM usage_export_tasks "+where, args, &total); err != nil {
		return nil, nil, err
	}
	if total == 0 {
		return []service.UsageExportTask{}, paginationResultFromTotal(0, params), nil
	}

	limitPos := len(args) + 1
	offsetPos := len(args) + 2
	listArgs := append(append([]any{}, args...), params.Limit(), params.Offset())
	query := fmt.Sprintf(
		"SELECT %s FROM usage_export_tasks %s ORDER BY created_at DESC, id DESC LIMIT $%d OFFSET $%d",
		usageExportTaskSelectColumns,
		where,
		limitPos,
		offsetPos,
	)
	rows, err := r.sql.QueryContext(ctx, query, listArgs...)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()

	tasks := make([]service.UsageExportTask, 0)
	for rows.Next() {
		task, err := scanUsageExportTask(rows)
		if err != nil {
			return nil, nil, err
		}
		tasks = append(tasks, *task)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	return tasks, paginationResultFromTotal(total, params), nil
}

func (r *usageExportRepository) CountRecentTasksByCreator(ctx context.Context, createdBy int64, scope string, since time.Time) (int64, error) {
	const query = `
		SELECT COUNT(*)
		FROM usage_export_tasks
		WHERE created_by = $1 AND scope = $2 AND created_at >= $3
	`
	var count int64
	if err := scanSingleRow(ctx, r.sql, query, []any{createdBy, scope, since}, &count); err != nil {
		return 0, err
	}
	return count, nil
}

// ClaimNextPendingTask 按指定车道抢占下一条待执行任务（支持心跳超时接管，避免进程重启丢任务）。
func (r *usageExportRepository) ClaimNextPendingTask(ctx context.Context, lane string, staleRunningAfterSeconds int64) (*service.UsageExportTask, error) {
	if staleRunningAfterSeconds <= 0 {
		staleRunningAfterSeconds = 120
	}
	query := fmt.Sprintf(`
		WITH candidate AS (
			SELECT id
			FROM usage_export_tasks
			WHERE lane = $1
			  AND (
				status = $2
				OR (status = $3 AND updated_at < NOW() - ($4 * INTERVAL '1 second'))
			  )
			ORDER BY
				CASE WHEN status = $2 THEN 0 ELSE 1 END,
				created_at ASC,
				id ASC
			FOR UPDATE SKIP LOCKED
			LIMIT 1
		)
		UPDATE usage_export_tasks t
		SET status = $3,
			started_at = COALESCE(t.started_at, NOW()),
			exported_rows = 0,
			progress_pct = 0,
			error_message = NULL,
			updated_at = NOW()
		FROM candidate
		WHERE t.id = candidate.id
		RETURNING %s
	`, usageExportTaskAliasedSelectColumns)

	rows, err := r.sql.QueryContext(
		ctx,
		query,
		lane,
		service.UsageExportStatusPending,
		service.UsageExportStatusRunning,
		staleRunningAfterSeconds,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return nil, rows.Err()
	}
	task, err := scanUsageExportTask(rows)
	if err != nil {
		return nil, err
	}
	return task, rows.Err()
}

func (r *usageExportRepository) GetTaskStatus(ctx context.Context, taskID int64) (string, error) {
	var status string
	err := scanSingleRow(ctx, r.sql, "SELECT status FROM usage_export_tasks WHERE id = $1", []any{taskID}, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", service.ErrUsageExportNotFound
	}
	return status, err
}

func (r *usageExportRepository) UpdateTaskProgress(ctx context.Context, taskID int64, exportedRows int64, progressPct int) error {
	if progressPct < 0 {
		progressPct = 0
	}
	if progressPct > 99 {
		progressPct = 99
	}
	const query = `
		UPDATE usage_export_tasks
		SET exported_rows = $2,
			progress_pct = $3,
			updated_at = NOW()
		WHERE id = $1 AND status = $4
	`
	_, err := r.sql.ExecContext(ctx, query, taskID, exportedRows, progressPct, service.UsageExportStatusRunning)
	return err
}

func (r *usageExportRepository) TouchTaskHeartbeat(ctx context.Context, taskID int64) error {
	const query = `
		UPDATE usage_export_tasks
		SET updated_at = NOW()
		WHERE id = $1 AND status = $2
	`
	_, err := r.sql.ExecContext(ctx, query, taskID, service.UsageExportStatusRunning)
	return err
}

func (r *usageExportRepository) CancelTask(ctx context.Context, taskID int64, scope string, ownerUserID *int64, canceledBy int64) (bool, error) {
	args := []any{
		service.UsageExportStatusCanceled,
		canceledBy,
		taskID,
		scope,
		service.UsageExportStatusPending,
		service.UsageExportStatusRunning,
	}
	ownerCond := ""
	if ownerUserID != nil {
		ownerCond = " AND created_by = $7"
		args = append(args, *ownerUserID)
	}
	query := fmt.Sprintf(`
		UPDATE usage_export_tasks
		SET status = $1,
			canceled_by = $2,
			canceled_at = NOW(),
			finished_at = NOW(),
			updated_at = NOW()
		WHERE id = $3 AND scope = $4 AND status IN ($5, $6)%s
	`, ownerCond)
	res, err := r.sql.ExecContext(ctx, query, args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *usageExportRepository) MarkTaskSucceeded(
	ctx context.Context,
	taskID int64,
	exportedRows int64,
	storageDriver, format, fileKey, fileName string,
	fileSizeBytes int64,
	partCount int,
	expiresAt time.Time,
) (bool, error) {
	const query = `
		UPDATE usage_export_tasks
		SET status = $2,
			exported_rows = $3,
			progress_pct = 100,
			storage_driver = $4,
			format = $5,
			file_key = $6,
			file_name = $7,
			file_size_bytes = $8,
			part_count = $9,
			error_message = NULL,
			finished_at = NOW(),
			expires_at = $10,
			updated_at = NOW()
		WHERE id = $1 AND status = $11
	`
	res, err := r.sql.ExecContext(
		ctx,
		query,
		taskID,
		service.UsageExportStatusSucceeded,
		exportedRows,
		storageDriver,
		format,
		fileKey,
		fileName,
		fileSizeBytes,
		partCount,
		expiresAt,
		service.UsageExportStatusRunning,
	)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

func (r *usageExportRepository) MarkTaskFailed(ctx context.Context, taskID int64, exportedRows int64, errorMsg string) error {
	const query = `
		UPDATE usage_export_tasks
		SET status = $2,
			exported_rows = $3,
			error_message = $4,
			finished_at = NOW(),
			updated_at = NOW()
		WHERE id = $1 AND status = $5
	`
	_, err := r.sql.ExecContext(
		ctx,
		query,
		taskID,
		service.UsageExportStatusFailed,
		exportedRows,
		errorMsg,
		service.UsageExportStatusRunning,
	)
	return err
}

func (r *usageExportRepository) RequeueRunningTask(ctx context.Context, taskID int64) error {
	const query = `
		UPDATE usage_export_tasks
		SET status = $2,
			exported_rows = 0,
			progress_pct = 0,
			updated_at = NOW()
		WHERE id = $1 AND status = $3
	`
	_, err := r.sql.ExecContext(ctx, query, taskID, service.UsageExportStatusPending, service.UsageExportStatusRunning)
	return err
}

func (r *usageExportRepository) ListExpiredSucceededTasks(ctx context.Context, now time.Time, limit int) ([]service.UsageExportTask, error) {
	if limit <= 0 {
		limit = 100
	}
	query := fmt.Sprintf(`
		SELECT %s
		FROM usage_export_tasks
		WHERE status = $1 AND expires_at IS NOT NULL AND expires_at <= $2
		ORDER BY expires_at ASC, id ASC
		LIMIT $3
	`, usageExportTaskSelectColumns)
	rows, err := r.sql.QueryContext(ctx, query, service.UsageExportStatusSucceeded, now, limit)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make([]service.UsageExportTask, 0)
	for rows.Next() {
		task, err := scanUsageExportTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *task)
	}
	return out, rows.Err()
}

func (r *usageExportRepository) MarkTaskExpired(ctx context.Context, taskID int64) error {
	const query = `
		UPDATE usage_export_tasks
		SET status = $2,
			file_key = NULL,
			file_size_bytes = 0,
			updated_at = NOW()
		WHERE id = $1 AND status = $3
	`
	_, err := r.sql.ExecContext(ctx, query, taskID, service.UsageExportStatusExpired, service.UsageExportStatusSucceeded)
	return err
}
