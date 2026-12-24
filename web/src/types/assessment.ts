export type AssessmentDifficulty = 'easy' | 'medium' | 'hard';
export type AssessmentState = 'awaiting_answer' | 'completed';
export type AssessmentQuestionKind = 'primary' | 'follow_up' | 'remediation';
export type AssessmentPolicyAction = 'follow_up' | 'remediation' | 'advance' | 'complete';

export interface AssessmentTopic {
  id: string;
  name: string;
  description?: string;
  sourceCount: number;
}

export interface AssessmentEvidenceRef {
  id: string;
  sourceId: string;
  locator: string;
}

export interface LearningSection {
  title: string;
  content: string;
}

export interface LearningCard {
  summary: string;
  whyItMatters: string;
  learningGoals: string[];
  prerequisites: string[];
  sections: LearningSection[];
  example?: string;
  boundaries: string[];
  misconceptions: string[];
  quickChecks: string[];
  estimatedMinutes: number;
  compilerVersion: string;
  sourceHash: string;
}

export interface KnowledgePoint {
  id: string;
  topicId: string;
  topicName: string;
  title: string;
  learningContent: string;
  learningCard?: LearningCard;
  source: string;
  evidenceRefs: AssessmentEvidenceRef[];
}

export interface DailyQuestion {
  id: string;
  parentId?: string;
  text: string;
  kind: AssessmentQuestionKind;
  difficulty: AssessmentDifficulty;
  evidenceRefs: AssessmentEvidenceRef[];
}

export interface AnswerFrameworkStep {
  title: string;
  prompt: string;
}

export interface AnswerFramework {
  type: string;
  name: string;
  memoryFormula: string;
  steps: AnswerFrameworkStep[];
  personalizedGaps: string[];
  fillableTemplate: string;
  shortVersion: string;
  followUpDirections: string[];
  templateVersion: string;
}

export interface AssessmentPolicyDecision {
  action: AssessmentPolicyAction;
  reasonCode: string;
  summary: string;
}

export interface SupplementalLearning {
  title: string;
  summary: string;
  focusPoints: string[];
  source: string;
  evidenceRefs: AssessmentEvidenceRef[];
}

export interface LearningReport {
  overallScore: number;
  summary: string;
  strengths: string[];
  weaknesses: string[];
  recommendations: string[];
  generatedAt: string;
}

export interface KnowledgeEvaluation {
  score: number;
  correctness: number;
  completeness: number;
  depth: number;
  specificity: number;
  summary: string;
  strengths: string[];
  gaps: string[];
  factualErrors: string[];
  referenceAnswer: string;
  answerFramework?: AnswerFramework;
  evidenceRefs: AssessmentEvidenceRef[];
}

export interface AssessmentProgress {
  answered: number;
  total: number;
  current: number;
}

export interface AssessmentTurn {
  question: DailyQuestion;
  answer: string;
  evaluation: KnowledgeEvaluation;
  decision: AssessmentPolicyDecision;
  supplementalLearning?: SupplementalLearning;
  answeredAt: string;
}

export interface AssessmentSession {
  assessmentId: string;
  learningDate: string;
  difficulty: AssessmentDifficulty;
  state: AssessmentState;
  knowledgePoint: KnowledgePoint;
  question: DailyQuestion;
  answer?: string;
  evaluation?: KnowledgeEvaluation;
  turns: AssessmentTurn[];
  progress: AssessmentProgress;
  overallScore: number;
  startedAt: string;
  completedAt?: string;
  report?: LearningReport;
}

export interface TodayKnowledgeResponse {
  date: string;
  knowledgePoint: KnowledgePoint;
  session?: AssessmentSession;
}

export interface AssessmentDimensionScore {
  dimension: string;
  score: number;
  count: number;
}

export interface AssessmentMistake {
  assessmentId: string;
  questionId: string;
  learningDate: string;
  dimension: string;
  knowledgePoint: KnowledgePoint;
  question: DailyQuestion;
  originalAnswer: string;
  initialEvaluation: KnowledgeEvaluation;
  latestAnswer: string;
  latestEvaluation: KnowledgeEvaluation;
  reviewCount: number;
  mastered: boolean;
  updatedAt: string;
}

export interface AssessmentInsights {
  dimensionScores: AssessmentDimensionScore[];
  totalAnswered: number;
  averageScore: number;
  mistakeCount: number;
  masteredCount: number;
  mistakes: AssessmentMistake[];
}

export interface DailySchedule {
  clientSessionId: string;
  hour: number;
  minute: number;
  timeZone: string;
  enabled: boolean;
  nextRunAt: string;
  updatedAt: string;
}

export interface DailyLearningTask {
  id: string;
  clientSessionId: string;
  learningDate: string;
  knowledgePointId: string;
  title: string;
  status: string;
  createdAt: string;
}

export interface AssessmentNotification {
  id: string;
  clientSessionId: string;
  taskId: string;
  learningDate: string;
  title: string;
  message: string;
  status: 'pending' | 'delivered' | 'acknowledged';
  idempotencyKey: string;
  availableAt: string;
  deliveredAt?: string;
  acknowledgedAt?: string;
}

export interface AssessmentAutomation {
  schedule?: DailySchedule;
  todayTask?: DailyLearningTask;
  notifications: AssessmentNotification[];
}

