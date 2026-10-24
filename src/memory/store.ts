import { randomUUID } from 'node:crypto';
import type Database from 'better-sqlite3';
import type { MemoryEntry, MemoryQuery, MemoryType, UserProfile } from './types.js';

export class MemoryStore {
  private entries: MemoryEntry[] = [];
  private db?: Database.Database;

  constructor(db?: Database.Database) {
    this.db = db;
    if (db) this.loadFromDb();
  }

  create(type: MemoryType, key: string, value: unknown, expiresAt?: string): string {
    const now = new Date().toISOString();
    const entry: MemoryEntry = {
      id: `${type}:${key}:${Date.now()}:${randomUUID()}`,
      type,
      key,
      value,
      confidence: 0.5,
      createdAt: now,
      updatedAt: now,
      ...(expiresAt ? { expiresAt } : {}),
      accessCount: 0,
    };
    this.entries.push(entry);

    if (this.db) {
      this.db.prepare(`
        INSERT INTO memories (id, type, key, value, confidence, created_at, updated_at, expires_at, access_count)
        VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
      `).run(
        entry.id,
        entry.type,
        entry.key,
        JSON.stringify(entry.value),
        entry.confidence,
        entry.createdAt,
        entry.updatedAt,
        entry.expiresAt ?? null,
        0,
      );
    }

    return entry.id;
  }

  retrieve(query: MemoryQuery = {}): MemoryEntry[] {
    const now = new Date().toISOString();
    let results = this.entries.filter((entry) => !entry.expiresAt || entry.expiresAt > now);

    if (query.type) results = results.filter((entry) => entry.type === query.type);
    if (query.key) {
      const key = query.key.toLowerCase();
      results = results.filter((entry) => entry.key.toLowerCase().includes(key));
    }
    if (query.minConfidence !== undefined) {
      results = results.filter((entry) => entry.confidence >= query.minConfidence!);
    }

    results.sort((a, b) => b.confidence - a.confidence || b.updatedAt.localeCompare(a.updatedAt));
    if (query.limit !== undefined) results = results.slice(0, query.limit);

    for (const entry of results) {
      entry.accessCount++;
      if (this.db) {
        this.db.prepare('UPDATE memories SET access_count = access_count + 1 WHERE id = ?').run(entry.id);
      }
    }

    return results;
  }

  query(query: MemoryQuery = {}): MemoryEntry[] {
    return this.retrieve(query);
  }

  update(id: string, value: unknown, boostConfidence = false): void {
    const entry = this.entries.find((candidate) => candidate.id === id);
    if (!entry) return;

    entry.value = value;
    entry.updatedAt = new Date().toISOString();
    if (boostConfidence) entry.confidence = Math.min(1, entry.confidence + 0.1);

    if (this.db) {
      this.db.prepare(`
        UPDATE memories
        SET value = ?, updated_at = ?, confidence = ?
        WHERE id = ?
      `).run(JSON.stringify(entry.value), entry.updatedAt, entry.confidence, id);
    }
  }

  delete(id: string): boolean {
    const index = this.entries.findIndex((entry) => entry.id === id);
    if (index === -1) return false;
    this.entries.splice(index, 1);
    if (this.db) this.db.prepare('DELETE FROM memories WHERE id = ?').run(id);
    return true;
  }

  remove(id: string): boolean {
    return this.delete(id);
  }

  deleteAll(type?: MemoryType): void {
    this.entries = type ? this.entries.filter((entry) => entry.type !== type) : [];
    if (this.db) {
      if (type) this.db.prepare('DELETE FROM memories WHERE type = ?').run(type);
      else this.db.prepare('DELETE FROM memories').run();
    }
  }

  getProfile(): UserProfile {
    const profile: UserProfile = {};
    for (const entry of this.retrieve({ type: 'user_profile' })) {
      if (entry.value && typeof entry.value === 'object') Object.assign(profile, entry.value);
    }
    return profile;
  }

  updateProfile(patch: Partial<UserProfile>): void {
    const existing = this.retrieve({ type: 'user_profile', key: 'main', limit: 1 })[0];
    if (existing) this.update(existing.id, { ...(existing.value as UserProfile), ...patch }, true);
    else this.create('user_profile', 'main', patch);
  }

  evictExpired(): number {
    const now = new Date().toISOString();
    const before = this.entries.length;
    this.entries = this.entries.filter((entry) => !entry.expiresAt || entry.expiresAt > now);
    if (this.db) {
      const result = this.db.prepare(`
        DELETE FROM memories WHERE expires_at IS NOT NULL AND expires_at <= datetime('now')
      `).run();
      return result.changes;
    }
    return before - this.entries.length;
  }

  getStats(): { total: number; byType: Record<string, number> } {
    const byType: Record<string, number> = {};
    for (const entry of this.entries) byType[entry.type] = (byType[entry.type] ?? 0) + 1;
    return { total: this.entries.length, byType };
  }

  size(): number {
    return this.entries.length;
  }

  private loadFromDb(): void {
    if (!this.db) return;

    const rows = this.db.prepare('SELECT * FROM memories').all() as Array<{
      id: string;
      type: string;
      key: string;
      value: string;
      confidence: number;
      created_at: string;
      updated_at: string;
      expires_at: string | null;
      access_count: number;
    }>;

    this.entries = rows.map((row) => ({
      id: row.id,
      type: row.type as MemoryType,
      key: row.key,
      value: JSON.parse(row.value) as unknown,
      confidence: row.confidence,
      createdAt: row.created_at,
      updatedAt: row.updated_at,
      ...(row.expires_at ? { expiresAt: row.expires_at } : {}),
      accessCount: row.access_count,
    }));
  }
}
