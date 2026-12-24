# 修 `PUT /bots/:id` 的覆盖语义（改为部分更新）

日期：2026-12-23
范围：麦浪 AI Workspace · Bot 模块

---

## 1. 问题

`PUT /api/v1/bots/:id` 是**全量覆盖**语义：后端对字符串字段直接赋值，
请求里没带哪个字段，哪个字段就被清空。

```go
b.Description = in.Description      // 没传 → 清空
b.SystemPrompt = in.SystemPrompt    // 没传 → 清空
b.WelcomeMessage = in.WelcomeMessage // 没传 → 清空
b.Tags = strings.Join(in.Tags, ",")  // 没传 → 清空
```

**这造成过一次真实数据丢失。** 2026-12-23 的完整回归里，我用
`PUT /bots/:id` 只传了 `{"name":"技术分析专家"}` 做测试，结果
`system_prompt` / `description` / `tags` 全被清空。

当时是靠 A6 的 Bot 版本化一键回滚救回来的——
**这个功能的价值在事故当天就得到了证明**。

值类型分不清两件本质不同的事：

| 用户的意图 | HTTP 表达 | 旧行为 |
| --- | --- | --- |
| 「我只想改名字」 | 不带 `description` | 清空了 description ❌ |
| 「我确实要清空简介」 | `description: ""` | 清空了 description ✅ |

两者在旧实现里无法区分。

---

## 2. 解决方案

把 `bot.Input` 的字符串字段全改成**指针型**：

```go
type Input struct {
	Name         string  `json:"name"`          // Update 时为空 = 不改
	Avatar       *string `json:"avatar"`        // nil = 不动，显式 "" = 清空
	Description  *string `json:"description"`
	SystemPrompt *string `json:"system_prompt"`
	ModelConfigID      *string `json:"model_config_id"`
	ImageModelConfigID *string `json:"image_model_config_id"`
	VideoModelConfigID *string `json:"video_model_config_id"`
	Temperature        *float64 `json:"temperature"`
	MaxTokens          *int     `json:"max_tokens"`
	WelcomeMessage *string `json:"welcome_message"`
	AllowTools     *bool   `json:"allow_tools"`
	RequireReview  *bool   `json:"require_review"`
	Tags           []string `json:"tags"`       // nil = 不动，空数组 = 清空
}
```

语义变成：

| 请求体 | 效果 |
| --- | --- |
| `{"name": "新名字"}` | 只改名字，其余不动 |
| `{"description": ""}` | 显式清空简介 |
| `{"description": null}` | 视为未传，不动 |
| `{}` | 无变化（不报错，也不产生新版本） |

`temperature` / `max_tokens` / `allow_tools` / `require_review` /
`image_model_config_id` / `video_model_config_id` 本来就是指针型，不用改。

### 一个必须处理的细节：`name` 的必填校验

原来 `Name` 上有 `vd:"len($)>0"` 标记，Hertz 的默认校验器会拒绝「没带 name」的请求。
但部分更新**本来就不该带 name**——带了就等于强制每次都传名字。

处理：去掉 `Name` 的 `vd` 标记，把必填校验移到 `Service.Create` 里
（那里本来就有 `if strings.TrimSpace(in.Name) == "" { return 400 }`）。

> 这一点是靠实测发现的，不是看代码看出来的：第一次改造后
> `PUT {"description":"x"}` 仍然返回 400「invalid parameter: Name」。

---

## 3. 顺带修好的一个 UI 谎言

前端「模型配置」下拉的第一个选项是「使用空间默认模型」（`value=""`）。

| | 旧行为 | 新行为 |
| --- | --- | --- |
| 选「使用空间默认模型」 | 空串被 `if in.ModelConfigID != ""` 忽略 → **实际还是旧模型** | 解析成该空间的默认 chat 配置 → 与标签一致 |

旧行为下这个选项是个**假选项**：用户选了它，界面上显示「使用空间默认模型」，
实际用的还是之前绑定的那个模型。

新语义下 `model_config_id` 显式传空串会被解析为该空间的默认配置
（`models.DefaultConfig(ctx, workspaceID)`）。

---

## 4. 前端

**不需要改。** 前端本来就每次提交全部字段（`form.value` 直接 `JSON.stringify`），
与新的合并语义天然兼容：

