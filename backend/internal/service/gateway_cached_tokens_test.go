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

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// ---------- reconcileCachedTokens 单元测试 ----------

func TestReconcileCachedTokens_NilUsage(t *testing.T) {
	assert.False(t, reconcileCachedTokens(nil, false))
}

func TestReconcileCachedTokens_AlreadyHasCacheRead(t *testing.T) {
	// 已有标准字段，不应覆盖
	usage := map[string]any{
		"cache_read_input_tokens": float64(100),
		"cached_tokens":           float64(50),
	}
	assert.False(t, reconcileCachedTokens(usage, false))
	assert.Equal(t, float64(100), usage["cache_read_input_tokens"])
}

func TestReconcileCachedTokens_StandardCacheReadSubtractsOnlyWhenConfigured(t *testing.T) {
	usage := map[string]any{
		"input_tokens":            float64(100),
		"cache_read_input_tokens": float64(30),
	}

	assert.True(t, reconcileCachedTokens(usage, true))
	assert.Equal(t, float64(70), usage["input_tokens"])
	assert.Equal(t, float64(30), usage["cache_read_input_tokens"])
}

func TestReconcileCachedTokens_KimiStyle(t *testing.T) {
	// Kimi 风格：cache_read_input_tokens=0，cached_tokens>0
	usage := map[string]any{
		"input_tokens":                float64(23),
		"cache_creation_input_tokens": float64(0),
		"cache_read_input_tokens":     float64(0),
		"cached_tokens":               float64(23),
	}
	assert.True(t, reconcileCachedTokens(usage, false))
	assert.Equal(t, float64(23), usage["cache_read_input_tokens"])
	assert.Equal(t, float64(23), usage["input_tokens"])
}

func TestReconcileCachedTokens_SubtractsCachedTokensFromInclusiveInput(t *testing.T) {
	usage := map[string]any{
		"input_tokens":  float64(100),
		"cached_tokens": float64(30),
	}

	assert.True(t, reconcileCachedTokens(usage, true))
	assert.Equal(t, float64(70), usage["input_tokens"])
	assert.Equal(t, float64(30), usage["cache_read_input_tokens"])
}

func TestAccountAnthropicCachedTokensInInput_IsExplicitOptIn(t *testing.T) {
	assert.False(t, (*Account)(nil).AnthropicCachedTokensInInput())
	assert.False(t, (&Account{}).AnthropicCachedTokensInInput())
	assert.False(t, (&Account{Extra: map[string]any{
		AccountExtraAnthropicCachedTokensInInput: false,
	}}).AnthropicCachedTokensInInput())
	assert.True(t, (&Account{Extra: map[string]any{
		AccountExtraAnthropicCachedTokensInInput: true,
	}}).AnthropicCachedTokensInInput())
}

func TestParseClaudeUsageFromResponseBody_CachedTokensInputMode(t *testing.T) {
	body := []byte(`{"usage":{"input_tokens":100,"output_tokens":5,"cached_tokens":30}}`)

	defaultUsage := parseClaudeUsageFromResponseBody(body)
	assert.Equal(t, 100, defaultUsage.InputTokens)
	assert.Equal(t, 30, defaultUsage.CacheReadInputTokens)

	inclusiveUsage := parseClaudeUsageFromResponseBodyWithOptions(body, true)
	assert.Equal(t, 70, inclusiveUsage.InputTokens)
	assert.Equal(t, 30, inclusiveUsage.CacheReadInputTokens)
}

func TestParseClaudeUsageFromResponseBody_StandardCacheReadInputMode(t *testing.T) {
	body := []byte(`{"usage":{"input_tokens":100,"output_tokens":5,"cache_read_input_tokens":30}}`)

	usage := parseClaudeUsageFromResponseBodyWithOptions(body, true)

	assert.Equal(t, 70, usage.InputTokens)
	assert.Equal(t, 30, usage.CacheReadInputTokens)
}

func TestParseSSEUsagePassthrough_CachedTokensInputMode(t *testing.T) {
	data := `{"type":"message_start","message":{"usage":{"input_tokens":100,"cached_tokens":30}}}`
	usage := &ClaudeUsage{}

	(&GatewayService{}).parseSSEUsagePassthroughWithOptions(data, usage, true)

	assert.Equal(t, 70, usage.InputTokens)
	assert.Equal(t, 30, usage.CacheReadInputTokens)
}

