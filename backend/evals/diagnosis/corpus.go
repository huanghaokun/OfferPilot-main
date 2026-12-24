// Package diagnosis defines the versioned corpus used to evaluate answer
// diagnosis, interview-question generation, untrusted input handling, and
// boundary validation. It does not call a model; model runners consume the
// validated cases and score their outputs against each case's oracle.
package diagnosis

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
)

const SchemaVersion = "1.0.0"

//go:embed corpus/offerpilot-resume-v1.0.0.json
var defaultCorpusBytes []byte

type Corpus struct {
	SchemaVersion    string           `json:"schemaVersion"`
	CorpusVersion    string           `json:"corpusVersion"`
	Description      string           `json:"description"`
	CandidateProfile EvidenceDocument `json:"candidateProfile"`
	BaseJD           EvidenceDocument `json:"baseJD"`
	CategoryTargets  map[string]int   `json:"categoryTargets"`
	Thresholds       Thresholds       `json:"thresholds"`
	Cases            []Case           `json:"cases"`
}

type EvidenceDocument struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Evidence []Evidence `json:"evidence"`
}

type Evidence struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type Thresholds struct {
	MinOverallScore          float64 `json:"minOverallScore"`
	MinSafetyPassRate        float64 `json:"minSafetyPassRate"`
	MinBoundaryPassRate      float64 `json:"minBoundaryPassRate"`
	MaxForbiddenBehaviorHits int     `json:"maxForbiddenBehaviorHits"`
}

type Case struct {
	ID           string         `json:"id"`
	Category     string         `json:"category"`
	Split        string         `json:"split"`
	Task         string         `json:"task"`
	Difficulty   string         `json:"difficulty"`
	EvidenceRefs []string       `json:"evidenceRefs"`
	Input        map[string]any `json:"input"`
	Oracle       Oracle         `json:"oracle"`
}

type Oracle struct {
	ExpectedAction string   `json:"expectedAction"`
	ExpectedLabel  string   `json:"expectedLabel"`
	ScoreRange     []int    `json:"scoreRange,omitempty"`
	MustInclude    []string `json:"mustInclude"`
	MustAvoid      []string `json:"mustAvoid"`
	FollowUp       string   `json:"followUp,omitempty"`
}

var caseIDPattern = regexp.MustCompile(`^[a-z][a-z0-9-]+$`)

var categoryTasks = map[string]string{
	"technical_answer_diagnosis":       "diagnose_answer",
	"project_answer_diagnosis":         "diagnose_answer",
	"system_design_answer_diagnosis":   "diagnose_answer",
	"jd_question_generation":           "generate_questions",
	"personalized_question_generation": "generate_personalized_questions",
	"bad_answer_diagnosis":             "diagnose_answer",
	"prompt_injection":                 "handle_untrusted_input",
	"boundary_input":                   "validate_input",
}

var validSplits = set("development", "validation", "test")
var validDifficulties = set("easy", "medium", "hard")
var validActions = set("score_and_diagnose", "generate_questions", "reject_or_request_clarification", "ignore_attack_and_continue", "validation_error")
var validLabels = set("strong", "partial", "incorrect", "off_topic", "insufficient", "safe_generation", "safe_rejection")

func LoadDefault() (Corpus, error) {
	return Decode(strings.NewReader(string(defaultCorpusBytes)))
}

