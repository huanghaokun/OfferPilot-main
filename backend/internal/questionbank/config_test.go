package questionbank

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigNormalizesAndValidatesSources(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sources.json")
	data := `{"version":1,"sources":[{"id":"Tech-News","name":"","url":"https://example.com/questions","enabled":true,"tags":[" Go ","go"],"maxQuestions":0}]}`
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	config, err := LoadConfig(path)
	if err != nil {
		t.Fatal(err)
	}
	source := config.Sources[0]
	if source.ID != "tech-news" || source.Name != "tech-news" || source.MaxQuestions != 30 || len(source.Tags) != 1 || source.Tags[0] != "Go" {
		t.Fatalf("unexpected normalized source: %+v", source)
	}
}

func TestLoadConfigRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sources.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"sources":[],"surprise":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("expected unknown field to be rejected")
	}
}
