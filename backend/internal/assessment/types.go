package assessment

import (
	"context"
	"time"
)

const (
	SnapshotSchemaVersion = 3
	DailyQuestionCount    = 3
)

type State string

const (
	StateAwaitingAnswer State = "awaiting_answer"
	StateCompleted      State = "completed"
)

type Difficulty string

const (
	DifficultyEasy   Difficulty = "easy"
	DifficultyMedium Difficulty = "medium"
	DifficultyHard   Difficulty = "hard"
)

type QuestionKind string

const (
	QuestionKindPrimary     QuestionKind = "primary"
	QuestionKindFollowUp    QuestionKind = "follow_up"
	QuestionKindRemediation QuestionKind = "remediation"
)

type PolicyAction string

const (
	ActionFollowUp    PolicyAction = "follow_up"
	ActionRemediation PolicyAction = "remediation"
	ActionAdvance     PolicyAction = "advance"
	ActionComplete    PolicyAction = "complete"
)

type Topic struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	SourceCount int    `json:"sourceCount"`
}

type EvidenceRef struct {
	ID       string `json:"id"`
	SourceID string `json:"sourceId"`
	Locator  string `json:"locator"`
}

type LearningSection struct {
	Title   string `json:"title"`
	Content string `json:"content"`
}

type LearningCard struct {
	Summary          string            `json:"summary"`
	WhyItMatters     string            `json:"whyItMatters"`
	LearningGoals    []string          `json:"learningGoals"`
	Prerequisites    []string          `json:"prerequisites"`
	Sections         []LearningSection `json:"sections"`
	Example          string            `json:"example,omitempty"`
	Boundaries       []string          `json:"boundaries"`
	Misconceptions   []string          `json:"misconceptions"`
	QuickChecks      []string          `json:"quickChecks"`
	EstimatedMinutes int               `json:"estimatedMinutes"`
	CompilerVersion  string            `json:"compilerVersion"`
	SourceHash       string            `json:"sourceHash"`
}

type KnowledgePoint struct {
	ID              string        `json:"id"`
	TopicID         string        `json:"topicId"`
	TopicName       string        `json:"topicName"`
	Title           string        `json:"title"`
	LearningContent string        `json:"learningContent"`
	LearningCard    *LearningCard `json:"learningCard,omitempty"`
	Source          string        `json:"source"`
	EvidenceRefs    []EvidenceRef `json:"evidenceRefs"`
}

type Question struct {
	ID           string        `json:"id"`
	ParentID     string        `json:"parentId,omitempty"`
	Text         string        `json:"text"`
	Kind         QuestionKind  `json:"kind"`
	Difficulty   Difficulty    `json:"difficulty"`
	EvidenceRefs []EvidenceRef `json:"evidenceRefs"`
}

type PolicyDecision struct {
	Action     PolicyAction `json:"action"`
	ReasonCode string       `json:"reasonCode"`
	Summary    string       `json:"summary"`
}

type SupplementalLearning struct {
	Title        string        `json:"title"`
	Summary      string        `json:"summary"`
	FocusPoints  []string      `json:"focusPoints"`
	Source       string        `json:"source"`
	EvidenceRefs []EvidenceRef `json:"evidenceRefs"`
}

type LearningReport struct {
	OverallScore    int       `json:"overallScore"`
	Summary         string    `json:"summary"`
	Strengths       []string  `json:"strengths"`
	Weaknesses      []string  `json:"weaknesses"`
	Recommendations []string  `json:"recommendations"`
	GeneratedAt     time.Time `json:"generatedAt"`
}

type AnswerFrameworkStep struct {
	Title  string `json:"title"`
	Prompt string `json:"prompt"`
}

type AnswerFramework struct {
	Type               string                `json:"type"`
	Name               string                `json:"name"`
	MemoryFormula      string                `json:"memoryFormula"`
	Steps              []AnswerFrameworkStep `json:"steps"`
	PersonalizedGaps   []string              `json:"personalizedGaps"`
	FillableTemplate   string                `json:"fillableTemplate"`
	ShortVersion       string                `json:"shortVersion"`
	FollowUpDirections []string              `json:"followUpDirections"`
	TemplateVersion    string                `json:"templateVersion"`
}

