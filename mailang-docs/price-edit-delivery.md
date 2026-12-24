# 价格可编辑交付记录

把参考单价从「只能改代码」变成界面可编辑，并修掉一处会导致改价无效的数据问题。

---

## 改动

| 位置 | 变化 |
| --- | --- |
| `models/service.go` | `UpdateModelPrice(modelID, {price_input?, price_output?})` + 校验 |
| `models/handler.go` | `PATCH /models/:id` |
| `settings/components/PriceDialog.vue`（新增） | 改价弹窗：两个输入框 + 单次成本估算 + 影响范围说明 |
| `ModelsView.vue` | 单价 chip 变成可点击按钮，打开改价弹窗 |

### 价格归属：模型，不是配置

单价存在 `ai_model` 上。所以**改一次会影响所有共用该模型的配置**——弹窗里明确写了这一点，而不是让用户自己发现。

这也是有意的取舍：单价属于「这个模型多少钱」，不是「这个工作空间的合同价」。若将来需要合同价，应另加 `ai_model_config.price_*` 覆盖层，而不是把模型价改乱。

### 校验

| 规则 | 理由 |
| --- | --- |
| 不能为负 | 负价会产出负成本，账单直接失真 |
| 每百万 token ≤ 10000 元 | 超过几乎一定是填错（例如把「分」当「元」） |
| 至少提供一个字段 | 空 patch 无意义，直接拒绝 |

被拒绝的请求**不会改动原值**——有测试断言这一点。

### 界面细节

- 当前价显示成「入 ¥0.8 · 出 ¥2 /M」，未定价时显示「未定价」
- 实时估算：按一次对话约 1500 输入 / 500 输出 token，换算成「单次约 ¥0.0022」，让抽象单价变得可感知
- 配置缺少 `model_id` 时禁用保存并解释原因（而不是静默失败）

---

## 修掉的问题：改价对某些配置无效

端到端验证时发现：把 qwen-plus 的模型价从 0.8/2 改成 3.2/12.8，配置列表里仍是 0.8/2。

原因有两层：

1. **该配置的 `model_id` 是空的**（早期创建时没写入），`Resolve` 走的是价目表兜底，自然不吃模型行上的改动。
2. 我早前测试时在 **mock provider** 下误建过一个 `qwen-plus` 模型行，而配置指向的是 **OpenAI 兼容 provider**——两者 provider 不匹配，按 provider+code 的回填也匹配不上。

处理：

- 新增**迁移 5** `backfill_model_config_model_id`：按 `provider_id + model_code` 把空的 `model_id` 补上（幂等，无匹配则跳过）
- 删除误建的 mock provider 下的 qwen-plus 模型行（无配置引用）
- 在正确的 provider 下重建 qwen-plus 模型行（131072 上下文、0.8/2.0）
- 把配置接到该模型行

修复后复核：

```text
配置列表：Qwen Plus（DashScope） | model_id: 有 | 价格: 3.2 12.8   ← 改价生效
改回后：  0.8 2
```

> 迁移只解决「provider 能对上」的情况。provider 错位这种脏数据无法用 SQL 猜出来，只能人工修——这点已记录，避免以后误以为迁移能兜住一切。

---

## 验证

### 单测（新增 5 条）

| 用例 | 断言 |
| --- | --- |
| `TestUpdateModelPricePersists` | 两列都改生效；**只改一列时另一列不被清零**；落库确认 |
| `TestUpdateModelPriceValidation` | 负数、超上限都被拒；**被拒后原值不变** |
| `TestUpdateModelPriceRequiresSomeField` | 空 patch 被拒 |
| `TestUpdateModelPriceUnknownModel` | 未知模型报 not found |
| `TestPriceChangeAffectsAllConfigsOfSameModel` | 同一模型的两个配置都吃到新价（证明价格归属在模型上） |

### 端到端

```text
PATCH /models/<id> {"price_input":3.2,"price_output":12.8} → 200，返回 3.2/12.8
PATCH 负数 → code 40001「单价不能为负数」
PATCH 99999 → code 40001「单价超出合理范围（每百万 token 最多 10000 元）」
配置列表 → Qwen Plus（DashScope）3.2 / 12.8
```

### 全量

```bash
cd mailang-server && go vet ./... && go test ./...   # 10 个包全绿
cd mailang-web && pnpm typecheck && pnpm build       # 通过
```

产物含「修改参考单价」「保存单价」「未定价」文案。迁移已到版本 5。

---

## 未做

- 配置级价格覆盖（合同价）：需要新增字段与优先级规则，等真有需求再做
- 价格变更历史（谁在什么时候改的）：需要审计表
- 浏览器可视确认：子代理配额未恢复，本轮仅 API + 构建核验
