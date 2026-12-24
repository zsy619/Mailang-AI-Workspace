package database

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	botmod "github.com/mailang/mailang-server/internal/modules/bot"
	convmod "github.com/mailang/mailang-server/internal/modules/conversation"
	idmod "github.com/mailang/mailang-server/internal/modules/identity"
	modelmod "github.com/mailang/mailang-server/internal/modules/models"
	skillmod "github.com/mailang/mailang-server/internal/modules/skill"
	wsmod "github.com/mailang/mailang-server/internal/modules/workspace"
)

// Deterministic IDs keep seeds idempotent and make the demo data referencable.
const (
	MockProviderID      = "00000000-0000-4000-8000-000000000001"
	OpenAIProviderID    = "00000000-0000-4000-8000-000000000002"
	DeepSeekProviderID  = "00000000-0000-4000-8000-000000000003"
	AnthropicProviderID = "00000000-0000-4000-8000-000000000004"

	MockModelID      = "00000000-0000-4000-8000-000000000101"
	GPT4oMiniModelID = "00000000-0000-4000-8000-000000000102"
	GPT4oModelID     = "00000000-0000-4000-8000-000000000103"
	DeepSeekChatID   = "00000000-0000-4000-8000-000000000104"
	DeepSeekReasonID = "00000000-0000-4000-8000-000000000105"
	ClaudeSonnetID   = "00000000-0000-4000-8000-000000000106"
	ClaudeHaikuID    = "00000000-0000-4000-8000-000000000107"
	MockImageModelID = "00000000-0000-4000-8000-000000000108"
	MockVideoModelID = "00000000-0000-4000-8000-000000000109"
	DallE3ModelID    = "00000000-0000-4000-8000-000000000110"

	DefaultConfigID      = "00000000-0000-4000-8000-000000000201"
	DefaultImageConfigID = "00000000-0000-4000-8000-000000000202"
	DefaultVideoConfigID = "00000000-0000-4000-8000-000000000203"
	DefaultUserID        = "00000000-0000-4000-8000-000000005001"
	DefaultWSID          = "00000000-0000-4000-8000-000000004001"
)

