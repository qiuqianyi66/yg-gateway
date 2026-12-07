package server

// providerkeys_test.go F9 多 key 轮询的牙齿：
// 轮询顺序、401 冷却后换 key、全冷却本地拒绝、冷却过期恢复。
// 牙齿：把 pick 改成恒返回 keys[0] → 轮询/换 key 用例 FAIL；把 401 冷却去掉 →
// TestServeProviderCompatRotatesOn401 第二次仍打 k1 FAIL。

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/pool"
)

func TestProviderKeyRingRotates(t *testing.T) {
	r := newProviderKeyRing()
	keys := []string{"k1", "k2", "k3"}
	now := time.Unix(1_800_000_000, 0)
	var got []string
	for i := 0; i < 4; i++ {
		k, ok := r.pick("ark", keys, now)
		if !ok {
			t.Fatalf("第 %d 次无 key 可用", i+1)
		}
		got = append(got, k)
	}
	want := []string{"k1", "k2", "k3", "k1"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("轮询顺序=%v，want %v", got, want)
		}
	}
}

func TestProviderKeyRingCooling(t *testing.T) {
	r := newProviderKeyRing()
	keys := []string{"k1", "k2"}
	now := time.Unix(1_800_000_000, 0)
	r.noteAuthFailure("k1", now)
	if k, ok := r.pick("ark", keys, now); !ok || k != "k2" {
		t.Fatalf("k1 冷却中应选 k2：got=%q ok=%v", k, ok)
	}
	r.noteAuthFailure("k2", now)
	if _, ok := r.pick("ark", keys, now); ok {
		t.Fatal("全部 key 冷却中应返回 ok=false（本地拒绝、0 出站）")
	}
	// 冷却过期后恢复
	later := now.Add(providerKeyCooldown + time.Second)
	if k, ok := r.pick("ark", keys, later); !ok || k == "" {
		t.Fatal("冷却过期后应恢复可用")
	}
	// noteOK 清冷却
	r2 := newProviderKeyRing()
	r2.noteAuthFailure("k1", now)
	r2.noteOK("k1")
	if k, ok := r2.pick("ark", keys, now); !ok || k == "" {
		t.Fatal("noteOK 后应立即可用")
	}
}

// TestServeProviderCompatRotatesOn401 端到端：k1 被 401 → 冷却 → 下一次自动用 k2。
func TestServeProviderCompatRotatesOn401(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Header.Get("Authorization"))
		mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer k1" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"invalid key"}}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"model":"m","choices":[]}`))
	}))
	defer srv.Close()

	p := pool.New("")
	p.Add(&auth.Auth{UID: "a1", Provider: "ark"})
	h := NewHandler(Config{
		Pool: p,
		Providers: map[string]ProviderEndpoint{"ark": {
			BaseURL: srv.URL, APIKeys: []string{"k1", "k2"},
		}},
	})
	acct := &auth.Auth{UID: "a1", Provider: "ark"}
	ep := h.cfg.Providers["ark"]

	run := &chatRun{h: h, st: &chatStat{}, bareModel: "m", body: []byte(`{"model":"m"}`)}
	if run.serveProviderCompat(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), acct, ep, time.Now()) {
		t.Fatal("401 不应被当作成功")
	}
	if run.lastProviderFail == nil || run.lastProviderFail.Kind != pfClient {
		t.Fatalf("轮询 key 的 401 应降级为 client（不罚账号），got=%+v", run.lastProviderFail)
	}

	run2 := &chatRun{h: h, st: &chatStat{}, bareModel: "m", body: []byte(`{"model":"m"}`)}
	if !run2.serveProviderCompat(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil), acct, ep, time.Now()) {
		t.Fatal("k2 应成功")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 2 || seen[0] != "Bearer k1" || seen[1] != "Bearer k2" {
		t.Fatalf("出站 key 顺序=%v，want [Bearer k1, Bearer k2]", seen)
	}
}

// TestServeProviderCompatAllKeysCooling：全部 key 冷却 → 本地拒绝（0 出站、返回 false）。
func TestServeProviderCompatAllKeysCooling(t *testing.T) {
	var hits int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits++
	}))
	defer srv.Close()

	p := pool.New("")
	p.Add(&auth.Auth{UID: "a1", Provider: "ark"})
	h := NewHandler(Config{
		Pool: p,
		Providers: map[string]ProviderEndpoint{"ark": {
			BaseURL: srv.URL, APIKeys: []string{"k1"},
		}},
	})
	now := time.Now()
	h.keyRing.noteAuthFailure("k1", now)

	run := &chatRun{h: h, st: &chatStat{}, bareModel: "m", body: []byte(`{"model":"m"}`)}
	if run.serveProviderCompat(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", nil),
		&auth.Auth{UID: "a1", Provider: "ark"}, h.cfg.Providers["ark"], now) {
		t.Fatal("全部 key 冷却时应本地拒绝")
	}
	if hits != 0 {
		t.Fatalf("冷却期内发生了 %d 次出站，want 0", hits)
	}
	if run.lastProviderFail == nil || run.lastProviderFail.Kind != pfClient {
		t.Fatalf("全 key 冷却应记 client（不罚账号），got=%+v", run.lastProviderFail)
	}
}
