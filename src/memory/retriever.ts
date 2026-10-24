import type { MemoryEntry, UserProfile } from './types.js';
import { MemoryStore } from './store.js';

export interface RetrievedMemories {
  profile: UserProfile;
  weakPoints: MemoryEntry[];
  history: MemoryEntry[];
  preferences: MemoryEntry[];
}

export class MemoryRetriever {
  constructor(private readonly store: MemoryStore) {}

  retrieveForDiagnosis(_question: string, dimension?: string): RetrievedMemories {
    const profile = this.store.getProfile();
    const weakPoints = this.store.retrieve({
      type: 'weak_point',
      ...(dimension ? { key: dimension } : {}),
      limit: 3,
      minConfidence: 0.6,
    });
    const history = this.store.retrieve({
      type: 'diagnosis_summary',
      limit: 2,
    });
    const preferences = this.store.retrieve({ type: 'preference', limit: 3 });

    return { profile, weakPoints, history, preferences };
  }

  formatForContext(memories: RetrievedMemories): string {
    const parts: string[] = [];
    const profile = memories.profile;

    if (profile.targetRole) parts.push(`目标岗位: ${profile.targetRole}`);
    if (profile.techStack?.length) parts.push(`技术栈: ${profile.techStack.join(', ')}`);
    if (profile.experience) parts.push(`工作经验: ${profile.experience}`);
    if (profile.weakDimensions?.length) parts.push(`历史弱项: ${profile.weakDimensions.join(', ')}`);
    if (profile.strongDimensions?.length) parts.push(`历史强项: ${profile.strongDimensions.join(', ')}`);
    if (profile.lastDiagnosisScore !== undefined) parts.push(`上次诊断分数: ${profile.lastDiagnosisScore}`);

    if (memories.preferences.length) {
      parts.push(`用户偏好:\n${memories.preferences.map((entry) => `- ${formatValue(entry.value)}`).join('\n')}`);
    }
    if (memories.weakPoints.length) {
      parts.push(`近期弱点:\n${memories.weakPoints.map((entry) => `- ${formatValue(entry.value)}`).join('\n')}`);
    }
    if (memories.history.length) {
      parts.push(`历史诊断摘要:\n${memories.history.map((entry) => `- ${formatValue(entry.value)}`).join('\n')}`);
    }

    return parts.join('\n');
  }
}

function formatValue(value: unknown): string {
  return typeof value === 'string' ? value : JSON.stringify(value);
}
