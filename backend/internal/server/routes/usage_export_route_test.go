//go:build unit

package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/handler"
	adminhandler "github.com/Wei-Shaw/sub2api/internal/handler/admin"
	servermiddleware "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestUsageExportRoutesRegistrationAndRateLimiterPlacement(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()

	// 确保在已有 /usage/:id 的情况下注册 /usage/export-tasks 不会触发 Gin 路由冲突 panic，
	// 并且用户导出接口不会挂载 Heavy() 重查询限流，也不会对管理员接口漏掉鉴权。
	handlers := &handler.Handlers{
		User:             &handler.UserHandler{},
		APIKey:           &handler.APIKeyHandler{},
		AvailableChannel: &handler.AvailableChannelHandler{},
		ModelPrice:       &handler.ModelPriceHandler{},
		Usage:            &handler.UsageHandler{},
		UsageExport:      handler.NewUsageExportHandler(nil, nil, nil, nil),
		Announcement:     &handler.AnnouncementHandler{},
		Redeem:           &handler.RedeemHandler{},
		Subscription:     &handler.SubscriptionHandler{},
		Entitlement:      &handler.EntitlementHandler{},
		ChannelMonitor:   &handler.ChannelMonitorUserHandler{},
		ChannelMonitorV2: &handler.ChannelMonitorV2Handler{},
		Referral:         &handler.ReferralHandler{},
		Totp:             &handler.TotpHandler{},
		Passkey:          &handler.PasskeyHandler{},
		Admin: &handler.AdminHandlers{
			Account:     &adminhandler.AccountHandler{},
			Usage:       &adminhandler.UsageHandler{},
			UsageExport: adminhandler.NewUsageExportHandler(nil),
		},
	}

	userChains := map[string][]string{}
	jwtAuth := servermiddleware.JWTAuthMiddleware(func(c *gin.Context) {
		userChains[c.FullPath()] = append([]string{}, c.HandlerNames()...)
		c.AbortWithStatus(http.StatusTeapot)
	})
	auditLog := servermiddleware.AuditLogMiddleware(func(c *gin.Context) { c.Next() })
	adminAuth := servermiddleware.AdminAuthMiddleware(func(c *gin.Context) {
		if c.GetHeader("Authorization") == "" {
			servermiddleware.AbortWithError(c, http.StatusUnauthorized, "UNAUTHORIZED", "Authorization required")
			return
		}
		servermiddleware.AbortWithError(c, http.StatusForbidden, "FORBIDDEN", "Admin access required")
	})
	stepUp := servermiddleware.StepUpAuthMiddleware(func(c *gin.Context) { c.Next() })

	v1 := router.Group("/api/v1")
	require.NotPanics(t, func() {
		RegisterUserRoutes(v1, handlers, jwtAuth, auditLog, nil, nil)
		RegisterAdminRoutes(v1, handlers, adminAuth, auditLog, stepUp, nil, nil)
	})

	// /usage/export-tasks 应由 authenticated 路由匹配且不包含 Heavy 中间件（而 /usage/stats 挂在 Heavy 组下）
	for _, p := range []string{"/api/v1/usage/export-tasks", "/api/v1/usage/stats"} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, p, nil))
		require.Equal(t, http.StatusTeapot, w.Code, p)
	}
	exportChain := strings.Join(userChains["/api/v1/usage/export-tasks"], "\n")
	require.NotEmpty(t, exportChain)
	require.NotContains(t, exportChain, "Heavy")

	// 短时能力直链无需 JWT（内部校验 HMAC token），nil service 返回 503 而非 418
	wSigned := httptest.NewRecorder()
	router.ServeHTTP(wSigned, httptest.NewRequest(http.MethodGet, "/api/v1/usage-export-files/1?token=x", nil))
	require.Equal(t, http.StatusServiceUnavailable, wSigned.Code)

	// 管理员导出路由必须经过 AdminAuthMiddleware 拦截
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/admin/usage/export-tasks"},
		{http.MethodPost, "/api/v1/admin/usage/export-tasks"},
		{http.MethodPost, "/api/v1/admin/usage/export-tasks/1/cancel"},
		{http.MethodPost, "/api/v1/admin/usage/export-tasks/1/download-url"},
		{http.MethodGet, "/api/v1/admin/usage/export-tasks/1/download"},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, nil))
		require.Equal(t, http.StatusUnauthorized, w.Code, tc.method+" "+tc.path)
	}
}
