package server

import (
	"testing"
	"time"
)

// F17 验收：rpd=200 的第 201 次在网关侧拒绝（0 出站），归因 daily_requests。
func TestProviderQuotaDailyLimit(t *testing.T) {
	q := newProviderQuota()
	free := &ProviderFreeSpec{RPD: 200}
	now := time.Date(2026, 12, 11, 9, 0, 0, 0, time.Local)
	for i := 0; i < 200; i++ {
		if ok, why, _ := q.check("p1", free, now); !ok {
			t.Fatalf("request %d should pass, rejected by %q", i+1, why)
		}
		now = now.Add(time.Second)
	}
	ok, why, retry := q.check("p1", free, now)
	if ok {
		t.Fatal("201st request must be rejected locally")
	}
	if why != "daily_requests" {
		t.Fatalf("reason = %q, want daily_requests", why)
	}
	if retry <= 0 || retry > 24*time.Hour {
		t.Fatalf("retry = %v, want until next local midnight", retry)
	}
	// 次日 00:00 之后恢复。
	next := time.Date(2026, 12, 12, 0, 0, 1, 0, time.Local)
	if ok, why, _ := q.check("p1", free, next); !ok {
		t.Fatalf("new day should reset daily counter, rejected by %q", why)
	}
}

func TestProviderQuotaRPMLimit(t *testing.T) {
	q := newProviderQuota()
	free := &ProviderFreeSpec{RPM: 2}
	now := time.Date(2026, 12, 11, 9, 30, 10, 0, time.Local)
	if ok, _, _ := q.check("p1", free, now); !ok {
		t.Fatal("1st should pass")
	}
	if ok, _, _ := q.check("p1", free, now.Add(5*time.Second)); !ok {
		t.Fatal("2nd should pass")
	}
	if ok, why, retry := q.check("p1", free, now.Add(10*time.Second)); ok || why != "rpm" {
		t.Fatalf("3rd in same minute: ok=%v reason=%q, want reject rpm", ok, why)
	} else if retry <= 0 || retry > time.Minute {
		t.Fatalf("retry = %v, want until next minute", retry)
	}
	if ok, _, _ := q.check("p1", free, now.Add(time.Minute)); !ok {
		t.Fatal("next minute should pass again")
	}
}

// 未知额度（nil / 全 0）一律放行：不知道不等于不能用（四态纪律）。
func TestProviderQuotaUnknownPasses(t *testing.T) {
	q := newProviderQuota()
	now := time.Now()
	if ok, _, _ := q.check("p1", nil, now); !ok {
		t.Fatal("nil Free must pass")
	}
	if ok, _, _ := q.check("p1", &ProviderFreeSpec{}, now); !ok {
		t.Fatal("zero limits must pass")
	}
}

// 计数按 provider 隔离：A 打满不影响 B。
func TestProviderQuotaIsolatedPerProvider(t *testing.T) {
	q := newProviderQuota()
	free := &ProviderFreeSpec{RPD: 1}
	now := time.Now()
	if ok, _, _ := q.check("a", free, now); !ok {
		t.Fatal("a 1st should pass")
	}
	if ok, _, _ := q.check("a", free, now); ok {
		t.Fatal("a 2nd should be rejected")
	}
	if ok, _, _ := q.check("b", free, now); !ok {
		t.Fatal("b should be unaffected")
	}
}