func TestReconcileCachedTokens_NoCachedTokens(t *testing.T) {
	// 无 cached_tokens 字段（原生 Claude）
	usage := map[string]any{
		"input_tokens":                float64(100),
		"cache_read_input_tokens":     float64(0),
		"cache_creation_input_tokens": float64(0),
	}
	assert.False(t, reconcileCachedTokens(usage, false))
	assert.Equal(t, float64(0), usage["cache_read_input_tokens"])
}

func TestReconcileCachedTokens_CachedTokensZero(t *testing.T) {
	// cached_tokens 为 0，不应覆盖
	usage := map[string]any{
		"cache_read_input_tokens": float64(0),
		"cached_tokens":           float64(0),
	}
	assert.False(t, reconcileCachedTokens(usage, false))
	assert.Equal(t, float64(0), usage["cache_read_input_tokens"])
}

func TestReconcileCachedTokens_MissingCacheReadField(t *testing.T) {
	// cache_read_input_tokens 字段完全不存在，cached_tokens > 0
	usage := map[string]any{
		"cached_tokens": float64(42),
	}
	assert.True(t, reconcileCachedTokens(usage, false))
	assert.Equal(t, float64(42), usage["cache_read_input_tokens"])
}

// ---------- 流式 message_start 事件 reconcile 测试 ----------

func TestStreamingReconcile_MessageStart(t *testing.T) {
	// 模拟 Kimi 返回的 message_start SSE 事件
	eventJSON := `{
		"type": "message_start",
		"message": {
			"id": "msg_123",
			"type": "message",
			"role": "assistant",
			"model": "kimi",
			"usage": {
				"input_tokens": 23,
				"cache_creation_input_tokens": 0,
				"cache_read_input_tokens": 0,
				"cached_tokens": 23
			}
		}
	}`

	var event map[string]any
	require.NoError(t, json.Unmarshal([]byte(eventJSON), &event))

	eventType, _ := event["type"].(string)
	require.Equal(t, "message_start", eventType)

	// 模拟 processSSEEvent 中的 reconcile 逻辑
	if msg, ok := event["message"].(map[string]any); ok {
		if u, ok := msg["usage"].(map[string]any); ok {
			reconcileCachedTokens(u, true)
		}
	}

	// 验证 cache_read_input_tokens 已被填充
	msg, ok := event["message"].(map[string]any)
	require.True(t, ok)
	usage, ok := msg["usage"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(23), usage["cache_read_input_tokens"])
	assert.Equal(t, float64(0), usage["input_tokens"])

	// 验证重新序列化后 JSON 也包含正确值
	data, err := json.Marshal(event)
	require.NoError(t, err)
	assert.Equal(t, int64(23), gjson.GetBytes(data, "message.usage.cache_read_input_tokens").Int())
}

func TestStreamingReconcile_MessageStart_NativeClaude(t *testing.T) {
	// 原生 Claude 不返回 cached_tokens，reconcile 不应改变任何值
	eventJSON := `{
		"type": "message_start",
		"message": {
			"usage": {
				"input_tokens": 100,
				"cache_creation_input_tokens": 50,
				"cache_read_input_tokens": 30
			}
		}
	}`

	var event map[string]any
	require.NoError(t, json.Unmarshal([]byte(eventJSON), &event))

	if msg, ok := event["message"].(map[string]any); ok {
		if u, ok := msg["usage"].(map[string]any); ok {
			reconcileCachedTokens(u, false)
		}
	}

	msg, ok := event["message"].(map[string]any)
	require.True(t, ok)
	usage, ok := msg["usage"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, float64(30), usage["cache_read_input_tokens"])
}

// ---------- 流式 message_delta 事件 reconcile 测试 ----------

func TestStreamingReconcile_MessageDelta(t *testing.T) {
	// 模拟 Kimi 返回的 message_delta SSE 事件
	eventJSON := `{
		"type": "message_delta",
		"usage": {
			"output_tokens": 7,
			"cache_read_input_tokens": 0,
			"cached_tokens": 15
		}
	}`

	var event map[string]any
	require.NoError(t, json.Unmarshal([]byte(eventJSON), &event))

	eventType, _ := event["type"].(string)
	require.Equal(t, "message_delta", eventType)

	// 模拟 processSSEEvent 中的 reconcile 逻辑
	usage, ok := event["usage"].(map[string]any)
	require.True(t, ok)
	reconcileCachedTokens(usage, false)
	assert.Equal(t, float64(15), usage["cache_read_input_tokens"])
}

