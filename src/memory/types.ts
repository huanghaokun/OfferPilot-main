export type MemoryType = 'user_profile' | 'diagnosis_summary' | 'weak_point' | 'preference';

export interface MemoryEntry {
  id: string;
  type: MemoryType;
  key: string;
  value: unknown;
  confidence: number;
  createdAt: string;
  updatedAt: string;
  expiresAt?: string;
  accessCount: number;
}

export interface MemoryQuery {
  type?: MemoryType;
  key?: string;
  limit?: number;
  minConfidence?: number;
}

export interface UserProfile {
  targetRole?: string;
  techStack?: string[];
  experience?: string;
  weakDimensions?: string[];
  strongDimensions?: string[];
  lastDiagnosisScore?: number;
  totalDiagnoses?: number;
  scoreHistory?: Array<{ date: string; score: number }>;
}
