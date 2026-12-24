# 用能力位拦不支持的模型 · 交付说明

- **日期**：2026-12-24
- **对应缺口**：`gap-review-2026-12-24.md` 里「`vision` 能力位只被解析、不被使用」
- **状态**：✅ 已交付并验证

---

## 一、要解决什么

`ai_model.capabilities` 里的 `vision` 标志位从项目初期就存在，
但**只被解析、从不参与判断**。

后果：用户给一个纯文本模型（比如 DeepSeek R1）发图片时——

1. 图片照常上传（几百 KB 的流量 + 一次缩放）
2. 图片照常存进消息
3. 图片照常编码成 base64 塞进请求
4. 供应商返回类似 `image_url is not supported by this model` 的**英文**错误
5. 用户看到一句莫名其妙的话，而且已经等了上传时间

**一个已知的能力位没被用上，等于把「我们知道自己不支持」变成了「让供应商告诉我们」。**

---

## 二、设计

### 2.1 在开流之前拦，不在流里拦

校验放在 `chat.Check`（SSE 开流前的预检）与 `chat.Stream`（服务层兜底）两处：

| 位置 | 作用 |
| --- | --- |
| `Check` | HTTP 层还能返回正常的 JSON 400，不是一段 SSE 里的 `error` 事件 |
| `Stream` | `NonStream` 等路径也会走这里，不能只靠上层 |

**为什么必须在开流前**：SSE 一旦开始，状态码已经发出去了，
只能发 `event: error`。前端处理这条路径比处理一个 400 麻烦得多，
而且用户已经看到「正在生成」的动画了。

### 2.2 只拦「带图的请求」

```go
if len(attachmentIDs) == 0 {
    return nil
}
```

纯文字对话照常能用纯文本模型——**这是最重要的一条回归柱**。

### 2.3 用能力位，不用「试了再说」

前端也判断，而不是等后端 400：

- 后端 400 是**兜底**（防绕过、防前端漏判）
- 前端禁用按钮是**主路径**（让用户在传图之前就知道不行）

用后端单独的校验做「唯一防线」的体验很差：用户传了 5MB 的图、
等了几秒上传、然后被告知「这个模型不能读图」。

### 2.4 错误文案要能指导下一步

```
模型「Qwen Plus（DashScope）」不支持读图。请换一个支持视觉的模型
（模型设置里带「视觉」标记的那些），或去掉图片后再发送。
```

三个要素：**哪个模型**、**为什么不行**、**怎么办**（两条出路都给了）。

模型名为空时退回 `model_code`，避免出现「模型「」不支持」这种空引号。

---

## 三、一个必须一起改的地方：演示模型要标上 vision

加上校验之后立刻出现一个问题：

**种子数据里演示模型（`mailang-demo`）的 capabilities 只有 `streaming`。**

于是「开箱即用 → 建会话 → 发图 → 看演示模型回应」这条路被堵死了——
而这正是演示模型存在的全部意义（在不配 API Key 的情况下验证链路）。

而 mock provider **确实**会回应「[收到 N 张图片]」，它真的"看到"了图片。
所以给它标 `vision` 是**诚实的**，不是为了让测试通过而放宽校验。

两处都改了：

| 位置 | 改动 |
| --- | --- |
| `seed.go` | 全新库：演示模型 capabilities → `streaming,vision` |
| 迁移 15 | 已有库：`UPDATE ai_model SET capabilities='streaming,vision' WHERE model_code='mailang-demo' AND capabilities='streaming'` |

迁移的 WHERE 条件限得很死：**只改那一个模型、只在它还是原值时改**，
不碰用户自己配的模型。

> 顺带发现：迁移执行是**按列表顺序**，不是按版本号排序。
> 我第一版把 15 插在 14 前面，虽然没有实际危害（两者互不依赖），
> 但会让「已应用版本的顺序」看起来很奇怪。已调整成 14 → 15。

---

## 四、改动清单

| 文件 | 改动 |
| --- | --- |
| `internal/modules/chat/check.go` | 新增 `requireVision`；`Check` 里调用 |
| `internal/modules/chat/service.go` | `Stream` 里也调用（兜底） |
| `internal/modules/chat/vision_test.go` | **新增**：4 条测试 |
| `internal/platform/database/seed.go` | 演示模型 capabilities 加 vision |
| `internal/platform/database/migrations.go` | **迁移 15 `demo_model_vision`** |
| `mailang-web/src/features/chat/ChatView.vue` | `currentModelSupportsVision` 计算属性，传给 ChatInput |
| `mailang-web/src/features/chat/components/ChatInput.vue` | `visionEnabled` prop；禁用按钮 + 说明性 title |

---

## 五、验证

### 5.1 单元测试（4 条）