func TestStreamingReconcile_MessageDelta_NativeClaude(t *testing.T) {
	// 原生 Claude 的 message_delta 通常没有 cached_tokens
	eventJSON := `{
		"type": "message_delta",
		"usage": {
			"output_tokens": 50
		}
	}`

	var event map[string]any
	require.NoError(t, json.Unmarshal([]byte(eventJSON), &event))

	usage, ok := event["usage"].(map[string]any)
	require.True(t, ok)
	reconcileCachedTokens(usage, false)
	_, hasCacheRead := usage["cache_read_input_tokens"]
	assert.False(t, hasCacheRead, "不应为原生 Claude 响应注入 cache_read_input_tokens")
}

// ---------- 非流式响应 reconcile 测试 ----------

func TestNonStreamingReconcile_KimiResponse(t *testing.T) {
	// 模拟 Kimi 非流式响应
	body := []byte(`{
		"id": "msg_123",
		"type": "message",
		"role": "assistant",
		"content": [{"type": "text", "text": "hello"}],
		"model": "kimi",
		"usage": {
			"input_tokens": 23,
			"output_tokens": 7,
			"cache_creation_input_tokens": 0,
			"cache_read_input_tokens": 0,
			"cached_tokens": 23,
			"prompt_tokens": 23,
			"completion_tokens": 7
		}
	}`)

	// 模拟 handleNonStreamingResponse 中的逻辑
	var response struct {
		Usage ClaudeUsage `json:"usage"`
	}
	require.NoError(t, json.Unmarshal(body, &response))

	// reconcile
	body = reconcileNonStreamingCachedTokens(body, &response.Usage, true)

	// 验证内部 usage（计费用）
	assert.Equal(t, 23, response.Usage.CacheReadInputTokens)
	assert.Equal(t, 0, response.Usage.InputTokens)
	assert.Equal(t, 7, response.Usage.OutputTokens)

	// 验证返回给客户端的 JSON body
	assert.Equal(t, int64(23), gjson.GetBytes(body, "usage.cache_read_input_tokens").Int())
	assert.Equal(t, int64(0), gjson.GetBytes(body, "usage.input_tokens").Int())
}

func TestNonStreamingReconcile_NativeClaude(t *testing.T) {
	// 原生 Claude 响应：cache_read_input_tokens 已有值
	body := []byte(`{
		"usage": {
			"input_tokens": 100,
			"output_tokens": 50,
			"cache_creation_input_tokens": 20,
			"cache_read_input_tokens": 30
		}
	}`)

	var response struct {
		Usage ClaudeUsage `json:"usage"`
	}
	require.NoError(t, json.Unmarshal(body, &response))

	// CacheReadInputTokens == 30，条件不成立，整个 reconcile 分支不会执行
	assert.NotZero(t, response.Usage.CacheReadInputTokens)
	assert.Equal(t, 30, response.Usage.CacheReadInputTokens)
}

func TestNonStreamingReconcile_NoCachedTokens(t *testing.T) {
	// 没有 cached_tokens 字段
	body := []byte(`{
		"usage": {
			"input_tokens": 100,
			"output_tokens": 50,
			"cache_creation_input_tokens": 0,
			"cache_read_input_tokens": 0
		}
	}`)

	var response struct {
		Usage ClaudeUsage `json:"usage"`
	}
	require.NoError(t, json.Unmarshal(body, &response))

	if response.Usage.CacheReadInputTokens == 0 {
		cachedTokens := gjson.GetBytes(body, "usage.cached_tokens").Int()
		if cachedTokens > 0 {
			response.Usage.CacheReadInputTokens = int(cachedTokens)
			if newBody, err := sjson.SetBytes(body, "usage.cache_read_input_tokens", cachedTokens); err == nil {
				body = newBody
			}
		}
	}

	// cache_read_input_tokens 应保持为 0
	assert.Equal(t, 0, response.Usage.CacheReadInputTokens)
	assert.Equal(t, int64(0), gjson.GetBytes(body, "usage.cache_read_input_tokens").Int())
}

