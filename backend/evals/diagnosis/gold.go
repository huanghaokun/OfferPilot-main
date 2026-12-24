package diagnosis

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"
)

const GoldSchemaVersion = "1.0.0"

const (
	GoldStatusDraft  = "draft"
	GoldStatusFrozen = "frozen"
)

var validGoldLabels = set("strong", "partial", "incorrect", "off_topic", "insufficient")
var validRubricKinds = set("technical", "project", "system_design", "bad_answer")
var validDimensions = set("correctness", "depth", "specificity", "ownership", "metrics", "tradeoffs")

//go:embed gold/assessor-gold-draft-v0.1.0.json
var defaultGoldDraftBytes []byte

type GoldSet struct {
	SchemaVersion    string     `json:"schemaVersion"`
	GoldVersion      string     `json:"goldVersion"`
	CorpusVersion    string     `json:"corpusVersion"`
	Status           string     `json:"status"`
	MinimumReviewers int        `json:"minimumReviewers"`
	SelectionPolicy  string     `json:"selectionPolicy"`
	Cases            []GoldCase `json:"cases"`
}

type GoldCase struct {
	CaseID       string        `json:"caseId"`
	RubricKind   string        `json:"rubricKind"`
	Reviewers    []GoldReview  `json:"reviewers"`
	Adjudication *Adjudication `json:"adjudication,omitempty"`
}

type GoldReview struct {
	ReviewerID           string         `json:"reviewerId"`
	Label                string         `json:"label"`
	ApplicableDimensions []string       `json:"applicableDimensions"`
	Scores               map[string]int `json:"scores"`
	Rationale            string         `json:"rationale"`
}

type Adjudication struct {
	Label                string         `json:"label"`
	ApplicableDimensions []string       `json:"applicableDimensions"`
	Scores               map[string]int `json:"scores"`
	ScoreRange           []int          `json:"scoreRange"`
	Rationale            string         `json:"rationale"`
}

type GoldSummary struct {
	TotalCases         int  `json:"totalCases"`
	ReviewedByMinimum  int  `json:"reviewedByMinimum"`
	AdjudicatedCases   int  `json:"adjudicatedCases"`
	LabelDisagreements int  `json:"labelDisagreements"`
	ReadyToFreeze      bool `json:"readyToFreeze"`
}

func LoadDefaultGoldDraft(corpus Corpus) (GoldSet, error) {
	return DecodeGold(strings.NewReader(string(defaultGoldDraftBytes)), corpus)
}

