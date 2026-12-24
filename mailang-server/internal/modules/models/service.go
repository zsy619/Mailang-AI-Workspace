package models

import (
	"context"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/google/uuid"

	"github.com/mailang/mailang-server/internal/platform/dbhelper"
	"github.com/mailang/mailang-server/internal/platform/security"
	"github.com/mailang/mailang-server/pkg/apperr"
)

type Capabilities struct {
	Streaming   bool `json:"streaming"`
	Vision      bool `json:"vision"`
	ToolCalling bool `json:"tool_calling"`
	Reasoning   bool `json:"reasoning"`
	Embedding   bool `json:"embedding"`
}

func parseCapabilities(csv string) Capabilities {
	var caps Capabilities
	for _, part := range strings.Split(csv, ",") {
		switch strings.TrimSpace(part) {
		case "streaming":
			caps.Streaming = true
		case "vision":
			caps.Vision = true
		case "tool_calling":
			caps.ToolCalling = true
		case "reasoning":
			caps.Reasoning = true
		case "embedding":
			caps.Embedding = true
		}
	}
	return caps
}

type ProviderDTO struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	BaseURL     string `json:"base_url"`
	Description string `json:"description"`
	Builtin     bool   `json:"builtin"`
}

type ProviderInput struct {
	Name        string `json:"name"`
	Protocol    string `json:"protocol"`
	BaseURL     string `json:"base_url"`
	Description string `json:"description"`
}

type ModelDTO struct {
	ID            string       `json:"id"`
	ProviderID    string       `json:"provider_id"`
	ProviderName  string       `json:"provider_name"`
	ModelCode     string       `json:"model_code"`
	DisplayName   string       `json:"display_name"`
	ContextWindow int          `json:"context_window"`
	Category      string       `json:"category"`
	Capabilities  Capabilities `json:"capabilities"`
	PriceInput    float64      `json:"price_input"`
	PriceOutput   float64      `json:"price_output"`
}

type ConfigDTO struct {
	ID           string       `json:"id"`
	WorkspaceID  string       `json:"workspace_id"`
	ProviderID   string       `json:"provider_id"`
	ProviderName string       `json:"provider_name"`
	Protocol     string       `json:"protocol"`
	ModelID      string       `json:"model_id"`
	ModelCode    string       `json:"model_code"`
	DisplayName  string       `json:"display_name"`
	Category     string       `json:"category"`
	BaseURL      string       `json:"base_url"`
	APIKeySet    bool         `json:"api_key_set"`
	APIKeyHint   string       `json:"api_key_hint"`
	Temperature  float64      `json:"temperature"`
	MaxTokens    int          `json:"max_tokens"`
	IsDefault    bool         `json:"is_default"`
	Enabled      bool         `json:"enabled"`
	Capabilities Capabilities `json:"capabilities"`
	PriceInput   float64      `json:"price_input"`
	PriceOutput  float64      `json:"price_output"`
	CreatedAt    string       `json:"created_at"`
}

// Resolved is what the AI gateway consumes: no gorm types, no ciphertext.
type Resolved struct {
	ConfigID      string
	ProviderID    string
	ProviderName  string
	Protocol      string
	BaseURL       string
	APIKey        string
	ModelCode     string
	DisplayName   string
	Category      string
	Temperature   float64
	MaxTokens     int
	ContextWindow int
	PriceInput    float64
	PriceOutput   float64
	Capabilities  Capabilities
}

// CostMicros 按每百万 token 的人民币价折算成本，单位 1e-6 元。
// 用整数微元避免浮点累积误差：1 token 的单价（元）恰好等于 price 微元。
func (r *Resolved) CostMicros(promptTokens, completionTokens int) int64 {
	if promptTokens <= 0 && completionTokens <= 0 {
		return 0
	}
	value := float64(promptTokens)*r.PriceInput + float64(completionTokens)*r.PriceOutput
	if value <= 0 {
		return 0
	}
	return int64(value + 0.5)
}

type Service struct {
	db     *gorm.DB
	cipher *security.Cipher
}

