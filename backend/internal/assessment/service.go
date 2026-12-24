package assessment

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const MaxAnswerCharacters = 20_000

type Service struct {
	catalog Catalog
	agent   Agent
	store   Store
	clock   Clock
	ids     IDGenerator
	locks   sync.Map
}

func NewService(catalog Catalog, agent Agent, store Store) *Service {
	if store == nil {
		store = NewMemoryStore()
	}
	return &Service{catalog: catalog, agent: agent, store: store, clock: systemClock{}, ids: randomIDs{}}
}

func (s *Service) Topics(ctx context.Context) ([]Topic, error) {
	if s.catalog == nil {
		return nil, unavailable("knowledge catalog is unavailable", nil)
	}
	topics, err := s.catalog.Topics(ctx)
	if err != nil {
		return nil, unavailable("knowledge topics are temporarily unavailable", err)
	}
	if topics == nil {
		topics = []Topic{}
	}
	return topics, nil
}

func (s *Service) Today(ctx context.Context, request TodayRequest) (TodayResponse, error) {
	date, err := normalizeDate(request.Date, s.clock.Now())
	if err != nil {
		return TodayResponse{}, err
	}
	if s.catalog == nil {
		return TodayResponse{}, unavailable("knowledge catalog is unavailable", nil)
	}
	point, err := s.dailyPoint(ctx, date, strings.TrimSpace(request.TopicID), request.ClientSessionID)
	if err != nil {
		return TodayResponse{}, unavailable("today's knowledge point is unavailable", err)
	}
	response := TodayResponse{Date: date, KnowledgePoint: point}
	if strings.TrimSpace(request.ClientSessionID) == "" {
		return response, nil
	}
	session, err := s.store.FindDaily(ctx, strings.TrimSpace(request.ClientSessionID), date)
	if err == nil {
		if refreshed, refreshErr := s.dailyPoint(ctx, date, session.KnowledgePoint.TopicID, request.ClientSessionID); refreshErr == nil &&
			refreshed.ID == session.KnowledgePoint.ID && refreshed.LearningContent != session.KnowledgePoint.LearningContent {
			expectedVersion := session.Version
			session.KnowledgePoint = refreshed
			session.Version++
			if saveErr := s.store.Save(ctx, session, expectedVersion); saveErr != nil {
				if reloaded, loadErr := s.store.FindDaily(ctx, session.ClientSessionID, date); loadErr == nil {
					session = reloaded
				}
			}
		}
		view := sessionView(session)
		response.Session = &view
		response.KnowledgePoint = session.KnowledgePoint
		return response, nil
	}
	if !errors.Is(err, ErrNotFound) {
		return TodayResponse{}, &DomainError{Code: CodeInternal, Message: "could not load today's progress", Cause: err}
	}
	return response, nil
}

func (s *Service) Start(ctx context.Context, request StartRequest) (StartResponse, error) {
	request.ClientSessionID = strings.TrimSpace(request.ClientSessionID)
	if request.ClientSessionID == "" || len(request.ClientSessionID) > 200 {
		return StartResponse{}, validation("clientSessionId", "clientSessionId is required")
	}
	date, err := normalizeDate(request.Date, s.clock.Now())
	if err != nil {
		return StartResponse{}, err
	}
	request.Difficulty = normalizeDifficulty(request.Difficulty)
	if s.catalog == nil || s.agent == nil {
		return StartResponse{}, unavailable("knowledge assessment model is not configured", nil)
	}
	if existing, findErr := s.store.FindDaily(ctx, request.ClientSessionID, date); findErr == nil {
		return StartResponse{Session: sessionView(existing)}, nil
	} else if !errors.Is(findErr, ErrNotFound) {
		return StartResponse{}, &DomainError{Code: CodeInternal, Message: "could not load daily assessment", Cause: findErr}
	}
	point, err := s.dailyPoint(ctx, date, strings.TrimSpace(request.TopicID), request.ClientSessionID)
	if err != nil {
		return StartResponse{}, unavailable("today's knowledge point is unavailable", err)
	}
	draft, err := s.generateQuestion(ctx, point, request.Difficulty, nil, QuestionRequest{})
	if err != nil {
		return StartResponse{}, err
	}
	now := s.clock.Now().UTC()
	session := Session{
		SchemaVersion: SnapshotSchemaVersion,
		ID:            s.ids.NewID("assessment"), ClientSessionID: request.ClientSessionID,
		LearningDate: date, Difficulty: request.Difficulty, State: StateAwaitingAnswer,
		KnowledgePoint: point,
		Question:       Question{ID: s.ids.NewID("question"), Text: strings.TrimSpace(draft.Text), Kind: QuestionKindPrimary, Difficulty: request.Difficulty, EvidenceRefs: canonicalRefs(point, draft.EvidenceRefIDs)},
		QuestionCount:  DailyQuestionCount,
		Answers:        []AnswerRecord{},
		Version:        1, StartedAt: now,
	}
	if err := s.store.Create(ctx, session); err != nil {
		if errors.Is(err, ErrConflict) {
			if existing, loadErr := s.store.FindDaily(ctx, request.ClientSessionID, date); loadErr == nil {
				return StartResponse{Session: sessionView(existing)}, nil
			}
			return StartResponse{}, conflict("daily assessment already exists", err)
		}
		return StartResponse{}, &DomainError{Code: CodeInternal, Message: "could not persist daily assessment", Cause: err}
	}
	return StartResponse{Session: sessionView(session)}, nil
}

