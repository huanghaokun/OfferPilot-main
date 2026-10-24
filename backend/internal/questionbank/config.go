package questionbank

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
)

var sourceIDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func LoadConfig(path string) (SourceConfig, error) {
	data, err := os.ReadFile(strings.TrimSpace(path))
	if err != nil {
		return SourceConfig{}, fmt.Errorf("questionbank: read source config: %w", err)
	}
	var config SourceConfig
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&config); err != nil {
		return SourceConfig{}, fmt.Errorf("questionbank: decode source config: %w", err)
	}
	if config.Version != 1 {
		return SourceConfig{}, fmt.Errorf("questionbank: unsupported source config version %d", config.Version)
	}
	seen := make(map[string]struct{}, len(config.Sources))
	for index := range config.Sources {
		source := &config.Sources[index]
		source.ID = strings.TrimSpace(strings.ToLower(source.ID))
		source.Name = strings.TrimSpace(source.Name)
		source.URL = strings.TrimSpace(source.URL)
		source.Category = strings.TrimSpace(source.Category)
		if !sourceIDPattern.MatchString(source.ID) {
			return SourceConfig{}, fmt.Errorf("questionbank: source %d has invalid id %q", index, source.ID)
		}
		if _, duplicate := seen[source.ID]; duplicate {
			return SourceConfig{}, fmt.Errorf("questionbank: duplicate source id %q", source.ID)
		}
		seen[source.ID] = struct{}{}
		if source.Name == "" {
			source.Name = source.ID
		}
		parsed, parseErr := url.Parse(source.URL)
		if parseErr != nil || parsed.Hostname() == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil {
			return SourceConfig{}, fmt.Errorf("questionbank: source %q must use a public HTTP(S) URL", source.ID)
		}
		if source.MaxQuestions <= 0 {
			source.MaxQuestions = 30
		}
		if source.MaxQuestions > 100 {
			return SourceConfig{}, fmt.Errorf("questionbank: source %q maxQuestions cannot exceed 100", source.ID)
		}
		source.Tags = cleanTags(source.Tags)
	}
	if len(config.Sources) == 0 {
		return SourceConfig{}, errors.New("questionbank: source config has no sources")
	}
	return config, nil
}

func cleanTags(values []string) []string {
	result := make([]string, 0, len(values))
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || len([]rune(value)) > 40 {
			continue
		}
		key := strings.ToLower(value)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		result = append(result, value)
		if len(result) == 12 {
			break
		}
	}
	return result
}
