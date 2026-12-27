package handler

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
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// UsageExportHandler 处理普通用户侧的使用记录异步导出接口与短时凭证下载。
type UsageExportHandler struct {
	exportService  *service.UsageExportService
	apiKeyService  *service.APIKeyService
	settingService *service.SettingService
	userService    *service.UserService
}

func NewUsageExportHandler(
	exportService *service.UsageExportService,
	apiKeyService *service.APIKeyService,
	settingService *service.SettingService,
	userService *service.UserService,
) *UsageExportHandler {
	return &UsageExportHandler{
		exportService:  exportService,
		apiKeyService:  apiKeyService,
		settingService: settingService,
		userService:    userService,
	}
}

// ensureUserExportEnabled 检查当前普通用户是否具备异步导出权限（管理员侧不受此限制）：
// 1. 后台系统设置「允许普通用户异步导出使用记录」全局开启时，全站激活普通用户可用；
// 2. 全局关闭时，在「用户管理 → 编辑用户」中单独开启「允许异步导出使用记录」的激活用户同样可用；
// 3. 其余普通用户或已禁用用户一律拒绝（403 USAGE_EXPORT_USER_DISABLED）。
// verifyActive 为 true 时（用于无 JWT 中间件的签名直链）即使全局开启也会实时校验用户激活状态。
func (h *UsageExportHandler) ensureUserExportEnabled(c *gin.Context, userID int64, verifyActive bool) bool {
	globalEnabled := h.settingService != nil && h.settingService.IsUsageExportUserEnabled(c.Request.Context())
	if globalEnabled && !verifyActive {
		return true
	}
	if h.userService != nil && userID > 0 {
		if allowed, err := h.userService.CanUseUsageExport(c.Request.Context(), userID, globalEnabled); err == nil && allowed {
			return true
		}
	} else if globalEnabled {
		return true
	}
	response.ErrorFrom(c, service.ErrUsageExportUserDisabled)
	return false
}

type createUserUsageExportRequest struct {
	ExportType         string   `json:"export_type"`          // "summary" | "detail"
	StartDate          string   `json:"start_date"`           // YYYY-MM-DD
	EndDate            string   `json:"end_date"`             // YYYY-MM-DD (inclusive)
	Timezone           string   `json:"timezone"`             // e.g. Asia/Shanghai
	APIKeyID           *int64   `json:"api_key_id"`           // optional
	GroupID            *int64   `json:"group_id"`             // optional
	Model              string   `json:"model"`                // optional
	RequestType        *string  `json:"request_type"`         // optional
	Stream             *bool    `json:"stream"`               // optional
	NativeCompactionV2 *bool    `json:"native_compaction_v2"` // optional
	BillingType        *int8    `json:"billing_type"`         // optional
	BillingMode        string   `json:"billing_mode"`         // optional
	SummaryGroupBy     []string `json:"summary_group_by"`     // optional (for summary)
}