func NewService(db *gorm.DB, cipher *security.Cipher) *Service {
	return &Service{db: db, cipher: cipher}
}

func (s *Service) Providers(ctx context.Context) ([]ProviderDTO, error) {
	var items []Provider
	if err := s.db.WithContext(ctx).Order("created_at asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list providers")
	}
	out := make([]ProviderDTO, 0, len(items))
	for _, p := range items {
		out = append(out, toProviderDTO(p))
	}
	return out, nil
}

// maxUnitPrice 是单价的合理上限（元 / 百万 token）。
// 超过这个值几乎一定是填错（比如把「分」当成「元」），宁可拒绝也不要写出离谱账单。
const maxUnitPrice = 10000.0

type PriceInput struct {
	PriceInput  *float64 `json:"price_input"`
	PriceOutput *float64 `json:"price_output"`
}

// UpdateModelPrice 修改模型参考单价。
//
// 价格挂在模型上而不是配置上：同一模型被多个配置复用时，改一次对所有配置生效。
// 这是有意的——单价属于「这个模型多少钱」，不是「这个工作空间的合同价」。
func (s *Service) UpdateModelPrice(ctx context.Context, modelID string, in PriceInput) (ModelDTO, error) {
	if in.PriceInput == nil && in.PriceOutput == nil {
		return ModelDTO{}, apperr.BadRequest("至少提供 price_input 或 price_output")
	}
	var model Model
	if err := s.db.WithContext(ctx).First(&model, "id = ?", modelID).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ModelDTO{}, apperr.NotFound("model not found")
		}
		return ModelDTO{}, apperr.Wrap(err, "load model")
	}

	updates := map[string]any{}
	if in.PriceInput != nil {
		if err := validatePrice(*in.PriceInput); err != nil {
			return ModelDTO{}, err
		}
		updates["price_input"] = *in.PriceInput
	}
	if in.PriceOutput != nil {
		if err := validatePrice(*in.PriceOutput); err != nil {
			return ModelDTO{}, err
		}
		updates["price_output"] = *in.PriceOutput
	}
	if err := s.db.WithContext(ctx).Model(&Model{}).Where("id = ?", modelID).Updates(updates).Error; err != nil {
		return ModelDTO{}, apperr.Wrap(err, "update model price")
	}
	if err := s.db.WithContext(ctx).First(&model, "id = ?", modelID).Error; err != nil {
		return ModelDTO{}, apperr.Wrap(err, "reload model")
	}
	return s.toModelDTO(model), nil
}

func validatePrice(value float64) error {
	if value < 0 {
		return apperr.BadRequest("单价不能为负数")
	}
	if value > maxUnitPrice {
		return apperr.BadRequest("单价超出合理范围（每百万 token 最多 10000 元）")
	}
	return nil
}

func (s *Service) providerNameMap(ctx context.Context) (map[string]Provider, error) {
	var providers []Provider
	if err := s.db.WithContext(ctx).Find(&providers).Error; err != nil {
		return nil, apperr.Wrap(err, "load providers")
	}
	m := make(map[string]Provider, len(providers))
	for _, p := range providers {
		m[p.ID] = p
	}
	return m, nil
}

func (s *Service) Models(ctx context.Context, providerID, category string) ([]ModelDTO, error) {
	q := s.db.WithContext(ctx).Order("created_at asc")
	if providerID != "" {
		q = q.Where("provider_id = ?", providerID)
	}
	if strings.TrimSpace(category) != "" {
		if NormalizeCategory(category) == CategoryChat {
			q = q.Where("category = ? OR category = '' OR category IS NULL", CategoryChat)
		} else {
			q = q.Where("category = ?", NormalizeCategory(category))
		}
	}
	var items []Model
	if err := q.Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list models")
	}
	providers, err := s.providerNameMap(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ModelDTO, 0, len(items))
	for _, m := range items {
		dto := s.toModelDTO(m)
		dto.ProviderName = providers[m.ProviderID].Name
		out = append(out, dto)
	}
	return out, nil
}

