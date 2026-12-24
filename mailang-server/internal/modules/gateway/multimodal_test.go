package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func sampleImage() Image {
	return Image{MIME: "image/png", Data: "iVBORw0KGgo="}
}

// 纯文本消息必须仍然发字符串 content。
//
// 这条是回归柱：很多 OpenAI 兼容实现（本地 vLLM、老版 Ollama）
// 只吃字符串，发数组会直接 400。
func TestOpenAITextOnlyStaysString(t *testing.T) {
	msgs := toOpenAIMessages([]Message{{Role: "user", Content: "你好"}})
	if len(msgs) != 1 {
		t.Fatalf("got %d messages", len(msgs))
	}
	if _, ok := msgs[0].Content.(string); !ok {
		t.Fatalf("text-only content should be a string, got %T", msgs[0].Content)
	}
	if msgs[0].Content != "你好" {
		t.Fatalf("content = %v", msgs[0].Content)
	}
}

// 带图片的消息必须升级成多模态数组。
func TestOpenAIWithImageBecomesArray(t *testing.T) {
	msgs := toOpenAIMessages([]Message{
		{Role: "user", Content: "这是什么？", Images: []Image{sampleImage()}},
	})
	parts, ok := msgs[0].Content.([]openAIContentPart)
	if !ok {
		t.Fatalf("expected content array, got %T", msgs[0].Content)
	}
	if len(parts) != 2 {
		t.Fatalf("expected text + image, got %d parts", len(parts))
	}
	if parts[0].Type != "text" || parts[0].Text != "这是什么？" {
		t.Fatalf("first part should be text: %+v", parts[0])
	}
	if parts[1].Type != "image_url" || parts[1].ImageURL == nil {
		t.Fatalf("second part should be image_url: %+v", parts[1])
	}
	// 必须是 data URL：本地附件模型访问不到我们的内网地址。
	if !strings.HasPrefix(parts[1].ImageURL.URL, "data:image/png;base64,") {
		t.Fatalf("image url should be a data URL, got %q", parts[1].ImageURL.URL)
	}
}

// 只有图片没有文字：数组里只应有 image_url。
func TestOpenAIImageOnlyMessage(t *testing.T) {
	msgs := toOpenAIMessages([]Message{
		{Role: "user", Content: "", Images: []Image{sampleImage()}},
	})
	parts, ok := msgs[0].Content.([]openAIContentPart)
	if !ok {
		t.Fatalf("expected array, got %T", msgs[0].Content)
	}
	if len(parts) != 1 || parts[0].Type != "image_url" {
		t.Fatalf("expected only image part, got %+v", parts)
	}
}

// 没有可用数据的图片要跳过，不能发出空 image_url。
func TestOpenAISkipsEmptyImage(t *testing.T) {
	msgs := toOpenAIMessages([]Message{
		{Role: "user", Content: "看图", Images: []Image{{MIME: "image/png"}}},
	})
	// 只剩文本 → 退化回字符串。
	if _, ok := msgs[0].Content.(string); !ok {
		t.Fatalf("empty image should be skipped, content = %T %v", msgs[0].Content, msgs[0].Content)
	}
}

// Anthropic 只接受 base64，不接受 URL。
func TestAnthropicImageUsesBase64Source(t *testing.T) {
	msgs := toAnthropicMessages([]Message{
		{Role: "user", Content: "看图", Images: []Image{sampleImage()}},
	})
	if len(msgs) != 1 {
		t.Fatalf("got %d messages", len(msgs))
	}
	blocks := msgs[0].Content
	if len(blocks) != 2 {
		t.Fatalf("expected image + text, got %d blocks", len(blocks))
	}
	// 图片在文本之前（Anthropic 建议「先图后文」）。
	if blocks[0].Type != "image" || blocks[0].Source == nil {
		t.Fatalf("first block should be image: %+v", blocks[0])
	}
	if blocks[0].Source.Type != "base64" {
		t.Fatalf("source type = %q, want base64", blocks[0].Source.Type)
	}
	if blocks[0].Source.MediaType != "image/png" {
		t.Fatalf("media type = %q", blocks[0].Source.MediaType)
	}
	if blocks[0].Source.Data != sampleImage().Data {
		t.Fatalf("data mismatch")
	}
	if blocks[1].Type != "text" {
		t.Fatalf("second block should be text: %+v", blocks[1])
	}
}

// 只有 URL 没有 base64 的图片在 Anthropic 上必须被跳过。
//
// 发一个空 source 会让整个请求被拒——那样用户会觉得「发图就坏」。
func TestAnthropicSkipsURLOnlyImage(t *testing.T) {
	msgs := toAnthropicMessages([]Message{
		{Role: "user", Content: "看图", Images: []Image{{MIME: "image/png", URL: "https://x/y.png"}}},
	})
	blocks := msgs[0].Content
	for _, b := range blocks {
		if b.Type == "image" {
			t.Fatalf("URL-only image must be skipped for Anthropic: %+v", b)
		}
	}
	if len(blocks) != 1 || blocks[0].Type != "text" {
		t.Fatalf("expected only text block, got %+v", blocks)
	}
}

// 序列化后的 JSON 形状必须符合两个协议的约定。
func TestMultimodalJSONShape(t *testing.T) {
	openai := toOpenAIMessages([]Message{
		{Role: "user", Content: "hi", Images: []Image{sampleImage()}},
	})
	raw, err := json.Marshal(openai)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `"content":[{"type":"text","text":"hi"},{"type":"image_url","image_url":{"url":"data:image/png;base64,iVBORw0KGgo="}}]`
	if !strings.Contains(string(raw), want) {
		t.Fatalf("openai JSON shape wrong:\n got %s\nwant to contain %s", raw, want)
	}

	anth := toAnthropicMessages([]Message{
		{Role: "user", Content: "hi", Images: []Image{sampleImage()}},
	})
	raw, err = json.Marshal(anth)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	wantAnth := `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"iVBORw0KGgo="}}`
	if !strings.Contains(string(raw), wantAnth) {
		t.Fatalf("anthropic JSON shape wrong:\n got %s\nwant to contain %s", raw, wantAnth)
	}
}
