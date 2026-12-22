package gateway

import (
	"strings"
	"testing"
)

func TestFormatHTTPErrorExtractsVendorMessage(t *testing.T) {
	body := []byte(`{"error":{"message":"Access denied, please make sure your account is in good standing.","type":"Arrearage","code":"Arrearage"}}`)

	got := FormatHTTPError(400, body)

	if !strings.Contains(got, "400") {
		t.Fatalf("status missing: %q", got)
	}
	if !strings.Contains(got, "Access denied") {
		t.Fatalf("vendor message missing: %q", got)
	}
	if !strings.Contains(got, "Arrearage") {
		t.Fatalf("vendor code missing: %q", got)
	}
	if strings.Contains(got, `{"error"`) {
		t.Fatalf("raw JSON should not be shown to users: %q", got)
	}
}

func TestFormatHTTPErrorHandlesAnthropicShape(t *testing.T) {
	body := []byte(`{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	got := FormatHTTPError(401, body)
	if !strings.Contains(got, "401") || !strings.Contains(got, "invalid x-api-key") || !strings.Contains(got, "authentication_error") {
		t.Fatalf("unexpected formatting: %q", got)
	}
}

func TestFormatHTTPErrorFallsBackSafely(t *testing.T) {
	if got := FormatHTTPError(502, nil); !strings.Contains(got, "502") {
		t.Fatalf("empty body: %q", got)
	}

	long := strings.Repeat("x", 1000)
	got := FormatHTTPError(500, []byte(long))
	if len([]rune(got)) > maxProviderErrorDetail+40 {
		t.Fatalf("detail not truncated: %d runes", len([]rune(got)))
	}
}
