package server

import (
	"math"
	"testing"
)

// TestCalibrationFactorF7 F7 的唯一可判定部分：样本足够才给倍率，不足返回未知。
func TestCalibrationFactorF7(t *testing.T) {
	// 样本不足：一律 nil，并给出还差几条（未知 ≠ 1.0）。
	samples := []GuardrailSample{{Est: 100, Upstream: 120}, {Est: 100, Upstream: 80}}
	f, need := calibrationFactor(samples)
	if f != nil {
		t.Fatalf("2 条样本不该给出倍率，得到 %v", *f)
	}
	if need != guardrailCalibrationMin-2 {
		t.Errorf("need = %d want %d", need, guardrailCalibrationMin-2)
	}

	// 12 条：est 恒 100、upstream 恒 80 → median(upstream/est)=0.8。
	samples = samples[:0]
	for i := 0; i < 12; i++ {
		samples = append(samples, GuardrailSample{Est: 100, Upstream: 80})
	}
	f, need = calibrationFactor(samples)
	if f == nil {
		t.Fatal("12 条样本应给出倍率")
	}
	if math.Abs(*f-0.8) > 1e-9 {
		t.Errorf("factor = %v want 0.8", *f)
	}
	if need != 0 {
		t.Errorf("need = %d want 0", need)
	}

	// 极端偏差：uplift 100 倍 → clamp 到 2（防一条坏样本把倍率推到天际）。
	samples = samples[:0]
	for i := 0; i < 12; i++ {
		samples = append(samples, GuardrailSample{Est: 10, Upstream: 1000})
	}
	f, _ = calibrationFactor(samples)
	if f == nil || *f != 2 {
		t.Errorf("clamp 上限失效：%v want 2", f)
	}
}

// TestCalibrationFactorIgnoresZeroEst 估算为 0 的样本不参与（除零/无意义），
// 且它们不能让「有效样本数」虚高。
func TestCalibrationFactorIgnoresZeroEst(t *testing.T) {
	var samples []GuardrailSample
	for i := 0; i < 12; i++ {
		samples = append(samples, GuardrailSample{Est: 0, Upstream: 100})
	}
	f, need := calibrationFactor(samples)
	if f != nil {
		t.Errorf("全是无效样本却给出倍率 %v", *f)
	}
	if need != guardrailCalibrationMin {
		t.Errorf("need = %d want %d", need, guardrailCalibrationMin)
	}
}

// TestGuardrailSnapshotExposesFactor /status 里样本不足时 calibration_factor 必须缺席
// （omitempty），并把 calibration_need 写出来——面板据此显示「还差 N 条」。
func TestGuardrailSnapshotExposesFactor(t *testing.T) {
	g := NewGuardrail()
	st := g.Snapshot()
	if st.CalibrationFactor != nil {
		t.Errorf("无样本却暴露了倍率 %v", *st.CalibrationFactor)
	}
	if st.CalibrationNeed != guardrailCalibrationMin {
		t.Errorf("calibration_need = %d want %d", st.CalibrationNeed, guardrailCalibrationMin)
	}
	for i := 0; i < guardrailCalibrationMin; i++ {
		g.RecordCalibration(100, 100)
	}
	st = g.Snapshot()
	if st.CalibrationFactor == nil {
		t.Fatal("样本够了却没给出倍率")
	}
	if math.Abs(*st.CalibrationFactor-1.0) > 1e-9 {
		t.Errorf("factor = %v want 1.0（est 与 upstream 相等）", *st.CalibrationFactor)
	}
}
