package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestFreeSpecUnknownFieldsOmitted F1 的核心口径：未知**不许**写成 0。
// 三个 limit 都是指针，nil 时整个键消失；reset_kind 空串也不出现。
func TestFreeSpecUnknownFieldsOmitted(t *testing.T) {
	p, ok := LookupPreset("xfyun")
	if !ok || p.Free == nil {
		t.Fatal("xfyun preset 缺失或未带 FreeSpec")
	}
	raw, err := json.Marshal(p.Free)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	s := string(raw)
	for _, k := range []string{"rpm", "tpm", "daily_requests"} {
		if strings.Contains(s, `"`+k+`"`) {
			t.Errorf("未知限速字段 %q 不该出现（等于写 0）：%s", k, s)
		}
	}
	if !strings.Contains(s, `"form":"B"`) {
		t.Errorf("form 缺失：%s", s)
	}
	if !strings.Contains(s, `"reset_kind":"one_shot"`) {
		t.Errorf("reset_kind 缺失：%s", s)
	}
}

// TestFreeSpecKnownLimitSerialized 已知值必须原样出现（不能因为用指针就永远省略）。
func TestFreeSpecKnownLimitSerialized(t *testing.T) {
	// 三家 preset 的官方口径都没给 RPM/TPM，故用合成 spec 测序列化本身。
	spec := &FreeSpec{Form: FreePermanent, ResetKind: ResetNone, Limits: FreeLimits{RPM: intPtr(30)}}
	raw, _ := json.Marshal(spec)
	if !strings.Contains(string(raw), `"rpm":30`) {
		t.Errorf("已知 rpm=30 未序列化：%s", string(raw))
	}
	if strings.Contains(string(raw), "expires_at") {
		t.Errorf("永久免费不该有 expires_at：%s", string(raw))
	}
	// 真实 preset 必须是「三个限速全未知」：官方没写，就不许编一个数。
	for _, id := range []string{"qiniu", "xfyun", "zhipu", "tokenhub", "bailian"} {
		p, _ := LookupPreset(id)
		l := p.Free.Limits
		if l.RPM != nil || l.TPM != nil || l.DailyRequests != nil {
			t.Errorf("%s 的限速应为未知（nil），实际 %+v", id, l)
		}
	}
}

// TestLookupPresetCopiesFree 返回副本：改返回值不得污染全局表（共享 *FreeSpec 是隐性 bug）。
func TestLookupPresetCopiesFree(t *testing.T) {
	p1, _ := LookupPreset("qiniu")
	p1.Free.Limits.RPM = intPtr(999)
	p1.Free.ResetKind = ResetWeekly

	p2, _ := LookupPreset("qiniu")
	if p2.Free.Limits.RPM != nil {
		t.Errorf("Free 指针被共享：改副本污染了全局表（rpm=%v）", *p2.Free.Limits.RPM)
	}
	if p2.Free.ResetKind != ResetDaily {
		t.Errorf("ResetKind = %q want daily（副本共享）", p2.Free.ResetKind)
	}
}

// TestPresetsCoverThreeForms M1 只做三家、各覆盖一种额度形态——这条防「接了三家但同形态」。
func TestPresetsCoverThreeForms(t *testing.T) {
	want := map[string]struct {
		form  FreeForm
		reset ResetKind
	}{
		"qiniu":    {FreeGrant, ResetDaily},
		"xfyun":    {FreeGrant, ResetOneShot},
		"zhipu":    {FreePermanent, ResetNone},
		"tokenhub": {FreeGrant, ResetOneShot},
		"bailian":  {FreeGrant, ResetOneShot},
	}
	for id, w := range want {
		p, ok := LookupPreset(id)
		if !ok || p.Free == nil {
			t.Fatalf("%s preset 缺失", id)
		}
		if p.Free.Form != w.form || p.Free.ResetKind != w.reset {
			t.Errorf("%s form/reset = %q/%q want %q/%q", id, p.Free.Form, p.Free.ResetKind, w.form, w.reset)
		}
		if p.BaseURL == "" || len(p.Models) == 0 {
			t.Errorf("%s 缺 base_url 或 models", id)
		}
		if p.Free.VerifiedAt == "" {
			t.Errorf("%s 缺 verified_at（厂商额度会变，必须有核实日期）", id)
		}
	}
}
