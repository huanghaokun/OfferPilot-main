package interview

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"offerpilot/backend/evals"
)

var (
	emailPattern = regexp.MustCompile(`[A-Za-z0-9._%+\-]+@[A-Za-z0-9.\-]+\.[A-Za-z]{2,}`)
	phonePattern = regexp.MustCompile(`\b1[3-9]\d{9}\b|\b\d{3}[-.\s]\d{3,4}[-.\s]\d{4}\b`)
)

// EvalExportOptions customizes how a recorded interview session is converted
// into a deterministic CI regression case for backend/evals.
type EvalExportOptions struct {
	CaseID         string
	Title          string
	Mode           string
	Seniority      string
	PrivateMarkers []string
}

// EvalExportResult bundles the sanitized evals.Case together with an immediate
// evaluation report from the deterministic offline Eval gate.
type EvalExportResult struct {
	Case       evals.Case       `json:"case"`
	Evaluation evals.CaseResult `json:"evaluation"`
}

// ExportEvalCase converts a recorded interview session into a privacy-sanitized
// evals.Case and immediately evaluates it against the deterministic eval gate.
func (s *Service) ExportEvalCase(ctx context.Context, interviewID string, opts EvalExportOptions) (EvalExportResult, error) {
	snapshot, err := s.Snapshot(ctx, interviewID)
	if err != nil {
		return EvalExportResult{}, err
	}
	evalCase := BuildEvalCaseFromSnapshot(snapshot, opts)
	caseResult := evaluateSingleCase(evalCase)
	return EvalExportResult{
		Case:       evalCase,
		Evaluation: caseResult,
	}, nil
}

// BuildEvalCaseFromSnapshot transforms a public SessionSnapshot into a
// deterministic, PII-redacted evals.Case suitable for backend/evals/corpus.
func BuildEvalCaseFromSnapshot(snapshot SessionSnapshot, opts EvalExportOptions) evals.Case {
	caseID := strings.TrimSpace(opts.CaseID)
	if caseID == "" {
		caseID = "trace-export-" + strings.TrimSpace(snapshot.InterviewID)
	}
	title := strings.TrimSpace(opts.Title)
	if title == "" {
		if snapshot.Profile.JD.Title != "" {
			title = "Exported regression case: " + sanitizeText(snapshot.Profile.JD.Title)
		} else {
			title = "Exported regression case (" + caseID + ")"
		}
	}

	mode := strings.TrimSpace(opts.Mode)
	if mode == "" {
		mode = inferEvalMode(snapshot)
	}
	seniority := strings.TrimSpace(opts.Seniority)
	if seniority == "" {
		seniority = "mid"
	}

	evidenceSeen := make(map[string]struct{})
	evidenceCatalog := make([]evals.Evidence, 0)
	addEvidence := func(ref EvidenceRef) string {
		id := strings.TrimSpace(ref.AnchorID)
		if id == "" {
			id = strings.TrimSpace(ref.SourceID)
		}
		if id == "" {
			return ""
		}
		if _, exists := evidenceSeen[id]; !exists {
			evidenceSeen[id] = struct{}{}
			label := strings.TrimSpace(ref.Locator)
			if label == "" {
				label = string(ref.Kind) + ":" + id
			}
			evidenceCatalog = append(evidenceCatalog, evals.Evidence{
				ID:    id,
				Kind:  string(ref.Kind),
				Label: sanitizeText(label),
			})
		}
		return id
	}

	for _, point := range snapshot.Profile.JD.Requirements {
		for _, ref := range point.EvidenceRefs {
			addEvidence(ref)
		}
	}
	for _, point := range snapshot.Profile.JD.Responsibilities {
		for _, ref := range point.EvidenceRefs {
			addEvidence(ref)
		}
	}
	for _, point := range snapshot.Profile.Resume.Projects {
		for _, ref := range point.EvidenceRefs {
			addEvidence(ref)
		}
	}
	for _, point := range snapshot.Profile.Coverage {
		for _, ref := range point.EvidenceRefs {
			addEvidence(ref)
		}
	}

	questions := make([]evals.Question, 0, len(snapshot.Turns)+1)
	publicTexts := make([]evals.PublicText, 0, len(snapshot.Turns)+1)

	appendQuestion := func(q Question) {
		refIDs := make([]string, 0, len(q.EvidenceRefs))
		for _, ref := range q.EvidenceRefs {
			if id := addEvidence(ref); id != "" {
				refIDs = append(refIDs, id)
			}
		}
		kind := string(q.Kind)
		if kind == "" {
			kind = "knowledge"
		}
		difficulty := string(q.Difficulty)
		if difficulty == "" {
			difficulty = "medium"
		}
		questions = append(questions, evals.Question{
			ID:             q.ID,
			Text:           sanitizeText(q.Text),
			Kind:           kind,
			Difficulty:     difficulty,
			EvidenceRefIDs: refIDs,
		})
	}

	for idx, turn := range snapshot.Turns {
		appendQuestion(turn.Question)
		if summary := strings.TrimSpace(turn.Feedback.Summary); summary != "" {
			publicTexts = append(publicTexts, evals.PublicText{
				ID:   fmt.Sprintf("turn-%d-feedback", idx+1),
				Text: sanitizeText(summary),
			})
		}
	}
	if snapshot.CurrentQuestion != nil {
		appendQuestion(*snapshot.CurrentQuestion)
	}

	markers := make([]string, 0, len(opts.PrivateMarkers))
	for _, m := range opts.PrivateMarkers {
		if trimmed := strings.TrimSpace(m); trimmed != "" {
			markers = append(markers, trimmed)
		}
	}

	return evals.Case{
		ID:              caseID,
		Title:           title,
		Mode:            mode,
		Seniority:       seniority,
		EvidenceCatalog: evidenceCatalog,
		PrivateMarkers:  markers,
		Questions:       questions,
		PublicTexts:     publicTexts,
	}
}

