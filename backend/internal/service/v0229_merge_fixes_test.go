//go:build unit

package service

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestV0229_WSIngressAndPassthroughRejectGPT63NoneOnCustomRelay(t *testing.T) {
	gin.SetMode(gin.TestMode)

	newTestConfig := func() *config.Config {
		cfg := &config.Config{}
		cfg.Security.URLAllowlist.Enabled = false
		cfg.Security.URLAllowlist.AllowInsecureHTTP = true
		cfg.Gateway.OpenAIWS.Enabled = true
		cfg.Gateway.OpenAIWS.OAuthEnabled = true
		cfg.Gateway.OpenAIWS.APIKeyEnabled = true
		cfg.Gateway.OpenAIWS.ResponsesWebsocketsV2 = true
		cfg.Gateway.OpenAIWS.MaxConnsPerAccount = 1
		cfg.Gateway.OpenAIWS.MinIdlePerAccount = 0
		cfg.Gateway.OpenAIWS.MaxIdlePerAccount = 1
		cfg.Gateway.OpenAIWS.QueueLimitPerConn = 8
		cfg.Gateway.OpenAIWS.DialTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.ReadTimeoutSeconds = 3
		cfg.Gateway.OpenAIWS.WriteTimeoutSeconds = 3
		return cfg
	}

	t.Run("ingress rejects gpt-6.3-astra reasoning.effort=none on custom base_url", func(t *testing.T) {
		cfg := newTestConfig()
		captureConn := &openAIWSCaptureConn{}
		captureDialer := &openAIWSCaptureDialer{conn: captureConn}
		pool := newOpenAIWSConnPool(cfg)
		pool.setClientDialerForTest(captureDialer)

		svc := &OpenAIGatewayService{
			cfg:              cfg,
			httpUpstream:     &httpUpstreamRecorder{},
			cache:            &stubGatewayCache{},
			openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
			toolCorrector:    NewCodexToolCorrector(),
			openaiWSPool:     pool,
		}
		account := &Account{
			ID:          9901,
			Name:        "relay-ws-ingress",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Concurrency: 1,
			Credentials: map[string]any{
				"api_key":       "sk-test",
				"base_url":      "https://relay.example.com/v1",
				"model_mapping": map[string]any{"public": "gpt-6.3-astra"},
			},
			Extra: map[string]any{
				"responses_websockets_v2_enabled": true,
			},
		}

		serverErrCh := make(chan error, 1)
		wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, nil)
			if err != nil {
				serverErrCh <- err
				return
			}
			defer func() { _ = conn.CloseNow() }()

			rec := httptest.NewRecorder()
			ginCtx, _ := gin.CreateTestContext(rec)
			req := r.Clone(r.Context())
			req.Header = req.Header.Clone()
			req.Header.Set("User-Agent", "unit-test-agent/1.0")
			ginCtx.Request = req

			readCtx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			_, firstMessage, readErr := conn.Read(readCtx)
			cancel()
			if readErr != nil {
				serverErrCh <- readErr
				return
			}
			serverErrCh <- svc.ProxyResponsesWebSocketFromClient(r.Context(), ginCtx, conn, account, "sk-test", firstMessage, nil)
		}))
		defer wsServer.Close()

		dialCtx, cancelDial := context.WithTimeout(context.Background(), 3*time.Second)
		clientConn, _, err := coderws.Dial(dialCtx, "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
		cancelDial()
		require.NoError(t, err)
		defer func() { _ = clientConn.CloseNow() }()

		frame := []byte(`{"type":"response.create","model":"public","input":"hi","reasoning":{"effort":"none"}}`)
		require.NoError(t, clientConn.Write(context.Background(), coderws.MessageText, frame))

		select {
		case srvErr := <-serverErrCh:
			require.Error(t, srvErr)
			require.ErrorContains(t, srvErr, "does not support reasoning effort")
			var closeErr *OpenAIWSClientCloseError
			require.ErrorAs(t, srvErr, &closeErr)
			require.Equal(t, coderws.StatusPolicyViolation, closeErr.statusCode)
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for ingress error")
		}
		require.Empty(t, captureConn.writes, "rejected frame must not reach upstream")
	})

	t.Run("v2 passthrough turn 1 rejects gpt-6.3-astra reasoning.effort=none on custom base_url", func(t *testing.T) {
		cfg := newTestConfig()
		svc := &OpenAIGatewayService{
			cfg:              cfg,
			httpUpstream:     &httpUpstreamRecorder{},
			cache:            &stubGatewayCache{},
			openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
			toolCorrector:    NewCodexToolCorrector(),
		}
		account := &Account{
			ID:          9902,
			Name:        "relay-ws-passthrough",
			Platform:    PlatformOpenAI,
			Type:        AccountTypeAPIKey,
			Status:      StatusActive,
			Schedulable: true,
			Credentials: map[string]any{
				"api_key":  "sk-test",
				"base_url": "https://relay.example.com/v1",
			},
			Extra: map[string]any{
				"responses_websockets_v2_mode": OpenAIWSIngressModePassthrough,
			},
		}

		serverErrCh := make(chan error, 1)
		wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := coderws.Accept(w, r, nil)
			if err != nil {
				serverErrCh <- err
				return
			}
			defer func() { _ = conn.CloseNow() }()

			rec := httptest.NewRecorder()
			ginCtx, _ := gin.CreateTestContext(rec)
			req := r.Clone(r.Context())
			req.Header = req.Header.Clone()
			req.Header.Set("User-Agent", "unit-test-agent/1.0")
			ginCtx.Request = req

			firstFrame := []byte(`{"type":"response.create","model":"gpt-6.3-astra","input":"hi","reasoning":{"effort":"none"}}`)
			serverErrCh <- svc.proxyResponsesWebSocketV2Passthrough(
				r.Context(),
				ginCtx,
				conn,
				account,
				"sk-test",
				firstFrame,
				nil,
				OpenAIWSProtocolDecision{Transport: OpenAIUpstreamTransportResponsesWebsocketV2},
			)
		}))
		defer wsServer.Close()

		dialCtx, cancelDial := context.WithTimeout(context.Background(), 3*time.Second)
		clientConn, _, err := coderws.Dial(dialCtx, "ws"+strings.TrimPrefix(wsServer.URL, "http"), nil)
		cancelDial()
		require.NoError(t, err)
		defer func() { _ = clientConn.CloseNow() }()

		select {
		case srvErr := <-serverErrCh:
			require.Error(t, srvErr)
			require.ErrorContains(t, srvErr, "does not support reasoning effort")
			var closeErr *OpenAIWSClientCloseError
			require.ErrorAs(t, srvErr, &closeErr)
			require.Equal(t, coderws.StatusPolicyViolation, closeErr.statusCode)
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for v2 passthrough error")
		}
	})
}

