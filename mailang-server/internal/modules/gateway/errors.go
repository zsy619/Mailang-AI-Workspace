package gateway

import (
	"encoding/json"
	"fmt"
	"strings"
)

// providerErrorPayload covers both the OpenAI shape
// ({"error":{"message","code","type"}}) and Anthropic's
// ({"error":{"message","type"}}).
type providerErrorPayload struct {
	Error struct {
		Message string `json:"message"`
		Code    any    `json:"code"`
		Type    string `json:"type"`
	} `json:"error"`
	Message string `json:"message"`
}

const maxProviderErrorDetail = 300

// FormatHTTPError turns a vendor error body into one readable line. Raw JSON in
// a chat bubble is technically honest but useless to the person reading it, so
// we surface the vendor's own message plus its code, and keep the status.
func FormatHTTPError(status int, body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return fmt.Sprintf("模型服务返回 %d（无响应体）", status)
	}

	var parsed providerErrorPayload
	if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
		msg := strings.TrimSpace(parsed.Error.Message)
		if msg == "" {
			msg = strings.TrimSpace(parsed.Message)
		}
		if msg != "" {
			code := ""
			switch v := parsed.Error.Code.(type) {
			case string:
				code = strings.TrimSpace(v)
			case float64:
				code = fmt.Sprintf("%.0f", v)
			}
			if code == "" {
				code = strings.TrimSpace(parsed.Error.Type)
			}
			msg = truncateDetail(msg)
			if code != "" && !strings.Contains(msg, code) {
				return fmt.Sprintf("模型服务返回 %d：%s（%s）", status, msg, code)
			}
			return fmt.Sprintf("模型服务返回 %d：%s", status, msg)
		}
	}

	// Unknown shape: keep a bounded excerpt so debugging is still possible.
	return fmt.Sprintf("模型服务返回 %d：%s", status, truncateDetail(strings.Join(strings.Fields(trimmed), " ")))
}

func truncateDetail(s string) string {
	runes := []rune(s)
	if len(runes) <= maxProviderErrorDetail {
		return s
	}
	return string(runes[:maxProviderErrorDetail]) + "…"
}
