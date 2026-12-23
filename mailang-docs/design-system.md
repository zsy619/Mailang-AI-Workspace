# 麦浪 AI Workspace · UI 设计规范（Modern Native）

## 1. 布局尺寸（强制）

| 项目 | 值 |
|---|---|
| 左侧导航栏展开 | 248px |
| 左侧导航栏折叠 | 64px |
| Logo 区高度 | 64px |
| 顶部 Header 高度 | 64px |
| 导航项高度 | 40px |
| 主内容最大宽度 | 960px（`max-width` + `margin:auto`） |
| 聊天消息列宽 | 820px |
| 聊天输入框宽 | 760px |
| 页面内边距 | 32px |
| 基础圆角 | 10px（另设 8 / 12 / 16） |

## 2. 颜色（CSS Variables，必须集中管理）

亮色：

| 变量 | 值 | 用途 |
|---|---|---|
| `--ml-bg` | `#FFFFFF` | 页面背景 |
| `--ml-surface` | `#FFFFFF` | 卡片 |
| `--ml-sidebar` | `#F8F8FA` | 侧边栏背景 |
| `--ml-hover` | `#F2F2F4` | hover |
| `--ml-active` | `#EDECF2` | 选中态 |
| `--ml-border` | `#EEEEF0` | 1px 边框 |
| `--ml-text` | `#202124` | 主文字 |
| `--ml-text-secondary` | `#85858F` | 次级文字 |
| `--ml-text-tertiary` | `#A9A9B2` | 三级文字 |
| `--ml-accent` | `#6E56CF` | 柔和紫强调色 |
| `--ml-accent-soft` | `#F1EEFC` | 强调色浅底 |

暗色：`--ml-bg #16161A`、`--ml-sidebar #1B1B20`、`--ml-hover #24242B`、`--ml-active #2C2C35`、`--ml-border #2A2A31`、`--ml-text #EDEDF0`、`--ml-text-secondary #9A9AA4`、`--ml-accent #8B7BEF`。

## 3. 字体 / 动效

字号由全局缩放 `--ml-font-scale` 统一控制，覆盖全部页面。默认档位下的令牌：

| 令牌 | 默认 | 用途 |
| --- | --- | --- |
| `--ml-fs-nav` | 13px | 侧栏导航项 |
| `--ml-fs-sidebar-title` | 13px | 侧栏联系人名、会话标题、用户名 |
| `--ml-fs-sidebar-meta` | 11px | 侧栏副标题、时间、分组标题、搜索框 |
| `--ml-fs-chat` | 15px | 对话正文、用户气泡、输入框 |
| `--ml-fs-chat-meta` | 12px | 对话元信息（模型名、Token、提示语） |

字号入口：**个人设置 → 外观 → 字号**，银行 App 式三档：

| 档位 | 缩放 | 说明 |
| --- | --- | --- |
| 大 | 1 | 默认 |
| 超大 | 1.2 | 更易阅读 |
| 特大 | 1.4 | 最大字号 |

行距入口：**个人设置 → 外观 → 行间距**，同样三档：

| 档位 | 缩放 | 说明 |
| --- | --- | --- |
| 标准 | 1 | 默认 |
| 宽松 | 1.4 | 更易阅读 |
| 很宽 | 1.85 | 最大行距 |

实现：`src/stores/app.ts` 写入 `--ml-font-scale` 与 `--ml-line-scale`，各页面字号、行高跟随；
持久化键 `mailang_font_mode` / `mailang_line_mode`（旧键 `mailang_font_sizes` / `mailang_font_scale` 会自动迁移）。

- 字体：`Inter, -apple-system, "PingFang SC", "Microsoft YaHei", sans-serif`
- 字号：正文 15px / 次级 13px / 标题 20–28px / 小标签 12px
- 行高：正文 1.75
- 动效：150–200ms `cubic-bezier(.2,.8,.2,1)`
- 阴影：`0 1px 2px rgba(16,16,20,.04)`，悬浮 `0 4px 16px rgba(16,16,20,.06)`。禁止重阴影与渐变。
- 图标：`lucide-vue-next`，默认 16–18px，`stroke-width: 1.75`

## 4. 左侧栏结构（自上而下）

1. Logo + 产品名「麦浪 AI Workspace」+ 折叠按钮
2. 主操作按钮「新建分析」（高对比度：深色底/白字，`--ml-text` 背景）
3. 导航：首页 / Bot / 空间（40px 行高，圆角 10px，选中 `--ml-active`）
4. 分组「联系人」：用户与 Bot 头像 + 在线小圆点
5. 分组「最近分析」：搜索框 + 最近会话列表，超出滚动
6. 底部：用户信息 + 设置入口

分组标题样式：12px / `--ml-text-tertiary` / `letter-spacing: .02em` / 上下 6px。

## 5. 页面清单

| 页面 | 路由 |
|---|---|
| 工作台 | `/home` |
| Bot 列表 | `/bots` |
| 创建 Bot | `/bots/create` |
| Bot 详情 | `/bots/:id` |
| 会话列表 | `/chats` |
| 会话详情 | `/chats/:id` |
| 空间 | `/spaces` |
| 空间详情 | `/spaces/:id` |
| 模型设置 | `/settings/models` |
| 个人设置 | `/settings/profile` |

## 6. 交互细则

- 输入框：`Enter` 发送、`Shift+Enter` 换行、生成中按钮变为「停止」
- 消息：Markdown 渲染 + 代码块高亮 + 一键复制 + Token 用量 + 重新生成
- **步骤导航**（对齐 DeepSeek）：对话区右侧边缘一列刻度，每个用户提问对应一个刻度；
  - 仅当提问数 > 2 时显示，垂直居中，不随内容滚动
  - 点击刻度平滑滚动到对应提问（`scroll-margin-top` 避免贴顶）
  - 当前阅读位置的刻度加宽加深，随滚动实时更新
  - hover 显示提问摘要气泡（序号 + 前 40 字）
  - 实现：`src/features/chat/components/TurnNavigator.vue` + `ChatView.vue` 中的锚点注册与 rAF 滚动追踪
- 流式：光标脉冲动画，禁止整页 loading 遮罩
- 空态：居中的轻量插画式图标 + 一句引导文案 + 主操作按钮
- 主题：跟随系统，可手动切换（亮/暗/跟随），持久化到 localStorage
