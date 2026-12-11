package main

import (
	"testing"

	"yg-gateway/internal/provider"
)

// F17：preset 的 FreeSpec 在未显式配置时被继承（qiniu = 每日 00:00 重置）。
func TestNormalizeProvidersInheritsPresetFree(t *testing.T) {
	cfg := &Config{Providers: []ProviderConfig{
		{ID: "qiniu", Preset: "qiniu", APIKey: "sk", Enabled: true},
	}}
	if err := cfg.normalizeProviders(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	free := cfg.Providers[0].Free
	if free == nil {
		t.Fatal("preset.Free 未继承：F17 的额度数据会丢失")
	}
	if free.ResetKind != provider.ResetDaily || free.ResetAt != "00:00" {
		t.Fatalf("free = %+v, want daily/00:00", free)
	}
}

// 显式 free 覆盖 preset，不被继承逻辑改写。
func TestNormalizeProvidersExplicitFreeWins(t *testing.T) {
	rpd := 200
	cfg := &Config{Providers: []ProviderConfig{
		{ID: "qiniu", Preset: "qiniu", APIKey: "sk", Enabled: true,
			Free: &provider.FreeSpec{Form: provider.FreeGrant, Limits: provider.FreeLimits{DailyRequests: &rpd}}},
	}}
	if err := cfg.normalizeProviders(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if cfg.Providers[0].Free.Limits.DailyRequests == nil || *cfg.Providers[0].Free.Limits.DailyRequests != 200 {
		t.Fatalf("explicit free lost: %+v", cfg.Providers[0].Free)
	}
}

// 指针 → 运行期整数：nil 保持 0（未知/不限），有值如实带出。
func TestProviderFreeRuntime(t *testing.T) {
	if providerFreeRuntime(nil) != nil {
		t.Fatal("nil FreeSpec must stay nil")
	}
	rpm, rpd, tpd := 60, 200, 1000000
	got := providerFreeRuntime(&provider.FreeSpec{
		Form: provider.FreeGrant, ResetKind: provider.ResetDaily, RequiresCard: true,
		Limits: provider.FreeLimits{RPM: &rpm, DailyRequests: &rpd, DailyTokens: &tpd},
	})
	if got == nil || got.RPM != 60 || got.RPD != 200 || got.TPD != 1000000 ||
		!got.RequiresCard || got.ResetKind != "daily" || got.Form != "B" {
		t.Fatalf("runtime = %+v", got)
	}
}