func TestMergeAnthropicUsageWithOptions_CachedTokensInInput(t *testing.T) {
	t.Run("default keeps input_tokens untouched", func(t *testing.T) {
		var usage ClaudeUsage
		mergeAnthropicUsage(&usage, apicompat.AnthropicUsage{
			InputTokens:          1000,
			CacheReadInputTokens: 800,
		})
		assert.Equal(t, 1000, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)
	})

	t.Run("opt-in subtracts once across message_start and message_delta", func(t *testing.T) {
		var usage ClaudeUsage
		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			InputTokens:          1000,
			CacheReadInputTokens: 800,
		}, true)
		assert.Equal(t, 200, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)

		// message_delta without input_tokens must not subtract again.
		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			OutputTokens: 50,
		}, true)
		assert.Equal(t, 200, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)
		assert.Equal(t, 50, usage.OutputTokens)

		// message_delta repeating inclusive input_tokens must still normalize to 200.
		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			InputTokens:          1000,
			CacheReadInputTokens: 800,
			OutputTokens:         60,
		}, true)
		assert.Equal(t, 200, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)
		assert.Equal(t, 60, usage.OutputTokens)
	})

	t.Run("authoritative prompt_tokens avoids double subtraction", func(t *testing.T) {
		var usage ClaudeUsage
		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			InputTokens:          1000,
			PromptTokens:         1000,
			CacheReadInputTokens: 800,
		}, true)
		assert.Equal(t, 200, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)
	})

	t.Run("split-event cache_read_input_tokens in message_delta without repeated input_tokens", func(t *testing.T) {
		var usage ClaudeUsage
		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			InputTokens:          1000,
			CacheReadInputTokens: 0,
		}, true)
		assert.Equal(t, 1000, usage.InputTokens)

		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			CacheReadInputTokens: 800,
			OutputTokens:         50,
		}, true)
		assert.Equal(t, 200, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)
		assert.Equal(t, 50, usage.OutputTokens)
	})

	t.Run("split-event cache_read_input_tokens increases in message_delta without repeated input_tokens", func(t *testing.T) {
		var usage ClaudeUsage
		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			InputTokens:          1000,
			CacheReadInputTokens: 200,
		}, true)
		assert.Equal(t, 800, usage.InputTokens)

		mergeAnthropicUsageWithOptions(&usage, apicompat.AnthropicUsage{
			CacheReadInputTokens: 800,
			OutputTokens:         50,
		}, true)
		assert.Equal(t, 200, usage.InputTokens)
		assert.Equal(t, 800, usage.CacheReadInputTokens)
	})
}

func TestParseSSEUsagePassthroughWithOptions_SplitEventCacheReadInDelta(t *testing.T) {
	usage := &ClaudeUsage{}
	parseSSEUsagePassthroughWithOptions(`{"type":"message_start","message":{"usage":{"input_tokens":1000,"output_tokens":0}}}`, usage, true)
	assert.Equal(t, 1000, usage.InputTokens)
	assert.Equal(t, 0, usage.CacheReadInputTokens)

	parseSSEUsagePassthroughWithOptions(`{"type":"message_delta","usage":{"cache_read_input_tokens":800,"output_tokens":50}}`, usage, true)
	assert.Equal(t, 200, usage.InputTokens)
	assert.Equal(t, 800, usage.CacheReadInputTokens)
	assert.Equal(t, 50, usage.OutputTokens)

	// Keep default wrapper exercised without extra build tags.
	defaultUsage := &ClaudeUsage{}
	parseSSEUsagePassthrough(`{"type":"message_start","message":{"usage":{"input_tokens":100,"cache_read_input_tokens":30}}}`, defaultUsage)
	assert.Equal(t, 100, defaultUsage.InputTokens)
	assert.Equal(t, 30, defaultUsage.CacheReadInputTokens)
}

