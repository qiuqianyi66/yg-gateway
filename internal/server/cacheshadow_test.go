package server

import (
	"testing"
	"time"
)

// F4：同模型 + 同 body 在 TTL 内重复 → potential hit；换模型不算。
func TestCacheShadowPotentialHits(t *testing.T) {
	c := newCacheShadow()
	now := time.Date(2026, 12, 11, 10, 0, 0, 0, time.Local)
	body := []byte(`{"model":"glm-5.2","messages":[{"role":"user","content":"hi"}]}`)
	c.note("glm-5.2", body, now)
	c.note("glm-5.2", body, now.Add(time.Minute))
	c.note("other", body, now.Add(2*time.Minute))

	total, hit := c.snapshot()
	if total != 3 || hit != 1 {
		t.Fatalf("total/hit = %d/%d, want 3/1", total, hit)
	}
}

func TestCacheShadowTTLExpires(t *testing.T) {
	c := newCacheShadow()
	now := time.Now()
	body := []byte(`{"x":1}`)
	c.note("m", body, now)
	c.note("m", body, now.Add(cacheShadowTTL+time.Second))
	if _, hit := c.snapshot(); hit != 0 {
		t.Fatalf("expired fingerprint must not count, hit=%d", hit)
	}
}

// 容量上界：塞 cap+100 条不 panic 且条数收敛到 cap。
func TestCacheShadowBounded(t *testing.T) {
	c := newCacheShadow()
	now := time.Now()
	for i := 0; i < cacheShadowCap+100; i++ {
		c.note("m", []byte{byte(i), byte(i >> 8)}, now)
	}
	c.mu.Lock()
	n := len(c.entries)
	c.mu.Unlock()
	if n > cacheShadowCap {
		t.Fatalf("entries=%d, want <= %d", n, cacheShadowCap)
	}
}

func TestCacheShadowNilSafe(t *testing.T) {
	var c *cacheShadow
	c.note("m", []byte(`{}`), time.Now())
	if total, hit := c.snapshot(); total != 0 || hit != 0 {
		t.Fatalf("nil snapshot = %d/%d", total, hit)
	}
}
