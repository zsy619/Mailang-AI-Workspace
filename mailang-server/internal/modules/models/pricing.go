package models

// PriceBook 是内置模型的参考单价（人民币 / 百万 token），仅用于成本估算。
//
// 数值来自各厂商公开定价，按 1 USD ≈ 7.2 CNY 折算并四舍五入到 0.1。
// 目的是给出量级而不是精确账单；用户可在「设置 → 模型」按实际合同价修改，
// 因此回填只发生在两列都为 0 时。
var PriceBook = map[string][2]float64{
	"mailang-demo":       {0, 0},
	"mailang-demo-image": {0, 0},
	"mailang-demo-video": {0, 0},
	"gpt-4o-mini":        {1.1, 4.3},
	"gpt-4o":             {18.0, 72.0},
	"deepseek-chat":      {2.0, 8.0},
	"deepseek-reasoner":  {4.0, 16.0},
	"claude-sonnet-4-5":  {21.5, 108.0},
	"claude-haiku-4-5":   {7.2, 36.0},
	"qwen-plus":          {0.8, 2.0},
	"qwen-max":           {2.4, 9.6},
	"qwen-turbo":         {0.3, 0.6},
	"dall-e-3":           {0, 0},
}

// PriceFor 返回某模型的参考单价；未收录时返回 0（未知即不计价，不猜）。
func PriceFor(code string) (input, output float64) {
	if price, ok := PriceBook[code]; ok {
		return price[0], price[1]
	}
	return 0, 0
}
