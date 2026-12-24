export type RAGSourceStatus = 'new' | 'ready' | 'error' | string;
export type RAGSyncStatus = 'queued' | 'running' | 'succeeded' | 'unchanged' | 'failed';
export type RAGRetrievalMode = 'bm25' | 'dense' | 'hybrid';

export interface RAGSource {
  id: string;
  name: string;
  url: string;
  canonical_url?: string;
  version: number;
  status: RAGSourceStatus;
  enabled: boolean;
  tags: string[];
  sync_interval_minutes?: number;
  next_sync_at?: string;
  embedding_model?: string;
  current_document_id?: string;
  last_synced_at?: string;
  error?: string;
  learning_chunk_count: number;
  filtered_chunk_count: number;
}

export interface RAGSyncJob {
  id: string;
  source_id: string;
  status: RAGSyncStatus;
  started_at?: string;
  finished_at?: string;
  document_version?: number;
  chunk_count: number;
  error?: string;
}

export interface RAGRetrievalHit {
  chunk_id: string;
  source_id: string;
  document_version: number;
  source_name: string;
  source_url: string;
  title: string;
  heading: string;
  text: string;
  bm25_score: number;
  dense_score: number;
  rrf_score: number;
  rerank_score: number;
  ranks: Record<string, number | null>;
}