- 表单里所有字段都有值 → 全部会被提交 → 全部会生效（与用户意图一致）
- `JSON.stringify` 自动省略 `undefined` 字段 → 对应「未传 = 不动」

`pnpm typecheck` 与 `pnpm build` 均通过。

---

## 5. 验证

### 5.1 后端单测（新增 7 条）

`internal/modules/bot/partial_update_test.go`：

| 用例 | 验证点 |
| --- | --- |
| `TestPartialUpdateDoesNotClearUnsetFields` | 只改 name，description / prompt / welcome / tags 全保留 |
| `TestExplicitEmptyStringClearsField` | 显式传空串确实清空这四个字段 |
| `TestEmptyUpdateIsNoOp` | 空 body 不报错、不改数据、不产生新版本 |
| `TestAvatarPartialUpdate` | avatar：未传不动、传 "" 清空 |
| `TestCreateRequiresName` | Create 不带 name 报错 |
| `TestUpdateWithoutNameKeepsName` | Update 不带 name = 不改名字（不是清空、不是报错） |
| `TestUpdateUnknownBotFails` | 不存在的 Bot 报错 |

**反向验证过**：把 `Update` 改回旧的直接赋值语义后，
`TestPartialUpdateDoesNotClearUnsetFields` 以
`description was cleared: ""` 失败。改回来后全绿。

### 5.2 接口实测（一次性库，端口 8903）

```
只传 description      → name/desc/prompt/welcome/tags 其余全保留 ✅
只传 system_prompt    → 其余全保留 ✅
description: ""       → 显式清空 ✅
system_prompt: ""     → 显式清空 ✅
null / 缺省           → 视为未传 ✅
空 body {}            → 无变化、不报错、不产生新版本 ✅
POST /bots {}         → 400「bot 名称必填」✅
```

### 5.3 线上库实测（真实数据，:8787）

```
更新前：技术分析专家 | prompt 65 字 | 代码审查、架构评估与技术方案选型 | 研发,架构
PUT {"name":"技术分析专家"}   ← 这条以前会清空一切
更新后：技术分析专家 | prompt 65 字 | 代码审查、架构评估与技术方案选型 | 研发,架构
```

**完全未变。** 且版本表没有产生多余记录（空改动不生成版本）。

### 5.4 回归

```
gofmt -l ./internal ./cmd ./pkg     干净
go build ./...                      通过
go vet ./...                        无告警
go test ./... -count=1              14 个包全绿
pnpm typecheck                      通过
pnpm build                          通过
```

改 `bot.Input` 的字段类型后，5 个测试文件里的构造需要跟着改
（`bot` / `chat` / `workspace` 三个包共 6 处）。

### 5.5 浏览器可视验证

browser 子代理（会话 `ed0600cb-c401-4528-8f15-24d5432c9dcc`）7 步全过：

| 步骤 | 结果 |
| --- | --- |
| 1. 记下基线（简介 / 提示词全文 / 标签） | ✅ |
| 2. 只改简介 → 保存 | toast「已保存」 |
| 3. 提示词逐字未变、标签未变、版本历史新增 v2「修改了 简介」 | ✅ |
| 4. 清空系统提示词 → 保存 | textarea 空、**简介未被连带清空**、新增 v3「修改了 系统提示词」 |
| 5. 恢复原文 → 保存 | 新增 v4「修改了 简介、系统提示词」 |
| 6. F5 刷新 | 三个字段均回到基线原值 |
| 7. 版本历史含 v4 摘要 | ✅ 两个字段被**分别**记为变更 |

验证产生的 4 条版本已清理，线上库恢复为 3 个 Bot 各一张 v1。

---

## 6. 遗留

- **其他模块也有同样的覆盖语义**：`conversation.Update`、`workspace.Update`
  也是「未传字段 = 清空」。本轮只改了 Bot（因为它有版本化兜底，且是实际出过事故的）。
  会话与空间的字段少、风险低，但同样的坑还在。
- **`PUT` 这个动词名现在有点误导**：语义上它更接近 PATCH。
  保留 `PUT` 是为了不破坏现有客户端；但按 REST 惯例，
  「部分更新」应该用 `PATCH`。下一轮可以考虑加 `PATCH /bots/:id` 作为别名。
- **`model_config_id` 传空串 = 用默认模型**，这是新引入的约定，
  与「传空串 = 清空」在其他字段上的含义不同。已在 API 契约里写明。
