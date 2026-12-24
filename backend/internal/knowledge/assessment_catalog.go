package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"sort"
	"strings"

	"offerpilot/backend/internal/assessment"
)

type AssessmentCatalog struct {
	index  *Index
	groups map[string][]assessmentCatalogEntry
}

type assessmentCatalogEntry struct {
	Entry
	content string
	card    assessment.LearningCard
}

func NewAssessmentCatalog(index *Index) (*AssessmentCatalog, error) {
	if index == nil {
		return nil, errors.New("knowledge: assessment catalog needs an index")
	}
	catalog := &AssessmentCatalog{index: index}
	catalog.groups = catalog.compileGroups()
	if len(catalog.groups) == 0 {
		return nil, errors.New("knowledge: assessment catalog has no compilable entries")
	}
	return catalog, nil
}

func (c *AssessmentCatalog) Topics(ctx context.Context) ([]assessment.Topic, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	groups := c.groupedEntries()
	ids := make([]string, 0, len(groups))
	for id := range groups {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	topics := make([]assessment.Topic, 0, len(ids))
	for _, id := range ids {
		entries := groups[id]
		sources := make(map[string]struct{})
		for _, entry := range entries {
			sources[entry.Source] = struct{}{}
		}
		topics = append(topics, assessment.Topic{
			ID: id, Name: entries[0].Title,
			Description: "从知识库中学习并练习「" + entries[0].Title + "」相关知识。",
			SourceCount: len(sources),
		})
	}
	return topics, nil
}

func (c *AssessmentCatalog) DailyPoint(ctx context.Context, date, topicID string) (assessment.KnowledgePoint, error) {
	if err := ctx.Err(); err != nil {
		return assessment.KnowledgePoint{}, err
	}
	groups := c.groupedEntries()
	entries := make([]assessmentCatalogEntry, 0)
	if topicID != "" {
		entries = append(entries, groups[topicID]...)
		if len(entries) == 0 {
			return assessment.KnowledgePoint{}, errors.New("knowledge: unknown topic")
		}
	} else {
		for _, group := range groups {
			entries = append(entries, group...)
		}
	}
	if len(entries) == 0 {
		return assessment.KnowledgePoint{}, errors.New("knowledge: no assessment entries")
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].ID < entries[j].ID })
	digest := sha256.Sum256([]byte(date + "\x00" + topicID))
	index := binary.BigEndian.Uint64(digest[:8]) % uint64(len(entries))
	entry := entries[index]
	resolvedTopicID := knowledgeTopicID(entry.Title)
	ref := assessment.EvidenceRef{ID: entry.ID, SourceID: entry.Source, Locator: entry.Source + "#" + entry.ID}
	return assessment.KnowledgePoint{
		ID: entry.ID, TopicID: resolvedTopicID, TopicName: entry.Title,
		Title: learningTitle(entry.Question), LearningContent: entry.content, LearningCard: &entry.card, Source: entry.Source,
		EvidenceRefs: []assessment.EvidenceRef{ref},
	}, nil
}

func (c *AssessmentCatalog) groupedEntries() map[string][]assessmentCatalogEntry {
	if c == nil {
		return map[string][]assessmentCatalogEntry{}
	}
	return c.groups
}

func (c *AssessmentCatalog) compileGroups() map[string][]assessmentCatalogEntry {
	groups := make(map[string][]assessmentCatalogEntry)
	if c == nil || c.index == nil {
		return groups
	}
	compiler := NewKnowledgeCompiler()
	for _, document := range c.index.documents {
		entry := publicEntry(document.entry, 0)
		if strings.TrimSpace(entry.Title) == "" {
			continue
		}
		card, err := compiler.Compile(document.entry)
		if err != nil {
			continue
		}
		content := RenderLearningCard(card)
		id := knowledgeTopicID(entry.Title)
		groups[id] = append(groups[id], assessmentCatalogEntry{Entry: entry, content: content, card: card})
	}
	return groups
}

func knowledgeTopicID(title string) string {
	normalized := strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(title)), " "))
	digest := sha256.Sum256([]byte(normalized))
	return "topic_" + hexBytes(digest[:8])
}

var _ assessment.Catalog = (*AssessmentCatalog)(nil)