func (s *Service) toModelDTO(m Model) ModelDTO {
	return ModelDTO{
		ID:            m.ID,
		ProviderID:    m.ProviderID,
		ModelCode:     m.ModelCode,
		DisplayName:   m.DisplayName,
		ContextWindow: m.ContextWindow,
		Category:      NormalizeCategory(m.Category),
		Capabilities:  parseCapabilities(m.Capabilities),
		PriceInput:    m.PriceInput,
		PriceOutput:   m.PriceOutput,
	}
}

func toProviderDTO(p Provider) ProviderDTO {
	return ProviderDTO{ID: p.ID, Name: p.Name, Protocol: p.Protocol, BaseURL: p.BaseURL, Description: p.Description, Builtin: p.Builtin}
}

func (s *Service) Configs(ctx context.Context, workspaceID string) ([]ConfigDTO, error) {
	var items []ModelConfig
	if err := s.db.WithContext(ctx).Where("workspace_id = ?", workspaceID).Order("is_default desc, created_at asc").Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "list model configs")
	}
	providers, err := s.providerNameMap(ctx)
	if err != nil {
		return nil, err
	}
	modelsByID, err := s.modelMap(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ConfigDTO, 0, len(items))
	for _, cfg := range items {
		model := modelsByID[cfg.ModelID]
		if model.ID == "" {
			// 与 Resolve 保持一致：缺模型行时用价目表兜底。
			model.ModelCode = cfg.ModelCode
			model.PriceInput, model.PriceOutput = PriceFor(cfg.ModelCode)
			model.Capabilities = "streaming"
		}
		out = append(out, toConfigDTO(cfg, providers[cfg.ProviderID], model))
	}
	return out, nil
}

// DisplayNames 批量返回配置 id → 展示名，供 Bot 列表等场景避免 N+1。
func (s *Service) DisplayNames(ctx context.Context, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	var items []ModelConfig
	if err := s.db.WithContext(ctx).Select("id", "display_name").Where("id IN ?", ids).Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "load model config names")
	}
	for _, it := range items {
		out[it.ID] = it.DisplayName
	}
	return out, nil
}

func (s *Service) modelMap(ctx context.Context) (map[string]Model, error) {
	var items []Model
	if err := s.db.WithContext(ctx).Find(&items).Error; err != nil {
		return nil, apperr.Wrap(err, "load models")
	}
	m := make(map[string]Model, len(items))
	for _, it := range items {
		m[it.ID] = it
	}
	return m, nil
}

