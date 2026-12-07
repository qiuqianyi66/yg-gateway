// opsagent_model_key_test.go 内部自调用 key 的选择规则。
package main

import "testing"

func boolPtr(b bool) *bool { return &b }

func TestInternalAPIKey(t *testing.T) {
	cases := []struct {
		name string
		cfg  *Config
		want string
	}{
		{
			name: "顶层 api_key 优先",
			cfg:  &Config{APIKey: "top", APIKeys: []APIKeyConfig{{Key: "cn", Realm: "cn"}}},
			want: "top",
		},
		{
			name: "顶层为空用 cn",
			cfg:  &Config{APIKeys: []APIKeyConfig{{Key: "g", Realm: "global"}, {Key: "c", Realm: "cn"}}},
			want: "c",
		},
		{
			name: "只有 global 返回空（不误用）",
			cfg:  &Config{APIKeys: []APIKeyConfig{{Key: "g", Realm: "global"}}},
			want: "",
		},
		{
			name: "空 realm 兜底",
			cfg:  &Config{APIKeys: []APIKeyConfig{{Key: "o", Realm: ""}}},
			want: "o",
		},
		{
			name: "disabled 跳过",
			cfg:  &Config{APIKeys: []APIKeyConfig{{Key: "d", Realm: "cn", Enabled: boolPtr(false)}, {Key: "c", Realm: "cn"}}},
			want: "c",
		},
		{
			name: "models 白名单不匹配跳过",
			cfg:  &Config{APIKeys: []APIKeyConfig{{Key: "m", Realm: "cn", Models: []string{"kimi-*"}}}},
			want: "",
		},
		{
			name: "models 通配命中",
			cfg:  &Config{APIKeys: []APIKeyConfig{{Key: "m", Realm: "cn", Models: []string{"glm-*", "hy4*"}}}},
			want: "m",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := internalAPIKey(tc.cfg, "cn:hy4flash-free")
			if got != tc.want {
				t.Fatalf("got=%q want=%q", got, tc.want)
			}
		})
	}
}

func TestModelAllowed(t *testing.T) {
	if !modelAllowed([]string{"*"}, "any") {
		t.Fatal("* 应命中任意模型")
	}
	if !modelAllowed([]string{"glm-*"}, "glm-5.3") {
		t.Fatal("glm-* 应命中 glm-5.3")
	}
	if modelAllowed([]string{"glm-*"}, "kimi-k3") {
		t.Fatal("glm-* 不应命中 kimi-k3")
	}
	if !modelAllowed([]string{"glm-5.3"}, "glm-5.3") {
		t.Fatal("精确匹配应命中")
	}
}
