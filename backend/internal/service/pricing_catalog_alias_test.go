package service

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestPricingCatalogAliases(t *testing.T) {
	cfg := &config.Config{}
	cfg.Pricing.OverrideFile = filepath.Join(t.TempDir(), "override.json")
	require.NoError(t, os.WriteFile(cfg.Pricing.OverrideFile, []byte(`{
		"gemini-helium":{"cache_read_input_token_cost":0.000000075},
		"variant":{"input_cost_per_token":0,"output_cost_per_token_priority":null}
	}`), 0o600))
	svc := NewPricingService(cfg, nil)
	data, _, err := svc.buildPricingData([]byte(`{
		"variant":{"alias_of":"gemini-4-helium"},
		"gemini-4-helium":{"alias_of":"gemini-helium"},
		"gemini-helium":{"input_cost_per_token":0.0000015,"output_cost_per_token":0.0000075,"output_cost_per_token_priority":0.0000135},
		"gpt-astra-latest":{"alias_of":"gpt-6.3-astra"},
		"gpt-6.3-astra":{"input_cost_per_token":0.000008,"output_cost_per_token":0.00004,"input_cost_per_token_above_256k_tokens":0.000016},
		"gpt-5.4":{"input_cost_per_token":0.0000025,"output_cost_per_token":0.000015},
		"image":{"output_cost_per_image":0.1},"image-alias":{"alias_of":"image"},
		"cycle-a":{"alias_of":"cycle-b"},"cycle-b":{"alias_of":"cycle-a"},
		"broken":{"alias_of":"missing"},"self":{"alias_of":"self"},
		"priced":{"alias_of":"missing","input_cost_per_token":1}
	}`))
	require.NoError(t, err)
	svc.pricingData = data
	for _, key := range []string{"cycle-a", "cycle-b", "broken", "self"} {
		require.NotContains(t, data, key)
	}
	require.Equal(t, 1.0, data["priced"].InputCostPerToken)
	require.Contains(t, data, "image-alias")
	require.True(t, data["image-alias"].TokenPricingAbsent)
	require.Contains(t, data, "variant")
	require.Equal(t, "gemini-helium", data["variant"].aliasTarget)
	require.True(t, data["variant"].priceOverrides.input)
	require.True(t, data["variant"].priceOverrides.cacheRead)
	require.Equal(t, 0.0, data["variant"].InputCostPerToken)
	require.Equal(t, 0.0, data["variant"].OutputCostPerTokenPriority)
	require.Equal(t, 7.5e-6, data["variant"].OutputCostPerToken)
	require.Equal(t, 1.5e-6, data["gemini-helium"].InputCostPerToken)
	require.Equal(t, 13.5e-6, data["gemini-helium"].OutputCostPerTokenPriority)
	billing := NewBillingService(cfg, svc)
	require.False(t, billing.HasIdentifiedTokenPricing("image-alias"))
	for alias, target := range map[string]string{"models/gemini-4-helium": "gemini-helium", "gpt-astra-latest": "gpt-6.3-astra"} {
		require.True(t, billing.HasIdentifiedPositiveTokenPricing(alias))
		a, err := billing.GetModelPricing(alias)
		require.NoError(t, err)
		b, err := billing.GetModelPricing(target)
		require.NoError(t, err)
		require.Equal(t, b.InputPricePerToken, a.InputPricePerToken)
		require.Equal(t, b.OutputPricePerToken, a.OutputPricePerToken)
		require.Equal(t, b.CacheReadPricePerToken, a.CacheReadPricePerToken)
		require.Equal(t, b.CacheCreationPricePerToken, a.CacheCreationPricePerToken)
		require.Equal(t, b.LongContextInputThreshold, a.LongContextInputThreshold)
	}
}