func toConfigDTO(cfg ModelConfig, p Provider, m Model) ConfigDTO {
	return ConfigDTO{
		ID:           cfg.ID,
		WorkspaceID:  cfg.WorkspaceID,
		ProviderID:   cfg.ProviderID,
		ProviderName: p.Name,
		Protocol:     p.Protocol,
		ModelID:      cfg.ModelID,
		ModelCode:    cfg.ModelCode,
		DisplayName:  cfg.DisplayName,
		Category:     categoryOf(cfg.Category, m.Category),
		BaseURL:      cfg.BaseURL,
		APIKeySet:    cfg.APIKeyCiphertext != "",
		APIKeyHint:   cfg.APIKeyHint,
		Temperature:  cfg.Temperature,
		MaxTokens:    cfg.MaxTokens,
		IsDefault:    cfg.IsDefault,
		Enabled:      cfg.Enabled,
		Capabilities: parseCapabilities(m.Capabilities),
		PriceInput:   m.PriceInput,
		PriceOutput:  m.PriceOutput,
		CreatedAt:    cfg.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func (s *Service) GetConfig(ctx context.Context, id string) (*ModelConfig, error) {
	var cfg ModelConfig
	if err := s.db.WithContext(ctx).First(&cfg, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("model config not found")
		}
		return nil, apperr.Wrap(err, "load model config")
	}
	return &cfg, nil
}

func (s *Service) DefaultConfig(ctx context.Context, workspaceID string) (*ModelConfig, error) {
	return s.DefaultConfigByCategory(ctx, workspaceID, CategoryChat)
}

func (s *Service) DefaultConfigByCategory(ctx context.Context, workspaceID, category string) (*ModelConfig, error) {
	category = NormalizeCategory(category)
	var cfg ModelConfig
	q := s.db.WithContext(ctx).Where("workspace_id = ? AND enabled = ?", workspaceID, true)
	if category == CategoryChat {
		q = q.Where("category = ? OR category = '' OR category IS NULL", CategoryChat)
	} else {
		q = q.Where("category = ?", category)
	}
	err := q.Order("is_default desc, created_at asc").First(&cfg).Error
	if err != nil {
		if err == gorm.ErrRecordNotFound {
			return nil, apperr.NotFound("no enabled model config, add one in 设置 → 模型")
		}
		return nil, apperr.Wrap(err, "load default model config")
	}
	return &cfg, nil
}

// Resolve turns a config id (or the workspace default) into gateway-ready data.
func (s *Service) Resolve(ctx context.Context, workspaceID, configID string) (*Resolved, error) {
	var cfg *ModelConfig
	var err error
	if configID != "" {
		cfg, err = s.GetConfig(ctx, configID)
	} else {
		cfg, err = s.DefaultConfig(ctx, workspaceID)
	}
	if err != nil {
		return nil, err
	}
	providers, err := s.providerNameMap(ctx)
	if err != nil {
		return nil, err
	}
	provider := providers[cfg.ProviderID]

	apiKey := ""
	if cfg.APIKeyCiphertext != "" {
		apiKey, err = s.cipher.Decrypt(cfg.APIKeyCiphertext)
		if err != nil {
			return nil, apperr.Internal("failed to decrypt api key")
		}
	}
	baseURL := cfg.BaseURL
	if baseURL == "" {
		baseURL = provider.BaseURL
	}
	modelsByID, err := s.modelMap(ctx)
	if err != nil {
		return nil, err
	}
	model := modelsByID[cfg.ModelID]
	// 兼容历史数据：早期创建的配置可能没有写入 model_id。
	// 没有 model 就拿不到上下文窗口与单价，成本与裁剪都会失效，所以按 code 回退。
	if model.ID == "" && cfg.ModelCode != "" {
		var fallback Model
		if err := s.db.WithContext(ctx).
			Where("provider_id = ? AND model_code = ?", cfg.ProviderID, cfg.ModelCode).
			First(&fallback).Error; err == nil {
			model = fallback
		}
	}
	// 连模型行都不存在时（旧配置、手工插入的配置），至少用价目表给出单价，
	// 这样成本能算、界面不会显示「未定价」。读路径不写库。
	priceIn, priceOut := model.PriceInput, model.PriceOutput
	contextWindow := model.ContextWindow
	if model.ID == "" {
		priceIn, priceOut = PriceFor(cfg.ModelCode)
		if contextWindow == 0 {
			contextWindow = 32768
		}
	}

	return &Resolved{
		ConfigID:      cfg.ID,
		ProviderID:    cfg.ProviderID,
		ProviderName:  provider.Name,
		Protocol:      provider.Protocol,
		BaseURL:       baseURL,
		APIKey:        apiKey,
		ModelCode:     cfg.ModelCode,
		DisplayName:   cfg.DisplayName,
		Category:      categoryOf(cfg.Category, model.Category),
		Temperature:   cfg.Temperature,
		MaxTokens:     cfg.MaxTokens,
		ContextWindow: contextWindow,
		PriceInput:    priceIn,
		PriceOutput:   priceOut,
		Capabilities:  parseCapabilities(model.Capabilities),
	}, nil
}

type ConfigInput struct {
	ProviderID  string   `json:"provider_id"`
	ModelCode   string   `json:"model_code"`
	DisplayName string   `json:"display_name"`
	Category    string   `json:"category"`
	BaseURL     string   `json:"base_url"`
	APIKey      string   `json:"api_key"`
	Temperature *float64 `json:"temperature"`
	MaxTokens   *int     `json:"max_tokens"`
	IsDefault   *bool    `json:"is_default"`
	Enabled     *bool    `json:"enabled"`
}

func (s *Service) CreateConfig(ctx context.Context, workspaceID string, in ConfigInput) (ConfigDTO, error) {
	if in.ProviderID == "" || in.ModelCode == "" {
		return ConfigDTO{}, apperr.BadRequest("provider_id 与 model_code 必填")
	}
	var provider Provider
	if err := s.db.WithContext(ctx).First(&provider, "id = ?", in.ProviderID).Error; err != nil {
		return ConfigDTO{}, apperr.NotFound("provider not found")
	}
	category := NormalizeCategory(firstNonEmpty(in.Category, ""))
	model, err := s.ensureModel(ctx, in.ProviderID, in.ModelCode, in.DisplayName, category)
	if err != nil {
		return ConfigDTO{}, err
	}
	if in.Category == "" {
		category = NormalizeCategory(model.Category)
	}

	cfg := &ModelConfig{
		ID:          uuid.NewString(),
		WorkspaceID: workspaceID,
		ProviderID:  in.ProviderID,
		ModelID:     model.ID,
		ModelCode:   in.ModelCode,
		DisplayName: firstNonEmpty(in.DisplayName, model.DisplayName, in.ModelCode),
		Category:    category,
		BaseURL:     firstNonEmpty(in.BaseURL, provider.BaseURL),
		Temperature: 0.7,
		MaxTokens:   4096,
		Enabled:     true,
	}
	if in.Temperature != nil {
		cfg.Temperature = *in.Temperature
	}
	if in.MaxTokens != nil {
		cfg.MaxTokens = *in.MaxTokens
	}
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if in.APIKey != "" {
		ciphertext, err := s.cipher.Encrypt(in.APIKey)
		if err != nil {
			return ConfigDTO{}, apperr.Wrap(err, "encrypt api key")
		}
		cfg.APIKeyCiphertext = ciphertext
		cfg.APIKeyHint = security.Hint(in.APIKey)
	}
	if in.IsDefault != nil && *in.IsDefault {
		s.clearDefault(ctx, workspaceID, cfg.Category)
		cfg.IsDefault = true
	} else if _, err := s.DefaultConfigByCategory(ctx, workspaceID, cfg.Category); err != nil {
		cfg.IsDefault = true
	}
	if err := s.db.WithContext(ctx).Create(cfg).Error; err != nil {
		return ConfigDTO{}, apperr.Wrap(err, "create model config")
	}
	providers, _ := s.providerNameMap(ctx)
	return toConfigDTO(*cfg, providers[cfg.ProviderID], *model), nil
}

func (s *Service) UpdateConfig(ctx context.Context, workspaceID, id string, in ConfigInput) (ConfigDTO, error) {
	cfg, err := s.GetConfig(ctx, id)
	if err != nil {
		return ConfigDTO{}, err
	}
	if cfg.WorkspaceID != workspaceID {
		return ConfigDTO{}, apperr.Forbidden("model config belongs to another workspace")
	}
	// 旧状态快照：算「哪些列真的变了」时要用。
	// 拷贝一份，不能直接用 cfg 的指针。
	before := *cfg
	if in.ProviderID != "" && in.ProviderID != cfg.ProviderID {
		var provider Provider
		if err := s.db.WithContext(ctx).First(&provider, "id = ?", in.ProviderID).Error; err != nil {
			return ConfigDTO{}, apperr.BadRequest("provider not found")
		}
		cfg.ProviderID = provider.ID
		if in.BaseURL == "" {
			cfg.BaseURL = provider.BaseURL
		}
		if in.DisplayName == "" {
			cfg.DisplayName = "" // 由下面的模型查找重新推导
		}
	}

	// 统一解析模型：无论是因为换供应商还是换模型，都必须在该供应商下存在。
	if in.ModelCode != "" || cfg.ModelID == "" {
		code := cfg.ModelCode
		if in.ModelCode != "" {
			code = in.ModelCode
		}
		category := NormalizeCategory(firstNonEmpty(in.Category, cfg.Category))
		model, err := s.ensureModel(ctx, cfg.ProviderID, code, in.DisplayName, category)
		if err != nil {
			return ConfigDTO{}, err
		}
		cfg.ModelCode = model.ModelCode
		cfg.ModelID = model.ID
		if in.Category == "" {
			cfg.Category = NormalizeCategory(firstNonEmpty(cfg.Category, model.Category))
		}
		if in.DisplayName == "" && strings.TrimSpace(cfg.DisplayName) == "" {
			cfg.DisplayName = firstNonEmpty(model.DisplayName, model.ModelCode)
		}
	}
	if in.Category != "" {
		cfg.Category = NormalizeCategory(in.Category)
	}
	if in.DisplayName != "" {
		cfg.DisplayName = in.DisplayName
	}
	if in.BaseURL != "" {
		cfg.BaseURL = in.BaseURL
	}
	if in.APIKey != "" {
		ciphertext, err := s.cipher.Encrypt(in.APIKey)
		if err != nil {
			return ConfigDTO{}, apperr.Wrap(err, "encrypt api key")
		}
		cfg.APIKeyCiphertext = ciphertext
		cfg.APIKeyHint = security.Hint(in.APIKey)
	}
	if in.Temperature != nil {
		cfg.Temperature = *in.Temperature
	}
	if in.MaxTokens != nil {
		cfg.MaxTokens = *in.MaxTokens
	}
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if in.IsDefault != nil && *in.IsDefault {
		s.clearDefault(ctx, workspaceID, cfg.Category)
		cfg.IsDefault = true
	}
	// 只写真正要改的列，不用 Save(整行)。
	//
	// 两个原因：
	//  1. clearDefault 把同空间其它配置的 is_default 置成了 false。
	//     Save 会把本行的**全部**列写回去，其中包括从别处读来的陈旧值——
	//     并发改两处配置时会把对方的改动盖掉。
	//  2. Save 会把 updated_at 也按旧值写回，autoUpdateTime 形同失效。
	changed, err := dbhelper.ChangedColumns(s.db, &ModelConfig{}, before, cfg)
	if err != nil {
		return ConfigDTO{}, apperr.Wrap(err, "compute changed columns")
	}
	if len(changed) > 0 {
		if err := s.db.WithContext(ctx).Model(&ModelConfig{}).Where("id = ?", cfg.ID).
			Updates(changed).Error; err != nil {
			return ConfigDTO{}, apperr.Wrap(err, "update model config")
		}
	}
	// 重新读一次，让返回的 DTO 带上数据库里的最终值。
	if err := s.db.WithContext(ctx).First(cfg, "id = ?", cfg.ID).Error; err != nil {
		return ConfigDTO{}, apperr.Wrap(err, "reload model config")
	}
	providers, _ := s.providerNameMap(ctx)
	modelsByID, _ := s.modelMap(ctx)
	return toConfigDTO(*cfg, providers[cfg.ProviderID], modelsByID[cfg.ModelID]), nil
}

func (s *Service) DeleteConfig(ctx context.Context, workspaceID, id string) error {
	cfg, err := s.GetConfig(ctx, id)
	if err != nil {
		return err
	}
	if cfg.WorkspaceID != workspaceID {
		return apperr.Forbidden("model config belongs to another workspace")
	}
	if err := s.db.WithContext(ctx).Delete(&ModelConfig{}, "id = ?", id).Error; err != nil {
		return apperr.Wrap(err, "delete model config")
	}
	return nil
}

// Test checks credentials by asking the gateway for a one-token completion.
// The gateway dependency is injected as a function to avoid a package cycle.
func (s *Service) Test(ctx context.Context, workspaceID, id string, ping func(ctx context.Context, r *Resolved) error) (bool, int64, string, error) {
	if _, err := s.GetConfig(ctx, id); err != nil {
		return false, 0, "", err
	}
	resolved, err := s.Resolve(ctx, workspaceID, id)
	if err != nil {
		return false, 0, "", err
	}
	start := time.Now()
	if resolved.Protocol != "mock" && resolved.APIKey == "" {
		return false, 0, "尚未配置 API Key", nil
	}
	if err := ping(ctx, resolved); err != nil {
		return false, time.Since(start).Milliseconds(), err.Error(), nil
	}
	return true, time.Since(start).Milliseconds(), "连接成功", nil
}

// ensureModel 取模型，不存在则登记到 ai_model。
//
// 严格拒绝会让「OpenAI 兼容」类供应商无法接入未声明的模型（Ollama、Qwen 等），
// 而默默忽略又会产出 ModelID 为空、capabilities 全 false 的脏配置。折中做法是
// 自动登记：capabilities 保守地只声明 streaming。
func (s *Service) clearDefault(ctx context.Context, workspaceID, category string) {
	category = NormalizeCategory(category)
	q := s.db.WithContext(ctx).Model(&ModelConfig{}).Where("workspace_id = ?", workspaceID)
	if category == CategoryChat {
		q = q.Where("category = ? OR category = '' OR category IS NULL", CategoryChat)
	} else {
		q = q.Where("category = ?", category)
	}
	q.Update("is_default", false)
}

func (s *Service) ensureModel(ctx context.Context, providerID, code, displayName, category string) (*Model, error) {
	var model Model
	err := s.db.WithContext(ctx).
		Where("provider_id = ? AND model_code = ?", providerID, code).
		First(&model).Error
	if err == nil {
		if category != "" && NormalizeCategory(model.Category) != NormalizeCategory(category) && model.Category == "" {
			model.Category = NormalizeCategory(category)
			// 只写这一列。模型行还有别的写者（价格更新），
			// 整行写回会把陈旧的价格盖回去。
			_ = s.db.WithContext(ctx).Model(&Model{}).Where("id = ?", model.ID).
				Update("category", model.Category).Error
		}
		return &model, nil
	}
	if err != gorm.ErrRecordNotFound {
		return nil, apperr.Wrap(err, "load model")
	}

	priceIn, priceOut := PriceFor(code)
	model = Model{
		ID:            uuid.NewString(),
		ProviderID:    providerID,
		ModelCode:     code,
		DisplayName:   firstNonEmpty(displayName, code),
		ContextWindow: 32768,
		Category:      NormalizeCategory(category),
		Capabilities:  "streaming",
		PriceInput:    priceIn,
		PriceOutput:   priceOut,
	}
	if err := s.db.WithContext(ctx).Create(&model).Error; err != nil {
		return nil, apperr.Wrap(err, "register model")
	}
	return &model, nil
}

// EnsureWorkspaceDefaults 给新空间写入可立即对话的演示模型配置。
func (s *Service) EnsureWorkspaceDefaults(ctx context.Context, workspaceID string) error {
	var n int64
	if err := s.db.WithContext(ctx).Model(&ModelConfig{}).Where("workspace_id = ?", workspaceID).Count(&n).Error; err != nil {
		return apperr.Wrap(err, "count workspace model configs")
	}
	if n > 0 {
		return nil
	}
	var provider Provider
	if err := s.db.WithContext(ctx).Where("protocol = ?", "mock").Order("created_at asc").First(&provider).Error; err != nil {
		return nil
	}
	seeds := []ConfigInput{
		{ProviderID: provider.ID, ModelCode: "mailang-demo", DisplayName: "麦浪演示模型", Category: CategoryChat},
		{ProviderID: provider.ID, ModelCode: "mailang-demo-image", DisplayName: "麦浪演示图像", Category: CategoryImage},
		{ProviderID: provider.ID, ModelCode: "mailang-demo-video", DisplayName: "麦浪演示视频", Category: CategoryVideo},
	}
	for _, in := range seeds {
		yes := true
		in.IsDefault = &yes
		if _, err := s.CreateConfig(ctx, workspaceID, in); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) CreateProvider(ctx context.Context, in ProviderInput) (ProviderDTO, error) {
	name := strings.TrimSpace(in.Name)
	protocol := strings.ToLower(strings.TrimSpace(in.Protocol))
	if name == "" {
		return ProviderDTO{}, apperr.BadRequest("供应商名称必填")
	}
	switch protocol {
	case "openai", "anthropic", "gemini":
	default:
		return ProviderDTO{}, apperr.BadRequest("protocol 仅支持 openai / anthropic / gemini")
	}
	p := Provider{
		ID:          uuid.NewString(),
		Name:        name,
		Protocol:    protocol,
		BaseURL:     strings.TrimSpace(in.BaseURL),
		Description: strings.TrimSpace(in.Description),
		Builtin:     false,
	}
	if err := s.db.WithContext(ctx).Create(&p).Error; err != nil {
		return ProviderDTO{}, apperr.Wrap(err, "create provider")
	}
	return toProviderDTO(p), nil
}

func (s *Service) UpdateProvider(ctx context.Context, id string, in ProviderInput) (ProviderDTO, error) {
	var p Provider
	if err := s.db.WithContext(ctx).First(&p, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return ProviderDTO{}, apperr.NotFound("provider not found")
		}
		return ProviderDTO{}, apperr.Wrap(err, "load provider")
	}
	// 旧状态快照：算「哪些列真的变了」时要用。
	before := p
	if strings.TrimSpace(in.Name) != "" {
		p.Name = strings.TrimSpace(in.Name)
	}
	if !p.Builtin && strings.TrimSpace(in.Protocol) != "" {
		protocol := strings.ToLower(strings.TrimSpace(in.Protocol))
		switch protocol {
		case "openai", "anthropic", "gemini":
			p.Protocol = protocol
		default:
			return ProviderDTO{}, apperr.BadRequest("protocol 仅支持 openai / anthropic / gemini")
		}
	}
	if in.BaseURL != "" || !p.Builtin {
		p.BaseURL = strings.TrimSpace(in.BaseURL)
	}
	if in.Description != "" || !p.Builtin {
		p.Description = strings.TrimSpace(in.Description)
	}
	// 只写真正要改的列，不用 Save(整行)。
	//
	// builtin 与 id 不该被普通更新碰：
	// builtin 决定「能不能改协议」，整行写回会把陈旧值也写一遍。
	changed, err := dbhelper.ChangedColumns(s.db, &Provider{}, before, &p)
	if err != nil {
		return ProviderDTO{}, apperr.Wrap(err, "compute changed columns")
	}
	if len(changed) > 0 {
		if err := s.db.WithContext(ctx).Model(&Provider{}).Where("id = ?", p.ID).
			Updates(changed).Error; err != nil {
			return ProviderDTO{}, apperr.Wrap(err, "update provider")
		}
	}
	if err := s.db.WithContext(ctx).First(&p, "id = ?", p.ID).Error; err != nil {
		return ProviderDTO{}, apperr.Wrap(err, "reload provider")
	}
	return toProviderDTO(p), nil
}

func (s *Service) DeleteProvider(ctx context.Context, id string) error {
	var p Provider
	if err := s.db.WithContext(ctx).First(&p, "id = ?", id).Error; err != nil {
		if err == gorm.ErrRecordNotFound {
			return apperr.NotFound("provider not found")
		}
		return apperr.Wrap(err, "load provider")
	}
	if p.Builtin {
		return apperr.BadRequest("内置供应商不能删除")
	}
	var n int64
	if err := s.db.WithContext(ctx).Model(&ModelConfig{}).Where("provider_id = ?", id).Count(&n).Error; err != nil {
		return apperr.Wrap(err, "count provider configs")
	}
	if n > 0 {
		return apperr.Conflict("该供应商仍有模型配置，请先删除相关配置")
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("provider_id = ?", id).Delete(&Model{}).Error; err != nil {
			return err
		}
		return tx.Delete(&Provider{}, "id = ?", id).Error
	})
}

// RequireConfig 校验配置属于当前空间、已启用，且分类匹配。
func (s *Service) RequireConfig(ctx context.Context, workspaceID, id, category string) (*ModelConfig, error) {
	if strings.TrimSpace(id) == "" {
		return nil, nil
	}
	cfg, err := s.GetConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if cfg.WorkspaceID != workspaceID {
		return nil, apperr.Forbidden("model config belongs to another workspace")
	}
	if !cfg.Enabled {
		return nil, apperr.BadRequest("模型配置已禁用")
	}
	if category != "" && categoryOf(cfg.Category) != NormalizeCategory(category) {
		return nil, apperr.BadRequest("模型分类不匹配，需要" + categoryOf(category) + "类配置")
	}
	return cfg, nil
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
