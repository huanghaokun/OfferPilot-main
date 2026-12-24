package assessment

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

func (s *SQLiteStore) UpsertSchedule(ctx context.Context, schedule DailySchedule) error {
	createdAt := schedule.UpdatedAt.UnixMilli()
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO assessment_daily_schedules (
			client_session_id, hour, minute, time_zone, enabled, next_run_at_ms, created_at_ms, updated_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(client_session_id) DO UPDATE SET
			hour = excluded.hour, minute = excluded.minute, time_zone = excluded.time_zone,
			enabled = excluded.enabled, next_run_at_ms = excluded.next_run_at_ms,
			updated_at_ms = excluded.updated_at_ms
	`, schedule.ClientSessionID, schedule.Hour, schedule.Minute, schedule.TimeZone, schedule.Enabled,
		schedule.NextRunAt.UnixMilli(), createdAt, createdAt)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: upsert schedule: %w", err)
	}
	return nil
}

func (s *SQLiteStore) LoadSchedule(ctx context.Context, clientSessionID string) (DailySchedule, error) {
	return scanSchedule(s.db.QueryRowContext(ctx, `
		SELECT client_session_id, hour, minute, time_zone, enabled, next_run_at_ms, updated_at_ms
		FROM assessment_daily_schedules WHERE client_session_id = ?
	`, clientSessionID))
}

func scanSchedule(row *sql.Row) (DailySchedule, error) {
	var schedule DailySchedule
	var nextRunAt, updatedAt int64
	if err := row.Scan(&schedule.ClientSessionID, &schedule.Hour, &schedule.Minute, &schedule.TimeZone,
		&schedule.Enabled, &nextRunAt, &updatedAt); errors.Is(err, sql.ErrNoRows) {
		return DailySchedule{}, ErrNotFound
	} else if err != nil {
		return DailySchedule{}, fmt.Errorf("assessment sqlite store: scan schedule: %w", err)
	}
	schedule.NextRunAt = time.UnixMilli(nextRunAt).UTC()
	schedule.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	return schedule, nil
}

func (s *SQLiteStore) ListDueSchedules(ctx context.Context, now time.Time) ([]DailySchedule, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT client_session_id, hour, minute, time_zone, enabled, next_run_at_ms, updated_at_ms
		FROM assessment_daily_schedules
		WHERE enabled = 1 AND next_run_at_ms <= ? ORDER BY next_run_at_ms, client_session_id
	`, now.UnixMilli())
	if err != nil {
		return nil, fmt.Errorf("assessment sqlite store: list due schedules: %w", err)
	}
	defer rows.Close()
	result := make([]DailySchedule, 0)
	for rows.Next() {
		var schedule DailySchedule
		var nextRunAt, updatedAt int64
		if err := rows.Scan(&schedule.ClientSessionID, &schedule.Hour, &schedule.Minute, &schedule.TimeZone,
			&schedule.Enabled, &nextRunAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("assessment sqlite store: scan due schedule: %w", err)
		}
		schedule.NextRunAt = time.UnixMilli(nextRunAt).UTC()
		schedule.UpdatedAt = time.UnixMilli(updatedAt).UTC()
		result = append(result, schedule)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) AdvanceSchedule(ctx context.Context, clientSessionID string, nextRunAt, updatedAt time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE assessment_daily_schedules SET next_run_at_ms = ?, updated_at_ms = ? WHERE client_session_id = ?
	`, nextRunAt.UnixMilli(), updatedAt.UnixMilli(), clientSessionID)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: advance schedule: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows != 1 {
		return ErrNotFound
	}
	return nil
}

func (s *SQLiteStore) CreateDailyTaskAndNotification(ctx context.Context, task DailyTask, notification Notification) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO assessment_daily_tasks (id, client_session_id, learning_date, knowledge_point_id, title, status, created_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, task.ID, task.ClientSessionID, task.LearningDate, task.KnowledgePointID, task.Title, task.Status, task.CreatedAt.UnixMilli()); err != nil {
		if isSQLiteConstraint(err) {
			return ErrConflict
		}
		return fmt.Errorf("assessment sqlite store: create daily task: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO assessment_notification_outbox (
			id, client_session_id, task_id, learning_date, title, message, status,
			idempotency_key, available_at_ms
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, notification.ID, notification.ClientSessionID, notification.TaskID, notification.LearningDate,
		notification.Title, notification.Message, notification.Status, notification.IdempotencyKey,
		notification.AvailableAt.UnixMilli()); err != nil {
		if isSQLiteConstraint(err) {
			return ErrConflict
		}
		return fmt.Errorf("assessment sqlite store: create notification: %w", err)
	}
	return tx.Commit()
}

func (s *SQLiteStore) FindDailyTask(ctx context.Context, clientSessionID, date string) (DailyTask, error) {
	var task DailyTask
	var createdAt int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, client_session_id, learning_date, knowledge_point_id, title, status, created_at_ms
		FROM assessment_daily_tasks WHERE client_session_id = ? AND learning_date = ?
	`, clientSessionID, date).Scan(&task.ID, &task.ClientSessionID, &task.LearningDate,
		&task.KnowledgePointID, &task.Title, &task.Status, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return DailyTask{}, ErrNotFound
	}
	if err != nil {
		return DailyTask{}, fmt.Errorf("assessment sqlite store: find daily task: %w", err)
	}
	task.CreatedAt = time.UnixMilli(createdAt).UTC()
	return task, nil
}