func TestPricingCatalogAliasDeepSeekPolicy(t *testing.T) {
	cfg := &config.Config{}
	svc := NewPricingService(cfg, nil)
	data, err := svc.parsePricingData([]byte(`{
		"deepseek-pro-latest":{"alias_of":"deepseek-v4-pro"},
		"deepseek-v4-pro":{"input_cost_per_token":0.00000132,"output_cost_per_token":0.00000396}
	}`))
	require.NoError(t, err)
	svc.pricingData = data
	billing := NewBillingService(cfg, svc)
	resolver := NewModelPricingResolver(nil, billing)
	for _, hour := range []int{2, 12} {
		cost := func(model string) float64 {
			v, err := billing.CalculateCostUnified(CostInput{
				Ctx: context.Background(), Model: model,
				Tokens:         UsageTokens{InputTokens: 1000, OutputTokens: 500, CacheReadTokens: 1000},
				RateMultiplier: 1, Resolver: resolver,
				PricingAt: time.Date(2026, 8, 24, hour, 0, 0, 0, time.UTC),
			})
			require.NoError(t, err)
			return v.TotalCost
		}
		require.Equal(t, cost("deepseek-v4-pro"), cost("deepseek-pro-latest"))
	}
}

func TestPricingCatalogAliasAppliesTargetTierAndFastPolicies(t *testing.T) {
	cfg := &config.Config{}
	svc := NewPricingService(cfg, nil)
	data, err := svc.parsePricingData([]byte(`{
		"claude-opus-fast-alias":{"alias_of":"claude-opus-4-6"},
		"claude-opus-4-6":{"input_cost_per_token":0.000015,"output_cost_per_token":0.000075},
		"gpt-54-alias":{"alias_of":"gpt-5.4"},
		"gpt-5.4":{"input_cost_per_token":0.0000025,"output_cost_per_token":0.000015,"input_cost_per_token_priority":0.000005,"output_cost_per_token_priority":0.00003,"input_cost_per_token_above_272k_tokens":0.000005,"output_cost_per_token_above_272k_tokens":0.0000225}
	}`))
	require.NoError(t, err)
	svc.pricingData = data
	billing := NewBillingService(cfg, svc)
	resolver := NewModelPricingResolver(nil, billing)

	// Anthropic fast speed=2x must apply equally to alias_of claude-opus-4-6.
	fastTokens := UsageTokens{InputTokens: 1000, OutputTokens: 500}
	targetFast, err := billing.CalculateCostUnified(CostInput{
		Ctx: context.Background(), Model: "claude-opus-4-6",
		Tokens: fastTokens, RateMultiplier: 1, ServiceTier: "fast", Resolver: resolver,
	})
	require.NoError(t, err)
	aliasFast, err := billing.CalculateCostUnified(CostInput{
		Ctx: context.Background(), Model: "claude-opus-fast-alias",
		Tokens: fastTokens, RateMultiplier: 1, ServiceTier: "fast", Resolver: resolver,
	})
	require.NoError(t, err)
	require.Equal(t, targetFast.TotalCost, aliasFast.TotalCost)

	// Legacy CalculateCostWithServiceTier and Resolver-less CalculateCostUnified must also apply target policy.
	legacyTargetFast, err := billing.CalculateCostWithServiceTier("claude-opus-4-6", fastTokens, 1, "fast")
	require.NoError(t, err)
	legacyAliasFast, err := billing.CalculateCostWithServiceTier("claude-opus-fast-alias", fastTokens, 1, "fast")
	require.NoError(t, err)
	require.Equal(t, legacyTargetFast.TotalCost, legacyAliasFast.TotalCost)

	noResolverAliasFast, err := billing.CalculateCostUnified(CostInput{
		Ctx: context.Background(), Model: "claude-opus-fast-alias",
		Tokens: fastTokens, RateMultiplier: 1, ServiceTier: "fast",
	})
	require.NoError(t, err)
	require.Equal(t, targetFast.TotalCost, noResolverAliasFast.TotalCost)

	// GPT-5.4 priority >272K must apply target long-context policy equally to alias_of gpt-5.4.
	longCtxTokens := UsageTokens{InputTokens: 300_000, OutputTokens: 1000}
	targetGPT54, err := billing.CalculateCostUnified(CostInput{
		Ctx: context.Background(), Model: "gpt-5.4",
		Tokens: longCtxTokens, RateMultiplier: 1, ServiceTier: "priority", Resolver: resolver,
	})
	require.NoError(t, err)
	aliasGPT54, err := billing.CalculateCostUnified(CostInput{
		Ctx: context.Background(), Model: "gpt-54-alias",
		Tokens: longCtxTokens, RateMultiplier: 1, ServiceTier: "priority", Resolver: resolver,
	})
	require.NoError(t, err)
	require.Equal(t, targetGPT54.TotalCost, aliasGPT54.TotalCost)
}
