package main

// provider_keys_config_test.go F9 配置层：api_keys 去重/去空、与 api_key 互斥 fail fast。

import (
	"strings"
	"testing"
)

func baseProvider(id string) ProviderConfig {
	return ProviderConfig{
		ID:      id,
		Kind:    "ark",
		Quota:   "metered",
		BaseURL: "https://ark.example/api/v3",
		Enabled: true,
	}
}

func TestNormalizeProvidersAPIKeys(t *testing.T) {
	p := baseProvider("ark")
	p.APIKeys = []string{" k1 ", "k1", "", "k2"}
	cfg := &Config{Providers: []ProviderConfig{p}}
	if err := cfg.normalizeProviders(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	keys := cfg.Providers[0].APIKeys
	if len(keys) != 2 || keys[0] != "k1" || keys[1] != "k2" {
		t.Fatalf("归一化结果=%v，want [k1 k2]", keys)
	}
}

func TestNormalizeProvidersAPIKeyConflict(t *testing.T) {
	p := baseProvider("ark")
	p.APIKey = "sk-single"
	p.APIKeys = []string{"k1"}
	cfg := &Config{Providers: []ProviderConfig{p}}
	err := cfg.normalizeProviders()
	if err == nil || !strings.Contains(err.Error(), "只能二选一") {
		t.Fatalf("api_key 与 api_keys 并存应 fail fast，got=%v", err)
	}
}