func TestV0229_AdminCreateAccountSanitizesCredentialsAndNormalizesProtocolRules(t *testing.T) {
	repo := &codexFingerprintLifecycleAccountRepo{}
	svc := &adminServiceImpl{accountRepo: repo}

	created, err := svc.CreateAccount(context.Background(), &CreateAccountInput{
		Name:                 "grok-sanitized",
		Platform:             PlatformGrok,
		Type:                 AccountTypeAPIKey,
		SkipDefaultGroupBind: true,
		Credentials: map[string]any{
			"api_key":           "xai-test-key",
			"password":          "ephemeral-password",
			"sso_token":         "ephemeral-sso",
			"clearTextPassword": "ephemeral-clear",
			"cookie":            "sso=ephemeral",
		},
	})
	require.NoError(t, err)
	require.NotNil(t, created)
	require.Equal(t, "xai-test-key", created.Credentials["api_key"])
	for _, secretKey := range []string{"password", "sso_token", "clearTextPassword", "cookie"} {
		require.NotContains(t, created.Credentials, secretKey, "ephemeral key %s must not be persisted", secretKey)
	}
}

func TestV0229_ExplicitModelMappingSupportsGPT63MaxAndCompact(t *testing.T) {
	account := &Account{
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"model_mapping": map[string]any{
				"gpt-6.3-astra": "gpt-6.3-astra",
				"gpt-6.2-astra": "gpt-6.2-astra",
				"gpt-6.1-terra": "gpt-6.1-terra",
			},
		},
	}

	for _, model := range []string{
		"gpt-6.3-astra",
		"gpt-6.3-astra-high",
		"gpt-6.3-astra-max",
		"gpt-6.3-astra-openai-compact",
		"gpt-6.3-astra-2026-12-11",
		"gpt-6.2-astra-max",
		"gpt-6.2-astra-openai-compact",
		"gpt-6.1-terra-openai-compact",
	} {
		require.True(t, account.IsModelSupported(model), "expected model %s to match explicit whitelist", model)
	}
	require.False(t, account.IsModelSupported("gpt-6.2-sol-max"))
}