func (s *Service) Answer(ctx context.Context, request AnswerRequest) (AnswerResponse, error) {
	request.AssessmentID = strings.TrimSpace(request.AssessmentID)
	request.QuestionID = strings.TrimSpace(request.QuestionID)
	request.ClientAnswerID = strings.TrimSpace(request.ClientAnswerID)
	request.Answer = strings.TrimSpace(request.Answer)
	if request.AssessmentID == "" {
		return AnswerResponse{}, validation("assessmentId", "assessmentId is required")
	}
	if request.QuestionID == "" {
		return AnswerResponse{}, validation("questionId", "questionId is required")
	}
	if request.ClientAnswerID == "" || len(request.ClientAnswerID) > 200 {
		return AnswerResponse{}, validation("clientAnswerId", "clientAnswerId is required")
	}
	if request.Answer == "" {
		return AnswerResponse{}, validation("answer", "answer is required")
	}
	if utf8.RuneCountInString(request.Answer) > MaxAnswerCharacters {
		return AnswerResponse{}, validation("answer", fmt.Sprintf("answer exceeds %d characters", MaxAnswerCharacters))
	}

	lock := s.sessionLock(request.AssessmentID)
	lock.Lock()
	defer lock.Unlock()

	session, err := s.store.Load(ctx, request.AssessmentID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return AnswerResponse{}, &DomainError{Code: CodeNotFound, Message: "assessment not found", Cause: err}
		}
		return AnswerResponse{}, &DomainError{Code: CodeInternal, Message: "could not load assessment", Cause: err}
	}
	hash := answerHash(request.QuestionID, request.Answer)
	for _, previous := range session.Answers {
		if previous.ClientAnswerID == request.ClientAnswerID && previous.RequestHash == hash {
			return answerResponse(session, previous), nil
		}
		if previous.ClientAnswerID == request.ClientAnswerID {
			return AnswerResponse{}, conflict("clientAnswerId was reused with a different answer", nil)
		}
		if previous.Question.ID == request.QuestionID {
			return AnswerResponse{}, conflict("this question has already been answered", nil)
		}
	}
	if session.State != StateAwaitingAnswer || session.Question.ID != request.QuestionID {
		return AnswerResponse{}, conflict("questionId is stale or assessment is not awaiting an answer", nil)
	}
	if s.agent == nil {
		return AnswerResponse{}, unavailable("knowledge assessment model is not configured", nil)
	}
	draft, err := s.assess(ctx, session, request.Answer)
	if err != nil {
		return AnswerResponse{}, err
	}
	evaluation := evaluationFromDraft(session.KnowledgePoint, draft)
	evaluation.AnswerFramework = buildAnswerFramework(session.Question, session.KnowledgePoint, evaluation)
	now := s.clock.Now().UTC()
	expectedVersion := session.Version
	record := AnswerRecord{
		ClientAnswerID: request.ClientAnswerID, Question: session.Question, Answer: request.Answer,
		RequestHash: hash, Evaluation: evaluation, AnsweredAt: now,
	}
	answered := len(session.Answers) + 1
	record.Decision = derivePolicy(evaluation, answered, session.QuestionCount)
	if record.Decision.Action == ActionRemediation {
		record.Supplemental = supplementalLearning(session.KnowledgePoint, evaluation)
	}
	if record.Decision.Action != ActionComplete {
		nextDifficulty := session.Difficulty
		nextKind := QuestionKindPrimary
		if record.Decision.Action == ActionFollowUp {
			nextKind = QuestionKindFollowUp
		}
		if record.Decision.Action == ActionRemediation {
			nextKind = QuestionKindRemediation
			nextDifficulty = easierDifficulty(session.Difficulty)
		}
		questionContext := QuestionRequest{
			Action: record.Decision.Action, ParentQuestion: record.Question.Text,
			PreviousEvaluation: &record.Evaluation, Supplemental: record.Supplemental,
		}
		nextDraft, questionErr := s.generateQuestion(ctx, session.KnowledgePoint, nextDifficulty, append(session.Answers, record), questionContext)
		if questionErr != nil {
			return AnswerResponse{}, questionErr
		}
		next := Question{
			ID: s.ids.NewID("question"), ParentID: record.Question.ID, Text: strings.TrimSpace(nextDraft.Text), Kind: nextKind, Difficulty: nextDifficulty,
			EvidenceRefs: canonicalRefs(session.KnowledgePoint, nextDraft.EvidenceRefIDs),
		}
		record.NextQuestion = &next
		session.Question = next
		session.State = StateAwaitingAnswer
	} else {
		session.State = StateCompleted
		session.CompletedAt = now
	}
	session.Answers = append(session.Answers, record)
	if session.State == StateCompleted {
		session.Report = reportFor(session, now)
	}
	// Keep the latest answer for schema-v1 readers while v2 uses Answers.
	session.Answer = &record
	session.Version++
	if err := s.store.Save(ctx, session, expectedVersion); err != nil {
		if errors.Is(err, ErrConflict) {
			return AnswerResponse{}, conflict("assessment changed concurrently; reload it", err)
		}
		return AnswerResponse{}, &DomainError{Code: CodeInternal, Message: "could not persist assessment result", Cause: err}
	}
	return answerResponse(session, record), nil
}

