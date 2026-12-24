package assessment

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

func (s *Service) ConfigureSchedule(ctx context.Context, request ConfigureScheduleRequest) (AutomationView, error) {
	automation, err := s.automationStore()
	if err != nil {
		return AutomationView{}, err
	}
	request.ClientSessionID = strings.TrimSpace(request.ClientSessionID)
	request.TimeZone = strings.TrimSpace(request.TimeZone)
	if request.ClientSessionID == "" || len(request.ClientSessionID) > 200 {
		return AutomationView{}, validation("clientSessionId", "clientSessionId is required")
	}
	if request.Hour < 0 || request.Hour > 23 || request.Minute < 0 || request.Minute > 59 {
		return AutomationView{}, validation("time", "hour or minute is invalid")
	}
	location, loadErr := time.LoadLocation(request.TimeZone)
	if loadErr != nil {
		return AutomationView{}, validation("timeZone", "timeZone must be a valid IANA timezone")
	}
	now := s.clock.Now().UTC()
	schedule := DailySchedule{
		ClientSessionID: request.ClientSessionID, Hour: request.Hour, Minute: request.Minute,
		TimeZone: request.TimeZone, Enabled: request.Enabled,
		NextRunAt: nextScheduleRun(now, location, request.Hour, request.Minute), UpdatedAt: now,
	}
	if err := automation.UpsertSchedule(ctx, schedule); err != nil {
		return AutomationView{}, &DomainError{Code: CodeInternal, Message: "could not save daily schedule", Cause: err}
	}
	return s.Automation(ctx, request.ClientSessionID, now.In(location).Format("2006-01-02"))
}

func (s *Service) Automation(ctx context.Context, clientSessionID, date string) (AutomationView, error) {
	automation, err := s.automationStore()
	if err != nil {
		return AutomationView{}, err
	}
	clientSessionID = strings.TrimSpace(clientSessionID)
	if clientSessionID == "" || len(clientSessionID) > 200 {
		return AutomationView{}, validation("clientSessionId", "clientSessionId is required")
	}
	date, err = normalizeDate(date, s.clock.Now())
	if err != nil {
		return AutomationView{}, err
	}
	view := AutomationView{Notifications: []Notification{}}
	if schedule, loadErr := automation.LoadSchedule(ctx, clientSessionID); loadErr == nil {
		view.Schedule = &schedule
	} else if !errors.Is(loadErr, ErrNotFound) {
		return AutomationView{}, &DomainError{Code: CodeInternal, Message: "could not load daily schedule", Cause: loadErr}
	}
	if task, loadErr := automation.FindDailyTask(ctx, clientSessionID, date); loadErr == nil {
		view.TodayTask = &task
	} else if !errors.Is(loadErr, ErrNotFound) {
		return AutomationView{}, &DomainError{Code: CodeInternal, Message: "could not load daily task", Cause: loadErr}
	}
	if deliverErr := automation.MarkNotificationsDelivered(ctx, clientSessionID, s.clock.Now().UTC()); deliverErr != nil {
		return AutomationView{}, &DomainError{Code: CodeInternal, Message: "could not deliver notification outbox", Cause: deliverErr}
	}
	notifications, loadErr := automation.ListNotifications(ctx, clientSessionID, 20)
	if loadErr != nil {
		return AutomationView{}, &DomainError{Code: CodeInternal, Message: "could not load notification outbox", Cause: loadErr}
	}
	view.Notifications = notifications
	return view, nil
}

func (s *Service) RunDailyNow(ctx context.Context, clientSessionID, date string) (AutomationView, error) {
	clientSessionID = strings.TrimSpace(clientSessionID)
	if clientSessionID == "" || len(clientSessionID) > 200 {
		return AutomationView{}, validation("clientSessionId", "clientSessionId is required")
	}
	date, err := normalizeDate(date, s.clock.Now())
	if err != nil {
		return AutomationView{}, err
	}
	if err := s.materializeDaily(ctx, clientSessionID, date, s.clock.Now().UTC()); err != nil && !errors.Is(err, ErrConflict) {
		return AutomationView{}, err
	}
	return s.Automation(ctx, clientSessionID, date)
}

