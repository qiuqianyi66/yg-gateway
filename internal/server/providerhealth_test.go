package server

// providerhealth_test.go F8 通道级健康闸的牙齿：
// 「冷却期内 0 出站 / 到期单放 1 次 / 429 窗口按剩余时间拒绝 / 试探失败重新冷却」。
// 把 allow() 里的冷却判定改成恒 true，前 4 条用例必须 FAIL。

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func transient() *providerFailure { return &providerFailure{Kind: pfTransient} }

func TestProviderGateBreakerAfter3Transient(t *testing.T) {
	g := newProviderGate()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < providerBreakerFails; i++ {
		if ok, _, _ := g.allow("ark", now); !ok {
			t.Fatalf("第 %d 次前就被拒：阈值应是 %d", i+1, providerBreakerFails)
		}
		g.noteFailure("ark", transient(), now)
	}
	ok, wait, rate := g.allow("ark", now)
	if ok {
		t.Fatal("连败 3 次后应进入冷却（本地拒绝、0 出站）")
	}
	if rate {
		t.Fatal("5xx 熔断不是额度窗，不应回 429 语义")
	}
	if wait <= 0 || wait > providerBreakerCooldown {
		t.Fatalf("剩余冷却时长异常: %s", wait)
	}
}

func TestProviderGateHalfOpenSingleProbe(t *testing.T) {
	g := newProviderGate()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < providerBreakerFails; i++ {
		g.noteFailure("ark", transient(), now)
	}
	// 冷却到期：只放 1 次
	later := now.Add(providerBreakerCooldown + time.Second)
	if ok, _, _ := g.allow("ark", later); !ok {
		t.Fatal("冷却到期应放行 1 次 half-open 试探")
	}
	if ok, _, _ := g.allow("ark", later.Add(time.Second)); ok {
		t.Fatal("试探未回报时不得放第二个请求")
	}
	// 试探成功 → 复位
	g.noteSuccess("ark")
	if ok, _, _ := g.allow("ark", later.Add(2*time.Second)); !ok {
		t.Fatal("试探成功后应恢复正常放行")
	}
}

func TestProviderGateProbeFailureReCools(t *testing.T) {
	g := newProviderGate()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < providerBreakerFails; i++ {
		g.noteFailure("ark", transient(), now)
	}
	later := now.Add(providerBreakerCooldown + time.Second)
	if ok, _, _ := g.allow("ark", later); !ok {
		t.Fatal("应放行试探")
	}
	g.noteFailure("ark", transient(), later) // 试探失败
	if ok, wait, _ := g.allow("ark", later.Add(time.Second)); ok || wait <= 0 {
		t.Fatal("试探失败应重新冷却（不再给第二次机会）")
	}
}

func TestProviderGateRateWindow(t *testing.T) {
	g := newProviderGate()
	now := time.Unix(1_800_000_000, 0)
	g.noteFailure("ofm", &providerFailure{Kind: pfRateLimit, RetryAfter: 90 * time.Second}, now)
	ok, wait, rate := g.allow("ofm", now.Add(30*time.Second))
	if ok || !rate {
		t.Fatalf("429 窗口内应拒绝且标注 rate：ok=%v rate=%v", ok, rate)
	}
	if wait != 60*time.Second {
		t.Fatalf("剩余窗口 = %s，want 60s", wait)
	}
	if ok, _, _ := g.allow("ofm", now.Add(91*time.Second)); !ok {
		t.Fatal("窗口过后应放行")
	}
}

func TestProviderGateIgnoresClientErrors(t *testing.T) {
	g := newProviderGate()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 5; i++ {
		g.noteFailure("ark", &providerFailure{Kind: pfClient}, now)
		g.noteFailure("ark", &providerFailure{Kind: pfModelGone}, now)
	}
	if ok, _, _ := g.allow("ark", now); !ok {
		t.Fatal("4xx/模型下线不是通道故障，不应触发熔断")
	}
}

// TestFallbackSkipsCooledEndpoint 端到端：冷却中的 fallback 端点必须被跳过（0 出站）。
func TestFallbackSkipsCooledEndpoint(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[]}`))
	}))
	defer srv.Close()

	h := NewHandler(Config{Fallback: &FallbackConfig{Endpoints: []FallbackEndpoint{{
		BaseURL: srv.URL, Models: map[string]bool{"m": true},
	}}}})
	key := "fallback:" + srv.URL
	now := time.Now()
	for i := 0; i < providerBreakerFails; i++ {
		h.providerGate.noteFailure(key, transient(), now)
	}

	if h.fallbackForward(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{}`), "m") {
		t.Fatal("冷却中的端点不应转发成功")
	}
	if got := hits.Load(); got != 0 {
		t.Fatalf("冷却期内发生了 %d 次出站，want 0", got)
	}

	// 复位后可正常转发（证明跳过是冷却态导致，不是配置问题）。
	h.providerGate.noteSuccess(key)
	if !h.fallbackForward(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), []byte(`{}`), "m") {
		t.Fatal("复位后应正常转发")
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("复位后出站次数 = %d，want 1", got)
	}
}