type Evaluation struct {
	Score           int             `json:"score"`
	Correctness     int             `json:"correctness"`
	Completeness    int             `json:"completeness"`
	Depth           int             `json:"depth"`
	Specificity     int             `json:"specificity"`
	Summary         string          `json:"summary"`
	Strengths       []string        `json:"strengths"`
	Gaps            []string        `json:"gaps"`
	FactualErrors   []string        `json:"factualErrors"`
	ReferenceAnswer string          `json:"referenceAnswer"`
	AnswerFramework AnswerFramework `json:"answerFramework"`
	EvidenceRefs    []EvidenceRef   `json:"evidenceRefs"`
}

type AnswerRecord struct {
	ClientAnswerID string                `json:"clientAnswerId"`
	Question       Question              `json:"question"`
	Answer         string                `json:"answer"`
	RequestHash    string                `json:"requestHash"`
	Evaluation     Evaluation            `json:"evaluation"`
	Decision       PolicyDecision        `json:"decision"`
	Supplemental   *SupplementalLearning `json:"supplementalLearning,omitempty"`
	NextQuestion   *Question             `json:"nextQuestion,omitempty"`
	Reviews        []ReviewRecord        `json:"reviews,omitempty"`
	AnsweredAt     time.Time             `json:"answeredAt"`
}

type ReviewRecord struct {
	ClientReviewID string     `json:"clientReviewId"`
	Answer         string     `json:"answer"`
	RequestHash    string     `json:"requestHash"`
	Evaluation     Evaluation `json:"evaluation"`
	ReviewedAt     time.Time  `json:"reviewedAt"`
}

type Session struct {
	SchemaVersion   int            `json:"schemaVersion"`
	ID              string         `json:"id"`
	ClientSessionID string         `json:"clientSessionId"`
	LearningDate    string         `json:"learningDate"`
	Difficulty      Difficulty     `json:"difficulty"`
	State           State          `json:"state"`
	KnowledgePoint  KnowledgePoint `json:"knowledgePoint"`
	Question        Question       `json:"question"`
	QuestionCount   int            `json:"questionCount"`
	Answers         []AnswerRecord `json:"answers"`
	// Answer is retained only to upgrade schema v1 snapshots.
	Answer      *AnswerRecord   `json:"answer,omitempty"`
	Version     int64           `json:"version"`
	StartedAt   time.Time       `json:"startedAt"`
	CompletedAt time.Time       `json:"completedAt,omitempty"`
	Report      *LearningReport `json:"report,omitempty"`
}

type TodayRequest struct {
	ClientSessionID string
	Date            string
	TopicID         string
}

type TodayResponse struct {
	Date           string         `json:"date"`
	KnowledgePoint KnowledgePoint `json:"knowledgePoint"`
	Session        *SessionView   `json:"session,omitempty"`
}

type StartRequest struct {
	ClientSessionID string     `json:"clientSessionId"`
	Date            string     `json:"date"`
	TopicID         string     `json:"topicId,omitempty"`
	Difficulty      Difficulty `json:"difficulty"`
}

type StartResponse struct {
	Session SessionView `json:"session"`
}

type AnswerRequest struct {
	AssessmentID   string `json:"-"`
	QuestionID     string `json:"questionId"`
	ClientAnswerID string `json:"clientAnswerId"`
	Answer         string `json:"answer"`
}

type AnswerResponse struct {
	AssessmentID string                `json:"assessmentId"`
	State        State                 `json:"state"`
	Evaluation   Evaluation            `json:"evaluation"`
	Decision     PolicyDecision        `json:"decision"`
	Supplemental *SupplementalLearning `json:"supplementalLearning,omitempty"`
	NextQuestion *Question             `json:"nextQuestion,omitempty"`
	Progress     Progress              `json:"progress"`
	OverallScore int                   `json:"overallScore"`
	CompletedAt  time.Time             `json:"completedAt,omitempty"`
	Report       *LearningReport       `json:"report,omitempty"`
}