func (s *Service) Snapshot(ctx context.Context, id string) (SessionView, error) {
	session, err := s.store.Load(ctx, strings.TrimSpace(id))
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return SessionView{}, &DomainError{Code: CodeNotFound, Message: "assessment not found", Cause: err}
		}
		return SessionView{}, &DomainError{Code: CodeInternal, Message: "could not load assessment", Cause: err}
	}
	return sessionView(session), nil
}

func (s *Service) Review(ctx context.Context, request ReviewRequest) (ReviewResponse, error) {
	request.AssessmentID = strings.TrimSpace(request.AssessmentID)
	request.QuestionID = strings.TrimSpace(request.QuestionID)
	request.ClientReviewID = strings.TrimSpace(request.ClientReviewID)
	request.Answer = strings.TrimSpace(request.Answer)
	if request.AssessmentID == "" || request.QuestionID == "" {
		return ReviewResponse{}, validation("questionId", "assessmentId and questionId are required")
	}
	if request.ClientReviewID == "" || len(request.ClientReviewID) > 200 {
		return ReviewResponse{}, validation("clientReviewId", "clientReviewId is required")
	}
	if request.Answer == "" {
		return ReviewResponse{}, validation("answer", "answer is required")
	}
	if utf8.RuneCountInString(request.Answer) > MaxAnswerCharacters {
		return ReviewResponse{}, validation("answer", fmt.Sprintf("answer exceeds %d characters", MaxAnswerCharacters))
	}
	lock := s.sessionLock(request.AssessmentID)
	lock.Lock()
	defer lock.Unlock()
	session, err := s.store.Load(ctx, request.AssessmentID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return ReviewResponse{}, &DomainError{Code: CodeNotFound, Message: "assessment not found", Cause: err}
		}
		return ReviewResponse{}, &DomainError{Code: CodeInternal, Message: "could not load assessment", Cause: err}
	}
	answerIndex := -1
	for index := range session.Answers {
		if session.Answers[index].Question.ID == request.QuestionID {
			answerIndex = index
			break
		}
	}
	if answerIndex < 0 {
		return ReviewResponse{}, &DomainError{Code: CodeNotFound, Message: "question was not found in this assessment"}
	}
	record := &session.Answers[answerIndex]
	hash := answerHash(request.QuestionID, request.Answer)
	for _, review := range record.Reviews {
		if review.ClientReviewID == request.ClientReviewID && review.RequestHash == hash {
			return reviewResponse(session.ID, record.Question.ID, review.Evaluation, len(record.Reviews)), nil
		}
		if review.ClientReviewID == request.ClientReviewID {
			return ReviewResponse{}, conflict("clientReviewId was reused with a different answer", nil)
		}
	}
	if s.agent == nil {
		return ReviewResponse{}, unavailable("knowledge assessment model is not configured", nil)
	}
	evaluation, err := s.assessQuestion(ctx, session.KnowledgePoint, record.Question, request.Answer)
	if err != nil {
		return ReviewResponse{}, err
	}
	expectedVersion := session.Version
	record.Reviews = append(record.Reviews, ReviewRecord{
		ClientReviewID: request.ClientReviewID, Answer: request.Answer, RequestHash: hash,
		Evaluation: evaluation, ReviewedAt: s.clock.Now().UTC(),
	})
	session.Version++
	if err := s.store.Save(ctx, session, expectedVersion); err != nil {
		if errors.Is(err, ErrConflict) {
			return ReviewResponse{}, conflict("assessment changed concurrently; reload it", err)
		}
		return ReviewResponse{}, &DomainError{Code: CodeInternal, Message: "could not persist mistake review", Cause: err}
	}
	return reviewResponse(session.ID, record.Question.ID, evaluation, len(record.Reviews)), nil
}

