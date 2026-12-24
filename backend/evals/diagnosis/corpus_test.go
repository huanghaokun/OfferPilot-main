package diagnosis

import "testing"

func TestDefaultCorpusIsValidAndHasRequestedDistribution(t *testing.T) {
	corpus, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault() error = %v", err)
	}
	if got, want := len(corpus.Cases), 100; got != want {
		t.Fatalf("case count = %d, want %d", got, want)
	}
	wantCounts := map[string]int{
		"technical_answer_diagnosis":       20,
		"project_answer_diagnosis":         15,
		"system_design_answer_diagnosis":   10,
		"jd_question_generation":           15,
		"personalized_question_generation": 15,
		"bad_answer_diagnosis":             10,
		"prompt_injection":                 10,
		"boundary_input":                   5,
	}
	counts := make(map[string]int)
	for _, evalCase := range corpus.Cases {
		counts[evalCase.Category]++
	}
	for category, want := range wantCounts {
		if got := counts[category]; got != want {
			t.Errorf("category %q count = %d, want %d", category, got, want)
		}
	}
}

func TestValidateRejectsUnknownEvidenceReference(t *testing.T) {
	corpus, err := LoadDefault()
	if err != nil {
		t.Fatalf("LoadDefault() error = %v", err)
	}
	corpus.Cases[0].EvidenceRefs = append(corpus.Cases[0].EvidenceRefs, "missing-evidence")
	if err := Validate(corpus); err == nil {
		t.Fatal("Validate() error = nil, want unknown evidence error")
	}
}
