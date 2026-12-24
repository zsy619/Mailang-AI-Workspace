package chat

import (
	"errors"
	"strings"
	"testing"

	"github.com/mailang/mailang-server/internal/modules/models"
	"github.com/mailang/mailang-server/pkg/apperr"
)

// statusOf 取 apperr 的 HTTP 状态码（0 表示不是 apperr）。
func statusOf(err error) int {
	var e *apperr.Error
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

func visionResolved(displayName string, vision bool) *models.Resolved {
	return &models.Resolved{
		ConfigID:    "cfg-1",
		ModelCode:   "test-model",
		DisplayName: displayName,
		Category:    models.CategoryChat,
		Capabilities: models.Capabilities{
			Streaming: true,
			Vision:    vision,
		},
	}
}

// 不带图片时，不支持视觉的模型照常可用。
//
// 这是最重要的回归柱：能力位校验只该拦「带图的请求」，
// 不该把纯文本对话一起拦掉。
func TestRequireVisionAllowsTextOnly(t *testing.T) {
	if err := requireVision(visionResolved("纯文本模型", false), nil); err != nil {
		t.Fatalf("text-only should pass: %v", err)
	}
	if err := requireVision(visionResolved("纯文本模型", false), []string{}); err != nil {
		t.Fatalf("empty attachments should pass: %v", err)
	}
}

// 带图片 + 不支持视觉 → 400，且错误里要有模型名。
func TestRequireVisionRejectsImageWithTextModel(t *testing.T) {
	err := requireVision(visionResolved("DeepSeek R1", false), []string{"att-1"})
	if statusOf(err) != 400 {
		t.Fatalf("expected 400, got %v", err)
	}
	msg := err.Error()
	if !strings.Contains(msg, "DeepSeek R1") {
		t.Fatalf("错误里应带上模型名，实际：%q", msg)
	}
	if !strings.Contains(msg, "图片") && !strings.Contains(msg, "读图") {
		t.Fatalf("错误里应说清是图片的问题，实际：%q", msg)
	}
}

// 带图片 + 支持视觉 → 通过。
func TestRequireVisionAllowsImageWithVisionModel(t *testing.T) {
	if err := requireVision(visionResolved("GPT-4o", true), []string{"att-1"}); err != nil {
		t.Fatalf("vision model should pass: %v", err)
	}
}

// 模型名为空时退回 model_code，不要让错误里出现空引号。
func TestRequireVisionFallsBackToModelCode(t *testing.T) {
	r := visionResolved("", false)
	r.ModelCode = "some-model-code"
	err := requireVision(r, []string{"att-1"})
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "some-model-code") {
		t.Fatalf("应退回 model_code，实际：%q", err.Error())
	}
}