func TestV0229_UsesLegacyOpenAIMaxEffortCoversForkLegacyAliases(t *testing.T) {
	for _, legacy := range []string{
		"gpt-5.2-chat-latest",
		"gpt-5.4-chat",
		"gpt-5.4-codex",
		"gpt-5.5-chat",
		"gpt-5.5-codex",
		"gpt-5.5-openai",
	} {
		require.True(t, usesLegacyOpenAIMaxEffort(legacy), "legacy alias %s should normalize max->xhigh", legacy)
		require.Equal(t, "xhigh", normalizeOpenAIReasoningEffortForModel("max", legacy))
	}
	for _, modern := range []string{"gpt-6.3-astra", "gpt-6.2-astra", "gpt-5.6-sol"} {
		require.False(t, usesLegacyOpenAIMaxEffort(modern))
		require.Equal(t, "max", normalizeOpenAIReasoningEffortForModel("max", modern))
	}
}

func TestV0229_ChatCompletionsResponsesShapePersistentDowngradeRecordsEffort(t *testing.T) {
	gin.SetMode(gin.TestMode)

	ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
		ID:                          1,
		Platform:                    PlatformOpenAI,
		Status:                      StatusActive,
		Hydrated:                    true,
		MaxReasoningEffort:          "high",
		MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDowngrade,
	})
	account := &Account{
		ID:       42,
		Name:     "openai-relay",
		Platform: PlatformOpenAI,
		Type:     AccountTypeAPIKey,
		Credentials: map[string]any{
			"api_key":       "sk-test",
			"base_url":      "https://relay.example.com/v1",
			"model_mapping": map[string]any{"public": "gpt-6.3-astra"},
		},
	}

	respSSE := "event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_1\",\"object\":\"response\",\"status\":\"completed\",\"model\":\"gpt-6.3-astra\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"ok\"}]}],\"usage\":{\"input_tokens\":10,\"output_tokens\":5,\"total_tokens\":15}}}\n\n"
	capture := &httpUpstreamRecorder{
		resp: &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(respSSE)),
		},
	}
	svc := &OpenAIGatewayService{
		cfg:          rawChatCompletionsTestConfig(),
		httpUpstream: capture,
	}

	body := []byte(`{"model":"public","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
	c.Request.Header.Set("Content-Type", "application/json")

	res, err := svc.forwardAsChatCompletions(ctx, c, account, body, "", "", false)
	require.NoError(t, err)
	require.NotNil(t, res)
	require.NotNil(t, res.ReasoningEffort, "downgraded persistent reasoning effort must be recorded for usage billing")
	require.Equal(t, "high", *res.ReasoningEffort)

	var outbound map[string]any
	require.NoError(t, json.Unmarshal(capture.lastBody, &outbound))
	reasoningObj, _ := outbound["reasoning"].(map[string]any)
	require.Equal(t, "high", reasoningObj["effort"])
}

func TestV0229_ResponsesShapedChatCompletionsEnforcesGPT63PersistentCeiling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	makeAccount := func() *Account {
		return &Account{
			ID:       505,
			Name:     "adaptive-cc-only",
			Platform: PlatformZhipu,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"api_key":       "sk-test",
				"base_url":      "https://relay.example.com/v1",
				"api_protocol":  APIProtocolAdaptive,
				"model_mapping": map[string]any{"public": "gpt-6.3-astra"},
			},
		}
	}

	t.Run("deny returns 403 before converting Responses shape to Chat Completions", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
			ID:                          1,
			Platform:                    PlatformOpenAI,
			Status:                      StatusActive,
			Hydrated:                    true,
			MaxReasoningEffort:          "high",
			MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDeny,
		})
		capture := &httpUpstreamRecorder{}
		svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: capture}

		body := []byte(`{"model":"public","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
		c.Request.Header.Set("Content-Type", "application/json")

		_, err := svc.forwardAsChatCompletions(ctx, c, makeAccount(), body, "", "", false)
		require.Error(t, err)
		require.True(t, IsReasoningEffortPolicyDenied(err))
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.Empty(t, capture.requests, "denied persistent request must not reach upstream")
	})

	t.Run("downgrade caps persistent reasoning into reasoning_effort before Chat conversion", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), ctxkey.Group, &Group{
			ID:                          1,
			Platform:                    PlatformOpenAI,
			Status:                      StatusActive,
			Hydrated:                    true,
			MaxReasoningEffort:          "high",
			MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDowngrade,
		})
		ccResp := `{"id":"chatcmpl_1","object":"chat.completion","model":"gpt-6.3-astra","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":10,"completion_tokens":5,"total_tokens":15}}`
		capture := &httpUpstreamRecorder{
			resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(strings.NewReader(ccResp)),
			},
		}
		svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: capture}

		body := []byte(`{"model":"public","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
		c.Request.Header.Set("Content-Type", "application/json")

		res, err := svc.forwardAsChatCompletions(ctx, c, makeAccount(), body, "", "", false)
		require.NoError(t, err)
		require.NotNil(t, res)
		var outbound map[string]any
		require.NoError(t, json.Unmarshal(capture.lastBody, &outbound))
		require.Equal(t, "high", outbound["reasoning_effort"])
	})
}

func TestV0229_DatedGPT63DeterministicPricing(t *testing.T) {
	basePrice := &LiteLLMModelPricing{
		InputCostPerToken:  8e-6,
		OutputCostPerToken: 40e-6,
	}
	pricingSvc := &PricingService{
		pricingData: map[string]*LiteLLMModelPricing{
			"gpt-6.3-astra": basePrice,
		},
	}
	got := pricingSvc.GetIdentifiedModelPricing("gpt-6.3-astra-2026-12-11")
	require.NotNil(t, got)
	require.Equal(t, 8e-6, got.InputCostPerToken)

	// Explicit dated override takes precedence over the base entry.
	overridePrice := &LiteLLMModelPricing{
		InputCostPerToken:  9e-6,
		OutputCostPerToken: 45e-6,
	}
	pricingSvc.pricingData["gpt-6.3-astra-2026-12-11"] = overridePrice
	gotOverride := pricingSvc.GetIdentifiedModelPricing("gpt-6.3-astra-2026-12-11")
	require.NotNil(t, gotOverride)
	require.Equal(t, 9e-6, gotOverride.InputCostPerToken)

	// Fallback-only BillingService also identifies dated GPT-6.3 snapshots deterministically.
	billingSvc := NewBillingService(&config.Config{}, nil)
	require.True(t, billingSvc.HasIdentifiedTokenPricing("gpt-6.3-astra-2026-12-11"))
	require.True(t, billingSvc.HasIdentifiedPositiveTokenPricing("gpt-6.3-astra-2026-12-11"))
}

func TestV0229_DuplicateAccountSanitizesStoredCredentials(t *testing.T) {
	repo := &serviceTierExtraRepoStub{
		account: &Account{
			ID:       601,
			Name:     "grok-source",
			Platform: PlatformGrok,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"api_key":           "xai-real",
				"password":          "leaked-pw",
				"sso_token":         "leaked-sso",
				"clearTextPassword": "leaked-clear",
				"cookie":            "leaked-cookie",
			},
		},
	}
	svc := &adminServiceImpl{accountRepo: repo, accountDuplicateRepo: repo}
	dup, err := svc.DuplicateAccount(context.Background(), 601, "", "")
	require.NoError(t, err)
	require.NotNil(t, dup)
	require.Equal(t, "xai-real", dup.Credentials["api_key"])
	for _, secretKey := range []string{"password", "sso_token", "clearTextPassword", "cookie"} {
		require.NotContains(t, dup.Credentials, secretKey)
	}
}

func TestV0229_CRSSyncSanitizesCredentialsAndAutoResetExtra(t *testing.T) {
	t.Run("mergeCRSOpenAIExtra strips incoming runtime state and cleans keys off OAuth", func(t *testing.T) {
		existing := map[string]any{
			OpenAIAutoResetCreditStateExtraKey: map[string]any{"status": OpenAIAutoResetStatusResetting, "attempt_credit_hash": "hash-1"},
		}
		incoming := map[string]any{
			OpenAIAutoResetCreditEnabledExtraKey: true,
			OpenAIAutoResetCreditStateExtraKey:   map[string]any{"status": "forged"},
		}
		merged, err := mergeCRSOpenAIExtra(AccountTypeOAuth, existing, incoming)
		require.NoError(t, err)
		stateMap, ok := merged[OpenAIAutoResetCreditStateExtraKey].(map[string]any)
		require.True(t, ok)
		require.Equal(t, OpenAIAutoResetStatusResetting, stateMap["status"])
		require.Equal(t, "hash-1", stateMap["attempt_credit_hash"])

		// Switching OAuth -> APIKey strips auto-reset keys.
		apiKeyMerged, err := mergeCRSOpenAIExtra(AccountTypeAPIKey, map[string]any{
			OpenAIAutoResetCreditEnabledExtraKey: true,
			OpenAIAutoResetCreditStateExtraKey:   map[string]any{"status": OpenAIAutoResetStatusAvailable},
		}, map[string]any{})
		require.NoError(t, err)
		require.NotContains(t, apiKeyMerged, OpenAIAutoResetCreditEnabledExtraKey)
		require.NotContains(t, apiKeyMerged, OpenAIAutoResetCreditStateExtraKey)
	})

	t.Run("createSyncedAccount sanitizes ephemeral credentials and strips runtime state", func(t *testing.T) {
		repo := &serviceTierExtraRepoStub{}
		crs := &CRSSyncService{accountRepo: repo}
		acc := &Account{
			Platform: PlatformGrok,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"api_key":   "xai-key",
				"password":  "secret-pw",
				"sso_token": "secret-sso",
			},
			Extra: map[string]any{
				OpenAIAutoResetCreditStateExtraKey: map[string]any{"status": "forged"},
			},
		}
		require.NoError(t, crs.createSyncedAccount(context.Background(), acc))
		require.NotNil(t, repo.createdAccount)
		require.NotContains(t, repo.createdAccount.Credentials, "password")
		require.NotContains(t, repo.createdAccount.Credentials, "sso_token")
		require.NotContains(t, repo.createdAccount.Extra, OpenAIAutoResetCreditStateExtraKey)
	})

	t.Run("createSyncedAccount and updateSyncedAccount reject explicit auto-reset keys on Anthropic and Gemini", func(t *testing.T) {
		repo := &serviceTierExtraRepoStub{}
		crs := &CRSSyncService{accountRepo: repo}
		for _, platform := range []string{PlatformAnthropic, PlatformGemini} {
			acc := &Account{
				Platform: platform,
				Type:     AccountTypeOAuth,
				Extra: map[string]any{
					OpenAIAutoResetCreditEnabledExtraKey: true,
				},
			}
			require.Error(t, crs.createSyncedAccount(context.Background(), acc), "platform=%s create should reject", platform)
			require.Error(t, crs.updateSyncedAccount(context.Background(), acc), "platform=%s update should reject", platform)
		}
	})
}

func TestV0229_NativeAnthropicEnforcesGPT63PersistentCeiling(t *testing.T) {
	gin.SetMode(gin.TestMode)

	makeAccount := func() *Account {
		return &Account{
			ID:       804,
			Name:     "zhipu-anthropic",
			Platform: PlatformZhipu,
			Type:     AccountTypeAPIKey,
			Credentials: map[string]any{
				"api_key":       "sk-test",
				"base_url":      "https://relay.example.com/v1",
				"api_protocol":  APIProtocolAnthropic,
				"model_mapping": map[string]any{"public": "gpt-6.3-astra"},
			},
		}
	}

	anthropicSSE := "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"gpt-6.3-astra\",\"content\":[],\"usage\":{\"input_tokens\":10,\"output_tokens\":0}}}\n\nevent: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":0,\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"ok\"}}\n\nevent: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":0}\n\nevent: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":5}}\n\nevent: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"

	t.Run("forwardResponsesViaNativeAnthropic denies and downgrades persistent ceiling", func(t *testing.T) {
		denyCtx := context.WithValue(context.Background(), ctxkey.Group, &Group{
			ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
			MaxReasoningEffort: "high", MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDeny,
		})
		capture := &httpUpstreamRecorder{}
		svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: capture}
		body := []byte(`{"model":"public","input":"hi","reasoning":{"experimental":{"persistent":{"deadline":"24h"}}}}`)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
		_, err := svc.forwardResponsesViaNativeAnthropic(denyCtx, c, makeAccount(), body, "")
		require.Error(t, err)
		require.True(t, IsReasoningEffortPolicyDenied(err))
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.Empty(t, capture.requests)

		downgradeCtx := context.WithValue(context.Background(), ctxkey.Group, &Group{
			ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
			MaxReasoningEffort: "high", MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDowngrade,
		})
		captureDown := &httpUpstreamRecorder{
			resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(anthropicSSE)),
			},
		}
		svcDown := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: captureDown}
		recDown := httptest.NewRecorder()
		cDown, _ := gin.CreateTestContext(recDown)
		cDown.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", strings.NewReader(string(body)))
		res, err := svcDown.forwardResponsesViaNativeAnthropic(downgradeCtx, cDown, makeAccount(), body, "")
		require.NoError(t, err)
		require.NotNil(t, res)
		var outbound map[string]any
		require.NoError(t, json.Unmarshal(captureDown.lastBody, &outbound))
		outputCfg, ok := outbound["output_config"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "high", outputCfg["effort"])
	})

	t.Run("forwardChatCompletionsViaNativeAnthropic denies and downgrades persistent disabled effort", func(t *testing.T) {
		denyCtx := context.WithValue(context.Background(), ctxkey.Group, &Group{
			ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
			MaxReasoningEffort: "high", MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDeny,
		})
		capture := &httpUpstreamRecorder{}
		svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: capture}
		body := []byte(`{"model":"public","messages":[{"role":"user","content":"hi"}],"reasoning_effort":"disabled"}`)

		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
		_, err := svc.forwardChatCompletionsViaNativeAnthropic(denyCtx, c, makeAccount(), body, "")
		require.Error(t, err)
		require.True(t, IsReasoningEffortPolicyDenied(err))
		require.Equal(t, http.StatusForbidden, rec.Code)
		require.Empty(t, capture.requests)

		downgradeCtx := context.WithValue(context.Background(), ctxkey.Group, &Group{
			ID: 1, Platform: PlatformOpenAI, Status: StatusActive, Hydrated: true,
			MaxReasoningEffort: "high", MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDowngrade,
		})
		captureDown := &httpUpstreamRecorder{
			resp: &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader(anthropicSSE)),
			},
		}
		svcDown := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: captureDown}
		recDown := httptest.NewRecorder()
		cDown, _ := gin.CreateTestContext(recDown)
		cDown.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(string(body)))
		res, err := svcDown.forwardChatCompletionsViaNativeAnthropic(downgradeCtx, cDown, makeAccount(), body, "")
		require.NoError(t, err)
		require.NotNil(t, res)
		var outbound map[string]any
		require.NoError(t, json.Unmarshal(captureDown.lastBody, &outbound))
		outputCfg, ok := outbound["output_config"].(map[string]any)
		require.True(t, ok)
		require.Equal(t, "high", outputCfg["effort"])
	})
}