| 测试 | 覆盖 |
| --- | --- |
| `TestRequireVisionAllowsTextOnly` | **不带图 → 纯文本模型照常可用**（最重要的回归柱） |
| `TestRequireVisionRejectsImageWithTextModel` | 带图 + 无 vision → 400，错误里含模型名与「图片/读图」 |
| `TestRequireVisionAllowsImageWithVisionModel` | 带图 + 有 vision → 通过 |
| `TestRequireVisionFallsBackToModelCode` | 模型名为空 → 退回 model_code，不出现空引号 |

### 5.2 反向验证

去掉 `requireVision` 的校验 → 两条测试 FAIL：

```
--- FAIL: TestRequireVisionRejectsImageWithTextModel
    expected 400, got <nil>
--- FAIL: TestRequireVisionFallsBackToModelCode
    expected error
```

而 `TestRequireVisionAllowsTextOnly` 仍然通过——
这说明反向验证改的是「拦截逻辑」，没有误伤「放行逻辑」。

### 5.3 端到端（三种情况）

| 情况 | 结果 |
| --- | --- |
| **A. 无视觉模型（qwen-plus）+ 图片** | **HTTP 400**，`模型「Qwen Plus（DashScope）」不支持读图。请换一个支持视觉的模型…或去掉图片后再发送。` |
| **B. 无视觉模型 + 纯文字** | **放行**，正常开流（`event:run_started`） |
| **C. 演示模型（已标 vision）+ 图片** | **放行**，消息 parts 里有 `('user','image',...)`，助手回复含「[收到 1 张图片]」 |

> 测 C 时我一开始用了一个已有会话，结果被拦下了——因为测 B 时
> 那个会话的模型已被改成 qwen-plus。**这不是 bug**，而是
> `pickChatConfigID(in.ModelConfigID, conv.ModelConfigID, bot.ModelConfigID)`
> 的正常级联。换新会话后 C 通过。

### 5.4 迁移

```
schema 版本：15
mailang-demo        → streaming,vision   ← 迁移 15 生效
gpt-4o              → streaming,vision,tool_calling  ← 本来就对，未受影响
deepseek-reasoner    → streaming,reasoning  ← 未受影响（正确）
```

### 5.5 回归

- `gofmt -l .` → 空
- `go vet ./...` → 无输出
- `go test ./... -count=1` → 17 个包全绿
- `pnpm typecheck` / `pnpm build` → 干净
- 生产库恢复原状（会话 3、配置 4、附件 0）

---

## 六、诚实说明与已知边界

### 已验证

- 4 条单测 + 反向验证
- 端到端三种情况（拦 / 放行文字 / 放行带图）
- 迁移 15 在真实库上生效，且没误伤其它模型
- **前端禁用按钮的浏览器实测**（三态往返）
- 全量回归

### 未验证 / 已知边界

1. ~~**前端「禁用按钮」只做了代码与构建验证，没有浏览器实测**~~ ✅ **已补**。
   浏览器实测三态往返，全部通过：

   | 场景 | 观察 |
   | --- | --- |
   | 麦浪演示模型（有 vision） | `disabled` 未设置，可点击成功，title「添加图片」 |
   | Qwen Plus（无 vision） | **真 `disabled`**（点击被拒 `element is disabled`，不是视觉假禁用），title 正是那句完整提示 |
   | 切回演示模型 | 恢复可点，title 回到「添加图片」 |

   顺带确认：模型选择器里只出现「对话」分类的配置，图像/视频模型不出现（符合预期）。
   视觉上 `disabled:opacity-35` + `text-dim` 在浅色主题下辨识度足够；
   **深色主题的对比度没专程看过**（有设计令牌兜底，但没实测）。

2. **能力位是「模型级」的，不是「配置级」的**。
   同一个模型（比如 `gpt-4o`）在不同配置里能力相同——这是对的。
   但如果某个供应商给的模型实际能力与登记的 `capabilities` 不符，
   我们只会照 `capabilities` 判断。**用户要自己保证登记的准确**。
   而 UI 里**没有编辑 capabilities 的入口**——要改只能改库。

3. **只拦了 vision，没拦 tool_calling**。
   给不支持工具的模型开「允许工具调用」会怎样？现在不会报错，
   会静默降级（模型收不到 tools 就只是普通回答）。
   这比 vision 温和，但同样值得统一处理——下一轮可以做。

4. **错误文案是硬编码中文**。项目还没有 i18n（盘点里的 G-10），
   跟前端其它文案一致。要做 i18n 时这里也要一起迁。

5. **PostgreSQL 未测**（本轮只用了 SQLite）。

6. **没考虑「模型支持视觉但供应商限制图片尺寸」**的情况。
   我们按 1568px 缩放，但不知道每个供应商的实际上限。
   撞上了还是供应商报错。

---

## 七、相关文档

- `gap-review-2026-12-24.md` —— 本轮交付的来源
- `attachment-vision-delivery.md` —— 附件功能（边界 6 就是本条）
- `image-resize-delivery.md` —— 缩放（决定了我们送多大的图）
- `api-contract.md` —— 第 8.5.3 节「带图片对话」
- `database.md` —— 迁移 15