func (s *Service) generateQuestion(ctx context.Context, point KnowledgePoint, difficulty Difficulty, history []AnswerRecord, contextRequest QuestionRequest) (QuestionDraft, error) {
	previous := make([]string, 0, len(history))
	for _, record := range history {
		previous = append(previous, record.Question.Text)
	}
	request := contextRequest
	request.KnowledgePoint = point
	request.Difficulty = difficulty
	request.PreviousQuestions = previous
	for attempt := 0; attempt < 2; attempt++ {
		draft, err := s.agent.GenerateQuestion(ctx, request)
		if err == nil {
			if validateErr := validateQuestionDraft(point, draft, previous); validateErr == nil {
				return draft, nil
			} else {
				err = validateErr
			}
		}
		if attempt == 0 {
			request.Repair = "Return one non-empty question and copy at least one evidenceRefId exactly from knowledgePoint.evidenceRefs."
			continue
		}
		return QuestionDraft{}, &DomainError{Code: CodeGrounding, Message: "could not generate a grounded question", Cause: err}
	}
	return QuestionDraft{}, &DomainError{Code: CodeGrounding, Message: "could not generate a grounded question"}
}

func (s *Service) dailyPoint(ctx context.Context, date, topicID, learnerID string) (KnowledgePoint, error) {
	if personalized, ok := s.catalog.(PersonalizedCatalog); ok {
		return personalized.DailyPointFor(ctx, date, topicID, s.selectionProfile(ctx, learnerID))
	}
	return s.catalog.DailyPoint(ctx, date, topicID)
}

func (s *Service) selectionProfile(ctx context.Context, learnerID string) SelectionProfile {
	profile := SelectionProfile{LearnerID: strings.TrimSpace(learnerID)}
	if profile.LearnerID == "" || s.store == nil {
		return profile
	}
	sessions, err := s.store.ListByClient(ctx, profile.LearnerID)
	if err != nil {
		return profile
	}
	cutoff := s.clock.Now().AddDate(0, 0, -7).Format("2006-01-02")
	weak := make(map[string]struct{})
	for _, session := range sessions {
		if session.LearningDate >= cutoff && session.KnowledgePoint.ID != "" {
			profile.RecentPointIDs = appendUnique(profile.RecentPointIDs, session.KnowledgePoint.ID)
		}
		if len(session.Answers) == 0 {
			continue
		}
		total := 0
		for _, answer := range session.Answers {
			total += answer.Evaluation.Score
		}
		if total/len(session.Answers) < 60 {
			weak[session.KnowledgePoint.TopicName] = struct{}{}
		}
	}
	for topic := range weak {
		profile.WeakTopics = append(profile.WeakTopics, topic)
	}
	return profile
}

func (s *Service) assess(ctx context.Context, session Session, answer string) (EvaluationDraft, error) {
	return s.assessDraft(ctx, AssessRequest{KnowledgePoint: session.KnowledgePoint, Question: session.Question, Answer: answer})
}

