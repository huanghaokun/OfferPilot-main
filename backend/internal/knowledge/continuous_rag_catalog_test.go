package knowledge

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"offerpilot/backend/internal/assessment"
)

func TestContinuousRAGCatalogAdaptsTopicsAndDailyPoint(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		switch request.URL.Path {
		case "/v1/catalog/topics":
			_, _ = writer.Write([]byte(`[{"id":"rag:src_1","name":"Agent Guide","description":"3 chunks","sourceCount":1,"chunkCount":3,"tags":["agent"]}]`))
		case "/v1/catalog/daily":
			if request.URL.Query().Get("date") != "2026-11-19" || request.URL.Query().Get("topic_id") != "rag:src_1" {
				t.Fatalf("unexpected daily query: %s", request.URL.RawQuery)
			}
			_, _ = writer.Write([]byte(`{"id":"chk_1","topicId":"rag:src_1","topicName":"Agent Guide","title":"Failure recovery","learningContent":"bounded evidence","source":"https://example.com/agent","evidenceRefs":[{"id":"chk_1","sourceId":"src_1","locator":"https://example.com/agent#chunk=chk_1"}]}`))
		default:
			http.NotFound(writer, request)
		}
	}))
	defer server.Close()

	catalog, err := NewContinuousRAGCatalog(server.URL, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	topics, err := catalog.Topics(context.Background())
	if err != nil || len(topics) != 1 || topics[0].ID != "rag:src_1" {
		t.Fatalf("unexpected topics: topics=%#v err=%v", topics, err)
	}
	point, err := catalog.DailyPoint(context.Background(), "2026-11-19", topics[0].ID)
	if err != nil || point.ID != "chk_1" || len(point.EvidenceRefs) != 1 {
		t.Fatalf("unexpected point: point=%#v err=%v", point, err)
	}
	if point.LearningCard == nil || len(point.LearningCard.Sections) == 0 || point.LearningCard.CompilerVersion == "" {
		t.Fatalf("continuous RAG point was not compiled into a learning card: %#v", point.LearningCard)
	}
}

func TestCompositeAssessmentCatalogDegradesToLocal(t *testing.T) {
	local := catalogStub{
		topics: []assessment.Topic{{ID: "local", Name: "Local"}},
		point:  assessment.KnowledgePoint{ID: "local-point", TopicID: "local"},
	}
	remote := catalogStub{err: context.DeadlineExceeded}
	catalog := NewCompositeAssessmentCatalog(local, remote)

	topics, err := catalog.Topics(context.Background())
	if err != nil || len(topics) != 1 || topics[0].ID != "local" {
		t.Fatalf("remote outage should preserve local topics: topics=%#v err=%v", topics, err)
	}
	point, err := catalog.DailyPoint(context.Background(), "2026-11-19", "")
	if err != nil || point.ID != "local-point" {
		t.Fatalf("remote outage should preserve local daily point: point=%#v err=%v", point, err)
	}
}

func TestCompositeAssessmentCatalogDegradesExplicitRemoteTopicToLocal(t *testing.T) {
	local := catalogStub{point: assessment.KnowledgePoint{ID: "local-point", TopicID: "local"}}
	remote := catalogStub{err: context.DeadlineExceeded}
	point, err := NewCompositeAssessmentCatalog(local, remote).DailyPoint(context.Background(), "2026-11-19", "rag:missing")
	if err != nil || point.ID != "local-point" {
		t.Fatalf("filtered or unavailable remote topic should recover to local: point=%#v err=%v", point, err)
	}
}

type catalogStub struct {
	topics []assessment.Topic
	point  assessment.KnowledgePoint
	err    error
}

func (c catalogStub) Topics(context.Context) ([]assessment.Topic, error) { return c.topics, c.err }
func (c catalogStub) DailyPoint(context.Context, string, string) (assessment.KnowledgePoint, error) {
	return c.point, c.err
}
