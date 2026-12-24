package assessment

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestSQLiteStoreReopensAndUsesCAS(t *testing.T) {
	path := filepath.Join(t.TempDir(), "assessment.db")
	first, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	session := sampleSession()
	if err := first.Create(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}

	second, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	loaded, err := second.FindDaily(context.Background(), session.ClientSessionID, session.LearningDate)
	if err != nil || loaded.ID != session.ID {
		t.Fatalf("FindDaily after reopen=%#v err=%v", loaded, err)
	}
	loaded.Version++
	if err := second.Save(context.Background(), loaded, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale Save error=%v", err)
	}
	if err := second.Save(context.Background(), loaded, 1); err != nil {
		t.Fatalf("valid Save: %v", err)
	}
	round := sampleSession()
	round.ID = "assessment-round-1"
	round.ClientSessionID = session.ClientSessionID + ":round:1"
	if err := second.Create(context.Background(), round); err != nil {
		t.Fatal(err)
	}
	sessions, err := second.ListByClient(context.Background(), session.ClientSessionID)
	if err != nil || len(sessions) != 2 {
		t.Fatalf("ListByClient sessions=%#v err=%v", sessions, err)
	}
}

func TestSQLiteStorePersistsAutomationOutbox(t *testing.T) {
	path := filepath.Join(t.TempDir(), "automation.db")
	store, err := OpenSQLiteStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)
	schedule := DailySchedule{ClientSessionID: "client", Hour: 9, TimeZone: "Asia/Shanghai", Enabled: true, NextRunAt: now, UpdatedAt: now}
	if err := store.UpsertSchedule(context.Background(), schedule); err != nil {
		t.Fatal(err)
	}
	due, err := store.ListDueSchedules(context.Background(), now)
	if err != nil || len(due) != 1 {
		t.Fatalf("ListDueSchedules=%#v err=%v", due, err)
	}
	task := DailyTask{ID: "task-1", ClientSessionID: "client", LearningDate: "2026-11-13", KnowledgePointID: "point-1", Title: "RAG", Status: "ready", CreatedAt: now}
	notification := Notification{ID: "notification-1", ClientSessionID: "client", TaskID: task.ID, LearningDate: task.LearningDate, Title: "Today", Message: "Learn RAG", Status: NotificationPending, IdempotencyKey: "daily:client:2026-11-13", AvailableAt: now}
	if err := store.CreateDailyTaskAndNotification(context.Background(), task, notification); err != nil {
		t.Fatal(err)
	}
	if err := store.CreateDailyTaskAndNotification(context.Background(), task, notification); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate materialization error=%v", err)
	}
	if err := store.MarkNotificationsDelivered(context.Background(), "client", now); err != nil {
		t.Fatal(err)
	}
	items, err := store.ListNotifications(context.Background(), "client", 20)
	if err != nil || len(items) != 1 || items[0].Status != NotificationDelivered {
		t.Fatalf("ListNotifications=%#v err=%v", items, err)
	}
}