func (s *Service) assessDraft(ctx context.Context, request AssessRequest) (EvaluationDraft, error) {
	for attempt := 0; attempt < 2; attempt++ {
		draft, err := s.agent.AssessAnswer(ctx, request)
		if err == nil {
			if validateErr := validateEvaluationDraft(request.KnowledgePoint, draft); validateErr == nil {
				return draft, nil
			} else {
				err = validateErr
			}
		}
		if attempt == 0 {
			request.Repair = "Use scores from 0 to 5, provide summary and referenceAnswer, and copy evidenceRefIds only from knowledgePoint.evidenceRefs."
			continue
		}
		return EvaluationDraft{}, &DomainError{Code: CodeGrounding, Message: "could not produce a grounded evaluation", Cause: err}
	}
	return EvaluationDraft{}, &DomainError{Code: CodeGrounding, Message: "could not produce a grounded evaluation"}
}

func (s *Service) assessQuestion(ctx context.Context, point KnowledgePoint, question Question, answer string) (Evaluation, error) {
	draft, err := s.assessDraft(ctx, AssessRequest{KnowledgePoint: point, Question: question, Answer: answer})
	if err != nil {
		return Evaluation{}, err
	}
	evaluation := evaluationFromDraft(point, draft)
	evaluation.AnswerFramework = buildAnswerFramework(question, point, evaluation)
	return evaluation, nil
}

func reviewResponse(assessmentID, questionID string, evaluation Evaluation, reviewCount int) ReviewResponse {
	return ReviewResponse{
		AssessmentID: assessmentID, QuestionID: questionID, Evaluation: evaluation,
		Mastered: !isMistake(evaluation), ReviewCount: reviewCount,
	}
}

func validateQuestionDraft(point KnowledgePoint, draft QuestionDraft, previous []string) error {
	if strings.TrimSpace(draft.Text) == "" || utf8.RuneCountInString(draft.Text) > 1000 {
		return errors.New("question text is empty or too long")
	}
	for _, asked := range previous {
		if normalizeQuestion(asked) == normalizeQuestion(draft.Text) {
			return errors.New("question repeats a previous question")
		}
	}
	return validateEvidenceIDs(point, draft.EvidenceRefIDs)
}

func validateEvaluationDraft(point KnowledgePoint, draft EvaluationDraft) error {
	for _, score := range []int{draft.Correctness, draft.Completeness, draft.Depth, draft.Specificity} {
		if score < 0 || score > 5 {
			return errors.New("evaluation score is outside 0..5")
		}
	}
	if strings.TrimSpace(draft.Summary) == "" || strings.TrimSpace(draft.ReferenceAnswer) == "" {
		return errors.New("evaluation summary or reference answer is empty")
	}
	return validateEvidenceIDs(point, draft.EvidenceRefIDs)
}

func validateEvidenceIDs(point KnowledgePoint, ids []string) error {
	if len(ids) == 0 {
		return errors.New("at least one evidence reference is required")
	}
	allowed := make(map[string]struct{}, len(point.EvidenceRefs))
	for _, ref := range point.EvidenceRefs {
		allowed[ref.ID] = struct{}{}
	}
	for _, id := range ids {
		if _, exists := allowed[id]; !exists {
			return fmt.Errorf("unknown evidence reference %q", id)
		}
	}
	return nil
}

func canonicalRefs(point KnowledgePoint, ids []string) []EvidenceRef {
	wanted := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		wanted[id] = struct{}{}
	}
	result := make([]EvidenceRef, 0, len(wanted))
	for _, ref := range point.EvidenceRefs {
		if _, exists := wanted[ref.ID]; exists {
			result = append(result, ref)
		}
	}
	return result
}

func evaluationFromDraft(point KnowledgePoint, draft EvaluationDraft) Evaluation {
	total := draft.Correctness + draft.Completeness + draft.Depth + draft.Specificity
	score := int(math.Round(float64(total) / 20 * 100))
	if len(draft.FactualErrors) > 0 && score > 59 {
		score = 59
	}
	return Evaluation{
		Score: score, Correctness: draft.Correctness, Completeness: draft.Completeness,
		Depth: draft.Depth, Specificity: draft.Specificity, Summary: strings.TrimSpace(draft.Summary),
		Strengths: nonNil(draft.Strengths), Gaps: nonNil(draft.Gaps), FactualErrors: nonNil(draft.FactualErrors),
		ReferenceAnswer: strings.TrimSpace(draft.ReferenceAnswer), EvidenceRefs: canonicalRefs(point, draft.EvidenceRefIDs),
	}
}

