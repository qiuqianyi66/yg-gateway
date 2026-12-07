package server

// modelbyid_test.go GET /v1/models/{id}（F6）的契约：
// 列表里存在的 id（含 cn: 前缀与倍率后缀）回 200 且 id 与列表逐字一致；
// 裸名可查；不存在回 404 model_not_found。
// 牙齿：删掉精确/归一化匹配 → 前两条 FAIL；把 404 改成 200 → 第三条 FAIL。

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"yg-gateway/internal/auth"
)

func TestModelByIDEndpoint(t *testing.T) {
	up := newFakeUpstream(t, func(authz string) (int, string, bool) {
		return 200, `{"code":0,"data":{"models":[{"id":"glm-5.2","credits":"x0.05 credits","maxInputTokens":131072}]}}`, false
	})
	h := NewHandler(Config{
		Pool:     testPoolWith(&auth.Auth{UID: "u1", AccessToken: "at", ExpiresAt: 9999999999}),
		Upstream: up,
	})

	// 先取列表里的真实 id（带前缀/后缀），详情必须能按它回查
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("models code=%d", rec.Code)
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil || len(list.Data) == 0 {
		t.Fatalf("models 解析失败: %v", err)
	}
	fullID, _ := list.Data[0]["id"].(string)
	if fullID == "" {
		t.Fatal("列表缺 id")
	}

	// exact id（URL 编码后请求，模拟真实客户端）
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models/"+url.PathEscape(fullID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("按列表 id 查询 code=%d body=%s", rec.Code, rec.Body.String())
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("详情解析失败: %v", err)
	}
	if got["id"] != fullID {
		t.Fatalf("详情 id=%v，want 与列表一致 %q", got["id"], fullID)
	}

	// 裸名可查
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models/glm-5.2", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("裸名查询 code=%d body=%s", rec.Code, rec.Body.String())
	}

	// 不存在 → 404 model_not_found
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/models/no-such-model", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("未知模型 code=%d，want 404", rec.Code)
	}
	var errResp struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil || errResp.Error.Code != "model_not_found" {
		t.Fatalf("404 信封 code=%q err=%v", errResp.Error.Code, err)
	}
}

// TestNormalizeModelLookupID 归一化规则：去 realm 前缀与倍率后缀。
func TestNormalizeModelLookupID(t *testing.T) {
	cases := map[string]string{
		"cn:glm-5.2":          "glm-5.2",
		"global:gpt-6":        "gpt-6",
		"cn:glm-5.2 ×0.05":    "glm-5.2",
		"glm-5.2":             "glm-5.2",
		"  global: kimi-k3  ": "kimi-k3",
	}
	for in, want := range cases {
		if got := normalizeModelLookupID(in); got != want {
			t.Errorf("normalize(%q)=%q，want %q", in, got, want)
		}
	}
}
