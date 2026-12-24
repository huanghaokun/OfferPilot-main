package llm

import (
	"errors"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	ProviderOpenAI   = "openai"
	ProviderDeepSeek = "deepseek"

	ResponseFormatAuto       = "auto"
	ResponseFormatJSONSchema = "json_schema"
	ResponseFormatJSONObject = "json_object"

	defaultProvider        = ProviderOpenAI
	defaultBaseURL         = "https://api.openai.com/v1"
	defaultModel           = "gpt-4o-mini"
	defaultDeepSeekBaseURL = "https://api.deepseek.com"
	defaultDeepSeekModel   = "deepseek-flash"
	defaultTimeout         = 90 * time.Second
)

type Config struct {
	Provider      string
	APIKey        string
	BaseURL       string
	Model         string
	Timeout       time.Duration
	MaxRetries    int
	RetryBaseWait time.Duration
	MaxTokens     int
	Temperature   *float64
	// ResponseFormatMode controls the provider-side structured-output contract.
	// Auto uses json_object for DeepSeek and json_schema for providers that
	// support strict schemas. Local decoding and domain validation remain strict
	// in both modes.
	ResponseFormatMode string
	MetricsSink        func(CallMetrics)
}

func ConfigFromEnv() Config {
	provider := strings.ToLower(envOr("OFFERPILOT_TEXT_PROVIDER", defaultProvider))
	apiKey := strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
	baseURL := envOr("OPENAI_BASE_URL", defaultBaseURL)
	model := envOr("OPENAI_MODEL", defaultModel)
	if provider == ProviderDeepSeek {
		apiKey = strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
		baseURL = envOr("DEEPSEEK_BASE_URL", defaultDeepSeekBaseURL)
		model = envOr("DEEPSEEK_MODEL", defaultDeepSeekModel)
	}
	return Config{
		Provider:      provider,
		APIKey:        apiKey,
		BaseURL:       baseURL,
		Model:         model,
		Timeout:       durationEnv("OPENAI_TIMEOUT", defaultTimeout),
		MaxRetries:    intEnv("OPENAI_MAX_RETRIES", 2),
		RetryBaseWait: durationEnv("OPENAI_RETRY_BASE_WAIT", 250*time.Millisecond),
		MaxTokens:     intEnv("OPENAI_MAX_TOKENS", 4096),
		ResponseFormatMode: strings.ToLower(envOr(
			"OFFERPILOT_STRUCTURED_OUTPUT_MODE",
			ResponseFormatAuto,
		)),
	}
}

func (c Config) normalized() (Config, error) {
	c.Provider = strings.ToLower(strings.TrimSpace(c.Provider))
	if c.Provider == "" {
		c.Provider = defaultProvider
	}
	if c.Provider != ProviderOpenAI && c.Provider != ProviderDeepSeek {
		return Config{}, errors.New("llm: OFFERPILOT_TEXT_PROVIDER must be openai or deepseek")
	}
	c.APIKey = strings.TrimSpace(c.APIKey)
	c.BaseURL = strings.TrimRight(strings.TrimSpace(c.BaseURL), "/")
	c.Model = strings.TrimSpace(c.Model)
	if c.APIKey == "" {
		return Config{}, errors.New("llm: selected provider API key is required")
	}
	if c.BaseURL == "" {
		c.BaseURL = defaultBaseURL
	}
	if c.Model == "" {
		c.Model = defaultModel
	}
	if c.Timeout <= 0 {
		c.Timeout = defaultTimeout
	}
	if c.MaxRetries < 0 {
		c.MaxRetries = 0
	}
	if c.RetryBaseWait <= 0 {
		c.RetryBaseWait = 250 * time.Millisecond
	}
	if c.MaxTokens <= 0 {
		c.MaxTokens = 4096
	}
	c.ResponseFormatMode = strings.ToLower(strings.TrimSpace(c.ResponseFormatMode))
	if c.ResponseFormatMode == "" {
		c.ResponseFormatMode = ResponseFormatAuto
	}
	switch c.ResponseFormatMode {
	case ResponseFormatAuto, ResponseFormatJSONSchema, ResponseFormatJSONObject:
	default:
		return Config{}, errors.New("llm: OFFERPILOT_STRUCTURED_OUTPUT_MODE must be auto, json_schema or json_object")
	}
	return c, nil
}

func (c Config) resolvedResponseFormatMode() string {
	if c.ResponseFormatMode != ResponseFormatAuto {
		return c.ResponseFormatMode
	}
	if c.Provider == ProviderDeepSeek {
		return ResponseFormatJSONObject
	}
	return ResponseFormatJSONSchema
}

func (c Config) APIKeyEnvironmentName() string {
	if strings.EqualFold(c.Provider, ProviderDeepSeek) {
		return "DEEPSEEK_API_KEY"
	}
	return "OPENAI_API_KEY"
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func intEnv(key string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(os.Getenv(key)))
	if err != nil {
		return fallback
	}
	return value
}

func durationEnv(key string, fallback time.Duration) time.Duration {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	if parsed, err := time.ParseDuration(value); err == nil {
		return parsed
	}
	// A bare number is interpreted as milliseconds for deployment friendliness.
	if millis, err := strconv.Atoi(value); err == nil && millis > 0 {
		return time.Duration(millis) * time.Millisecond
	}
	return fallback
}
