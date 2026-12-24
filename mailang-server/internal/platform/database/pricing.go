package database

import (
	"gorm.io/gorm"

	modelmod "github.com/mailang/mailang-server/internal/modules/models"
)

// BackfillModelPrices 给「价格仍为 0」的内置模型补上参考价。
//
// 只在两列都为 0 时写入：这样既能把老库补齐，又不会覆盖用户手动填过的价格
// （用户填过的价至少有一列非 0，除非他真的把两列都设成了 0）。
func BackfillModelPrices(db *gorm.DB) (int64, error) {
	var updated int64
	for code, price := range modelmod.PriceBook {
		if price[0] == 0 && price[1] == 0 {
			continue
		}
		res := db.Model(&modelmod.Model{}).
			Where("model_code = ? AND price_input = 0 AND price_output = 0", code).
			Updates(map[string]any{
				"price_input":  price[0],
				"price_output": price[1],
			})
		if res.Error != nil {
			return updated, res.Error
		}
		updated += res.RowsAffected
	}
	return updated, nil
}
