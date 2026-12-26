package dto

import (
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// UsageExportTask 表示异步使用记录导出任务的前端响应结构。
type UsageExportTask struct {
	ID             int64                      `json:"id"`
	Scope          string                     `json:"scope"`
	ExportType     string                     `json:"export_type"`
	Lane           string                     `json:"lane"`
	Format         string                     `json:"format"`
	Status         string                     `json:"status"`
	CreatedBy      int64                      `json:"created_by"`
	Filters        service.UsageExportFilters `json:"filters"`
	SummaryGroupBy []string                   `json:"summary_group_by"`
	Timezone       string                     `json:"timezone"`
	SnapshotEndAt  time.Time                  `json:"snapshot_end_at"`
	EstimatedRows  int64                      `json:"estimated_rows"`
	ExportedRows   int64                      `json:"exported_rows"`
	ProgressPct    int                        `json:"progress_pct"`
	StorageDriver  string                     `json:"storage_driver"`
	FileName       *string                    `json:"file_name,omitempty"`
	FileSizeBytes  int64                      `json:"file_size_bytes"`
	PartCount      int                        `json:"part_count"`
	ReadSource     string                     `json:"read_source"`
	ErrorMessage   *string                    `json:"error_message,omitempty"`
	CanceledBy     *int64                     `json:"canceled_by,omitempty"`
	CanceledAt     *time.Time                 `json:"canceled_at,omitempty"`
	StartedAt      *time.Time                 `json:"started_at,omitempty"`
	FinishedAt     *time.Time                 `json:"finished_at,omitempty"`
	ExpiresAt      *time.Time                 `json:"expires_at,omitempty"`
	CreatedAt      time.Time                  `json:"created_at"`
	UpdatedAt      time.Time                  `json:"updated_at"`
}

func UsageExportTaskFromService(t *service.UsageExportTask) *UsageExportTask {
	if t == nil {
		return nil
	}
	groupBy := t.SummaryGroupBy
	if groupBy == nil {
		groupBy = []string{}
	}
	return &UsageExportTask{
		ID:             t.ID,
		Scope:          t.Scope,
		ExportType:     t.ExportType,
		Lane:           t.Lane,
		Format:         t.Format,
		Status:         t.Status,
		CreatedBy:      t.CreatedBy,
		Filters:        t.Filters,
		SummaryGroupBy: groupBy,
		Timezone:       t.Timezone,
		SnapshotEndAt:  t.SnapshotEndAt,
		EstimatedRows:  t.EstimatedRows,
		ExportedRows:   t.ExportedRows,
		ProgressPct:    t.ProgressPct,
		StorageDriver:  t.StorageDriver,
		FileName:       t.FileName,
		FileSizeBytes:  t.FileSizeBytes,
		PartCount:      t.PartCount,
		ReadSource:     t.ReadSource,
		ErrorMessage:   t.ErrorMsg,
		CanceledBy:     t.CanceledBy,
		CanceledAt:     t.CanceledAt,
		StartedAt:      t.StartedAt,
		FinishedAt:     t.FinishedAt,
		ExpiresAt:      t.ExpiresAt,
		CreatedAt:      t.CreatedAt,
		UpdatedAt:      t.UpdatedAt,
	}
}

func UsageExportTasksFromService(tasks []service.UsageExportTask) []UsageExportTask {
	out := make([]UsageExportTask, 0, len(tasks))
	for i := range tasks {
		if item := UsageExportTaskFromService(&tasks[i]); item != nil {
			out = append(out, *item)
		}
	}
	return out
}
