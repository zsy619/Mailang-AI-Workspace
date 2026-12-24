# B2 交付记录 · 可执行 Skill

把 `ai_skill` 从「只有名字的目录」变成「能影响模型行为的单元」。

---

## 「可执行」的边界先讲清

| kind | 做什么 | 为什么这个范围 |
| --- | --- | --- |
| `prompt` | 指令注入系统提示词 | 安全、可测、无副作用 |
| `tool` | 把只读工具暴露给 Bot（用于收窄工具集） | 复用 B1 的工具，不新增执行面 |
| ~~`script`~~ | **不做** | 执行脚本需要沙箱与白名单，是独立的安全工程 |

在没有沙箱时给模型「跑命令」的能力，等于把宿主机交出去。宁可少一个能力，也不要一个看起来很强、实则危险的开关。**所以这里没有「执行脚本」这种假能力。**

---

## 改动

### 数据（迁移 9）

| 表 | 变化 |
| --- | --- |
| `ai_skill` | 新增 `kind`（prompt/tool）、`instruction`（注入文本）、`tool_name` |
| `ai_bot_skill`（新增） | Bot ↔ Skill 绑定，含 `enabled` |

`EnsureSeedInstructions` 在启动时给内置 6 个 Skill 补指令，**只填空值**——用户改过的不覆盖。老库升级后这些 Skill 立刻「有内容」，而不是空壳。

### 后端

| 位置 | 内容 |
| --- | --- |
| `skill/skill.go` | `KindPrompt`/`KindTool`、`PromptInstructions()`、`ToolNames()`、`BoundToBot()`、`SetBotSkills()` |
| `chat/service.go` | 系统提示词追加「【已启用 Skill】」段落；绑定了 tool 型 Skill 时**收窄工具集** |
| 接口 | `GET /skills`（含 kind/instruction）、`GET|PUT /bots/:id/skills` |

### 工具集收窄的两种模式

- **绑定了 tool 型 Skill** → 只暴露这些工具（更可控）
- **没绑定** → 提供全部只读工具（保持 B1 原行为）

这样两种用法都成立：想让 Bot 只查会话，就绑一个 `search_conversations`；想放开全部，就什么都不绑。

---

## 验证

### 单测（新增 12 条）

| 文件 | 覆盖 |
| --- | --- |
| `skill/skill_test.go`（8 条） | 只有 prompt 型进提示词；空指令跳过；tool 型不进提示词；绑定去重与覆盖；未知 Skill 拒绝；**只返回启用中的**；补种子指令不覆盖用户修改；未知 kind 归一化 |
| `chat/skills_prompt_test.go`（4 条） | **绑定的 prompt 指令真的出现在系统提示词里**（并保留原提示词）；未绑定时不出现空标题；tool 型 Skill 把工具集收窄到 1 个；未绑定时仍是全部 4 个 |

其中最关键的是第一个：它用一个会记录 `req.SystemPrompt` 的假 provider，直接断言注入内容——否则只能证明「流程跑通」，证明不了「内容真的进去了」。

### 端到端

```text
GET /skills → 6 个 Skill，kind=prompt，指令长度 34–50 字
PUT /bots/:id/skills → 绑定 2 个成功
对话 → parts: thinking(14) + text(494)，status=completed（无异常）
清理后解绑
```

### 全量

```bash
cd mailang-server && go vet ./... && go test ./... -count=1   # 14 个包全绿
```

---

## 两个我修掉的测试陷阱

**① 复用同一个结构体连续 `First`**

```go
var got Skill
db.First(&got, "id = ?", empty.ID)
db.First(&got, "id = ?", edited.ID)   // ← 又把第一条查回来了
```

Gorm 会把已存在的主键也当查询条件，第二次查询返回的仍是第一条，导致断言假失败。函数本身是对的（调试时打印确认过）。改成每次用新变量。

**② chat 的测试库没有 skill 表**

新测试直接创建 Skill 时报 `no such table: ai_skill`。生产由迁移 9 建表，测试库需要就地 `AutoMigrate`。

---

## 仍未做

- **没有 `kind=script`**（见上）
- Skill 的 UI 编辑（新增/改指令/绑定）：接口已就绪，前端只有展示
- Skill 市场 / 导入导出
- 工具型 Skill 目前只能引用内置 4 个只读工具，不能自定义
