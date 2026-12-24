package assessment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type SQLiteStore struct {
	db *sql.DB
}

func OpenSQLiteStore(path string) (*SQLiteStore, error) {
	if path == "" {
		return nil, errors.New("assessment sqlite store: path is empty")
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("assessment sqlite store: open: %w", err)
	}
	store, err := NewSQLiteStore(db)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func NewSQLiteStore(db *sql.DB) (*SQLiteStore, error) {
	if db == nil {
		return nil, errors.New("assessment sqlite store: database is nil")
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, pragma := range []string{
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
		"PRAGMA synchronous = NORMAL",
		"PRAGMA foreign_keys = ON",
	} {
		if _, err := db.ExecContext(ctx, pragma); err != nil {
			return nil, fmt.Errorf("assessment sqlite store: configure %q: %w", pragma, err)
		}
	}
	store := &SQLiteStore{db: db}
	if err := store.migrate(ctx); err != nil {
		return nil, err
	}
	return store, nil
}

func (s *SQLiteStore) Close() error { return s.db.Close() }

func (s *SQLiteStore) Create(ctx context.Context, session Session) error {
	payload, err := json.Marshal(session)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: encode session: %w", err)
	}
	now := time.Now().UTC().UnixMilli()
	result, err := s.db.ExecContext(ctx, `
		INSERT INTO assessment_sessions (
			id, client_session_id, learning_date, schema_version, state, version,
			snapshot_json, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING
	`, session.ID, session.ClientSessionID, session.LearningDate, session.SchemaVersion,
		session.State, session.Version, payload, now, now)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: create: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("assessment sqlite store: inspect create: %w", err)
	}
	if rows != 1 {
		return ErrConflict
	}
	return nil
}

func (s *SQLiteStore) Load(ctx context.Context, id string) (Session, error) {
	return s.scanSession(s.db.QueryRowContext(ctx, `
		SELECT version, snapshot_json FROM assessment_sessions WHERE id = ?
	`, id))
}

func (s *SQLiteStore) FindDaily(ctx context.Context, clientSessionID, date string) (Session, error) {
	return s.scanSession(s.db.QueryRowContext(ctx, `
		SELECT version, snapshot_json FROM assessment_sessions
		WHERE client_session_id = ? AND learning_date = ?
	`, clientSessionID, date))
}

func (s *SQLiteStore) scanSession(row *sql.Row) (Session, error) {
	var version int64
	var payload []byte
	if err := row.Scan(&version, &payload); errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	} else if err != nil {
		return Session{}, fmt.Errorf("assessment sqlite store: scan: %w", err)
	}
	return decodeSession(version, payload)
}

func decodeSession(version int64, payload []byte) (Session, error) {
	var session Session
	if err := json.Unmarshal(payload, &session); err != nil {
		return Session{}, fmt.Errorf("assessment sqlite store: decode: %w", err)
	}
	if session.Version != version {
		return Session{}, errors.New("assessment sqlite store: incompatible or corrupt snapshot")
	}
	if session.SchemaVersion == 1 {
		upgradeV1Session(&session)
	}
	if session.SchemaVersion == 2 {
		upgradeV2Session(&session)
	} else if session.SchemaVersion != SnapshotSchemaVersion {
		return Session{}, errors.New("assessment sqlite store: incompatible snapshot version")
	}
	return session, nil
}

func (s *SQLiteStore) ListByClient(ctx context.Context, clientSessionID string) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT version, snapshot_json FROM assessment_sessions`)
	if err != nil {
		return nil, fmt.Errorf("assessment sqlite store: list sessions: %w", err)
	}
	defer rows.Close()
	result := make([]Session, 0)
	for rows.Next() {
		var version int64
		var payload []byte
		if err := rows.Scan(&version, &payload); err != nil {
			return nil, fmt.Errorf("assessment sqlite store: scan list: %w", err)
		}
		session, err := decodeSession(version, payload)
		if err != nil {
			return nil, err
		}
		if session.ClientSessionID == clientSessionID || strings.HasPrefix(session.ClientSessionID, clientSessionID+":round:") {
			result = append(result, session)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("assessment sqlite store: iterate list: %w", err)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].LearningDate == result[j].LearningDate {
			return result[i].StartedAt.Before(result[j].StartedAt)
		}
		return result[i].LearningDate < result[j].LearningDate
	})
	return result, nil
}

func upgradeV1Session(session *Session) {
	session.SchemaVersion = 2
	if session.Answer != nil {
		record := *session.Answer
		if record.Question.ID == "" {
			record.Question = session.Question
		}
		session.Answers = []AnswerRecord{record}
	}
	if session.State == StateCompleted {
		session.QuestionCount = max(1, len(session.Answers))
	} else {
		session.QuestionCount = DailyQuestionCount
	}
	if session.Answers == nil {
		session.Answers = []AnswerRecord{}
	}
}

func upgradeV2Session(session *Session) {
	session.SchemaVersion = SnapshotSchemaVersion
	if session.Question.Kind == "" {
		session.Question.Kind = QuestionKindPrimary
	}
	for index := range session.Answers {
		if session.Answers[index].Question.Kind == "" {
			session.Answers[index].Question.Kind = QuestionKindPrimary
		}
		if session.Answers[index].NextQuestion != nil && session.Answers[index].NextQuestion.Kind == "" {
			session.Answers[index].NextQuestion.Kind = QuestionKindPrimary
		}
		if session.Answers[index].Decision.Action == "" {
			session.Answers[index].Decision = PolicyDecision{Action: ActionAdvance, ReasonCode: "legacy_session", Summary: "历史答题记录。"}
		}
	}
	if session.State == StateCompleted && session.Report == nil {
		session.Report = reportFor(*session, session.CompletedAt)
	}
}

func max(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func (s *SQLiteStore) Save(ctx context.Context, session Session, expectedVersion int64) error {
	if session.Version != expectedVersion+1 {
		return ErrConflict
	}
	payload, err := json.Marshal(session)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: encode save: %w", err)
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE assessment_sessions
		SET schema_version = ?, state = ?, version = ?, snapshot_json = ?, updated_at_ms = ?
		WHERE id = ? AND version = ?
	`, session.SchemaVersion, session.State, session.Version, payload,
		time.Now().UTC().UnixMilli(), session.ID, expectedVersion)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: save: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("assessment sqlite store: inspect save: %w", err)
	}
	if rows != 1 {
		var exists int
		if err := s.db.QueryRowContext(ctx, `SELECT 1 FROM assessment_sessions WHERE id = ?`, session.ID).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		return ErrConflict
	}
	return nil
}

