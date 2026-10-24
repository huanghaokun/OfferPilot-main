import type { MemoryStore } from './store.js';
import type { UserProfile } from './types.js';

export interface DiagnosisReport {
  summary: {
    overallScore: number;
    totalQuestions: number;
    contentAvg?: number;
    speechAvg?: number;
    topWeaknesses: string[];
  };
}

export interface SingleQuestionDiagnosis {
  overallScore: number;
  keyMissing: string[];
}

export class MemoryTriggers {
  constructor(private readonly store: MemoryStore) {}

  afterDiagnosis(report: DiagnosisReport): void {
    const profile = this.store.getProfile();
    this.store.updateProfile({
      lastDiagnosisScore: report.summary.overallScore,
      totalDiagnoses: (profile.totalDiagnoses ?? 0) + 1,
      scoreHistory: [
        ...(profile.scoreHistory ?? []),
        {
          date: new Date().toISOString().slice(0, 10),
          score: report.summary.overallScore,
        },
      ].slice(-20),
    });

    if (report.summary.topWeaknesses.length > 0) {
      this.updateWeakDimensions(report.summary.topWeaknesses);
    }

    this.store.create('diagnosis_summary', `diag-${Date.now()}`, {
      date: new Date().toISOString().slice(0, 10),
      totalQuestions: report.summary.totalQuestions,
      overallScore: report.summary.overallScore,
      ...(report.summary.contentAvg !== undefined ? { contentAvg: report.summary.contentAvg } : {}),
      ...(report.summary.speechAvg !== undefined ? { speechAvg: report.summary.speechAvg } : {}),
      topWeaknesses: report.summary.topWeaknesses.slice(0, 3),
    });
  }

  afterSingleQuestion(
    question: string,
    diagnosis: SingleQuestionDiagnosis,
    dimension: string,
  ): void {
    if (diagnosis.overallScore >= 50) return;

    const existing = this.store.retrieve({ type: 'weak_point', key: dimension });
    const description = diagnosis.keyMissing[0] ?? '回答深度不足';
    const match = existing.find((entry) => {
      if (!entry.value || typeof entry.value !== 'object') return false;
      return description && 'description' in entry.value && entry.value.description === description;
    });

    if (match) {
      this.store.update(match.id, match.value, true);
      return;
    }

    this.store.create('weak_point', dimension, {
      question: question.slice(0, 80),
      score: diagnosis.overallScore,
      description,
      dimension,
    });
  }

  onUserInfo(info: Partial<UserProfile>): void {
    this.store.updateProfile(info);
  }

  private updateWeakDimensions(weaknesses: string[]): void {
    const profile = this.store.getProfile();
    const current = new Set(profile.weakDimensions ?? []);
    weaknesses.forEach((weakness) => current.add(weakness));
    this.store.updateProfile({ weakDimensions: [...current].slice(-5) });
  }
}
