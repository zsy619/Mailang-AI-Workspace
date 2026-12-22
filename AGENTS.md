# 麦浪 AI Workspace · AGENTS.md

## 1. 项目定位

麦浪 AI Workspace（Mailang）是基于 Go + Vue 3 的**多 Bot、多模型、多 Agent AI 工作平台**，Modern Native 设计风格。
核心目标：多 Bot 管理、多模型接入、AI 流式对话、会话历史管理、Agent 执行引擎、Skills 扩展、工作空间管理。

## 2. 技术栈

- Frontend: Vue 3, TypeScript, Vite, Tailwind CSS 4, shadcn-vue 风格组件（Reka UI 底层）, Pinia, Vue Router, Lucide Vue Next, markdown-it, Shiki
- Backend: Go, CloudWeGo Hertz, Gorm, PostgreSQL（本地可用 SQLite）
- AI: OpenAI 兼容协议 / Anthropic / Gemini / Mock
- Communication: REST API + SSE
- Deployment: Docker Compose + Nginx

## 3. 架构要求

- 后端模块化单体：`identity, workspace, bot, conversation, message, model, gateway, agent, skill, knowledge`
- 前端 Feature-based：`src/features/{bot,chat,space,settings,home}`
- 模块之间通过明确接口交互，**不允许跨模块访问内部实现**
- 所有 AI 调用必须经过 `gateway`，任何 Bot 业务禁止直连供应商 SDK

## 4. UI 规范

- Modern Native：简洁、轻量、现代；左侧固定导航 + 中间主内容
- 支持导航栏折叠、明暗主题、系统主题跟随、响应式
- 统一圆角、间距、字体、图标；颜色只通过 CSS Variables 定义
- 不使用 Element Plus / Ant Design 作为主 UI 体系
- 严格参考 `mailang-docs/design-system.md`，不要擅自改变视觉方向

## 5. 数据规范

- 主键统一 UUID；所有业务表含 `created_at` / `updated_at`
- 所有业务数据必须带 `workspace_id` 隔离
- 消息采用 `Message + MessagePart` 结构，禁止只存单一 `content` 字段
- API Key 必须加密存储（AES-GCM），禁止明文入库、禁止硬编码
- 时间统一 UTC；DTO 与数据库 Model 分离

## 6. AI Gateway 规范

- 统一 `ChatRequest` / `StreamEvent` / `ModelCapabilities`
- Provider 能力注册：Streaming / Vision / ToolCalling / Reasoning / Embedding
- 不得假设所有模型能力相同
- SSE 事件类型固定：`run_started, message_start, content_delta, thinking_delta, usage, message_complete, error, done`

## 7. 开发规范

- 优先完成 P0，不提前开发复杂功能；禁止过度设计
- API 统一 `/api/v1`，统一响应包络与错误码（见 `mailang-docs/api-contract.md`）
- Handler 不写业务逻辑；Service 不依赖 HTTP Context；Repository 统一管理 Gorm 访问
- 不允许伪造接口返回成功
- 关键链路（Gateway / SSE）必须有测试

## 8. 命令

```bash
make dev-server     # 启动 Go 后端 (8787)
make dev-web        # 启动前端 (5173)
make build          # 构建前后端
make up             # Docker Compose 一键启动
make test           # 后端测试
```

## 9. P0 验收

打开平台 → 新建 Bot → Bot 出现在列表与侧栏 → 点击 Bot 建会话 → 发消息 → SSE 流式返回 → 消息入库 → 刷新后会话与历史完整恢复 → 可停止生成、可重新生成、可切换模型。