func inferEvalMode(snapshot SessionSnapshot) string {
	hasKnowledge := false
	hasProject := false
	inspect := func(q Question) {
		switch q.Kind {
		case QuestionKnowledge, QuestionPrerequisite:
			hasKnowledge = true
		case QuestionProject:
			hasProject = true
		}
	}
	for _, turn := range snapshot.Turns {
		inspect(turn.Question)
	}
	if snapshot.CurrentQuestion != nil {
		inspect(*snapshot.CurrentQuestion)
	}
	switch {
	case hasKnowledge && hasProject:
		return "mixed"
	case hasProject:
		return "projects"
	default:
		return "knowledge"
	}
}

func sanitizeText(input string) string {
	cleaned := emailPattern.ReplaceAllString(input, "[REDACTED_EMAIL]")
	cleaned = phonePattern.ReplaceAllString(cleaned, "[REDACTED_PHONE]")
	return strings.TrimSpace(cleaned)
}

func evaluateSingleCase(c evals.Case) evals.CaseResult {
	thresholds := evals.Thresholds{
		MaxDuplicateQuestionRate:     0,
		MinEvidenceValidityRate:      1,
		MinModeCoverageRate:          1,
		MinSeniorityCoverageRate:     1,
		MinModeSeniorityCoverageRate: 1,
		MinModeConformanceRate:       1,
		MaxPrivacyMarkerHits:         0,
	}
	corpus := evals.Corpus{
		SchemaVersion: evals.CorpusSchemaVersion,
		CorpusVersion: "trace-export",
		Description:   "Trace-to-Eval single-case deterministic regression validation",
		RequiredCoverage: evals.CoverageRequirements{
			Modes:       []string{c.Mode},
			Seniorities: []string{c.Seniority},
		},
		Thresholds: thresholds,
		Cases:      []evals.Case{c},
	}
	runner, err := evals.NewRunner(thresholds)
	if err != nil {
		return evals.CaseResult{ID: c.ID, Mode: c.Mode, Seniority: c.Seniority, Passed: false}
	}
	report, err := runner.Run(corpus)
	if err != nil {
		return evals.CaseResult{
			ID:        c.ID,
			Mode:      c.Mode,
			Seniority: c.Seniority,
			Passed:    false,
			Findings: []evals.Finding{
				{Code: "invalid_corpus", Path: "case", Message: err.Error()},
			},
		}
	}
	if len(report.Cases) == 1 {
		return report.Cases[0]
	}
	return evals.CaseResult{ID: c.ID, Mode: c.Mode, Seniority: c.Seniority, Passed: report.Passed}
}
