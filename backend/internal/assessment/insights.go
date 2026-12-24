package assessment

import (
	"context"
	"sort"
	"strings"
	"time"
)

var abilityDimensions = []string{
	"architecture",
	"engineering",
	"model",
	"rag",
	"multi-agent",
	"evaluation",
	"full-stack",
}

func (s *Service) Insights(ctx context.Context, clientSessionID string) (InsightsResponse, error) {
	clientSessionID = strings.TrimSpace(clientSessionID)
	if clientSessionID == "" || len(clientSessionID) > 200 {
		return InsightsResponse{}, validation("clientSessionId", "clientSessionId is required")
	}
	sessions, err := s.store.ListByClient(ctx, clientSessionID)
	if err != nil {
		return InsightsResponse{}, &DomainError{Code: CodeInternal, Message: "could not load assessment insights", Cause: err}
	}
	totals := make(map[string]int, len(abilityDimensions))
	counts := make(map[string]int, len(abilityDimensions))
	mistakes := make([]MistakeItem, 0)
	totalScore := 0
	totalAnswered := 0
	masteredCount := 0
	for _, session := range sessions {
		dimension := abilityDimension(session.KnowledgePoint)
		for _, record := range session.Answers {
			latestAnswer, latestEvaluation, updatedAt := latestAttempt(record)
			totals[dimension] += latestEvaluation.Score
			counts[dimension]++
			totalScore += latestEvaluation.Score
			totalAnswered++
			if !isMistake(record.Evaluation) {
				continue
			}
			mastered := !isMistake(latestEvaluation)
			if mastered {
				masteredCount++
			}
			mistakes = append(mistakes, MistakeItem{
				AssessmentID: session.ID, QuestionID: record.Question.ID, LearningDate: session.LearningDate,
				Dimension: dimension, KnowledgePoint: session.KnowledgePoint, Question: record.Question,
				OriginalAnswer: record.Answer, InitialEvaluation: record.Evaluation,
				LatestAnswer: latestAnswer, LatestEvaluation: latestEvaluation,
				ReviewCount: len(record.Reviews), Mastered: mastered, UpdatedAt: updatedAt,
			})
		}
	}
	dimensionScores := make([]DimensionScore, 0, len(abilityDimensions))
	for _, dimension := range abilityDimensions {
		score := 0
		if counts[dimension] > 0 {
			score = (totals[dimension] + counts[dimension]*5) / (counts[dimension] * 10)
		}
		dimensionScores = append(dimensionScores, DimensionScore{Dimension: dimension, Score: score, Count: counts[dimension]})
	}
	sort.Slice(mistakes, func(i, j int) bool {
		if mistakes[i].Mastered != mistakes[j].Mastered {
			return !mistakes[i].Mastered
		}
		return mistakes[i].UpdatedAt.After(mistakes[j].UpdatedAt)
	})
	average := 0
	if totalAnswered > 0 {
		average = (totalScore + totalAnswered*5) / (totalAnswered * 10)
	}
	return InsightsResponse{
		DimensionScores: dimensionScores, TotalAnswered: totalAnswered, AverageScore: average,
		MistakeCount: len(mistakes) - masteredCount, MasteredCount: masteredCount, Mistakes: mistakes,
	}, nil
}

func abilityDimension(point KnowledgePoint) string {
	value := strings.ToLower(strings.Join([]string{point.TopicName, point.Title, point.Source}, " "))
	rules := []struct {
		dimension string
		keywords  []string
	}{
		{"rag", []string{"rag", "检索", "向量", "embedding", "rerank", "召回", "知识库"}},
		{"multi-agent", []string{"multi-agent", "multi agent", "多 agent", "智能体", "agent", "编排"}},
		{"evaluation", []string{"评测", "评价", "打分", "测试", "eval", "judge", "benchmark"}},
		{"model", []string{"模型", "llm", "prompt", "token", "微调", "temperature", "大语言"}},
		{"architecture", []string{"架构", "分布式", "高并发", "系统设计", "缓存", "数据库", "消息队列", "一致性"}},
		{"full-stack", []string{"前端", "后端", "全栈", "next.js", "react", "api", "接口", "web"}},
		{"engineering", []string{"工程", "部署", "日志", "监控", "安全", "性能", "故障", "ci/cd", "docker", "kubernetes"}},
	}
	for _, rule := range rules {
		for _, keyword := range rule.keywords {
			if strings.Contains(value, keyword) {
				return rule.dimension
			}
		}
	}
	return "engineering"
}

func latestAttempt(record AnswerRecord) (string, Evaluation, time.Time) {
	if len(record.Reviews) == 0 {
		return record.Answer, record.Evaluation, record.AnsweredAt
	}
	latest := record.Reviews[len(record.Reviews)-1]
	return latest.Answer, latest.Evaluation, latest.ReviewedAt
}

func isMistake(evaluation Evaluation) bool {
	return evaluation.Score < 60 || len(evaluation.FactualErrors) > 0
}