type ReviewRequest struct {
	AssessmentID   string `json:"-"`
	QuestionID     string `json:"questionId"`
	ClientReviewID string `json:"clientReviewId"`
	Answer         string `json:"answer"`
}

type ReviewResponse struct {
	AssessmentID string     `json:"assessmentId"`
	QuestionID   string     `json:"questionId"`
	Evaluation   Evaluation `json:"evaluation"`
	Mastered     bool       `json:"mastered"`
	ReviewCount  int        `json:"reviewCount"`
}

type DimensionScore struct {
	Dimension string `json:"dimension"`
	Score     int    `json:"score"`
	Count     int    `json:"count"`
}

type MistakeItem struct {
	AssessmentID      string         `json:"assessmentId"`
	QuestionID        string         `json:"questionId"`
	LearningDate      string         `json:"learningDate"`
	Dimension         string         `json:"dimension"`
	KnowledgePoint    KnowledgePoint `json:"knowledgePoint"`
	Question          Question       `json:"question"`
	OriginalAnswer    string         `json:"originalAnswer"`
	InitialEvaluation Evaluation     `json:"initialEvaluation"`
	LatestAnswer      string         `json:"latestAnswer"`
	LatestEvaluation  Evaluation     `json:"latestEvaluation"`
	ReviewCount       int            `json:"reviewCount"`
	Mastered          bool           `json:"mastered"`
	UpdatedAt         time.Time      `json:"updatedAt"`
}

type InsightsResponse struct {
	DimensionScores []DimensionScore `json:"dimensionScores"`
	TotalAnswered   int              `json:"totalAnswered"`
	AverageScore    int              `json:"averageScore"`
	MistakeCount    int              `json:"mistakeCount"`
	MasteredCount   int              `json:"masteredCount"`
	Mistakes        []MistakeItem    `json:"mistakes"`
}

type Progress struct {
	Answered int `json:"answered"`
	Total    int `json:"total"`
	Current  int `json:"current"`
}

type TurnView struct {
	Question     Question              `json:"question"`
	Answer       string                `json:"answer"`
	Evaluation   Evaluation            `json:"evaluation"`
	Decision     PolicyDecision        `json:"decision"`
	Supplemental *SupplementalLearning `json:"supplementalLearning,omitempty"`
	AnsweredAt   time.Time             `json:"answeredAt"`
}

type SessionView struct {
	AssessmentID   string          `json:"assessmentId"`
	LearningDate   string          `json:"learningDate"`
	Difficulty     Difficulty      `json:"difficulty"`
	State          State           `json:"state"`
	KnowledgePoint KnowledgePoint  `json:"knowledgePoint"`
	Question       Question        `json:"question"`
	Answer         string          `json:"answer,omitempty"`
	Evaluation     *Evaluation     `json:"evaluation,omitempty"`
	Turns          []TurnView      `json:"turns"`
	Progress       Progress        `json:"progress"`
	OverallScore   int             `json:"overallScore"`
	StartedAt      time.Time       `json:"startedAt"`
	CompletedAt    time.Time       `json:"completedAt,omitempty"`
	Report         *LearningReport `json:"report,omitempty"`
}

type QuestionRequest struct {
	KnowledgePoint     KnowledgePoint        `json:"knowledgePoint"`
	Difficulty         Difficulty            `json:"difficulty"`
	PreviousQuestions  []string              `json:"previousQuestions"`
	Action             PolicyAction          `json:"action,omitempty"`
	ParentQuestion     string                `json:"parentQuestion,omitempty"`
	PreviousEvaluation *Evaluation           `json:"previousEvaluation,omitempty"`
	Supplemental       *SupplementalLearning `json:"supplementalLearning,omitempty"`
	Repair             string                `json:"repair,omitempty"`
}

type QuestionDraft struct {
	Text           string   `json:"text"`
	EvidenceRefIDs []string `json:"evidenceRefIds"`
}

type AssessRequest struct {
	KnowledgePoint KnowledgePoint `json:"knowledgePoint"`
	Question       Question       `json:"question"`
	Answer         string         `json:"answer"`
	Repair         string         `json:"repair,omitempty"`
}

