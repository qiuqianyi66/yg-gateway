// providerkeys.go providers[].api_keys[] 的多 Key 轮询（F9）。
//
// 场景：一个 provider 配多把 key（免费额度按 key 计算，撞到 401/403 的那把进冷却，
// 其余继续服务）。与 F8 的 provider 闸、F15 的判定矩阵分层：
//   - key 环只回答"这次用哪把 key"；某把被拒 → 该 key 冷却 30min，下一次自动换下一把；
//   - 401/403 由 key 承担，不记到账号头上（否则换 key 无效，还会误伤健康账号）。
//
// 轮询游标与冷却只存进程内，重启清零（与 providerGate 一致：健康是当下观测）。
package server

import (
	"sync"
	"time"
)

// providerKeyCooldown 单把 key 被 401/403 后的冷却时长。
// 30min：免费额度的 key 失效多为"额度耗尽/被上游停用"，短时间重试无意义；
// 又比 provider 级 6h 窗口短，便于操作者补 key 后快速恢复。
const providerKeyCooldown = 30 * time.Minute

// providerKeyRing provider 内部的多 key 轮询环。
type providerKeyRing struct {
	mu   sync.Mutex
	next map[string]int       // pid → 下一次起始下标（round-robin）
	cool map[string]time.Time // key → 冷却截止
}

func newProviderKeyRing() *providerKeyRing {
	return &providerKeyRing{next: map[string]int{}, cool: map[string]time.Time{}}
}

// pick 选一把此刻可用的 key。全部冷却中 → ok=false（调用方本地拒绝，0 出站）。
func (r *providerKeyRing) pick(pid string, keys []string, now time.Time) (string, bool) {
	if r == nil || len(keys) == 0 {
		return "", false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.next == nil {
		r.next = map[string]int{}
	}
	if r.cool == nil {
		r.cool = map[string]time.Time{}
	}
	start := r.next[pid] % len(keys)
	for i := 0; i < len(keys); i++ {
		idx := (start + i) % len(keys)
		k := keys[idx]
		if until, ok := r.cool[k]; ok {
			if now.Before(until) {
				continue
			}
			delete(r.cool, k) // 冷却已过：顺手清理，允许复用
		}
		r.next[pid] = (idx + 1) % len(keys)
		return k, true
	}
	return "", false
}

// noteAuthFailure 某把 key 被 401/403：冷却 providerKeyCooldown，下一把顶上。
func (r *providerKeyRing) noteAuthFailure(key string, now time.Time) {
	if r == nil || key == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cool == nil {
		r.cool = map[string]time.Time{}
	}
	r.cool[key] = now.Add(providerKeyCooldown)
}

// noteOK 某把 key 成功出站：清掉它的冷却（防御：被 reset 的 key 立即恢复）。
func (r *providerKeyRing) noteOK(key string) {
	if r == nil || key == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.cool, key)
}
