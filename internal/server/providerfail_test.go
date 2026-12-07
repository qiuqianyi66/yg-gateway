package server

// providerfail_test.go F15 判定矩阵的牙齿。
//
// 「有牙齿」的标准：把 penalizesAccount 里 pfRateLimit 从"不罚"改回"罚"，本文件
// 至少一条用例必须 FAIL（TestProviderFailureMatrix/permanent_429 + TestNoteProviderFailure429DoesNotPenalize）。

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/pool"
)

func TestProviderFailureMatrix(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		retryAfter time.Duration
		wantKind   providerFailKind
		wantPenal  bool
		wantWindow time.Duration
	}{
		{"429 无 Retry-After", 429, "slow down", 0, pfRateLimit, false, providerFreeTierWindow},
		{"429 带 Retry-After", 429, "slow down", 90 * time.Second, pfRateLimit, false, 90 * time.Second},
		{"404 纯状态码", 404, "", 0, pfModelGone, false, 0},
		{"400 但文案是模型不可用", 400, `{"error":{"message":"Model is unavailable"}}`, 0, pfModelGone, false, 0},
		{"401 凭证", 401, "unauthorized", 0, pfCredential, true, 0},
		{"403 凭证", 403, "forbidden", 0, pfCredential, true, 0},
		{"500 上游抖", 500, "boom", 0, pfTransient, true, 0},
		{"502 上游抖", 502, "bad gateway", 0, pfTransient, true, 0},
		{"400 请求问题", 400, "bad request", 0, pfClient, false, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := classifyProviderFailure(c.status, c.body, c.retryAfter)
			if f.Kind != c.wantKind {
				t.Fatalf("Kind=%s，want %s", f.Kind, c.wantKind)
			}
			if got := f.penalizesAccount(); got != c.wantPenal {
				t.Fatalf("penalizesAccount=%v，want %v（判错会把额度窗记成账号故障）", got, c.wantPenal)
			}
			if got := f.EffectiveWindow(); got != c.wantWindow {
				t.Fatalf("EffectiveWindow=%s，want %s", got, c.wantWindow)
			}
		})
	}
}

func TestProviderFailureNilIsConservative(t *testing.T) {
	var f *providerFailure
	if !f.penalizesAccount() {
		t.Fatal("判定缺失时必须按上游故障处理（与改动前行为一致），不能静默放过")
	}
	if f.EffectiveWindow() != 0 {
		t.Fatal("判定缺失时没有窗口")
	}
}

// TestNoteProviderFailure429DoesNotPenalize 是「牙齿」：429 不许动账号的 ErrTotal。
func TestNoteProviderFailure429DoesNotPenalize(t *testing.T) {
	p := pool.New("")
	p.Add(&auth.Auth{UID: "a1", Provider: "ofm"})
	h := NewHandler(Config{Pool: p})

	if h.noteProviderFailure("a1", classifyProviderFailure(429, "quota", time.Minute)) {
		t.Fatal("429 被记为账号失败：换 key 换号都会无效")
	}
	st, ok := p.Status("a1")
	if !ok {
		t.Fatal("账号不存在")
	}
	if st.ErrTotal != 0 {
		t.Fatalf("429 之后 ErrTotal=%d，want 0", st.ErrTotal)
	}
}

// TestNoteProviderFailure500Penalizes 反向牙齿：5xx 必须照常喂熔断计数。
func TestNoteProviderFailure500Penalizes(t *testing.T) {
	p := pool.New("")
	p.Add(&auth.Auth{UID: "a1", Provider: "ofm"})
	h := NewHandler(Config{Pool: p})

	if !h.noteProviderFailure("a1", classifyProviderFailure(500, "boom", 0)) {
		t.Fatal("5xx 未记为账号失败：上游持续挂掉时永远不会熔断")
	}
	st, _ := p.Status("a1")
	if st.ErrTotal != 1 {
		t.Fatalf("5xx 之后 ErrTotal=%d，want 1", st.ErrTotal)
	}
}

// TestServeProviderCompatCapturesVerdict 端到端到出站层：429 的判定与窗口
// 必须真的从响应头里取到（Retry-After 解析不能只靠单测里的构造值）。
func TestServeProviderCompatCapturesVerdict(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "120")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":{"message":"rate limited"}}`))
	}))
	defer srv.Close()

	p := pool.New("")
	p.Add(&auth.Auth{UID: "a1", Provider: "ofm"})
	h := NewHandler(Config{
		Pool:      p,
		Providers: map[string]ProviderEndpoint{"ofm": {BaseURL: srv.URL, APIKey: "sk-x"}},
	})
	run := &chatRun{h: h, st: &chatStat{}, bareModel: "m", body: []byte(`{"model":"m"}`)}
	req := httptest.NewRequest(http.MethodPost, "/", nil)

	if run.serveProviderCompat(httptest.NewRecorder(), req, &auth.Auth{UID: "a1", Provider: "ofm"}, h.cfg.Providers["ofm"], time.Now()) {
		t.Fatal("429 不应被当作成功")
	}
	if run.lastProviderFail == nil {
		t.Fatal("429 没有留下判定：调用方会退回无条件 NoteError")
	}
	if run.lastProviderFail.Kind != pfRateLimit {
		t.Fatalf("Kind=%s，want rate_limit", run.lastProviderFail.Kind)
	}
	if got := run.lastProviderFail.EffectiveWindow(); got != 120*time.Second {
		t.Fatalf("窗口=%s，want 120s（必须采信 Retry-After 头）", got)
	}
}
