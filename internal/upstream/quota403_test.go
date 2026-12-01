package upstream

import (
	"net/http"
	"testing"
)

// TestClassifyQuota403IsHardCredit F2 的核心断言：七牛那类「额度用尽直接拒」
// 是 403/400 + 额度语义，必须归 ErrHardCredit（长冷却到次日、**不是**永久禁用、
// 也不能退化成 ErrWafBlock 的软冷却 —— 软冷却会在当日额度确实为空时反复选中它）。
//
// 这条同时钉住「不换 UA 硬顶」的前提被满足：分类对了，才轮不到改报文去试（R8）。
func TestClassifyQuota403IsHardCredit(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"403 英文额度", http.StatusForbidden, `{"code":403,"msg":"quota exceeded for today"}`},
		// 中文文案只认 hardMarkers 里已有的确切措辞（"额度用尽"/"积分不足"）。
		// 七牛/讯飞的真实错误文案**未实测**（无 key），不凭印象往词表里加——
		// 词表放宽会把参数错误误判成余额耗尽（见 softRateMarkers 的同类教训）。
		{"403 中文额度", http.StatusForbidden, `{"code":403,"msg":"今日额度用尽，请明天再来"}`},
		{"400 英文额度", http.StatusBadRequest, `{"code":1001,"msg":"insufficient credit"}`},
		{"403 积分用完", http.StatusForbidden, `{"code":403,"msg":"积分不足，请充值"}`},
	}
	for _, c := range cases {
		if got := Classify(c.status, c.body); got != ErrHardCredit {
			t.Errorf("%s: Classify = %v want hard_credit", c.name, got)
		}
	}
}

// TestClassifyQuota403NotSessionDeadOrFault 额度 403 绝不能被读成
// 「账号失效」（会永久伤号）或「账号风控故障」（会无限轮换）。
func TestClassifyQuota403NotSessionDeadOrFault(t *testing.T) {
	for _, body := range []string{
		`{"code":403,"msg":"quota exceeded"}`,
		`{"code":403,"msg":"额度不足"}`,
	} {
		got := Classify(http.StatusForbidden, body)
		if got == ErrSessionDead || got == ErrAccountFault {
			t.Errorf("body=%s 被误判成 %v（额度问题不该伤号）", body, got)
		}
	}
}

// TestClassifyWaf403StillWaf 反面对照：空体/HTML 的 403 仍是 WAF，
// 不能被上一条的额度规则吞掉（否则 WAF 拦截只会软冷却一次就继续重试）。
func TestClassifyWaf403StillWaf(t *testing.T) {
	if got := Classify(http.StatusForbidden, ""); got != ErrWafBlock {
		t.Errorf("空体 403 = %v want waf_block", got)
	}
	if got := Classify(http.StatusForbidden, "<html><body>403 Forbidden</body></html>"); got != ErrWafBlock {
		t.Errorf("HTML 403 = %v want waf_block", got)
	}
}
