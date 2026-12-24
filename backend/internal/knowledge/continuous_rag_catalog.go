package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"offerpilot/backend/internal/assessment"
)

// ContinuousRAGCatalog adapts the independently deployed Continuous RAG API
// to the assessment domain without giving an LLM unrestricted retrieval tools.
type ContinuousRAGCatalog struct {
	baseURL string
	client  *http.Client
}

func NewContinuousRAGCatalog(baseURL string, client *http.Client) (*ContinuousRAGCatalog, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, errors.New("knowledge: continuous RAG URL must be an absolute HTTP(S) URL")
	}
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	return &ContinuousRAGCatalog{baseURL: baseURL, client: client}, nil
}

func (c *ContinuousRAGCatalog) Topics(ctx context.Context) ([]assessment.Topic, error) {
	var topics []assessment.Topic
	if err := c.get(ctx, "/v1/catalog/topics", &topics); err != nil {
		return nil, err
	}
	return topics, nil
}

func (c *ContinuousRAGCatalog) DailyPoint(ctx context.Context, date, topicID string) (assessment.KnowledgePoint, error) {
	return c.DailyPointFor(ctx, date, topicID, assessment.SelectionProfile{})
}

func (c *ContinuousRAGCatalog) DailyPointFor(ctx context.Context, date, topicID string, profile assessment.SelectionProfile) (assessment.KnowledgePoint, error) {
	query := url.Values{"date": []string{date}}
	if strings.TrimSpace(topicID) != "" {
		query.Set("topic_id", strings.TrimSpace(topicID))
	}
	if strings.TrimSpace(profile.LearnerID) != "" {
		query.Set("learner_id", strings.TrimSpace(profile.LearnerID))
	}
	for _, pointID := range profile.RecentPointIDs {
		if value := strings.TrimSpace(pointID); value != "" {
			query.Add("recent_point_id", value)
		}
	}
	for _, topic := range profile.WeakTopics {
		if value := strings.TrimSpace(topic); value != "" {
			query.Add("weak_topic", value)
		}
	}
	var point assessment.KnowledgePoint
	if err := c.get(ctx, "/v1/catalog/daily?"+query.Encode(), &point); err != nil {
		return assessment.KnowledgePoint{}, err
	}
	compileContinuousRAGPoint(&point)
	return point, nil
}

func compileContinuousRAGPoint(point *assessment.KnowledgePoint) {
	if point == nil || strings.TrimSpace(point.LearningContent) == "" {
		return
	}
	contentLines := strings.Split(strings.ReplaceAll(point.LearningContent, "\r\n", "\n"), "\n")
	cleanLines := make([]string, 0, len(contentLines))
	for _, line := range contentLines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "> 来源：") {
			continue
		}
		cleanLines = append(cleanLines, line)
	}
	content := strings.TrimSpace(strings.Join(cleanLines, "\n"))
	if content == "" {
		return
	}
	entry := Entry{
		ID: point.ID, Source: point.Source, Title: point.TopicName, Question: point.Title,
		Excerpt: content, markdown: content, body: content,
	}
	card, err := NewKnowledgeCompiler().Compile(entry)
	if err != nil {
		return
	}
	point.LearningCard = &card
	point.LearningContent = RenderLearningCard(card)
}

func (c *ContinuousRAGCatalog) get(ctx context.Context, path string, output any) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return fmt.Errorf("knowledge: create continuous RAG request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := c.client.Do(request)
	if err != nil {
		return fmt.Errorf("knowledge: continuous RAG unavailable: %w", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return fmt.Errorf("knowledge: read continuous RAG response: %w", err)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("knowledge: continuous RAG returned %s: %s", response.Status, strings.TrimSpace(string(body)))
	}
	if err := json.Unmarshal(body, output); err != nil {
		return fmt.Errorf("knowledge: decode continuous RAG response: %w", err)
	}
	return nil
}

// CompositeAssessmentCatalog merges durable local Markdown knowledge with
// synchronized web knowledge. Remote outages degrade to the local catalog for
// default selection, while explicitly selected remote topics fail visibly.
type CompositeAssessmentCatalog struct {
	local  assessment.Catalog
	remote assessment.Catalog
}

func NewCompositeAssessmentCatalog(local, remote assessment.Catalog) *CompositeAssessmentCatalog {
	return &CompositeAssessmentCatalog{local: local, remote: remote}
}

func (c *CompositeAssessmentCatalog) Topics(ctx context.Context) ([]assessment.Topic, error) {
	localTopics, localErr := c.local.Topics(ctx)
	if localErr != nil {
		return nil, localErr
	}
	remoteTopics, remoteErr := c.remote.Topics(ctx)
	if remoteErr != nil {
		return localTopics, nil
	}
	result := append(append([]assessment.Topic{}, localTopics...), remoteTopics...)
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}

func (c *CompositeAssessmentCatalog) DailyPoint(ctx context.Context, date, topicID string) (assessment.KnowledgePoint, error) {
	return c.DailyPointFor(ctx, date, topicID, assessment.SelectionProfile{})
}

func (c *CompositeAssessmentCatalog) DailyPointFor(ctx context.Context, date, topicID string, profile assessment.SelectionProfile) (assessment.KnowledgePoint, error) {
	topicID = strings.TrimSpace(topicID)
	if strings.HasPrefix(topicID, "rag:") {
		point, err := dailyPointFor(ctx, c.remote, date, topicID, profile)
		if err == nil {
			return point, nil
		}
		return c.local.DailyPoint(ctx, date, "")
	}
	if topicID != "" {
		return c.local.DailyPoint(ctx, date, topicID)
	}
	topics, err := c.Topics(ctx)
	if err != nil || len(topics) == 0 {
		return c.local.DailyPoint(ctx, date, "")
	}
	digest := sha256.Sum256([]byte(date))
	selected := topics[binary.BigEndian.Uint64(digest[:8])%uint64(len(topics))]
	if strings.HasPrefix(selected.ID, "rag:") {
		point, remoteErr := dailyPointFor(ctx, c.remote, date, selected.ID, profile)
		if remoteErr == nil {
			return point, nil
		}
		return c.local.DailyPoint(ctx, date, "")
	}
	return c.local.DailyPoint(ctx, date, selected.ID)
}

func dailyPointFor(ctx context.Context, catalog assessment.Catalog, date, topicID string, profile assessment.SelectionProfile) (assessment.KnowledgePoint, error) {
	if personalized, ok := catalog.(assessment.PersonalizedCatalog); ok {
		return personalized.DailyPointFor(ctx, date, topicID, profile)
	}
	return catalog.DailyPoint(ctx, date, topicID)
}

var _ assessment.Catalog = (*ContinuousRAGCatalog)(nil)
var _ assessment.Catalog = (*CompositeAssessmentCatalog)(nil)
var _ assessment.PersonalizedCatalog = (*ContinuousRAGCatalog)(nil)
var _ assessment.PersonalizedCatalog = (*CompositeAssessmentCatalog)(nil)