func (s *SQLiteStore) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS assessment_schema_migrations (
			version INTEGER PRIMARY KEY,
			applied_at_ms INTEGER NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("assessment sqlite store: create migration table: %w", err)
	}
	migrations := []struct {
		version    int
		statements []string
	}{
		{version: 1, statements: []string{`
		CREATE TABLE IF NOT EXISTS assessment_sessions (
			id TEXT PRIMARY KEY,
			client_session_id TEXT NOT NULL,
			learning_date TEXT NOT NULL,
			schema_version INTEGER NOT NULL,
			state TEXT NOT NULL CHECK (state IN ('awaiting_answer', 'completed')),
			version INTEGER NOT NULL CHECK (version >= 1),
			snapshot_json BLOB NOT NULL,
			created_at_ms INTEGER NOT NULL,
			updated_at_ms INTEGER NOT NULL,
			UNIQUE(client_session_id, learning_date)
		)
	`}},
		{version: 2, statements: []string{`
		CREATE TABLE IF NOT EXISTS assessment_daily_schedules (
			client_session_id TEXT PRIMARY KEY,
			hour INTEGER NOT NULL CHECK (hour BETWEEN 0 AND 23),
			minute INTEGER NOT NULL CHECK (minute BETWEEN 0 AND 59),
			time_zone TEXT NOT NULL,
			enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
			next_run_at_ms INTEGER NOT NULL,
			created_at_ms INTEGER NOT NULL,
			updated_at_ms INTEGER NOT NULL
		)
	`, `
		CREATE TABLE IF NOT EXISTS assessment_daily_tasks (
			id TEXT PRIMARY KEY,
			client_session_id TEXT NOT NULL,
			learning_date TEXT NOT NULL,
			knowledge_point_id TEXT NOT NULL,
			title TEXT NOT NULL,
			status TEXT NOT NULL,
			created_at_ms INTEGER NOT NULL,
			UNIQUE(client_session_id, learning_date)
		)
	`, `
		CREATE TABLE IF NOT EXISTS assessment_notification_outbox (
			id TEXT PRIMARY KEY,
			client_session_id TEXT NOT NULL,
			task_id TEXT NOT NULL,
			learning_date TEXT NOT NULL,
			title TEXT NOT NULL,
			message TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('pending', 'delivered', 'acknowledged')),
			idempotency_key TEXT NOT NULL UNIQUE,
			available_at_ms INTEGER NOT NULL,
			delivered_at_ms INTEGER,
			acknowledged_at_ms INTEGER,
			FOREIGN KEY(task_id) REFERENCES assessment_daily_tasks(id)
		)
	`, `
		CREATE INDEX IF NOT EXISTS idx_assessment_notification_client
		ON assessment_notification_outbox(client_session_id, available_at_ms DESC)
	`, `
		CREATE INDEX IF NOT EXISTS idx_assessment_schedule_due
		ON assessment_daily_schedules(enabled, next_run_at_ms)
	`}},
	}
	for _, migration := range migrations {
		var applied int
		err := s.db.QueryRowContext(ctx, `SELECT 1 FROM assessment_schema_migrations WHERE version = ?`, migration.version).Scan(&applied)
		if err == nil {
			continue
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("assessment sqlite store: read migration %d: %w", migration.version, err)
		}
		tx, beginErr := s.db.BeginTx(ctx, nil)
		if beginErr != nil {
			return fmt.Errorf("assessment sqlite store: begin migration %d: %w", migration.version, beginErr)
		}
		for _, statement := range migration.statements {
			if _, err := tx.ExecContext(ctx, statement); err != nil {
				_ = tx.Rollback()
				return fmt.Errorf("assessment sqlite store: migration %d: %w", migration.version, err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO assessment_schema_migrations (version, applied_at_ms) VALUES (?, ?)`, migration.version, time.Now().UTC().UnixMilli()); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("assessment sqlite store: record migration %d: %w", migration.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("assessment sqlite store: commit migration %d: %w", migration.version, err)
		}
	}
	return nil
}

var _ Store = (*SQLiteStore)(nil)
var _ AutomationStore = (*SQLiteStore)(nil)