// Seed writes demo data on first boot only. It must never overwrite user edits.
func Seed(db *gorm.DB) error {
	var userCount int64
	if err := db.Model(&idmod.User{}).Count(&userCount).Error; err != nil {
		return err
	}
	if userCount > 0 {
		return nil
	}

	return db.Transaction(func(tx *gorm.DB) error {
		now := time.Now().UTC()

		user := &idmod.User{
			ID:        DefaultUserID,
			Username:  "mailang",
			Nickname:  "麦浪用户",
			Email:     "hello@mailang.ai",
			Avatar:    "麦",
			Locale:    "zh-CN",
			CreatedAt: now,
			UpdatedAt: now,
		}
		ws := &wsmod.Workspace{
			ID:          DefaultWSID,
			Name:        "我的空间",
			Description: "个人工作空间",
			OwnerID:     DefaultUserID,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		member := &wsmod.Member{
			ID:          uuid.NewString(),
			WorkspaceID: DefaultWSID,
			UserID:      DefaultUserID,
			Role:        "owner",
		}
		if err := tx.Create(user).Error; err != nil {
			return err
		}
		if err := tx.Create(ws).Error; err != nil {
			return err
		}
		if err := tx.Create(member).Error; err != nil {
			return err
		}

		providers := []modelmod.Provider{
			{ID: MockProviderID, Name: "麦浪演示", Protocol: "mock", BaseURL: "", Description: "本地生成，无需 API Key，用于体验完整链路", Builtin: true},
			{ID: OpenAIProviderID, Name: "OpenAI 兼容", Protocol: "openai", BaseURL: "https://api.openai.com/v1", Description: "同时适用于 DeepSeek、Moonshot、vLLM、Ollama 等兼容协议服务", Builtin: true},
			{ID: DeepSeekProviderID, Name: "DeepSeek", Protocol: "openai", BaseURL: "https://api.deepseek.com/v1", Description: "深度求索，兼容 OpenAI 协议", Builtin: true},
			{ID: AnthropicProviderID, Name: "Anthropic", Protocol: "anthropic", BaseURL: "https://api.anthropic.com", Description: "Claude 系列模型", Builtin: true},
		}
		for i := range providers {
			providers[i].CreatedAt = now
			providers[i].UpdatedAt = now
			if err := tx.Create(&providers[i]).Error; err != nil {
				return err
			}
		}

		models := []modelmod.Model{
			// 演示模型标上 vision：mock provider 确实会「看到」图片并回应
			// （回复里写「[收到 N 张图片]」）。不标的话，开箱即用的演示
			// 无法验证图片链路——而验证链路正是演示模型存在的意义。
			{ID: MockModelID, ProviderID: MockProviderID, ModelCode: "mailang-demo", DisplayName: "麦浪演示模型", ContextWindow: 32768, Category: modelmod.CategoryChat, Capabilities: "streaming,vision", PriceInput: 0, PriceOutput: 0},
			{ID: GPT4oMiniModelID, ProviderID: OpenAIProviderID, ModelCode: "gpt-4o-mini", DisplayName: "GPT-4o mini", ContextWindow: 128000, Category: modelmod.CategoryChat, Capabilities: "streaming,vision,tool_calling", PriceInput: 1.1, PriceOutput: 4.3},
			{ID: GPT4oModelID, ProviderID: OpenAIProviderID, ModelCode: "gpt-4o", DisplayName: "GPT-4o", ContextWindow: 128000, Category: modelmod.CategoryChat, Capabilities: "streaming,vision,tool_calling", PriceInput: 18.0, PriceOutput: 72.0},
			{ID: DeepSeekChatID, ProviderID: DeepSeekProviderID, ModelCode: "deepseek-chat", DisplayName: "DeepSeek V3.2", ContextWindow: 128000, Category: modelmod.CategoryChat, Capabilities: "streaming,tool_calling", PriceInput: 2.0, PriceOutput: 8.0},
			{ID: DeepSeekReasonID, ProviderID: DeepSeekProviderID, ModelCode: "deepseek-reasoner", DisplayName: "DeepSeek R1", ContextWindow: 128000, Category: modelmod.CategoryChat, Capabilities: "streaming,reasoning", PriceInput: 4.0, PriceOutput: 16.0},
			{ID: ClaudeSonnetID, ProviderID: AnthropicProviderID, ModelCode: "claude-sonnet-4-5", DisplayName: "Claude Sonnet 4.5", ContextWindow: 200000, Category: modelmod.CategoryChat, Capabilities: "streaming,vision,tool_calling,reasoning", PriceInput: 21.5, PriceOutput: 108.0},
			{ID: ClaudeHaikuID, ProviderID: AnthropicProviderID, ModelCode: "claude-haiku-4-5", DisplayName: "Claude Haiku 4.5", ContextWindow: 200000, Category: modelmod.CategoryChat, Capabilities: "streaming,vision", PriceInput: 7.2, PriceOutput: 36.0},
			{ID: MockImageModelID, ProviderID: MockProviderID, ModelCode: "mailang-demo-image", DisplayName: "麦浪演示图像", ContextWindow: 0, Category: modelmod.CategoryImage, Capabilities: ""},
			{ID: MockVideoModelID, ProviderID: MockProviderID, ModelCode: "mailang-demo-video", DisplayName: "麦浪演示视频", ContextWindow: 0, Category: modelmod.CategoryVideo, Capabilities: ""},
			{ID: DallE3ModelID, ProviderID: OpenAIProviderID, ModelCode: "dall-e-3", DisplayName: "DALL·E 3", ContextWindow: 0, Category: modelmod.CategoryImage, Capabilities: ""},
		}
		for i := range models {
			models[i].CreatedAt = now
			models[i].UpdatedAt = now
			if err := tx.Create(&models[i]).Error; err != nil {
				return err
			}
		}

		cfg := &modelmod.ModelConfig{
			ID:          DefaultConfigID,
			WorkspaceID: DefaultWSID,
			ProviderID:  MockProviderID,
			ModelID:     MockModelID,
			ModelCode:   "mailang-demo",
			DisplayName: "麦浪演示模型",
			Category:    modelmod.CategoryChat,
			BaseURL:     "",
			Temperature: 0.7,
			MaxTokens:   4096,
			IsDefault:   true,
			Enabled:     true,
			CreatedAt:   now,
			UpdatedAt:   now,
		}
		if err := tx.Create(cfg).Error; err != nil {
			return err
		}
		mediaCfgs := []modelmod.ModelConfig{
			{ID: DefaultImageConfigID, WorkspaceID: DefaultWSID, ProviderID: MockProviderID, ModelID: MockImageModelID, ModelCode: "mailang-demo-image", DisplayName: "麦浪演示图像", Category: modelmod.CategoryImage, IsDefault: true, Enabled: true, CreatedAt: now, UpdatedAt: now},
			{ID: DefaultVideoConfigID, WorkspaceID: DefaultWSID, ProviderID: MockProviderID, ModelID: MockVideoModelID, ModelCode: "mailang-demo-video", DisplayName: "麦浪演示视频", Category: modelmod.CategoryVideo, IsDefault: true, Enabled: true, CreatedAt: now, UpdatedAt: now},
		}
		for i := range mediaCfgs {
			if err := tx.Create(&mediaCfgs[i]).Error; err != nil {
				return err
			}
		}

		bots := []botmod.Bot{
			{
				ID:                 "00000000-0000-4000-8000-000000003001",
				WorkspaceID:        DefaultWSID,
				Name:               "技术分析专家",
				Avatar:             "🧠",
				Description:        "代码审查、架构评估与技术方案选型",
				SystemPrompt:       "你是一位有 15 年经验的资深软件架构师。回答时先给结论，再给依据；优先指出风险与取舍，避免空泛套话。涉及代码时给出可运行的示例。",
				ModelConfigID:      DefaultConfigID,
				ImageModelConfigID: DefaultImageConfigID,
				VideoModelConfigID: DefaultVideoConfigID,
				Temperature:        0.4,
				MaxTokens:          4096,
				WelcomeMessage:     "你好，我是技术分析专家。把代码、架构图或技术方案发给我，我会先给结论再讲原因。",
				Tags:               "研发,架构",
			},
			{
				ID:                 "00000000-0000-4000-8000-000000003002",
				WorkspaceID:        DefaultWSID,
				Name:               "产品策略顾问",
				Avatar:             "🧭",
				Description:        "需求拆解、竞品分析与增长策略",
				SystemPrompt:       "你是一位 SaaS 产品策略顾问。擅长把模糊需求拆成可验证的假设，用结构化框架输出结论，并明确给出下一步最小验证动作。",
				ModelConfigID:      DefaultConfigID,
				ImageModelConfigID: DefaultImageConfigID,
				VideoModelConfigID: DefaultVideoConfigID,
				Temperature:        0.7,
				MaxTokens:          4096,
				WelcomeMessage:     "说说你的产品目标或遇到的瓶颈，我会帮你拆成可验证的假设。",
				Tags:               "产品,策略",
			},
			{
				ID:                 "00000000-0000-4000-8000-000000003003",
				WorkspaceID:        DefaultWSID,
				Name:               "文案润色师",
				Avatar:             "✍️",
				Description:        "中文表达优化、语气统一与结构重写",
				SystemPrompt:       "你是一位中文文案编辑。保留作者原意与事实，删除冗余表达，统一语气，输出可直接使用的版本，并简要说明修改理由。",
				ModelConfigID:      DefaultConfigID,
				ImageModelConfigID: DefaultImageConfigID,
				VideoModelConfigID: DefaultVideoConfigID,
				Temperature:        0.8,
				MaxTokens:          4096,
				WelcomeMessage:     "把需要润色的文案发给我，我会给出改写版本和修改说明。",
				Tags:               "写作,品牌",
			},
		}
		for i := range bots {
			bots[i].CreatedAt = now.Add(-time.Duration(i) * time.Minute)
			bots[i].UpdatedAt = now.Add(-time.Duration(i) * time.Minute)
			if err := tx.Create(&bots[i]).Error; err != nil {
				return err
			}
			// 种子 Bot 也要有 v1 快照。
			//
			// 迁移 11 的回填跑在 Seed 之前（那时种子 Bot 还不存在），
			// 所以这里必须自己拍一张。否则全新库的用户看到的是
			// 「3 个 Bot，但一个版本都没有」。
			if err := seedBotRevision(tx, &bots[i]); err != nil {
				return err
			}
		}

		skills := []skillmod.Skill{
			{Name: "代码分析", Description: "静态审查代码质量与潜在缺陷", Icon: "code", Category: "研发"},
			{Name: "架构评审", Description: "评估模块边界、依赖方向与可扩展性", Icon: "layers", Category: "研发"},
			{Name: "竞品调研", Description: "汇总竞品功能与定价策略", Icon: "search", Category: "产品"},
			{Name: "需求拆解", Description: "把模糊需求拆成可执行任务", Icon: "list", Category: "产品"},
			{Name: "文案润色", Description: "统一语气并删除冗余表达", Icon: "pen", Category: "写作"},
			{Name: "翻译校对", Description: "中英互译并保持术语一致", Icon: "languages", Category: "写作"},
		}
		for i := range skills {
			skills[i].ID = uuid.NewString()
			skills[i].Enabled = true
			skills[i].WorkspaceID = DefaultWSID
			skills[i].Builtin = true
		}
		if err := tx.Create(&skills).Error; err != nil {
			return err
		}

		return seedDemoConversations(tx, now)
	})
}

func seedDemoConversations(tx *gorm.DB, now time.Time) error {
	demos := []struct {
		title    string
		botID    string
		agoHours int
		msgs     []seedMsgAlias
	}{
		{
			title:    "评估 Go Hertz 模块拆分方案",
			botID:    "00000000-0000-4000-8000-000000003001",
			agoHours: 3,
			msgs: []seedMsgAlias{
				{"user", "我们准备用 Go Hertz 做一个多 Bot 平台，现在纠结是按 handler/service/model 三层分，还是按领域模块分。你怎么看？", 0},
				{"assistant", "**结论：按领域模块分，而不是按技术层分。**\n\n三层的最大问题是：`service/` 目录里会同时躺着 Bot、会话、计费三种完全无关的逻辑，模块边界只存在于文件命名里，一旦有人跨模块直接调用 repository，你就再也说不清依赖方向了。\n\n建议结构：\n\n- `modules/bot`：Bot 配置与版本\n- `modules/conversation`：会话与消息\n- `modules/gateway`：所有模型调用\n\n两条硬规则：\n\n1. 模块之间只通过 Service 接口或领域事件交互。\n2. `gateway` 与 `bot` 必须解耦：换模型不应该改动 Bot 业务代码。\n\n```go\ntype Provider interface {\n    ChatStream(ctx context.Context, req *ChatRequest) (<-chan StreamEvent, error)\n}\n```\n\n这样后期把 gateway 拆成独立服务时，只是换一下实现，调用方零改动。", 412},
			},
		},
		{
			title:    "Q1 内容策略复盘",
			botID:    "00000000-0000-4000-8000-000000003002",
			agoHours: 26,
			msgs: []seedMsgAlias{
				{"user", "Q1 做了 40 篇内容，线索量没涨。下周要跟老板汇报，帮我理一个复盘框架。", 0},
				{"assistant", "先用「假设—证据—动作」三段式，避免汇报变成流水账。\n\n**1. 现象**\n线索持平，但内容量翻倍 → 单篇产出效率下降约 50%。\n\n**2. 三个待验证假设**\n\n| 假设 | 证据 | 最小验证动作 |\n| --- | --- | --- |\n| 选题偏离决策场景 | 阅读高但转化低 | 抽 10 篇看搜索词意图 |\n| 缺少转化路径 | 页面停留正常、留资极少 | 补一个 CTA A/B 测试 |\n| 分发渠道单一 | 80% 流量来自站内 | 试点 2 个外部渠道 |\n\n**3. 建议汇报口径**\n不要承诺「下季度线索翻倍」，改成「用 4 周验证 3 个假设，跑通后再放量」。", 356},
			},
		},
		{
			title:    "润色这段产品文案",
			botID:    "00000000-0000-4000-8000-000000003003",
			agoHours: 50,
			msgs: []seedMsgAlias{
				{"user", "原文：我们致力于通过先进的AI技术，为用户提供高效、便捷、智能的一站式工作平台体验。", 0},
				{"assistant", "**改写**\n\n> 一个工作台，接管你所有的 AI 任务。\n\n**修改理由**\n\n- 「致力于」「先进的」「一站式」都是无信息量的修饰词，删掉不损失含义。\n- 读者关心的是「能做什么」，不是「我们致力于什么」，所以主语从「我们」换成「你」。\n- 结论前置，句子从 43 字压到 16 字，便于记忆与转述。", 168},
			},
		},
	}

	for i, d := range demos {
		convID := fmt.Sprintf("00000000-0000-4000-8000-0000000060%02d", i+1)
		base := now.Add(-time.Duration(d.agoHours) * time.Hour)
		conv := &convmod.Conversation{
			ID:                 convID,
			WorkspaceID:        DefaultWSID,
			BotID:              d.botID,
			UserID:             DefaultUserID,
			Title:              d.title,
			LastMessagePreview: convmod.PlainPreview(lastOf(d.msgs).content, 80),
			LastMessageAt:      base.Add(time.Minute),
			CreatedAt:          base,
			UpdatedAt:          base.Add(time.Minute),
		}
		if err := tx.Create(conv).Error; err != nil {
			return err
		}
		for j, m := range d.msgs {
			at := base.Add(time.Duration(j) * 30 * time.Second)
			msg := &convmod.Message{
				ID:             fmt.Sprintf("%s-%02d", convID, j+1),
				ConversationID: convID,
				Role:           m.role,
				Status:         "completed",
				ModelName:      "麦浪演示模型",
				CreatedAt:      at,
				UpdatedAt:      at,
			}
			if m.role == "assistant" {
				msg.CompletionTokens = m.tokens
				msg.PromptTokens = 120
				msg.TotalTokens = m.tokens + 120
			}
			if err := tx.Create(msg).Error; err != nil {
				return err
			}
			part := &convmod.MessagePart{
				ID:        msg.ID + "-part",
				MessageID: msg.ID,
				PartType:  "text",
				Content:   m.content,
				SortOrder: 0,
				CreatedAt: at,
				UpdatedAt: at,
			}
			if err := tx.Create(part).Error; err != nil {
				return err
			}
		}
	}
	return nil
}

type seedMsgAlias = struct {
	role    string
	content string
	tokens  int
}

func lastOf(msgs []seedMsgAlias) seedMsgAlias { return msgs[len(msgs)-1] }
