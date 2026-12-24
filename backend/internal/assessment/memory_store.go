package assessment

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"sync"
	"time"
)

type MemoryStore struct {
	mu            sync.RWMutex
	sessions      map[string]Session
	schedules     map[string]DailySchedule
	tasks         map[string]DailyTask
	notifications map[string]Notification
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		sessions: make(map[string]Session), schedules: make(map[string]DailySchedule),
		tasks: make(map[string]DailyTask), notifications: make(map[string]Notification),
	}
}

func (s *MemoryStore) UpsertSchedule(ctx context.Context, schedule DailySchedule) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.schedules[schedule.ClientSessionID] = schedule
	return nil
}

func (s *MemoryStore) LoadSchedule(ctx context.Context, clientSessionID string) (DailySchedule, error) {
	if err := ctx.Err(); err != nil {
		return DailySchedule{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	schedule, exists := s.schedules[clientSessionID]
	if !exists {
		return DailySchedule{}, ErrNotFound
	}
	return schedule, nil
}

func (s *MemoryStore) ListDueSchedules(ctx context.Context, now time.Time) ([]DailySchedule, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]DailySchedule, 0)
	for _, schedule := range s.schedules {
		if schedule.Enabled && !schedule.NextRunAt.After(now) {
			result = append(result, schedule)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].NextRunAt.Before(result[j].NextRunAt) })
	return result, nil
}

func (s *MemoryStore) AdvanceSchedule(ctx context.Context, clientSessionID string, nextRunAt, updatedAt time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	schedule, exists := s.schedules[clientSessionID]
	if !exists {
		return ErrNotFound
	}
	schedule.NextRunAt = nextRunAt
	schedule.UpdatedAt = updatedAt
	s.schedules[clientSessionID] = schedule
	return nil
}

func (s *MemoryStore) CreateDailyTaskAndNotification(ctx context.Context, task DailyTask, notification Notification) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, existing := range s.tasks {
		if existing.ClientSessionID == task.ClientSessionID && existing.LearningDate == task.LearningDate {
			return ErrConflict
		}
	}
	for _, existing := range s.notifications {
		if existing.IdempotencyKey == notification.IdempotencyKey {
			return ErrConflict
		}
	}
	s.tasks[task.ID] = task
	s.notifications[notification.ID] = notification
	return nil
}

func (s *MemoryStore) FindDailyTask(ctx context.Context, clientSessionID, date string) (DailyTask, error) {
	if err := ctx.Err(); err != nil {
		return DailyTask{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, task := range s.tasks {
		if task.ClientSessionID == clientSessionID && task.LearningDate == date {
			return task, nil
		}
	}
	return DailyTask{}, ErrNotFound
}

func (s *MemoryStore) ListNotifications(ctx context.Context, clientSessionID string, limit int) ([]Notification, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Notification, 0)
	for _, item := range s.notifications {
		if item.ClientSessionID == clientSessionID {
			result = append(result, item)
		}
	}
	sort.Slice(result, func(i, j int) bool { return result[i].AvailableAt.After(result[j].AvailableAt) })
	if limit > 0 && len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (s *MemoryStore) MarkNotificationsDelivered(ctx context.Context, clientSessionID string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, item := range s.notifications {
		if item.ClientSessionID == clientSessionID && item.Status == NotificationPending && !item.AvailableAt.After(now) {
			item.Status = NotificationDelivered
			item.DeliveredAt = now
			s.notifications[id] = item
		}
	}
	return nil
}

func (s *MemoryStore) AcknowledgeNotification(ctx context.Context, clientSessionID, notificationID string, now time.Time) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, exists := s.notifications[notificationID]
	if !exists || item.ClientSessionID != clientSessionID {
		return ErrNotFound
	}
	item.Status = NotificationAcknowledged
	if item.DeliveredAt.IsZero() {
		item.DeliveredAt = now
	}
	item.AcknowledgedAt = now
	s.notifications[notificationID] = item
	return nil
}

var _ AutomationStore = (*MemoryStore)(nil)

func (s *MemoryStore) Create(ctx context.Context, session Session) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.sessions[session.ID]; exists {
		return ErrConflict
	}
	for _, current := range s.sessions {
		if current.ClientSessionID == session.ClientSessionID && current.LearningDate == session.LearningDate {
			return ErrConflict
		}
	}
	s.sessions[session.ID] = cloneSession(session)
	return nil
}

func (s *MemoryStore) Load(ctx context.Context, id string) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	s.mu.RLock()
	session, exists := s.sessions[id]
	s.mu.RUnlock()
	if !exists {
		return Session{}, ErrNotFound
	}
	return cloneSession(session), nil
}

func (s *MemoryStore) FindDaily(ctx context.Context, clientSessionID, date string) (Session, error) {
	if err := ctx.Err(); err != nil {
		return Session{}, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, session := range s.sessions {
		if session.ClientSessionID == clientSessionID && session.LearningDate == date {
			return cloneSession(session), nil
		}
	}
	return Session{}, ErrNotFound
}

func (s *MemoryStore) ListByClient(ctx context.Context, clientSessionID string) ([]Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Session, 0)
	for _, session := range s.sessions {
		if session.ClientSessionID == clientSessionID || strings.HasPrefix(session.ClientSessionID, clientSessionID+":round:") {
			result = append(result, cloneSession(session))
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].LearningDate == result[j].LearningDate {
			return result[i].StartedAt.Before(result[j].StartedAt)
		}
		return result[i].LearningDate < result[j].LearningDate
	})
	return result, nil
}

func (s *MemoryStore) Save(ctx context.Context, session Session, expectedVersion int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	current, exists := s.sessions[session.ID]
	if !exists {
		return ErrNotFound
	}
	if current.Version != expectedVersion || session.Version != expectedVersion+1 {
		return ErrConflict
	}
	s.sessions[session.ID] = cloneSession(session)
	return nil
}

func cloneSession(session Session) Session {
	payload, err := json.Marshal(session)
	if err != nil {
		panic(err)
	}
	var result Session
	if err := json.Unmarshal(payload, &result); err != nil {
		panic(err)
	}
	return result
}
