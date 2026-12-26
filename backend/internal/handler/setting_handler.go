package handler

import (
	"encoding/json"
	"html"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
	"github.com/Wei-Shaw/sub2api/internal/service"

	"github.com/gin-gonic/gin"
)

// connectivityMaxProbeResponseBytes is the probe protocol's hard response cap.
// It mirrors the frontend's limit; the handler must never exceed it.
const connectivityMaxProbeResponseBytes = 1024

// SettingHandler 公开设置处理器（无需认证）
type SettingHandler struct {
	settingService           *service.SettingService
	notificationEmailService *service.NotificationEmailService
	version                  string
}

// NewSettingHandler 创建公开设置处理器
func NewSettingHandler(settingService *service.SettingService, version string) *SettingHandler {
	return &SettingHandler{
		settingService: settingService,
		version:        version,
	}
}

// SetNotificationEmailService attaches the public notification email service without
// changing the constructor signature used by existing tests.
func (h *SettingHandler) SetNotificationEmailService(notificationEmailService *service.NotificationEmailService) {
	h.notificationEmailService = notificationEmailService
}

// GetPublicSettings 获取公开设置
// GET /api/v1/settings/public
func (h *SettingHandler) GetPublicSettings(c *gin.Context) {
	settings, err := h.settingService.GetPublicSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}

	response.Success(c, dto.PublicSettings{
		RegistrationEnabled:                 settings.RegistrationEnabled,
		EmailVerifyEnabled:                  settings.EmailVerifyEnabled,
		ForceEmailOnThirdPartySignup:        settings.ForceEmailOnThirdPartySignup,
		RegistrationEmailSuffixWhitelist:    settings.RegistrationEmailSuffixWhitelist,
		RegistrationEmailDomainQuotaEnabled: settings.RegistrationEmailDomainQuotaEnabled,
		PromoCodeEnabled:                    settings.PromoCodeEnabled,
		PasswordResetEnabled:                settings.PasswordResetEnabled,
		InvitationCodeEnabled:               settings.InvitationCodeEnabled,
		TotpEnabled:                         settings.TotpEnabled,
		PasskeyEnabled:                      settings.PasskeyEnabled,
		LoginAgreementEnabled:               settings.LoginAgreementEnabled,
		LoginAgreementMode:                  settings.LoginAgreementMode,
		LoginAgreementUpdatedAt:             settings.LoginAgreementUpdatedAt,
		LoginAgreementRevision:              settings.LoginAgreementRevision,
		LoginAgreementDocuments:             publicLoginAgreementDocumentsToDTO(settings.LoginAgreementDocuments),
		TurnstileEnabled:                    settings.TurnstileEnabled,
		TurnstileSiteKey:                    settings.TurnstileSiteKey,
		TencentCaptchaEnabled:               settings.TencentCaptchaEnabled,
		TencentCaptchaAppID:                 settings.TencentCaptchaAppID,
		TencentCaptchaRegion:                settings.TencentCaptchaRegion,
		AliyunCaptchaEnabled:                settings.AliyunCaptchaEnabled,
		AliyunCaptchaSceneID:                settings.AliyunCaptchaSceneID,
		AliyunCaptchaPrefix:                 settings.AliyunCaptchaPrefix,
		AliyunCaptchaRegion:                 settings.AliyunCaptchaRegion,
		SiteName:                            settings.SiteName,
		SiteLogo:                            settings.SiteLogo,
		SiteSubtitle:                        settings.SiteSubtitle,
		APIBaseURL:                          settings.APIBaseURL,
		ContactInfo:                         settings.ContactInfo,
		DocURL:                              settings.DocURL,
		HomeContent:                         settings.HomeContent,
		CompactHomeEnabled:                  settings.CompactHomeEnabled,
		HideCcsImportButton:                 settings.HideCcsImportButton,
		PurchaseSubscriptionEnabled:         settings.PurchaseSubscriptionEnabled,
		PurchaseSubscriptionURL:             settings.PurchaseSubscriptionURL,
		TableDefaultPageSize:                settings.TableDefaultPageSize,
		TablePageSizeOptions:                settings.TablePageSizeOptions,
		CustomMenuItems:                     dto.ParseUserVisibleMenuItems(settings.CustomMenuItems),
		CustomEndpoints:                     dto.ParseCustomEndpoints(settings.CustomEndpoints),
		ConnectivityTestEnabled:             settings.ConnectivityTestEnabled,
		ConnectivityClientIPEnabled:         settings.ConnectivityClientIPEnabled,
		ConnectivityGradeThresholds:         settings.ConnectivityGradeThresholds,
		ConnectivityProbeSamples:            settings.ConnectivityProbeSamples,
		ConnectivityProbeWarmup:             settings.ConnectivityProbeWarmup,
		ConnectivityProbeMaxConcurrency:     settings.ConnectivityProbeMaxConcurrency,
		ConnectivityProbeTimeoutMS:          settings.ConnectivityProbeTimeoutMS,
		ConnectivityTestEndpoints:           settings.ConnectivityTestEndpoints,
		DingTalkOAuthEnabled:                settings.DingTalkOAuthEnabled,
		LinuxDoOAuthEnabled:                 settings.LinuxDoOAuthEnabled,
		WeChatOAuthEnabled:                  settings.WeChatOAuthEnabled,
		WeChatOAuthOpenEnabled:              settings.WeChatOAuthOpenEnabled,
		WeChatOAuthMPEnabled:                settings.WeChatOAuthMPEnabled,
		WeChatOAuthMobileEnabled:            settings.WeChatOAuthMobileEnabled,
		OIDCOAuthEnabled:                    settings.OIDCOAuthEnabled,
		OIDCOAuthProviderName:               settings.OIDCOAuthProviderName,
		GitHubOAuthEnabled:                  settings.GitHubOAuthEnabled,
		GoogleOAuthEnabled:                  settings.GoogleOAuthEnabled,
		BackendModeEnabled:                  settings.BackendModeEnabled,
		MCPEnabled:                          settings.MCPEnabled,
		PaymentEnabled:                      settings.PaymentEnabled,
		ReferralEnabled:                     settings.ReferralEnabled,
		ReferralAllowManualInput:            settings.ReferralAllowManualInput,
		ReferralBindBeforeFirstPaidOnly:     settings.ReferralBindBeforeFirstPaidOnly,
		ReferralWithdrawEnabled:             settings.ReferralWithdrawEnabled,
		ReferralCreditConversionEnabled:     settings.ReferralCreditConversionEnabled,
		ReferralCreditConversionRate:        settings.ReferralCreditConversionRate,
		ReferralSettlementCurrency:          settings.ReferralSettlementCurrency,
		ReferralWithdrawMethodsEnabled:      settings.ReferralWithdrawMethodsEnabled,
		ReferralLevel1Enabled:               settings.ReferralLevel1Enabled,
		ReferralLevel1Rate:                  settings.ReferralLevel1Rate,
		ReferralRewardMode:                  settings.ReferralRewardMode,
		ReferralSettlementDelayDays:         settings.ReferralSettlementDelayDays,
		LobeHubEnabled:                      settings.LobeHubEnabled,
		LobeHubChatURL:                      settings.LobeHubChatURL,
		LobeHubOIDCIssuer:                   settings.LobeHubOIDCIssuer,
		LobeHubDefaultProvider:              settings.LobeHubDefaultProvider,
		LobeHubDefaultModel:                 settings.LobeHubDefaultModel,
		LobeHubRuntimeConfigVersion:         settings.LobeHubRuntimeConfigVersion,
		HideLobeHubImportButton:             settings.HideLobeHubImportButton,
		PaymentBalanceDisabled:              settings.PaymentBalanceDisabled,
		Version:                             h.version,
		ServerTimezone:                      timezone.Name(),
		ServerUTCOffset:                     timezone.UTCOffset(),
		BalanceLowNotifyEnabled:             settings.BalanceLowNotifyEnabled,
		AccountQuotaNotifyEnabled:           settings.AccountQuotaNotifyEnabled,
		BalanceLowNotifyThreshold:           settings.BalanceLowNotifyThreshold,
		BalanceLowNotifyRechargeURL:         settings.BalanceLowNotifyRechargeURL,

		ChannelMonitorEnabled:                settings.ChannelMonitorEnabled,
		ChannelMonitorMode:                   settings.ChannelMonitorMode,
		ChannelMonitorDefaultIntervalSeconds: settings.ChannelMonitorDefaultIntervalSeconds,
		ChannelMonitorHideThroughput:         settings.ChannelMonitorHideThroughput,
		ChannelMonitorShowQuota:              settings.ChannelMonitorShowQuota,
		ChannelMonitorHideUserRanking:        settings.ChannelMonitorHideUserRanking,

		AvailableChannelsEnabled: settings.AvailableChannelsEnabled,
		ModelPricesUserVisible:   settings.ModelPricesUserVisible,
		SubscriptionEnabled:      settings.SubscriptionEnabled,

		ModelPlazaEnabled:       settings.ModelPlazaEnabled,
		ModelPlazaRequireAuth:   settings.ModelPlazaRequireAuth,
		PluginManagementEnabled: settings.PluginManagementEnabled,

		AffiliateEnabled: settings.AffiliateEnabled,

		RiskControlEnabled: settings.RiskControlEnabled,

		AllowUserViewErrorRequests: settings.AllowUserViewErrorRequests,
		UsageExportUserEnabled:     settings.UsageExportUserEnabled,
		ModelPriceUSDCNYRate:       settings.ModelPriceUSDCNYRate,
		ModelPriceCNYPerQuotaUSD:   settings.ModelPriceCNYPerQuotaUSD,
	})
}