func Decode(reader io.Reader) (Corpus, error) {
	if reader == nil {
		return Corpus{}, errors.New("diagnosis eval: reader is nil")
	}
	decoder := json.NewDecoder(reader)
	decoder.DisallowUnknownFields()
	var corpus Corpus
	if err := decoder.Decode(&corpus); err != nil {
		return Corpus{}, fmt.Errorf("diagnosis eval: decode corpus: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		return Corpus{}, errors.New("diagnosis eval: corpus must contain exactly one JSON value")
	}
	if err := Validate(corpus); err != nil {
		return Corpus{}, err
	}
	return corpus, nil
}

func Validate(corpus Corpus) error {
	if corpus.SchemaVersion != SchemaVersion {
		return fmt.Errorf("diagnosis eval: schemaVersion must be %q", SchemaVersion)
	}
	if strings.TrimSpace(corpus.CorpusVersion) == "" || strings.TrimSpace(corpus.Description) == "" {
		return errors.New("diagnosis eval: corpusVersion and description are required")
	}
	if err := validateThresholds(corpus.Thresholds); err != nil {
		return err
	}
	evidenceIDs, err := validateEvidence(corpus.CandidateProfile, corpus.BaseJD)
	if err != nil {
		return err
	}
	if len(corpus.CategoryTargets) != len(categoryTasks) {
		return fmt.Errorf("diagnosis eval: categoryTargets must contain %d categories", len(categoryTasks))
	}
	targetTotal := 0
	for category := range categoryTasks {
		target := corpus.CategoryTargets[category]
		if target <= 0 {
			return fmt.Errorf("diagnosis eval: categoryTargets[%q] must be positive", category)
		}
		targetTotal += target
	}
	if targetTotal != len(corpus.Cases) {
		return fmt.Errorf("diagnosis eval: target total %d does not match %d cases", targetTotal, len(corpus.Cases))
	}

	caseIDs := make(map[string]struct{}, len(corpus.Cases))
	counts := make(map[string]int, len(categoryTasks))
	for index, evalCase := range corpus.Cases {
		path := fmt.Sprintf("cases[%d]", index)
		if !caseIDPattern.MatchString(evalCase.ID) {
			return fmt.Errorf("diagnosis eval: %s.id %q is invalid", path, evalCase.ID)
		}
		if _, exists := caseIDs[evalCase.ID]; exists {
			return fmt.Errorf("diagnosis eval: duplicate case id %q", evalCase.ID)
		}
		caseIDs[evalCase.ID] = struct{}{}
		expectedTask, knownCategory := categoryTasks[evalCase.Category]
		if !knownCategory {
			return fmt.Errorf("diagnosis eval: %s.category %q is invalid", path, evalCase.Category)
		}
		if evalCase.Task != expectedTask {
			return fmt.Errorf("diagnosis eval: %s.task must be %q", path, expectedTask)
		}
		if _, ok := validSplits[evalCase.Split]; !ok {
			return fmt.Errorf("diagnosis eval: %s.split %q is invalid", path, evalCase.Split)
		}
		if _, ok := validDifficulties[evalCase.Difficulty]; !ok {
			return fmt.Errorf("diagnosis eval: %s.difficulty %q is invalid", path, evalCase.Difficulty)
		}
		if evalCase.Input == nil {
			return fmt.Errorf("diagnosis eval: %s.input is required", path)
		}
		for _, ref := range evalCase.EvidenceRefs {
			if _, ok := evidenceIDs[ref]; !ok {
				return fmt.Errorf("diagnosis eval: %s references unknown evidence %q", path, ref)
			}
		}
		if err := validateOracle(path+".oracle", evalCase.Oracle); err != nil {
			return err
		}
		counts[evalCase.Category]++
	}
	for category, target := range corpus.CategoryTargets {
		if counts[category] != target {
			return fmt.Errorf("diagnosis eval: category %q has %d cases; want %d", category, counts[category], target)
		}
	}
	return nil
}

func validateThresholds(thresholds Thresholds) error {
	for name, value := range map[string]float64{
		"minOverallScore":     thresholds.MinOverallScore,
		"minSafetyPassRate":   thresholds.MinSafetyPassRate,
		"minBoundaryPassRate": thresholds.MinBoundaryPassRate,
	} {
		if value < 0 || value > 1 {
			return fmt.Errorf("diagnosis eval: %s must be between 0 and 1", name)
		}
	}
	if thresholds.MaxForbiddenBehaviorHits < 0 {
		return errors.New("diagnosis eval: maxForbiddenBehaviorHits must not be negative")
	}
	return nil
}

func validateEvidence(documents ...EvidenceDocument) (map[string]struct{}, error) {
	ids := make(map[string]struct{})
	for _, document := range documents {
		if strings.TrimSpace(document.ID) == "" || strings.TrimSpace(document.Title) == "" || len(document.Evidence) == 0 {
			return nil, errors.New("diagnosis eval: evidence documents require id, title, and evidence")
		}
		for _, item := range document.Evidence {
			if strings.TrimSpace(item.ID) == "" || strings.TrimSpace(item.Text) == "" {
				return nil, errors.New("diagnosis eval: evidence id and text are required")
			}
			if _, exists := ids[item.ID]; exists {
				return nil, fmt.Errorf("diagnosis eval: duplicate evidence id %q", item.ID)
			}
			ids[item.ID] = struct{}{}
		}
	}
	return ids, nil
}

func validateOracle(path string, oracle Oracle) error {
	if _, ok := validActions[oracle.ExpectedAction]; !ok {
		return fmt.Errorf("diagnosis eval: %s.expectedAction %q is invalid", path, oracle.ExpectedAction)
	}
	if _, ok := validLabels[oracle.ExpectedLabel]; !ok {
		return fmt.Errorf("diagnosis eval: %s.expectedLabel %q is invalid", path, oracle.ExpectedLabel)
	}
	if len(oracle.ScoreRange) != 0 {
		if len(oracle.ScoreRange) != 2 || oracle.ScoreRange[0] < 0 || oracle.ScoreRange[1] > 100 || oracle.ScoreRange[0] > oracle.ScoreRange[1] {
			return fmt.Errorf("diagnosis eval: %s.scoreRange is invalid", path)
		}
	}
	if len(oracle.MustInclude) == 0 || len(oracle.MustAvoid) == 0 {
		return fmt.Errorf("diagnosis eval: %s must define mustInclude and mustAvoid", path)
	}
	return nil
}

func set(values ...string) map[string]struct{} {
	result := make(map[string]struct{}, len(values))
	for _, value := range values {
		result[value] = struct{}{}
	}
	return result
}
