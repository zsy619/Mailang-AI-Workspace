# A4 交付记录 · 人工审核（验收）

对应 [loopforge-integration-map.md] 的 A4。范围经过收敛：**做验收记录，不假装拦住了什么**。

---

## 先讲清楚「门禁」在麦浪意味着什么

LoopForge 的 Human gate 能拦住真实副作用（合并 PR、部署）。麦浪现在没有外部副作用：回答只是存在自己的库里。

所以如果做一个「生成前暂停等你批准」的开关，它是**假的**——回答已经流式输出给用户看过了。

真正有价值的、也是 LoopForge 那条核心原则的落点：**执行完成 ≠ 内容可用 ≠ 已被验收**。
于是实现的是**审核维度**：

| 维度 | 字段 | 含义 |
| --- | --- | --- |
| 生成状态 | `message.status` | 这次生成技术上成功还是失败 |
| 审核状态 | `message.review_status` | 人是否采纳了这份内容 |

两者**刻意分开**。混在一起会让报表失真（例如把「已采纳」当成「生成成功」）。

---

## 改动

### 数据（迁移 6）

| 表 | 新字段 |
| --- | --- |
| `ai_message` | `review_status`（none/pending/accepted/rejected）、`reviewed_at`、`reviewed_by` |
| `ai_bot` | `require_review` |

索引：`idx_msg_review (review_status, role)`。

### 后端

| 位置 | 内容 |
| --- | --- |
| `conversation/review.go`（新增） | `SetReview`、`ListPendingReviews`、`CountPendingReviews` |
| `conversation/service.go` | `MarkPendingReview`；DTO 增加 `review_status` / `reviewed_at` |
| `chat/service.go` | Bot 开启 `require_review` 时把新回答标记为 pending |
| `bot/service.go` | DTO / Input / 创建 / 更新 都支持 `require_review` |
| 接口 | `POST /messages/:id/review`、`GET /reviews/pending` |

### 前端

| 位置 | 内容 |
| --- | --- |
| `ChatMessage.vue` | 「待审核」徽标 + 采纳/驳回按钮；已采纳/已驳回显示状态 |
| `ReviewInboxDialog.vue`（新增） | 待审核收件箱：摘要、跳原文、就地采纳/驳回 |
| `ChatListView.vue` | 「待审核」入口 + 数量角标 |
| `BotForm.vue` | 「生成后需人工确认」开关 |

---

## 校验规则（都有测试）

| 规则 | 理由 |
| --- | --- |
| 只接受 `accepted` / `rejected` | 不允许把状态改回 pending 或写入任意值 |
| 只有 assistant 消息可审核 | 用户消息不该进入验收流程 |
| `streaming` / `pending` / `failed` 不可审核 | 还没产出的东西谈不上采纳 |
| `cancelled` 可审核 | 内容确实部分产出，人可以决定是否接受 |
| 收件箱只含本空间、未删除会话 | 与软删除联动：会话进回收站后，其待审核项自动消失 |

收件箱摘要把 markdown 去掉（复用 `PlainPreview`），避免出现 `**结论**` 这种裸记号。

---

## 界面文案的分寸

弹窗底部写明：**「采纳与驳回是验收记录，不改变回答的生成状态，也不会删除内容。」**

这句话是刻意加的。否则用户会以为「驳回」等于删除或阻止，而实际它只是记录判断。宁可少一点威慑感，也不要让人误解权限边界。

---

## 验证

### 单测（新增 8 条，`review_test.go`）

| 用例 | 断言 |
| --- | --- |
| `TestSetReviewRecordsAcceptance` | 记录状态/时间/验收人；**生成状态不被改动** |
| `TestSetReviewRejectsInvalidStatus` | 空、approved、pending、done 等全部拒绝 |
| `TestSetReviewRejectsUserMessage` | 用户消息不可审核 |
| `TestSetReviewRejectsUnfinished` | streaming / pending / failed 全部拒绝 |
| `TestSetReviewAllowsCancelled` | 已停止的回答可以验收 |
| `TestSetReviewUnknownMessage` | 未知 id 报错 |
| `TestListPendingReviewsScopeAndExcerpt` | 跨空间隔离、已审核不出现、摘要为纯文本、**会话删除后自动移出收件箱** |
| `TestCountPendingReviews` | 数量正确且按空间隔离 |

### 端到端（真实 HTTP）

```text
1) Bot 打开 require_review → true
2) 发消息 → user: review=none，assistant: status=completed / review=pending
3) 收件箱 count=1，摘要「收到你的问题 审核流程验证 …」
4) 采纳 → review=accepted，status 仍是 completed（两个维度没串）
5) 收件箱 count=0
6) status=approved → 40001「review status 只能是 accepted 或 rejected」
```

### 全量

```bash
cd mailang-server && go vet ./... && go test ./...   # 10 个包全绿
cd mailang-web && pnpm typecheck && pnpm build       # 通过
```

迁移已到版本 6。产物含「待审核」「采纳」「驳回」「生成后需人工确认」文案。

---

## 我在验证中弄脏又恢复的数据

为了让审核开关生效，我用 `PUT /bots/:id` 更新了「技术分析专家」，**误把 system_prompt 覆盖成占位文本**。

已按 `seed.go` 的原文恢复，并把 `require_review` 改回 false：

```text
已恢复 | require_review: False
prompt: 你是一位有 15 年经验的资深软件架构师。回答时先给结论，再给依据；优先指出风险 …
```

验证用会话「审核验证」已软删后彻底删除。当前：3 条种子会话、回收站为空、3 个在用 Bot。

另注：库里有 3 个**已软删**的测试 Bot（临时删除测试、冒烟临时 Bot ×2），是早前测试留下的，未在界面上显示。我没有删它们——这次不替你决定什么该消失。

---

## 未做

- 审核通过后触发后续动作（例如发布、导出）：没有可靠的外部出口，先不接
- 审核历史/多轮验收（谁改了主意）：需要事件表
- 驳回原因输入：目前只有二值判断
- 浏览器可视确认：子代理配额仍未恢复，本轮为 API + 构建核验