// EdgeProbe serves a fixed, side-effect-free connectivity response outside all
// authentication, billing, subscription, usage, and upstream request paths.
func (h *SettingHandler) EdgeProbe(c *gin.Context) {
	var clientIP any
	var clientLocation any
	if h != nil && h.settingService != nil {
		if context := h.settingService.ConnectivityProbeClientContext(c.Request); context != nil {
			clientIP = context.IP
			if context.Location != nil {
				clientLocation = context.Location
			}
		}
	}
	payload := gin.H{
		"ok":              true,
		"client_ip":       clientIP,
		"client_location": clientLocation,
	}
	// Defend the probe protocol's 1 KiB hard cap: if a malformed database ever
	// produced an oversized location, drop it and keep the verified IP rather
	// than returning a response the strict frontend would reject.
	if clientLocation != nil {
		if serialized, err := json.Marshal(payload); err != nil || len(serialized) > connectivityMaxProbeResponseBytes {
			delete(payload, "client_location")
		}
	}
	c.Header("Cache-Control", "no-store, max-age=0")
	c.JSON(http.StatusOK, payload)
}

// UnsubscribeNotificationEmail handles optional notification email opt-outs.
// GET /api/v1/settings/email-unsubscribe?token=...
func (h *SettingHandler) UnsubscribeNotificationEmail(c *gin.Context) {
	if h.notificationEmailService == nil {
		response.InternalError(c, "notification email service is not configured")
		return
	}
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		response.BadRequest(c, "token is required")
		return
	}
	result, err := h.notificationEmailService.Unsubscribe(c.Request.Context(), token)
	if err != nil {
		response.BadRequest(c, err.Error())
		return
	}
	body := "<!doctype html><html><head><meta charset=\"utf-8\"><title>Unsubscribed</title></head><body style=\"font-family:-apple-system,BlinkMacSystemFont,Segoe UI,sans-serif;padding:32px;\"><h1>Unsubscribed</h1><p>You have unsubscribed <strong>" + html.EscapeString(result.Email) + "</strong> from <strong>" + html.EscapeString(result.Event) + "</strong> emails.</p></body></html>"
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(body))
}

func publicLoginAgreementDocumentsToDTO(items []service.LoginAgreementDocument) []dto.LoginAgreementDocument {
	result := make([]dto.LoginAgreementDocument, 0, len(items))
	for _, item := range items {
		result = append(result, dto.LoginAgreementDocument{
			ID:        item.ID,
			Title:     item.Title,
			ContentMD: item.ContentMD,
		})
	}
	return result
}
