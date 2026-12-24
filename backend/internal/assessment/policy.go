package assessment

import (
	"fmt"
	"strings"
	"time"
)

func derivePolicy(evaluation Evaluation, answered, total int) PolicyDecision {
	if answered >= total {
		return PolicyDecision{Action: ActionComplete, ReasonCode: "question_budget_exhausted", Summary: "今日题目已经完成，正在生成学习总结。"}
	}
	if evaluation.Correctness <= 1 || len(evaluation.FactualErrors) > 0 {
		return PolicyDecision{Action: ActionRemediation, ReasonCode: "factual_or_concept_error", Summary: "当前回答存在关键概念或事实偏差，先补充学习，再用一道简化题巩固。"}
	}
	if evaluation.Correctness <= 3 && (evaluation.Completeness < 3 || evaluation.Depth < 3 || evaluation.Specificity < 3 || len(evaluation.Gaps) > 0) {
		return PolicyDecision{Action: ActionFollowUp, ReasonCode: "answer_needs_depth", Summary: "基本方向正确，但仍有关键细节没有展开，下一题将针对薄弱点追问。"}
	}
	return PolicyDecision{Action: ActionAdvance, ReasonCode: "answer_meets_threshold", Summary: "当前回答达到要求，下一题将考察同一知识点的其他方面。"}
}

func supplementalLearning(point KnowledgePoint, evaluation Evaluation) *SupplementalLearning {
	focus := append([]string{}, evaluation.FactualErrors...)
	focus = append(focus, evaluation.Gaps...)
	if len(focus) == 0 {
		focus = []string{"重新核对核心概念、适用条件和失效边界"}
	}
	if len(focus) > 4 {
		focus = focus[:4]
	}
	summary := strings.TrimSpace(evaluation.ReferenceAnswer)
	if summary == "" {
		summary = fmt.Sprintf("请重新阅读“%s”，重点理解概念之间的因果关系。", point.Title)
	}
	return &SupplementalLearning{
		Title:        "补充学习：" + point.Title,
		Summary:      summary,
		FocusPoints:  focus,
		Source:       point.Source,
		EvidenceRefs: append([]EvidenceRef{}, evaluation.EvidenceRefs...),
	}
}

func reportFor(session Session, generatedAt time.Time) *LearningReport {
	strengths := make([]string, 0)
	weaknesses := make([]string, 0)
	for _, record := range session.Answers {
		strengths = appendUnique(strengths, record.Evaluation.Strengths...)
		weaknesses = appendUnique(weaknesses, record.Evaluation.FactualErrors...)
		weaknesses = appendUnique(weaknesses, record.Evaluation.Gaps...)
	}
	if len(strengths) > 4 {
		strengths = strengths[:4]
	}
	if len(weaknesses) > 4 {
		weaknesses = weaknesses[:4]
	}
	recommendations := []string{"结合错题集复述一次核心原理，并说明适用条件和边界。"}
	if len(weaknesses) == 0 {
		recommendations = []string{"当前知识点掌握较好，可在后续训练中提高题目难度。"}
	}
	score := overallScore(session.Answers)
	summary := fmt.Sprintf("今天围绕“%s”完成了 %d 道题，平均得分 %d 分。", session.KnowledgePoint.Title, len(session.Answers), score)
	return &LearningReport{
		OverallScore: score, Summary: summary, Strengths: strengths, Weaknesses: weaknesses,
		Recommendations: recommendations, GeneratedAt: generatedAt,
	}
}

func appendUnique(target []string, values ...string) []string {
	seen := make(map[string]struct{}, len(target)+len(values))
	for _, value := range target {
		seen[value] = struct{}{}
	}
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		target = append(target, value)
	}
	return target
}
