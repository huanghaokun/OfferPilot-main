import type { RAGRetrievalHit, RAGRetrievalMode, RAGSource, RAGSyncJob } from '@/types/rag';

export class RAGRequestError extends Error {
  constructor(message: string, readonly code = 'rag_request_failed') {
    super(message);
    this.name = 'RAGRequestError';
  }
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  let response: Response;
  try {
    response = await fetch(url, { ...init, cache: 'no-store' });
  } catch (error) {
    throw new RAGRequestError(`无法连接持续知识库：${(error as Error).message}`, 'rag_unavailable');
  }
  let payload: unknown;
  try {
    payload = await response.json();
  } catch {
    throw new RAGRequestError(`持续知识库返回了无效响应（${response.status}）`, 'invalid_response');
  }
  if (!response.ok) {
    const detail = payload as { detail?: string; error?: { message?: string } };
    throw new RAGRequestError(detail.detail || detail.error?.message || `请求失败（${response.status}）`);
  }
  return payload as T;
}

const json = (body: object): RequestInit => ({
  method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(body),
});

export const ragClient = {
  health: () => request<{ status: string }>('/api/rag?resource=health'),
  sources: () => request<RAGSource[]>('/api/rag?resource=sources'),
  createSource: (input: { name: string; url: string; tags: string[]; syncIntervalMinutes?: number }) => request<RAGSource>(
    '/api/rag', json({ action: 'createSource', ...input }),
  ),
  syncSource: (sourceId: string) => request<RAGSyncJob>('/api/rag', json({ action: 'syncSource', sourceId })),
  syncJob: (jobId: string) => request<RAGSyncJob>(`/api/rag?resource=job&jobId=${encodeURIComponent(jobId)}`),
  retrieve: (query: string, mode: RAGRetrievalMode, sourceIds: string[] = []) => request<RAGRetrievalHit[]>(
    '/api/rag', json({ action: 'retrieve', query, mode, sourceIds, topK: 5 }),
  ),
};
