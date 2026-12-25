package admin

import (
	"fmt"
	"io"
	"net/http"
	"path"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/pagination"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/pkg/usagestats"
	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// UsageExportHandler 处理管理员侧的使用记录异步导出接口。
type UsageExportHandler struct {
	exportService *service.UsageExportService
}

func NewUsageExportHandler(exportService *service.UsageExportService) *UsageExportHandler {
	return &UsageExportHandler{exportService: exportService}
}

type createAdminUsageExportRequest struct {
	ExportType            string   `json:"export_type"`             // "summary" | "detail"
	StartDate             string   `json:"start_date"`              // YYYY-MM-DD
	EndDate               string   `json:"end_date"`                // YYYY-MM-DD (inclusive)
	Timezone              string   `json:"timezone"`                // e.g. Asia/Shanghai
	UserID                *int64   `json:"user_id"`                 // optional
	APIKeyID              *int64   `json:"api_key_id"`              // optional
	AccountID             *int64   `json:"account_id"`              // optional
	GroupID               *int64   `json:"group_id"`                // optional
	EntitlementID         *int64   `json:"entitlement_id"`          // optional
	Model                 string   `json:"model"`                   // optional
	ModelSource           string   `json:"model_source"`            // optional: requested | upstream
	RequestID             string   `json:"request_id"`              // optional
	RequestType           *string  `json:"request_type"`            // optional
	Stream                *bool    `json:"stream"`                  // optional
	NativeCompactionV2    *bool    `json:"native_compaction_v2"`    // optional
	BillingType           *int8    `json:"billing_type"`            // optional
	BillingMode           string   `json:"billing_mode"`            // optional
	UpstreamModelMismatch *bool    `json:"upstream_model_mismatch"` // optional
	SummaryGroupBy        []string `json:"summary_group_by"`        // optional
}

// CreateTask 管理员创建异步导出任务
// POST /api/v1/admin/usage/export-tasks
func (h *UsageExportHandler) CreateTask(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}

	var req createAdminUsageExportRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	if strings.TrimSpace(req.StartDate) == "" || strings.TrimSpace(req.EndDate) == "" {
		response.BadRequest(c, "start_date and end_date are required")
		return
	}
	userTZ := strings.TrimSpace(req.Timezone)
	startTime, err := timezone.ParseInUserLocation("2006-01-02", strings.TrimSpace(req.StartDate), userTZ)
	if err != nil {
		response.BadRequest(c, "Invalid start_date format, use YYYY-MM-DD")
		return
	}
	endDate, err := timezone.ParseInUserLocation("2006-01-02", strings.TrimSpace(req.EndDate), userTZ)
	if err != nil {
		response.BadRequest(c, "Invalid end_date format, use YYYY-MM-DD")
		return
	}
	endTime := endDate.AddDate(0, 0, 1)

	var requestType *int16
	stream := req.Stream
	if req.RequestType != nil && strings.TrimSpace(*req.RequestType) != "" {
		parsed, err := service.ParseUsageRequestType(*req.RequestType)
		if err != nil {
			response.BadRequest(c, err.Error())
			return
		}
		v := int16(parsed)
		requestType = &v
		stream = nil
	}

	billingMode := strings.TrimSpace(req.BillingMode)
	if billingMode != "" && !service.BillingMode(billingMode).IsValidUsageFilter() {
		response.BadRequest(c, "Invalid billing_mode")
		return
	}

	modelSource := strings.TrimSpace(req.ModelSource)
	if modelSource != "" && modelSource != usagestats.ModelSourceRequested && modelSource != usagestats.ModelSourceUpstream {
		response.BadRequest(c, "Invalid model_source, use requested or upstream")
		return
	}

	task, err := h.exportService.CreateTask(c.Request.Context(), service.CreateUsageExportTaskInput{
		Scope:      service.UsageExportScopeAdmin,
		ExportType: req.ExportType,
		CreatedBy:  subject.UserID,
		Filters: service.UsageExportFilters{
			StartTime:             startTime,
			EndTime:               endTime,
			UserID:                positiveInt64Ptr(req.UserID),
			APIKeyID:              positiveInt64Ptr(req.APIKeyID),
			AccountID:             positiveInt64Ptr(req.AccountID),
			GroupID:               positiveInt64Ptr(req.GroupID),
			EntitlementID:         positiveInt64Ptr(req.EntitlementID),
			Model:                 strings.TrimSpace(req.Model),
			ModelFilterSource:     modelSource,
			RequestID:             strings.TrimSpace(req.RequestID),
			RequestType:           requestType,
			Stream:                stream,
			NativeCompactionV2:    req.NativeCompactionV2,
			BillingType:           req.BillingType,
			BillingMode:           billingMode,
			UpstreamModelMismatch: req.UpstreamModelMismatch,
		},
		SummaryGroupBy: req.SummaryGroupBy,
		Timezone:       userTZ,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.UsageExportTaskFromService(task))
}

// ListTasks 查看管理员侧导出任务列表
// GET /api/v1/admin/usage/export-tasks
func (h *UsageExportHandler) ListTasks(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	page, pageSize := response.ParsePagination(c)
	tasks, result, err := h.exportService.ListTasks(c.Request.Context(), service.UsageExportScopeAdmin, nil, pagination.PaginationParams{
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, dto.UsageExportTasksFromService(tasks), result.Total, page, pageSize)
}

// CancelTask 取消管理员侧导出任务
// POST /api/v1/admin/usage/export-tasks/:id/cancel
func (h *UsageExportHandler) CancelTask(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	canceled, err := h.exportService.CancelTask(c.Request.Context(), taskID, service.UsageExportScopeAdmin, nil, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if !canceled {
		response.ErrorFrom(c, service.ErrUsageExportNotFound)
		return
	}
	response.Success(c, gin.H{"id": taskID, "status": service.UsageExportStatusCanceled})
}

// CreateDownloadURL 签发短时下载链接
// POST /api/v1/admin/usage/export-tasks/:id/download-url
func (h *UsageExportHandler) CreateDownloadURL(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	url, fileName, err := h.exportService.CreateDownloadTicket(c.Request.Context(), taskID, service.UsageExportScopeAdmin, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"url": url, "file_name": fileName})
}

// Download 管理员流式下载导出文件
// GET /api/v1/admin/usage/export-tasks/:id/download
func (h *UsageExportHandler) Download(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "Unauthorized")
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	res, err := h.exportService.PrepareDownload(c.Request.Context(), taskID, service.UsageExportScopeAdmin, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	if res.RedirectURL != "" {
		c.Redirect(http.StatusFound, res.RedirectURL)
		return
	}
	defer func() { _ = res.Reader.Close() }()

	releaseSlot, ok := h.exportService.AcquireDownloadSlot()
	if !ok {
		response.ErrorFrom(c, service.ErrUsageExportTooManyDownloads)
		return
	}
	defer releaseSlot()

	safeName := path.Base(strings.ReplaceAll(res.FileName, `"`, ""))
	if safeName == "" || safeName == "." || safeName == "/" {
		safeName = "usage_export.csv"
	}
	c.Header("Content-Type", res.ContentType)
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=%q", safeName))
	c.Header("Cache-Control", "no-store")
	c.Header("X-Content-Type-Options", "nosniff")
	c.Header("X-Accel-Buffering", "no")
	if res.SizeBytes > 0 {
		c.Header("Content-Length", strconv.FormatInt(res.SizeBytes, 10))
	}
	c.Status(http.StatusOK)

	reader := service.NewRateLimitedReader(c.Request.Context(), res.Reader, h.exportService.DownloadRateLimitBytesPerSec())
	_, _ = io.Copy(c.Writer, reader)
}

func positiveInt64Ptr(v *int64) *int64 {
	if v == nil || *v <= 0 {
		return nil
	}
	x := *v
	return &x
}
