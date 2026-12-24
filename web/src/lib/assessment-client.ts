import type {
	AssessmentAutomation,
  AssessmentDifficulty,
  AssessmentInsights,
  AssessmentProgress,
  AssessmentSession,
  AssessmentTopic,
  KnowledgeEvaluation,
	AssessmentPolicyDecision,
	LearningReport,
	SupplementalLearning,
  TodayKnowledgeResponse,
} from '@/types/assessment';

export class AssessmentRequestError extends Error {
  constructor(message: string, readonly code = 'assessment_request_failed') {
    super(message);
    this.name = 'AssessmentRequestError';
  }
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(url, { ...init, cache: 'no-store' });
  } catch (error) {
    throw new AssessmentRequestError(`无法连接知识考察服务：${(error as Error).message}`, 'backend_unavailable');
  }
  let payload: unknown;
  try {
    payload = await response.json();
  } catch {
    throw new AssessmentRequestError(`知识考察服务返回了无效响应（${response.status}）`, 'invalid_response');
  }
  if (!response.ok) {
    const value = payload as { error?: { code?: string; message?: string } | string };
    const detail = typeof value.error === 'string' ? value.error : value.error?.message;
    const code = typeof value.error === 'object' ? value.error?.code : undefined;
    throw new AssessmentRequestError(detail || `请求失败（${response.status}）`, code);
  }
  return payload as T;
}

export const assessmentClient = {
  topics: async (): Promise<AssessmentTopic[]> => {
    const response = await request<{ topics: AssessmentTopic[] }>('/api/assessment?resource=topics');
    return response.topics;
  },
  today: (clientSessionId: string, date: string, topicId = '') => request<TodayKnowledgeResponse>(
    `/api/assessment?resource=today&clientSessionId=${encodeURIComponent(clientSessionId)}&date=${encodeURIComponent(date)}&topicId=${encodeURIComponent(topicId)}`,
  ),
  snapshot: (assessmentId: string) => request<AssessmentSession>(
    `/api/assessment?resource=snapshot&assessmentId=${encodeURIComponent(assessmentId)}`,
  ),
  insights: (clientSessionId: string) => request<AssessmentInsights>(
    `/api/assessment?resource=insights&clientSessionId=${encodeURIComponent(clientSessionId)}`,
  ),
  automation: (clientSessionId: string, date: string) => request<AssessmentAutomation>(
    `/api/assessment?resource=automation&clientSessionId=${encodeURIComponent(clientSessionId)}&date=${encodeURIComponent(date)}`,
  ),
  configureSchedule: (input: { clientSessionId: string; hour: number; minute: number; timeZone: string; enabled: boolean }) => request<AssessmentAutomation>('/api/assessment', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: 'configureSchedule', ...input }),
  }),
  runScheduleNow: (clientSessionId: string, date: string) => request<AssessmentAutomation>('/api/assessment', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: 'runScheduleNow', clientSessionId, date }),
  }),
  acknowledgeNotification: (clientSessionId: string, notificationId: string) => request<AssessmentAutomation>('/api/assessment', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ action: 'ackNotification', clientSessionId, notificationId }),
  }),
  start: async (input: { clientSessionId: string; date: string; topicId?: string; difficulty: AssessmentDifficulty }) => {
    const response = await request<{ session: AssessmentSession }>('/api/assessment', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ action: 'start', ...input }),
    });
    return response.session;
  },
  answer: (input: { assessmentId: string; questionId: string; clientAnswerId: string; text: string }) => request<{
    assessmentId: string;
    state: 'awaiting_answer' | 'completed';
    evaluation: KnowledgeEvaluation;
    decision: AssessmentPolicyDecision;
    supplementalLearning?: SupplementalLearning;
    nextQuestion?: AssessmentSession['question'];
    progress: AssessmentProgress;
    overallScore: number;
    completedAt?: string;
    report?: LearningReport;
  }>('/api/assessment', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      action: 'answer', assessmentId: input.assessmentId, questionId: input.questionId,
      clientAnswerId: input.clientAnswerId, answer: { text: input.text },
    }),
  }),
  review: (input: { assessmentId: string; questionId: string; clientReviewId: string; text: string }) => request<{
    assessmentId: string;
    questionId: string;
    evaluation: KnowledgeEvaluation;
    mastered: boolean;
    reviewCount: number;
  }>('/api/assessment', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      action: 'review', assessmentId: input.assessmentId, questionId: input.questionId,
      clientReviewId: input.clientReviewId, answer: { text: input.text },
    }),
  }),
};