func (s *Service) AcknowledgeNotification(ctx context.Context, clientSessionID, notificationID string) (AutomationView, error) {
	automation, err := s.automationStore()
	if err != nil {
		return AutomationView{}, err
	}
	clientSessionID = strings.TrimSpace(clientSessionID)
	notificationID = strings.TrimSpace(notificationID)
	if clientSessionID == "" || notificationID == "" {
		return AutomationView{}, validation("notificationId", "clientSessionId and notificationId are required")
	}
	if err := automation.AcknowledgeNotification(ctx, clientSessionID, notificationID, s.clock.Now().UTC()); err != nil {
		if errors.Is(err, ErrNotFound) {
			return AutomationView{}, &DomainError{Code: CodeNotFound, Message: "notification not found", Cause: err}
		}
		return AutomationView{}, &DomainError{Code: CodeInternal, Message: "could not acknowledge notification", Cause: err}
	}
	return s.Automation(ctx, clientSessionID, s.clock.Now().Format("2006-01-02"))
}

func (s *Service) MaterializeDue(ctx context.Context, now time.Time) (int, error) {
	automation, err := s.automationStore()
	if err != nil {
		return 0, err
	}
	now = now.UTC()
	schedules, err := automation.ListDueSchedules(ctx, now)
	if err != nil {
		return 0, &DomainError{Code: CodeInternal, Message: "could not load due schedules", Cause: err}
	}
	created := 0
	for _, schedule := range schedules {
		location, loadErr := time.LoadLocation(schedule.TimeZone)
		if loadErr != nil {
			continue
		}
		date := now.In(location).Format("2006-01-02")
		materializeErr := s.materializeDaily(ctx, schedule.ClientSessionID, date, now)
		if materializeErr == nil {
			created++
		} else if !errors.Is(materializeErr, ErrConflict) {
			continue
		}
		next := nextScheduleRun(now.Add(time.Minute), location, schedule.Hour, schedule.Minute)
		_ = automation.AdvanceSchedule(ctx, schedule.ClientSessionID, next, now)
	}
	return created, nil
}

func (s *Service) materializeDaily(ctx context.Context, clientSessionID, date string, now time.Time) error {
	automation, err := s.automationStore()
	if err != nil {
		return err
	}
	if s.catalog == nil {
		return unavailable("knowledge catalog is unavailable", nil)
	}
	point, err := s.dailyPoint(ctx, date, "", clientSessionID)
	if err != nil {
		return unavailable("today's knowledge point is unavailable", err)
	}
	task := DailyTask{
		ID: s.ids.NewID("daily_task"), ClientSessionID: clientSessionID, LearningDate: date,
		KnowledgePointID: point.ID, Title: point.Title, Status: "ready", CreatedAt: now,
	}
	notification := Notification{
		ID: s.ids.NewID("notification"), ClientSessionID: clientSessionID, TaskID: task.ID,
		LearningDate: date, Title: "今日知识点已准备好",
		Message: fmt.Sprintf("今天学习“%s”，阅读知识点后完成 3 道自适应题目。", point.Title),
		Status:  NotificationPending, IdempotencyKey: "daily-knowledge:" + clientSessionID + ":" + date,
		AvailableAt: now,
	}
	if err := automation.CreateDailyTaskAndNotification(ctx, task, notification); err != nil {
		if errors.Is(err, ErrConflict) {
			return ErrConflict
		}
		return &DomainError{Code: CodeInternal, Message: "could not create daily task notification", Cause: err}
	}
	return nil
}

func (s *Service) automationStore() (AutomationStore, error) {
	store, ok := s.store.(AutomationStore)
	if !ok {
		return nil, unavailable("daily automation store is unavailable", nil)
	}
	return store, nil
}

func nextScheduleRun(now time.Time, location *time.Location, hour, minute int) time.Time {
	local := now.In(location)
	next := time.Date(local.Year(), local.Month(), local.Day(), hour, minute, 0, 0, location)
	if !next.After(local) {
		next = next.AddDate(0, 0, 1)
	}
	return next.UTC()
}