// CreateTask 创建当前用户的异步导出任务
// POST /api/v1/usage/export-tasks
func (h *UsageExportHandler) CreateTask(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if !h.ensureUserExportEnabled(c, subject.UserID, false) {
		return
	}

	var req createUserUsageExportRequest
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

	var apiKeyIDPtr *int64
	if req.APIKeyID != nil && *req.APIKeyID > 0 {
		if h.apiKeyService == nil {
			response.InternalError(c, "API key service not available")
			return
		}
		apiKey, err := h.apiKeyService.GetByID(c.Request.Context(), *req.APIKeyID)
		if err != nil {
			response.ErrorFrom(c, err)
			return
		}
		if apiKey.UserID != subject.UserID {
			response.Forbidden(c, "Not authorized to access this API key's usage records")
			return
		}
		id := *req.APIKeyID
		apiKeyIDPtr = &id
	}

	var groupIDPtr *int64
	if req.GroupID != nil && *req.GroupID > 0 {
		id := *req.GroupID
		groupIDPtr = &id
	}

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

	uid := subject.UserID
	task, err := h.exportService.CreateTask(c.Request.Context(), service.CreateUsageExportTaskInput{
		Scope:      service.UsageExportScopeUser,
		ExportType: req.ExportType,
		CreatedBy:  subject.UserID,
		Filters: service.UsageExportFilters{
			StartTime:          startTime,
			EndTime:            endTime,
			UserID:             &uid,
			APIKeyID:           apiKeyIDPtr,
			GroupID:            groupIDPtr,
			Model:              strings.TrimSpace(req.Model),
			ModelFilterSource:  usagestats.ModelSourceRequested,
			RequestType:        requestType,
			Stream:             stream,
			NativeCompactionV2: req.NativeCompactionV2,
			BillingType:        req.BillingType,
			BillingMode:        billingMode,
		},
		SummaryGroupBy: req.SummaryGroupBy,
		Timezone:       userTZ,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, dto.UsageExportTaskFromServiceForUser(task))
}

// ListTasks 列出当前用户自己的导出任务
// GET /api/v1/usage/export-tasks
func (h *UsageExportHandler) ListTasks(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if !h.ensureUserExportEnabled(c, subject.UserID, false) {
		return
	}
	page, pageSize := response.ParsePagination(c)
	uid := subject.UserID
	tasks, result, err := h.exportService.ListTasks(c.Request.Context(), service.UsageExportScopeUser, &uid, pagination.PaginationParams{
		Page:     page,
		PageSize: pageSize,
	})
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Paginated(c, dto.UsageExportTasksFromServiceForUser(tasks), result.Total, page, pageSize)
}

// CancelTask 取消当前用户未完成的导出任务
// POST /api/v1/usage/export-tasks/:id/cancel
func (h *UsageExportHandler) CancelTask(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if !h.ensureUserExportEnabled(c, subject.UserID, false) {
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	uid := subject.UserID
	canceled, err := h.exportService.CancelTask(c.Request.Context(), taskID, service.UsageExportScopeUser, &uid, subject.UserID)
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

// CreateDownloadURL 签发短时下载链接（S3 预签名 URL 或本地 2 分钟 HMAC 直链）
// POST /api/v1/usage/export-tasks/:id/download-url
func (h *UsageExportHandler) CreateDownloadURL(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if !h.ensureUserExportEnabled(c, subject.UserID, false) {
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	url, fileName, err := h.exportService.CreateDownloadTicket(c.Request.Context(), taskID, service.UsageExportScopeUser, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"url": url, "file_name": fileName})
}

// Download 直接流式下载导出文件（供携带 Bearer Token 的 API 调用方使用）
// GET /api/v1/usage/export-tasks/:id/download
func (h *UsageExportHandler) Download(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	subject, ok := middleware2.GetAuthSubjectFromContext(c)
	if !ok || subject.UserID <= 0 {
		response.Unauthorized(c, "User not authenticated")
		return
	}
	if !h.ensureUserExportEnabled(c, subject.UserID, false) {
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	res, err := h.exportService.PrepareDownload(c.Request.Context(), taskID, service.UsageExportScopeUser, subject.UserID)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	streamUsageExportDownload(c, res, h.exportService)
}

// DownloadSignedFile 通过 2 分钟短时 HMAC 能力凭证提供浏览器原生流式文件下载（不占前端内存）。
// GET /api/v1/usage-export-files/:id?token=...
func (h *UsageExportHandler) DownloadSignedFile(c *gin.Context) {
	if h.exportService == nil {
		response.ErrorFrom(c, service.ErrUsageExportDisabled)
		return
	}
	taskID, err := strconv.ParseInt(strings.TrimSpace(c.Param("id")), 10, 64)
	if err != nil || taskID <= 0 {
		response.BadRequest(c, "Invalid task id")
		return
	}
	scope, uid, ok := h.exportService.VerifyDownloadToken(taskID, c.Query("token"))
	if !ok {
		response.Unauthorized(c, "Invalid or expired download token")
		return
	}
	// 普通用户直链无 JWT 中间件，除校验全局开关/单用户授权外，同时实时校验用户激活态。
	if scope == service.UsageExportScopeUser && !h.ensureUserExportEnabled(c, uid, true) {
		return
	}
	res, err := h.exportService.PrepareDownload(c.Request.Context(), taskID, scope, uid)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	streamUsageExportDownload(c, res, h.exportService)
}

func streamUsageExportDownload(c *gin.Context, res *service.UsageExportDownloadResult, svc *service.UsageExportService) {
	if res.RedirectURL != "" {
		c.Redirect(http.StatusFound, res.RedirectURL)
		return
	}
	defer func() { _ = res.Reader.Close() }()

	releaseSlot, ok := svc.AcquireDownloadSlot()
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

	reader := service.NewRateLimitedReader(c.Request.Context(), res.Reader, svc.DownloadRateLimitBytesPerSec())
	_, _ = io.Copy(c.Writer, reader)
}
