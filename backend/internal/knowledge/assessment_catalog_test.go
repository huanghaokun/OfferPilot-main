package knowledge

import (
	"context"
	"strings"
	"testing"
)

func TestAssessmentCatalogReturnsStableDailyPoint(t *testing.T) {
	t.Parallel()
	index := NewIndex([]Entry{
		{ID: "one", Source: "agent/one.md", Title: "Agent", Question: "What is a tool boundary?", Excerpt: "A tool boundary limits capabilities."},
		{ID: "two", Source: "rag/two.md", Title: "RAG", Question: "Why validate citations?", Excerpt: "Citation validation prevents invented evidence."},
	})
	catalog, err := NewAssessmentCatalog(index)
	if err != nil {
		t.Fatal(err)
	}
	topics, err := catalog.Topics(context.Background())
	if err != nil || len(topics) != 2 {
		t.Fatalf("Topics=%#v err=%v", topics, err)
	}
	first, err := catalog.DailyPoint(context.Background(), "2026-11-13", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := catalog.DailyPoint(context.Background(), "2026-11-13", "")
	if err != nil || first.ID != second.ID || first.LearningContent == "" || len(first.EvidenceRefs) != 1 {
		t.Fatalf("daily point is not stable: first=%#v second=%#v err=%v", first, second, err)
	}
}

func TestAssessmentCatalogUsesCompleteMarkdownBlock(t *testing.T) {
	t.Parallel()
	markdown := "# Memory\n\n### Q: How much storage is needed?\n\n**Answer**\n\n```text\n" + strings.Repeat("full-content ", 80) + "\n────────────────\ntotal\n```\n\n---\n\n## Next section\n\n### Q: Next?\n\nNext answer.\n"
	entries := parseMarkdown("memory.md", markdown)
	if len(entries) != 2 || len([]rune(entries[0].Excerpt)) > defaultExcerptRunes+3 {
		t.Fatalf("unexpected parsed entries: %#v", entries)
	}
	catalog, err := NewAssessmentCatalog(NewIndex(entries[:1]))
	if err != nil {
		t.Fatal(err)
	}
	point, err := catalog.DailyPoint(context.Background(), "2026-11-13", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(point.LearningContent, "```text") || !strings.Contains(point.LearningContent, "total") || len([]rune(point.LearningContent)) <= defaultExcerptRunes {
		t.Fatalf("learning content was flattened or truncated: %q", point.LearningContent)
	}
	if strings.Contains(point.LearningContent, "Next section") || strings.HasSuffix(strings.TrimSpace(point.LearningContent), "---") {
		t.Fatalf("learning content includes the next section boundary: %q", point.LearningContent)
	}
}
