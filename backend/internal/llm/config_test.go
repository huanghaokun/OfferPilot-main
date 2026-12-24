package llm

import (
	"testing"
	"time"
)

func TestConfigTimeoutDefaultsAndEnvironmentParsing(t *testing.T) {
	t.Setenv("OFFERPILOT_TEXT_PROVIDER", ProviderOpenAI)
	t.Setenv("OPENAI_TIMEOUT", "")
	if got := ConfigFromEnv().Timeout; got != 90*time.Second {
		t.Fatalf("default timeout = %s, want 90s", got)
	}

	t.Setenv("OPENAI_TIMEOUT", "2m")
	if got := ConfigFromEnv().Timeout; got != 2*time.Minute {
		t.Fatalf("duration timeout = %s, want 2m", got)
	}

	t.Setenv("OPENAI_TIMEOUT", "1500")
	if got := ConfigFromEnv().Timeout; got != 1500*time.Millisecond {
		t.Fatalf("millisecond timeout = %s, want 1500ms", got)
	}

	t.Setenv("OPENAI_TIMEOUT", "invalid")
	if got := ConfigFromEnv().Timeout; got != 90*time.Second {
		t.Fatalf("invalid timeout fallback = %s, want 90s", got)
	}

	normalized, err := (Config{APIKey: "test", Timeout: 0}).normalized()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Timeout != 90*time.Second {
		t.Fatalf("normalized timeout = %s, want 90s", normalized.Timeout)
	}
}

func TestConfigFromEnvSelectsDeepSeek(t *testing.T) {
	t.Setenv("OFFERPILOT_TEXT_PROVIDER", ProviderDeepSeek)
	t.Setenv("DEEPSEEK_API_KEY", "deepseek-test-key")
	t.Setenv("DEEPSEEK_BASE_URL", "https://api.deepseek.example")
	t.Setenv("DEEPSEEK_MODEL", "deepseek-test-model")
	t.Setenv("OPENAI_API_KEY", "openai-key-must-not-be-used")

	config := ConfigFromEnv()
	if config.Provider != ProviderDeepSeek {
		t.Fatalf("provider = %q, want %q", config.Provider, ProviderDeepSeek)
	}
	if config.APIKey != "deepseek-test-key" {
		t.Fatalf("API key did not come from DEEPSEEK_API_KEY")
	}
	if config.BaseURL != "https://api.deepseek.example" {
		t.Fatalf("base URL = %q", config.BaseURL)
	}
	if config.Model != "deepseek-test-model" {
		t.Fatalf("model = %q", config.Model)
	}
	if config.APIKeyEnvironmentName() != "DEEPSEEK_API_KEY" {
		t.Fatalf("API key environment = %q", config.APIKeyEnvironmentName())
	}
	normalized, err := config.normalized()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.resolvedResponseFormatMode() != ResponseFormatJSONObject {
		t.Fatalf("response format = %q, want %q", normalized.resolvedResponseFormatMode(), ResponseFormatJSONObject)
	}
}

func TestConfigRejectsUnknownProvider(t *testing.T) {
	_, err := (Config{Provider: "unknown", APIKey: "test"}).normalized()
	if err == nil {
		t.Fatal("expected unsupported provider to fail validation")
	}
}

func TestConfigValidatesStructuredOutputMode(t *testing.T) {
	t.Parallel()

	normalized, err := (Config{
		Provider: ProviderDeepSeek, APIKey: "test", ResponseFormatMode: ResponseFormatJSONSchema,
	}).normalized()
	if err != nil {
		t.Fatal(err)
	}
	if normalized.resolvedResponseFormatMode() != ResponseFormatJSONSchema {
		t.Fatalf("explicit response format = %q", normalized.resolvedResponseFormatMode())
	}

	if _, err = (Config{APIKey: "test", ResponseFormatMode: "yaml"}).normalized(); err == nil {
		t.Fatal("expected unsupported structured output mode to fail validation")
	}
}