func TestChatCompletionsFromAnthropic_CachedTokensInInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ssePayload := strings.Join([]string{
		`event: message_start`,
		`data: {"type":"message_start","message":{"id":"msg_cc_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":1000,"output_tokens":0,"cache_read_input_tokens":800}}}`,
		``,
		`event: content_block_start`,
		`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		``,
		`event: content_block_delta`,
		`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hi"}}`,
		``,
		`event: content_block_stop`,
		`data: {"type":"content_block_stop","index":0}`,
		``,
		`event: message_delta`,
		`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":12}}`,
		``,
		`event: message_stop`,
		`data: {"type":"message_stop"}`,
		``,
	}, "\n")

	newResp := func() *http.Response {
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
			Body:       io.NopCloser(strings.NewReader(ssePayload)),
		}
	}
	newCtx := func() *gin.Context {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
		return c
	}

	gw := &GatewayService{}
	resDefaultBuf, err := gw.handleCCBufferedFromAnthropic(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1000, resDefaultBuf.Usage.InputTokens)
	assert.Equal(t, 800, resDefaultBuf.Usage.CacheReadInputTokens)

	resOptBuf, err := gw.handleCCBufferedFromAnthropicWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), true)
	require.NoError(t, err)
	assert.Equal(t, 200, resOptBuf.Usage.InputTokens)
	assert.Equal(t, 800, resOptBuf.Usage.CacheReadInputTokens)

	resDefaultStream, err := gw.handleCCStreamingFromAnthropic(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1000, resDefaultStream.Usage.InputTokens)
	assert.Equal(t, 800, resDefaultStream.Usage.CacheReadInputTokens)

	resOptStream, err := gw.handleCCStreamingFromAnthropicWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), true)
	require.NoError(t, err)
	assert.Equal(t, 200, resOptStream.Usage.InputTokens)
	assert.Equal(t, 800, resOptStream.Usage.CacheReadInputTokens)

	oa := &OpenAIGatewayService{}
	nativeDefaultBuf, err := oa.handleCCBufferedFromNativeAnthropic(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1800, nativeDefaultBuf.Usage.InputTokens)
	assert.Equal(t, 800, nativeDefaultBuf.Usage.CacheReadInputTokens)

	nativeOptBuf, err := oa.handleCCBufferedFromNativeAnthropicWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), true)
	require.NoError(t, err)
	assert.Equal(t, 1000, nativeOptBuf.Usage.InputTokens)
	assert.Equal(t, 800, nativeOptBuf.Usage.CacheReadInputTokens)

	nativeDefaultStream, err := oa.handleCCStreamingFromNativeAnthropic(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now())
	require.NoError(t, err)
	assert.Equal(t, 1800, nativeDefaultStream.Usage.InputTokens)
	assert.Equal(t, 800, nativeDefaultStream.Usage.CacheReadInputTokens)

	nativeOptStream, err := oa.handleCCStreamingFromNativeAnthropicWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), true)
	require.NoError(t, err)
	assert.Equal(t, 1000, nativeOptStream.Usage.InputTokens)
	assert.Equal(t, 800, nativeOptStream.Usage.CacheReadInputTokens)

	// Responses-from-Anthropic parity (and default wrapper coverage without extra build tags).
	emptyTools := apicompat.ResponsesClientToolMapping{}
	gwRespDefBuf, err := gw.handleResponsesBufferedStreamingResponse(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools)
	require.NoError(t, err)
	assert.Equal(t, 1000, gwRespDefBuf.Usage.InputTokens)
	gwRespOptBuf, err := gw.handleResponsesBufferedStreamingResponseWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools, true)
	require.NoError(t, err)
	assert.Equal(t, 200, gwRespOptBuf.Usage.InputTokens)

	gwRespDefStream, err := gw.handleResponsesStreamingResponse(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools)
	require.NoError(t, err)
	assert.Equal(t, 1000, gwRespDefStream.Usage.InputTokens)
	gwRespOptStream, err := gw.handleResponsesStreamingResponseWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools, true)
	require.NoError(t, err)
	assert.Equal(t, 200, gwRespOptStream.Usage.InputTokens)

	oaRespDefBuf, err := oa.handleResponsesBufferedFromNativeAnthropic(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools)
	require.NoError(t, err)
	assert.Equal(t, 1800, oaRespDefBuf.Usage.InputTokens)
	oaRespOptBuf, err := oa.handleResponsesBufferedFromNativeAnthropicWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools, true)
	require.NoError(t, err)
	assert.Equal(t, 1000, oaRespOptBuf.Usage.InputTokens)

	oaRespDefStream, err := oa.handleResponsesStreamingFromNativeAnthropic(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools)
	require.NoError(t, err)
	assert.Equal(t, 1800, oaRespDefStream.Usage.InputTokens)
	oaRespOptStream, err := oa.handleResponsesStreamingFromNativeAnthropicWithOptions(newResp(), newCtx(), "claude-sonnet-4-5", "claude-sonnet-4-5", "claude-sonnet-4-5", nil, time.Now(), emptyTools, true)
	require.NoError(t, err)
	assert.Equal(t, 1000, oaRespOptStream.Usage.InputTokens)
}

