// chatrun_auth401.go 401 无业务信封的凭证自愈与止损。
//
// 从 chatrun.go 机械拆出（2026-12-11）：handleErrorPath 已接近深度棘轮的文件体量上限，
// 新增 401 处置若继续内联会让 maxFileLines 越过基线。语义与原实现逐行一致，仅换文件。
package server

import (
	"context"
	"errors"
	"log"
	"net/http"

	"yg-gateway/internal/auth"
	"yg-gateway/internal/logfmt"
	"yg-gateway/internal/upstream"
)

// errNoRefreshToken 账号没有 refreshToken，无法自愈，只能人工重登。
var errNoRefreshToken = errors.New("no refresh token")

// refreshOn401 对「401 且无业务信封」的上游响应强制刷新一次 token。
//
// 为什么需要：这类 401 常见于 access token 被上游提前吊销（refresh token 仍
// 可能有效），Classify 只能归 ErrClient（HTML 无 code 信封），旧逻辑只换号 +
// NoteFailures——同一死 token 会被同一请求反复选中重试（2026-12-11 实测 40 次）。
// 刷新一次成功即可换新 token 重试；刷新失败（12153/无 refreshToken）说明会话
// 已不可救，交给 handle401 禁用止损。
func (run *chatRun) refreshOn401(ctx context.Context, acct *auth.Auth) error {
	if acct.RefreshTokenValue() == "" {
		return errNoRefreshToken
	}
	if err := run.h.cfg.Upstream.RefreshTokenContext(ctx, acct); err != nil {
		return err
	}
	if err := acct.SaveAtomic(); err != nil {
		// 刷新成功但落盘失败：本次重试仍可用内存新 token，但下次启动会回旧 token，必须暴露。
		log.Printf("ERR: [server] chat refresh acct=%s: save auth failed: %v", logfmt.Label(acct.UID, acct.Nickname), err)
	}
	return nil
}

// handle401 处置「401 无业务信封」：每账号最多强制刷新一次；刷新成功允许同账号
// 重试一次，刷新失败或重试仍 401 则 Disable 并停止继续敲门。
//
// 返回 errRetry 让轮转循环继续（其他账号仍可能可用）；若池里没有别的号，
// selectAccount 会返回 selectAbort，末端用 run.lastErr 构造 503。
func (run *chatRun) handle401(i int, r *http.Request, acct *auth.Auth, respBody []byte, uerr *upstream.Error) errOutcome {
	h := run.h
	if run.authRetried == nil {
		run.authRetried = map[string]bool{}
	}
	if !run.authRetried[acct.UID] {
		run.authRetried[acct.UID] = true
		log.Printf("WARN: [server] chat acct=%s: 401 without envelope; forcing token refresh before retry",
			logfmt.Label(acct.UID, acct.Nickname))
		err := run.refreshOn401(r.Context(), acct)
		if err == nil {
			// 刷新成功：允许同账号再被选中一次（其余账号仍按原轮转顺序）。
			delete(run.tried, acct.UID)
			run.releaseHeld() // 保留粘性绑定：本次是凭证刷新，不是账号故障
			if !rotateBackoff(i, r.Context()) {
				return errAbort
			}
			return errRetry
		}
		var ue *upstream.Error
		sessionDead := errors.Is(err, errNoRefreshToken) ||
			(errors.As(err, &ue) && ue.Kind == upstream.ErrSessionDead)
		if sessionDead {
			log.Printf("WARN: [server] chat acct=%s: 401 refresh failed (%v); disable session", logfmt.Label(acct.UID, acct.Nickname), err)
			h.applyErrorPolicy(acct.UID, upstream.ErrSessionDead, string(respBody), run.bareModel, uerr)
			run.lastErr = &upstream.Error{Kind: upstream.ErrSessionDead, Status: http.StatusUnauthorized, Msg: string(respBody)}
		} else {
			// 刷新失败是网络/上游抖动，不是账号被吊销：只喂连败，不禁用。
			log.Printf("WARN: [server] chat acct=%s: 401 refresh transport failed: %v (account not disabled)", logfmt.Label(acct.UID, acct.Nickname), err)
			if r.Context().Err() == nil {
				h.cfg.Pool.NoteFailures(acct.UID)
			}
			run.lastErr = err
		}
		run.fail(acct.UID)
		if r.Context().Err() != nil {
			return errAbort
		}
		if !rotateBackoff(i, r.Context()) {
			return errAbort
		}
		return errRetry
	}
	// 已强制刷新过一次仍 401：新 token 也被拒，会话不可救，禁用止损。
	log.Printf("WARN: [server] chat acct=%s: 401 persisted after refresh; disable session", logfmt.Label(acct.UID, acct.Nickname))
	h.applyErrorPolicy(acct.UID, upstream.ErrSessionDead, string(respBody), run.bareModel, uerr)
	run.lastErr = &upstream.Error{Kind: upstream.ErrSessionDead, Status: http.StatusUnauthorized, Msg: string(respBody)}
	run.fail(acct.UID)
	if !rotateBackoff(i, r.Context()) {
		return errAbort
	}
	return errRetry
}