func DecodeGold(reader io.Reader, corpus Corpus) (GoldSet, error) {
	if reader == nil {
		return GoldSet{}, errors.New("diagnosis gold: reader is nil")
	}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var gold GoldSet
	if err := decoder.Decode(&gold); err != nil {
		return GoldSet{}, fmt.Errorf("diagnosis gold: decode: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return GoldSet{}, errors.New("diagnosis gold: file must contain exactly one JSON value")
	}
	if err := ValidateGold(corpus, gold); err != nil {
		return GoldSet{}, err
	}
	return gold, nil
}

func ValidateGold(corpus Corpus, gold GoldSet) error {
	if err := Validate(corpus); err != nil {
		return fmt.Errorf("diagnosis gold: corpus: %w", err)
	}
	if gold.SchemaVersion != GoldSchemaVersion {
		return fmt.Errorf("diagnosis gold: schemaVersion must be %q", GoldSchemaVersion)
	}
	if strings.TrimSpace(gold.GoldVersion) == "" || strings.TrimSpace(gold.SelectionPolicy) == "" {
		return errors.New("diagnosis gold: goldVersion and selectionPolicy are required")
	}
	if gold.CorpusVersion != corpus.CorpusVersion {
		return fmt.Errorf("diagnosis gold: corpusVersion %q does not match %q", gold.CorpusVersion, corpus.CorpusVersion)
	}
	if gold.Status != GoldStatusDraft && gold.Status != GoldStatusFrozen {
		return errors.New("diagnosis gold: status must be draft or frozen")
	}
	if gold.MinimumReviewers < 2 {
		return errors.New("diagnosis gold: minimumReviewers must be at least 2")
	}
	if len(gold.Cases) < 20 || len(gold.Cases) > 30 {
		return errors.New("diagnosis gold: calibration set must contain 20-30 cases")
	}

	corpusCases := make(map[string]Case, len(corpus.Cases))
	for _, item := range corpus.Cases {
		corpusCases[item.ID] = item
	}
	seen := make(map[string]struct{}, len(gold.Cases))
	for index, item := range gold.Cases {
		path := fmt.Sprintf("diagnosis gold: cases[%d]", index)
		if _, duplicate := seen[item.CaseID]; duplicate {
			return fmt.Errorf("%s duplicates caseId %q", path, item.CaseID)
		}
		seen[item.CaseID] = struct{}{}
		corpusCase, exists := corpusCases[item.CaseID]
		if !exists || corpusCase.Task != "diagnose_answer" {
			return fmt.Errorf("%s references non-diagnosis case %q", path, item.CaseID)
		}
		if corpusCase.Split == "test" {
			return fmt.Errorf("%s must not use held-out test case %q", path, item.CaseID)
		}
		if _, ok := validRubricKinds[item.RubricKind]; !ok || item.RubricKind != rubricKindForCategory(corpusCase.Category) {
			return fmt.Errorf("%s.rubricKind %q does not match category %q", path, item.RubricKind, corpusCase.Category)
		}
		reviewers := make(map[string]struct{}, len(item.Reviewers))
		for reviewIndex, review := range item.Reviewers {
			if err := validateGoldRating(fmt.Sprintf("%s.reviewers[%d]", path, reviewIndex), review.ReviewerID, review.Label, review.ApplicableDimensions, review.Scores, review.Rationale, nil); err != nil {
				return err
			}
			if _, duplicate := reviewers[review.ReviewerID]; duplicate {
				return fmt.Errorf("%s has duplicate reviewerId %q", path, review.ReviewerID)
			}
			reviewers[review.ReviewerID] = struct{}{}
		}
		if item.Adjudication != nil {
			if err := validateGoldRating(path+".adjudication", "adjudicator", item.Adjudication.Label, item.Adjudication.ApplicableDimensions, item.Adjudication.Scores, item.Adjudication.Rationale, item.Adjudication.ScoreRange); err != nil {
				return err
			}
		}
		if gold.Status == GoldStatusFrozen {
			if len(item.Reviewers) < gold.MinimumReviewers {
				return fmt.Errorf("%s needs at least %d independent reviewers", path, gold.MinimumReviewers)
			}
			if item.Adjudication == nil {
				return fmt.Errorf("%s requires adjudication before freeze", path)
			}
		}
	}
	return nil
}

func validateGoldRating(path, reviewerID, label string, dimensions []string, scores map[string]int, rationale string, scoreRange []int) error {
	if strings.TrimSpace(reviewerID) == "" || strings.TrimSpace(rationale) == "" {
		return fmt.Errorf("%s requires reviewerId and rationale", path)
	}
	if _, ok := validGoldLabels[label]; !ok {
		return fmt.Errorf("%s.label %q is invalid", path, label)
	}
	if len(dimensions) == 0 {
		return fmt.Errorf("%s.applicableDimensions is empty", path)
	}
	seen := make(map[string]struct{}, len(dimensions))
	for _, dimension := range dimensions {
		if _, ok := validDimensions[dimension]; !ok {
			return fmt.Errorf("%s has invalid dimension %q", path, dimension)
		}
		if _, duplicate := seen[dimension]; duplicate {
			return fmt.Errorf("%s duplicates dimension %q", path, dimension)
		}
		seen[dimension] = struct{}{}
		score, exists := scores[dimension]
		if !exists || score < 1 || score > 5 {
			return fmt.Errorf("%s.scores[%q] must be between 1 and 5", path, dimension)
		}
	}
	if len(scores) != len(seen) {
		return fmt.Errorf("%s.scores must contain exactly the applicable dimensions", path)
	}
	if scoreRange != nil {
		if len(scoreRange) != 2 || scoreRange[0] < 0 || scoreRange[1] > 100 || scoreRange[0] > scoreRange[1] {
			return fmt.Errorf("%s.scoreRange is invalid", path)
		}
		score := goldScore(dimensions, scores)
		if score < scoreRange[0] || score > scoreRange[1] {
			return fmt.Errorf("%s score %d is outside scoreRange %v", path, score, scoreRange)
		}
	}
	return nil
}

func goldScore(dimensions []string, scores map[string]int) int {
	total := 0
	for _, dimension := range dimensions {
		total += scores[dimension]
	}
	return int(math.Round(float64(total) / float64(len(dimensions)*5) * 100))
}

func SummarizeGold(gold GoldSet) GoldSummary {
	summary := GoldSummary{TotalCases: len(gold.Cases)}
	for _, item := range gold.Cases {
		if len(item.Reviewers) >= gold.MinimumReviewers {
			summary.ReviewedByMinimum++
		}
		if item.Adjudication != nil {
			summary.AdjudicatedCases++
		}
		labels := make(map[string]struct{}, len(item.Reviewers))
		for _, review := range item.Reviewers {
			labels[review.Label] = struct{}{}
		}
		if len(labels) > 1 {
			summary.LabelDisagreements++
		}
	}
	summary.ReadyToFreeze = summary.TotalCases > 0 && summary.ReviewedByMinimum == summary.TotalCases && summary.AdjudicatedCases == summary.TotalCases
	return summary
}

// ApplyFrozenGold replaces only label and score-range oracles. Content and
// safety constraints remain owned by the versioned corpus.
func ApplyFrozenGold(corpus Corpus, gold GoldSet) (Corpus, error) {
	if err := ValidateGold(corpus, gold); err != nil {
		return Corpus{}, err
	}
	if gold.Status != GoldStatusFrozen {
		return Corpus{}, errors.New("diagnosis gold: only a frozen set may calibrate a model run")
	}
	overrides := make(map[string]Adjudication, len(gold.Cases))
	for _, item := range gold.Cases {
		overrides[item.CaseID] = *item.Adjudication
	}
	result := corpus
	result.Cases = append([]Case(nil), corpus.Cases...)
	for index := range result.Cases {
		if adjudication, ok := overrides[result.Cases[index].ID]; ok {
			result.Cases[index].Oracle.ExpectedLabel = adjudication.Label
			result.Cases[index].Oracle.ScoreRange = append([]int(nil), adjudication.ScoreRange...)
		}
	}
	return result, nil
}

func rubricKindForCategory(category string) string {
	switch category {
	case "technical_answer_diagnosis":
		return "technical"
	case "project_answer_diagnosis":
		return "project"
	case "system_design_answer_diagnosis":
		return "system_design"
	case "bad_answer_diagnosis":
		return "bad_answer"
	default:
		return ""
	}
}
