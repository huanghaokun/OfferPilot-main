package diagnosis

import "testing"

func TestDefaultGoldDraftIsBalancedAndNotFrozen(t *testing.T) {
	corpus, err := LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	gold, err := LoadDefaultGoldDraft(corpus)
	if err != nil {
		t.Fatalf("LoadDefaultGoldDraft() error = %v", err)
	}
	if gold.Status != GoldStatusDraft || len(gold.Cases) != 30 {
		t.Fatalf("gold status=%q cases=%d", gold.Status, len(gold.Cases))
	}

	corpusCases := make(map[string]Case, len(corpus.Cases))
	for _, item := range corpus.Cases {
		corpusCases[item.ID] = item
	}
	wantCategories := map[string]int{
		"technical_answer_diagnosis":     10,
		"project_answer_diagnosis":       8,
		"system_design_answer_diagnosis": 6,
		"bad_answer_diagnosis":           6,
	}
	categoryCounts := make(map[string]int)
	splitCounts := make(map[string]int)
	for _, item := range gold.Cases {
		corpusCase := corpusCases[item.CaseID]
		categoryCounts[corpusCase.Category]++
		splitCounts[corpusCase.Split]++
	}
	for category, want := range wantCategories {
		if got := categoryCounts[category]; got != want {
			t.Errorf("category %q = %d, want %d", category, got, want)
		}
	}
	if splitCounts["test"] != 0 || splitCounts["development"] == 0 || splitCounts["validation"] == 0 {
		t.Fatalf("unexpected split distribution: %#v", splitCounts)
	}
	summary := SummarizeGold(gold)
	if summary.ReadyToFreeze || summary.ReviewedByMinimum != 0 || summary.AdjudicatedCases != 0 {
		t.Fatalf("draft summary = %#v", summary)
	}
	if _, err := ApplyFrozenGold(corpus, gold); err == nil {
		t.Fatal("draft gold unexpectedly calibrated the corpus")
	}
}

func TestFrozenGoldRequiresTwoReviewsAndAppliesAdjudication(t *testing.T) {
	corpus, err := LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	gold, err := LoadDefaultGoldDraft(corpus)
	if err != nil {
		t.Fatal(err)
	}
	gold.Status = GoldStatusFrozen
	for index := range gold.Cases {
		dimensions := dimensionsForRubric(gold.Cases[index].RubricKind)
		scores := scoresFor(dimensions, 4)
		gold.Cases[index].Reviewers = []GoldReview{
			{ReviewerID: "reviewer-a", Label: "strong", ApplicableDimensions: dimensions, Scores: scores, Rationale: "Independent rubric review A."},
			{ReviewerID: "reviewer-b", Label: "strong", ApplicableDimensions: dimensions, Scores: scoresFor(dimensions, 4), Rationale: "Independent rubric review B."},
		}
		gold.Cases[index].Adjudication = &Adjudication{
			Label: "strong", ApplicableDimensions: dimensions, Scores: scoresFor(dimensions, 4),
			ScoreRange: []int{75, 85}, Rationale: "Adjudicated from both independent reviews.",
		}
	}
	gold.Cases[0].Adjudication.Label = "partial"

	if err := ValidateGold(corpus, gold); err != nil {
		t.Fatalf("ValidateGold() error = %v", err)
	}
	summary := SummarizeGold(gold)
	if !summary.ReadyToFreeze || summary.ReviewedByMinimum != 30 || summary.AdjudicatedCases != 30 {
		t.Fatalf("frozen summary = %#v", summary)
	}
	calibrated, err := ApplyFrozenGold(corpus, gold)
	if err != nil {
		t.Fatal(err)
	}
	if calibrated.Cases[0].ID != gold.Cases[0].CaseID || calibrated.Cases[0].Oracle.ExpectedLabel != "partial" {
		t.Fatalf("calibrated first case = %#v", calibrated.Cases[0].Oracle)
	}
	if got := calibrated.Cases[0].Oracle.ScoreRange; len(got) != 2 || got[0] != 75 || got[1] != 85 {
		t.Fatalf("calibrated score range = %#v", got)
	}
}

func TestFrozenGoldRejectsIncompleteOrInconsistentRatings(t *testing.T) {
	corpus, err := LoadDefault()
	if err != nil {
		t.Fatal(err)
	}
	gold, err := LoadDefaultGoldDraft(corpus)
	if err != nil {
		t.Fatal(err)
	}
	gold.Status = GoldStatusFrozen
	if err := ValidateGold(corpus, gold); err == nil {
		t.Fatal("frozen gold without reviews was accepted")
	}

	gold.Status = GoldStatusDraft
	gold.Cases[0].Reviewers = []GoldReview{{
		ReviewerID: "reviewer-a", Label: "strong", ApplicableDimensions: []string{"correctness"},
		Scores: map[string]int{"correctness": 6}, Rationale: "Invalid out-of-range score.",
	}}
	if err := ValidateGold(corpus, gold); err == nil {
		t.Fatal("out-of-range reviewer score was accepted")
	}
}

func dimensionsForRubric(kind string) []string {
	switch kind {
	case "project":
		return []string{"correctness", "depth", "specificity", "ownership", "metrics", "tradeoffs"}
	case "system_design":
		return []string{"correctness", "depth", "specificity", "tradeoffs"}
	default:
		return []string{"correctness", "depth", "specificity"}
	}
}

func scoresFor(dimensions []string, score int) map[string]int {
	result := make(map[string]int, len(dimensions))
	for _, dimension := range dimensions {
		result[dimension] = score
	}
	return result
}