func TestAnthropicCachedTokensInInput_Round5PromptTotalAndStreamingRegressions(t *testing.T) {
	gw := &GatewayService{}

	t.Run("passthrough prompt_tokens does not re-subtract on message_stop", func(t *testing.T) {
		usage := &ClaudeUsage{}
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_start","message":{"usage":{"input_tokens":1000,"prompt_tokens":1000,"cache_read_input_tokens":0}}}`, usage, true)
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_delta","usage":{"input_tokens":600,"cache_read_input_tokens":400,"output_tokens":50}}`, usage, true)
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_stop"}`, usage, true)
		assert.Equal(t, 600, usage.InputTokens)
		assert.Equal(t, 400, usage.CacheReadInputTokens)
		assert.Equal(t, 50, usage.OutputTokens)
	})

	t.Run("prompt_cache_miss_tokens stays authoritative across message_delta", func(t *testing.T) {
		miss := 600
		hit := 400
		usage := &ClaudeUsage{}
		mergeAnthropicUsageWithOptions(usage, apicompat.AnthropicUsage{
			InputTokens:           600,
			PromptCacheMissTokens: &miss,
			PromptCacheHitTokens:  &hit,
		}, true)
		mergeAnthropicUsageWithOptions(usage, apicompat.AnthropicUsage{
			InputTokens:  600,
			OutputTokens: 25,
		}, true)
		assert.Equal(t, 600, usage.InputTokens)
		assert.Equal(t, 400, usage.CacheReadInputTokens)

		ptUsage := &ClaudeUsage{}
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_start","message":{"usage":{"input_tokens":1200,"prompt_cache_miss_tokens":400,"prompt_cache_hit_tokens":800}}}`, ptUsage, true)
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_delta","usage":{"input_tokens":1200,"output_tokens":30}}`, ptUsage, true)
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_stop"}`, ptUsage, true)
		assert.Equal(t, 400, ptUsage.InputTokens)
		assert.Equal(t, 800, ptUsage.CacheReadInputTokens)

		// Also verify cachedTokensInInput=false does not clobber prompt_cache_miss_tokens
		ptUsageDefault := &ClaudeUsage{}
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_start","message":{"usage":{"input_tokens":1200,"prompt_cache_miss_tokens":400,"prompt_cache_hit_tokens":800}}}`, ptUsageDefault, false)
		gw.parseSSEUsagePassthroughWithOptions(`{"type":"message_delta","usage":{"input_tokens":1200,"output_tokens":30}}`, ptUsageDefault, false)
		assert.Equal(t, 400, ptUsageDefault.InputTokens)

		// And standard streaming mergeSSEUsagePatchWithOptions preserves prompt_cache_miss_tokens across inclusive delta
		miss400 := 400
		stdMiss := &ClaudeUsage{}
		mergeSSEUsagePatchWithOptions(stdMiss, &sseUsagePatch{
			inputTokens:           1200,
			hasInputTokens:        true,
			rawInputTokens:        1200,
			hasRawInputTokens:     true,
			promptCacheMissTokens: &miss400,
			cacheReadInputTokens:  800,
			hasCacheReadInput:     true,
		}, true)
		mergeSSEUsagePatchWithOptions(stdMiss, &sseUsagePatch{
			inputTokens:       1200,
			hasInputTokens:    true,
			rawInputTokens:    1200,
			hasRawInputTokens: true,
			outputTokens:      30,
			hasOutputTokens:   true,
		}, true)
		assert.Equal(t, 400, stdMiss.InputTokens)
		assert.Equal(t, 800, stdMiss.CacheReadInputTokens)
	})

	t.Run("streaming authoritative prompt fields do not double-subtract client SSE input_tokens", func(t *testing.T) {
		assert.True(t, sseUsageHasAuthoritativePromptFields(map[string]any{"prompt_tokens": float64(1000)}))
		assert.True(t, sseUsageHasAuthoritativePromptFields(map[string]any{"prompt_cache_miss_tokens": float64(600)}))
		assert.False(t, sseUsageHasAuthoritativePromptFields(map[string]any{"input_tokens": float64(1000), "cache_read_input_tokens": float64(400)}))

		// Shrinking 100%-cached delta (rawInputTokens=1000, pre-reconciled input_tokens=0 -> hasInputTokens=false)
		uShrink := &ClaudeUsage{}
		mergeSSEUsagePatchWithOptions(uShrink, &sseUsagePatch{
			inputTokens:       1200,
			hasInputTokens:    true,
			rawInputTokens:    1200,
			hasRawInputTokens: true,
		}, true)
		mergeSSEUsagePatchWithOptions(uShrink, &sseUsagePatch{
			rawInputTokens:       1000,
			hasRawInputTokens:    true,
			cacheReadInputTokens: 1000,
			hasCacheReadInput:    true,
		}, true)
		assert.Equal(t, 0, uShrink.InputTokens)
		assert.Equal(t, 1000, uShrink.CacheReadInputTokens)
	})

	t.Run("standard streaming split-event cache_read subtracts without double subtraction", func(t *testing.T) {
		// Case 1: message_start has inclusive input_tokens=1000, message_delta adds cache_read=800
		u1 := &ClaudeUsage{}
		mergeSSEUsagePatchWithOptions(u1, &sseUsagePatch{
			inputTokens:       1000,
			hasInputTokens:    true,
			rawInputTokens:    1000,
			hasRawInputTokens: true,
		}, true)
		mergeSSEUsagePatchWithOptions(u1, &sseUsagePatch{
			cacheReadInputTokens: 800,
			hasCacheReadInput:    true,
			outputTokens:         50,
			hasOutputTokens:      true,
		}, true)
		assert.Equal(t, 200, u1.InputTokens)
		assert.Equal(t, 800, u1.CacheReadInputTokens)

		// Case 2: message_start pre-reconciled (raw=1000 -> input=800, cache_read=200), then delta bumps cache_read=800
		u2 := &ClaudeUsage{}
		mergeSSEUsagePatchWithOptions(u2, &sseUsagePatch{
			inputTokens:          800,
			hasInputTokens:       true,
			rawInputTokens:       1000,
			hasRawInputTokens:    true,
			cacheReadInputTokens: 200,
			hasCacheReadInput:    true,
		}, true)
		assert.Equal(t, 800, u2.InputTokens)
		mergeSSEUsagePatchWithOptions(u2, &sseUsagePatch{
			cacheReadInputTokens: 800,
			hasCacheReadInput:    true,
			outputTokens:         50,
			hasOutputTokens:      true,
		}, true)
		assert.Equal(t, 200, u2.InputTokens)
		assert.Equal(t, 800, u2.CacheReadInputTokens)
	})

	t.Run("non-streaming prompt_tokens is not double-subtracted", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		body := `{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":1000,"prompt_tokens":1000,"cache_read_input_tokens":400,"output_tokens":50}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}
		acc := &Account{
			ID:       42,
			Platform: PlatformAnthropic,
			Extra:    map[string]any{"anthropic_cached_tokens_in_input": true},
		}
		res, err := gw.handleNonStreamingResponse(context.Background(), resp, c, acc, "claude-sonnet-4-5", "claude-sonnet-4-5")
		require.NoError(t, err)
		assert.Equal(t, 600, res.InputTokens)
		assert.Equal(t, 400, res.CacheReadInputTokens)
		assert.Equal(t, 50, res.OutputTokens)
	})

	t.Run("non-streaming refusal marks reconciled cached token usage", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
		body := `{"id":"msg_refusal","type":"message","role":"assistant","model":"claude-sonnet-4-5","stop_reason":"refusal","content":[{"type":"text","text":"declined"}],"usage":{"input_tokens":1000,"cache_read_input_tokens":400,"output_tokens":50}}`
		resp := &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(body)),
		}
		acc := &Account{
			ID:       42,
			Platform: PlatformAnthropic,
			Extra:    map[string]any{"anthropic_cached_tokens_in_input": true},
		}
		res, err := gw.handleNonStreamingResponse(context.Background(), resp, c, acc, "claude-sonnet-4-5", "claude-sonnet-4-5")
		require.NoError(t, err)
		assert.Equal(t, 600, res.InputTokens)
		assert.Equal(t, 400, res.CacheReadInputTokens)
		mark := GetOpsCyberPolicy(c)
		require.NotNil(t, mark)
		assert.Equal(t, 1000, mark.UpstreamInTok)
		assert.Equal(t, 50, mark.UpstreamOutTok)
	})
}