func (s *SQLiteStore) ListNotifications(ctx context.Context, clientSessionID string, limit int) ([]Notification, error) {
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, client_session_id, task_id, learning_date, title, message, status,
			idempotency_key, available_at_ms, delivered_at_ms, acknowledged_at_ms
		FROM assessment_notification_outbox
		WHERE client_session_id = ? ORDER BY available_at_ms DESC LIMIT ?
	`, clientSessionID, limit)
	if err != nil {
		return nil, fmt.Errorf("assessment sqlite store: list notifications: %w", err)
	}
	defer rows.Close()
	result := make([]Notification, 0)
	for rows.Next() {
		var item Notification
		var available int64
		var delivered, acknowledged sql.NullInt64
		if err := rows.Scan(&item.ID, &item.ClientSessionID, &item.TaskID, &item.LearningDate,
			&item.Title, &item.Message, &item.Status, &item.IdempotencyKey, &available,
			&delivered, &acknowledged); err != nil {
			return nil, fmt.Errorf("assessment sqlite store: scan notification: %w", err)
		}
		item.AvailableAt = time.UnixMilli(available).UTC()
		if delivered.Valid {
			item.DeliveredAt = time.UnixMilli(delivered.Int64).UTC()
		}
		if acknowledged.Valid {
			item.AcknowledgedAt = time.UnixMilli(acknowledged.Int64).UTC()
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) MarkNotificationsDelivered(ctx context.Context, clientSessionID string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		UPDATE assessment_notification_outbox
		SET status = 'delivered', delivered_at_ms = COALESCE(delivered_at_ms, ?)
		WHERE client_session_id = ? AND status = 'pending' AND available_at_ms <= ?
	`, now.UnixMilli(), clientSessionID, now.UnixMilli())
	if err != nil {
		return fmt.Errorf("assessment sqlite store: deliver notifications: %w", err)
	}
	return nil
}

func (s *SQLiteStore) AcknowledgeNotification(ctx context.Context, clientSessionID, notificationID string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE assessment_notification_outbox
		SET status = 'acknowledged',
			delivered_at_ms = COALESCE(delivered_at_ms, ?), acknowledged_at_ms = ?
		WHERE id = ? AND client_session_id = ?
	`, now.UnixMilli(), now.UnixMilli(), notificationID, clientSessionID)
	if err != nil {
		return fmt.Errorf("assessment sqlite store: acknowledge notification: %w", err)
	}
	rows, _ := result.RowsAffected()
	if rows != 1 {
		return ErrNotFound
	}
	return nil
}

func isSQLiteConstraint(err error) bool {
	return err != nil && (containsFold(err.Error(), "constraint") || containsFold(err.Error(), "unique"))
}

func containsFold(value, part string) bool {
	for index := 0; index+len(part) <= len(value); index++ {
		if equalFoldASCII(value[index:index+len(part)], part) {
			return true
		}
	}
	return false
}

func equalFoldASCII(left, right string) bool {
	if len(left) != len(right) {
		return false
	}
	for index := range left {
		l, r := left[index], right[index]
		if l >= 'A' && l <= 'Z' {
			l += 'a' - 'A'
		}
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		if l != r {
			return false
		}
	}
	return true
}
