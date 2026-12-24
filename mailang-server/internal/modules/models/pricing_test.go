package models

import "testing"

// 成本用整数微元（1e-6 元）表达，避免浮点累积误差。
// 语义：1 token 的单价（元）= price（元/百万 token）的百万分之一，
// 所以 costMicros = promptTokens*priceInput + completionTokens*priceOutput。
func TestCostMicrosMath(t *testing.T) {
	r := &Resolved{PriceInput: 2.0, PriceOutput: 8.0}

	cases := []struct {
		name       string
		prompt     int
		completion int
		want       int64
	}{
		{"zero", 0, 0, 0},
		{"one million prompt", 1_000_000, 0, 2_000_000},     // ¥2
		{"one million completion", 0, 1_000_000, 8_000_000}, // ¥8
		{"mixed", 1_000, 500, 1000*2 + 500*8},               // ¥0.006
		{"rounding", 1, 1, 10},                              // 2+8=10 微元
	}
	for _, c := range cases {
		if got := r.CostMicros(c.prompt, c.completion); got != c.want {
			t.Fatalf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

// 价格为 0 的模型（演示模型）必须算作 0，而不是除零或 NaN。
func TestCostMicrosFreeModel(t *testing.T) {
	r := &Resolved{}
	if got := r.CostMicros(100_000, 50_000); got != 0 {
		t.Fatalf("free model should cost 0, got %d", got)
	}
}

// 负值不应产出负成本（防御性断言：调用方传错也不该污染账单）。
func TestCostMicrosIgnoresNegative(t *testing.T) {
	r := &Resolved{PriceInput: 2, PriceOutput: 8}
	if got := r.CostMicros(-10, -10); got != 0 {
		t.Fatalf("negative tokens should not produce negative cost, got %d", got)
	}
}

func TestPriceForKnownAndUnknown(t *testing.T) {
	in, out := PriceFor("deepseek-chat")
	if in != 2.0 || out != 8.0 {
		t.Fatalf("deepseek-chat price = %v/%v", in, out)
	}
	if in, out := PriceFor("not-a-real-model"); in != 0 || out != 0 {
		t.Fatalf("unknown model must be unpriced, got %v/%v", in, out)
	}
	if in, out := PriceFor("mailang-demo"); in != 0 || out != 0 {
		t.Fatalf("demo model should stay free, got %v/%v", in, out)
	}
}
