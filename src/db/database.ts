import Database from 'better-sqlite3';
import { existsSync, mkdirSync } from 'node:fs';
import { dirname } from 'node:path';

export function openDatabase(dbPath: string): Database.Database {
  const dir = dirname(dbPath);
  if (!existsSync(dir)) {
    mkdirSync(dir, { recursive: true });
  }

  const db = new Database(dbPath);
  db.pragma('journal_mode = WAL');
  db.pragma('foreign_keys = ON');
  return db;
}

export function initSchema(db: Database.Database): void {
  migrateLegacyMemories(db);

  db.exec(`
    CREATE TABLE IF NOT EXISTS knowledge (
      id TEXT PRIMARY KEY,
      title TEXT NOT NULL,
      dimension TEXT NOT NULL,
      content TEXT NOT NULL,
      source_file TEXT,
      question TEXT,
      expert_answer TEXT,
      novice_answer TEXT,
      tags TEXT,
      created_at INTEGER NOT NULL DEFAULT (unixepoch())
    );

    CREATE VIRTUAL TABLE IF NOT EXISTS knowledge_fts USING fts5(
      title, content, question, expert_answer, tags,
      content='knowledge',
      content_rowid='rowid'
    );

    CREATE TRIGGER IF NOT EXISTS knowledge_ai AFTER INSERT ON knowledge BEGIN
      INSERT INTO knowledge_fts(rowid, title, content, question, expert_answer, tags)
      VALUES (new.rowid, new.title, new.content, new.question, new.expert_answer, new.tags);
    END;

    CREATE TRIGGER IF NOT EXISTS knowledge_ad AFTER DELETE ON knowledge BEGIN
      INSERT INTO knowledge_fts(knowledge_fts, rowid, title, content, question, expert_answer, tags)
      VALUES ('delete', old.rowid, old.title, old.content, old.question, old.expert_answer, old.tags);
    END;

    CREATE TRIGGER IF NOT EXISTS knowledge_au AFTER UPDATE ON knowledge BEGIN
      INSERT INTO knowledge_fts(knowledge_fts, rowid, title, content, question, expert_answer, tags)
      VALUES ('delete', old.rowid, old.title, old.content, old.question, old.expert_answer, old.tags);
      INSERT INTO knowledge_fts(rowid, title, content, question, expert_answer, tags)
      VALUES (new.rowid, new.title, new.content, new.question, new.expert_answer, new.tags);
    END;

    CREATE TABLE IF NOT EXISTS embeddings (
      knowledge_id TEXT PRIMARY KEY REFERENCES knowledge(id),
      vector BLOB NOT NULL,
      model TEXT NOT NULL,
      created_at INTEGER NOT NULL DEFAULT (unixepoch())
    );

    CREATE TABLE IF NOT EXISTS sessions (
      id TEXT PRIMARY KEY,
      state TEXT NOT NULL DEFAULT 'idle',
      user_id TEXT,
      metadata TEXT,
      created_at INTEGER NOT NULL DEFAULT (unixepoch()),
      updated_at INTEGER NOT NULL DEFAULT (unixepoch())
    );

    CREATE TABLE IF NOT EXISTS messages (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      session_id TEXT NOT NULL REFERENCES sessions(id),
      role TEXT NOT NULL,
      content TEXT,
      tool_call_id TEXT,
      tool_calls TEXT,
      created_at INTEGER NOT NULL DEFAULT (unixepoch())
    );

    CREATE INDEX IF NOT EXISTS idx_messages_session ON messages(session_id);

    CREATE TABLE IF NOT EXISTS memories (
      id TEXT PRIMARY KEY,
      type TEXT NOT NULL,
      key TEXT NOT NULL,
      value TEXT NOT NULL,
      confidence REAL NOT NULL DEFAULT 0.5,
      created_at TEXT NOT NULL,
      updated_at TEXT NOT NULL,
      expires_at TEXT,
      access_count INTEGER NOT NULL DEFAULT 0
    );

    CREATE INDEX IF NOT EXISTS idx_memories_type ON memories(type);
    CREATE INDEX IF NOT EXISTS idx_memories_key ON memories(key);
    CREATE INDEX IF NOT EXISTS idx_memories_type_key ON memories(type, key);

    CREATE TABLE IF NOT EXISTS audit_log (
      id INTEGER PRIMARY KEY AUTOINCREMENT,
      session_id TEXT NOT NULL,
      tool_name TEXT NOT NULL,
      risk_level TEXT NOT NULL,
      decision TEXT NOT NULL,
      input TEXT,
      created_at INTEGER NOT NULL DEFAULT (unixepoch())
    );
  `);
}

function migrateLegacyMemories(db: Database.Database): void {
  const table = db.prepare(
    "SELECT name FROM sqlite_master WHERE type = 'table' AND name = 'memories'"
  ).get();
  if (!table) return;

  const columns = db.prepare('PRAGMA table_info(memories)').all() as Array<{ name: string }>;
  if (columns.some((column) => column.name === 'key')) return;

  db.exec('ALTER TABLE memories RENAME TO memories_legacy');
  db.exec(`
    CREATE TABLE memories (
      id TEXT PRIMARY KEY,
      type TEXT NOT NULL,
      key TEXT NOT NULL,
      value TEXT NOT NULL,
      confidence REAL NOT NULL DEFAULT 0.5,
      created_at TEXT NOT NULL,
      updated_at TEXT NOT NULL,
      expires_at TEXT,
      access_count INTEGER NOT NULL DEFAULT 0
    )
  `);

  const rows = db.prepare('SELECT * FROM memories_legacy').all() as Array<{
    id: string;
    session_id: string;
    type: string;
    content: string;
    importance: number;
    access_count: number;
    created_at: number;
    last_accessed_at: number;
  }>;
  const insert = db.prepare(`
    INSERT INTO memories (id, type, key, value, confidence, created_at, updated_at, access_count)
    VALUES (?, ?, ?, ?, ?, ?, ?, ?)
  `);
  const migrate = db.transaction(() => {
    for (const row of rows) {
      const timestamp = row.created_at > 10_000_000_000 ? row.created_at : row.created_at * 1000;
      const type = row.type === 'weakness' ? 'weak_point' : row.type === 'preference' ? 'preference' : 'user_profile';
      insert.run(
        row.id,
        type,
        `legacy:${row.session_id}`,
        JSON.stringify({ content: row.content, importance: row.importance }),
        Math.max(0, Math.min(1, row.importance)),
        new Date(timestamp).toISOString(),
        new Date(timestamp).toISOString(),
        row.access_count,
      );
    }
  });
  migrate();
  db.exec('DROP TABLE memories_legacy');
}