func sessionView(session Session) SessionView {
	turns := make([]TurnView, 0, len(session.Answers))
	for _, record := range session.Answers {
		evaluation := ensureAnswerFramework(record.Question, session.KnowledgePoint, record.Evaluation)
		turns = append(turns, TurnView{Question: record.Question, Answer: record.Answer, Evaluation: evaluation, Decision: record.Decision, Supplemental: record.Supplemental, AnsweredAt: record.AnsweredAt})
	}
	view := SessionView{
		AssessmentID: session.ID, LearningDate: session.LearningDate, Difficulty: session.Difficulty,
		State: session.State, KnowledgePoint: session.KnowledgePoint, Question: session.Question,
		Turns: turns, Progress: progressFor(session), OverallScore: overallScore(session.Answers),
		StartedAt: session.StartedAt, CompletedAt: session.CompletedAt, Report: session.Report,
	}
	if len(session.Answers) > 0 {
		latest := session.Answers[len(session.Answers)-1]
		view.Answer = latest.Answer
		evaluation := ensureAnswerFramework(latest.Question, session.KnowledgePoint, latest.Evaluation)
		view.Evaluation = &evaluation
	}
	return view
}

func answerResponse(session Session, record AnswerRecord) AnswerResponse {
	answered := 0
	for index := range session.Answers {
		if session.Answers[index].ClientAnswerID == record.ClientAnswerID {
			answered = index + 1
			break
		}
	}
	state := StateCompleted
	if record.NextQuestion != nil {
		state = StateAwaitingAnswer
	}
	completedAt := time.Time{}
	if state == StateCompleted {
		completedAt = session.CompletedAt
	}
	return AnswerResponse{
		AssessmentID: session.ID, State: state, Evaluation: ensureAnswerFramework(record.Question, session.KnowledgePoint, record.Evaluation), Decision: record.Decision,
		Supplemental: record.Supplemental, NextQuestion: record.NextQuestion,
		Progress:     Progress{Answered: answered, Total: session.QuestionCount, Current: min(answered+1, session.QuestionCount)},
		OverallScore: overallScore(session.Answers[:answered]), CompletedAt: completedAt, Report: session.Report,
	}
}

func ensureAnswerFramework(question Question, point KnowledgePoint, evaluation Evaluation) Evaluation {
	if strings.TrimSpace(evaluation.AnswerFramework.Type) == "" {
		evaluation.AnswerFramework = buildAnswerFramework(question, point, evaluation)
	}
	return evaluation
}

func progressFor(session Session) Progress {
	answered := len(session.Answers)
	current := answered + 1
	if session.State == StateCompleted || current > session.QuestionCount {
		current = session.QuestionCount
	}
	return Progress{Answered: answered, Total: session.QuestionCount, Current: current}
}

func overallScore(records []AnswerRecord) int {
	if len(records) == 0 {
		return 0
	}
	total := 0
	for _, record := range records {
		total += record.Evaluation.Score
	}
	return int(math.Round(float64(total) / float64(len(records))))
}

func normalizeQuestion(value string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(value)), " "))
}

func min(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func normalizeDate(value string, now time.Time) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return now.Format("2006-01-02"), nil
	}
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil || parsed.Format("2006-01-02") != value {
		return "", validation("date", "date must use YYYY-MM-DD")
	}
	return value, nil
}

func normalizeDifficulty(value Difficulty) Difficulty {
	switch value {
	case DifficultyEasy, DifficultyHard:
		return value
	default:
		return DifficultyMedium
	}
}

func easierDifficulty(value Difficulty) Difficulty {
	switch value {
	case DifficultyHard:
		return DifficultyMedium
	case DifficultyMedium:
		return DifficultyEasy
	default:
		return DifficultyEasy
	}
}

func answerHash(questionID, answer string) string {
	sum := sha256.Sum256([]byte(questionID + "\x00" + answer))
	return hex.EncodeToString(sum[:])
}

func (s *Service) sessionLock(id string) *sync.Mutex {
	lock, _ := s.locks.LoadOrStore(id, &sync.Mutex{})
	return lock.(*sync.Mutex)
}

func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

type systemClock struct{}

func (systemClock) Now() time.Time { return time.Now() }

type randomIDs struct{}

func (randomIDs) NewID(prefix string) string {
	buffer := make([]byte, 12)
	if _, err := rand.Read(buffer); err == nil {
		return prefix + "_" + hex.EncodeToString(buffer)
	}
	return fmt.Sprintf("%s_%d", prefix, time.Now().UnixNano())
}