type EvaluationDraft struct {
	Correctness     int      `json:"correctness"`
	Completeness    int      `json:"completeness"`
	Depth           int      `json:"depth"`
	Specificity     int      `json:"specificity"`
	Summary         string   `json:"summary"`
	Strengths       []string `json:"strengths"`
	Gaps            []string `json:"gaps"`
	FactualErrors   []string `json:"factualErrors"`
	ReferenceAnswer string   `json:"referenceAnswer"`
	EvidenceRefIDs  []string `json:"evidenceRefIds"`
}

type Catalog interface {
	Topics(context.Context) ([]Topic, error)
	DailyPoint(context.Context, string, string) (KnowledgePoint, error)
}

type SelectionProfile struct {
	LearnerID      string
	RecentPointIDs []string
	WeakTopics     []string
}

type PersonalizedCatalog interface {
	DailyPointFor(context.Context, string, string, SelectionProfile) (KnowledgePoint, error)
}

type Agent interface {
	GenerateQuestion(context.Context, QuestionRequest) (QuestionDraft, error)
	AssessAnswer(context.Context, AssessRequest) (EvaluationDraft, error)
}

type Store interface {
	Create(context.Context, Session) error
	Load(context.Context, string) (Session, error)
	FindDaily(context.Context, string, string) (Session, error)
	ListByClient(context.Context, string) ([]Session, error)
	Save(context.Context, Session, int64) error
}

type NotificationStatus string

const (
	NotificationPending      NotificationStatus = "pending"
	NotificationDelivered    NotificationStatus = "delivered"
	NotificationAcknowledged NotificationStatus = "acknowledged"
)

type DailySchedule struct {
	ClientSessionID string    `json:"clientSessionId"`
	Hour            int       `json:"hour"`
	Minute          int       `json:"minute"`
	TimeZone        string    `json:"timeZone"`
	Enabled         bool      `json:"enabled"`
	NextRunAt       time.Time `json:"nextRunAt"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type DailyTask struct {
	ID               string    `json:"id"`
	ClientSessionID  string    `json:"clientSessionId"`
	LearningDate     string    `json:"learningDate"`
	KnowledgePointID string    `json:"knowledgePointId"`
	Title            string    `json:"title"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"createdAt"`
}

type Notification struct {
	ID              string             `json:"id"`
	ClientSessionID string             `json:"clientSessionId"`
	TaskID          string             `json:"taskId"`
	LearningDate    string             `json:"learningDate"`
	Title           string             `json:"title"`
	Message         string             `json:"message"`
	Status          NotificationStatus `json:"status"`
	IdempotencyKey  string             `json:"idempotencyKey"`
	AvailableAt     time.Time          `json:"availableAt"`
	DeliveredAt     time.Time          `json:"deliveredAt,omitempty"`
	AcknowledgedAt  time.Time          `json:"acknowledgedAt,omitempty"`
}

type ConfigureScheduleRequest struct {
	ClientSessionID string `json:"clientSessionId"`
	Hour            int    `json:"hour"`
	Minute          int    `json:"minute"`
	TimeZone        string `json:"timeZone"`
	Enabled         bool   `json:"enabled"`
}

type AutomationView struct {
	Schedule      *DailySchedule `json:"schedule,omitempty"`
	TodayTask     *DailyTask     `json:"todayTask,omitempty"`
	Notifications []Notification `json:"notifications"`
}

type AutomationStore interface {
	UpsertSchedule(context.Context, DailySchedule) error
	LoadSchedule(context.Context, string) (DailySchedule, error)
	ListDueSchedules(context.Context, time.Time) ([]DailySchedule, error)
	AdvanceSchedule(context.Context, string, time.Time, time.Time) error
	CreateDailyTaskAndNotification(context.Context, DailyTask, Notification) error
	FindDailyTask(context.Context, string, string) (DailyTask, error)
	MarkNotificationsDelivered(context.Context, string, time.Time) error
	ListNotifications(context.Context, string, int) ([]Notification, error)
	AcknowledgeNotification(context.Context, string, string, time.Time) error
}

type Clock interface {
	Now() time.Time
}

type IDGenerator interface {
	NewID(string) string
}
