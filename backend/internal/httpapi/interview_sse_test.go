package httpapi

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"offerpilot/backend/internal/interview"
)

type sseFrame struct {
	ID    string
	Event string
	Data  string
}

type sseRecoveryStub struct {
	interviewStub
	mu     sync.Mutex
	events []interview.SessionEventSummary
}

func (s *sseRecoveryStub) Snapshot(context.Context, string) (interview.SessionSnapshot, error) {
	return interview.SessionSnapshot{InterviewID: "iv-sse"}, nil
}

func (s *sseRecoveryStub) SessionEvents(_ context.Context, interviewID string, after int64, limit int) (interview.SessionEventPage, error) {
	if interviewID != "iv-sse" {
		return interview.SessionEventPage{}, &interview.DomainError{Code: interview.CodeNotFound, Message: "not found"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]interview.SessionEventSummary, 0)
	next := after
	for _, ev := range s.events {
		if ev.Sequence > after {
			out = append(out, ev)
			if ev.Sequence > next {
				next = ev.Sequence
			}
			if limit > 0 && len(out) >= limit {
				break
			}
		}
	}
	return interview.SessionEventPage{
		InterviewID:  interviewID,
		Events:       out,
		NextSequence: next,
	}, nil
}

func (s *sseRecoveryStub) appendEvent(ev interview.SessionEventSummary) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, ev)
}

func parseSSEFrames(raw string) []sseFrame {
	var frames []sseFrame
	var cur sseFrame
	scanner := bufio.NewScanner(strings.NewReader(raw))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			if cur.ID != "" || cur.Event != "" || cur.Data != "" {
				frames = append(frames, cur)
				cur = sseFrame{}
			}
			continue
		}
		if strings.HasPrefix(line, ":") || strings.HasPrefix(line, "retry:") {
			continue
		}
		if v, ok := strings.CutPrefix(line, "id: "); ok {
			cur.ID = v
		} else if v, ok := strings.CutPrefix(line, "event: "); ok {
			cur.Event = v
		} else if v, ok := strings.CutPrefix(line, "data: "); ok {
			cur.Data = v
		}
	}
	if cur.ID != "" || cur.Event != "" || cur.Data != "" {
		frames = append(frames, cur)
	}
	return frames
}

func TestInterviewEventsSSEReplayAndLastEventIDResume(t *testing.T) {
	now := time.Now().UTC()
	stub := &sseRecoveryStub{
		events: []interview.SessionEventSummary{
			{EventID: "ev-1", Sequence: 1, Type: "interview.started", CreatedAt: now},
			{EventID: "ev-2", Sequence: 2, Type: "question.asked", CreatedAt: now},
			{EventID: "ev-3", Sequence: 3, Type: "answer.recorded", CreatedAt: now},
		},
	}
	server := newTestServer(t, Config{ModelConfigured: true}, stub)

	// 1) Initial full replay without Last-Event-ID
	rec1 := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/iv-sse/events/stream?follow=false", nil)
	server.Handler().ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", rec1.Code, rec1.Body.String())
	}
	if ct := rec1.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Fatalf("Content-Type = %q, want text/event-stream", ct)
	}
	if !strings.Contains(rec1.Body.String(), "retry: 3000") {
		t.Fatalf("missing SSE retry directive: %s", rec1.Body.String())
	}
	frames1 := parseSSEFrames(rec1.Body.String())
	if len(frames1) != 4 {
		t.Fatalf("expected 3 events + 1 replay_complete = 4 frames, got %d: %+v", len(frames1), frames1)
	}
	if frames1[0].ID != "1" || frames1[1].ID != "2" || frames1[2].ID != "3" || frames1[3].Event != "replay_complete" {
		t.Fatalf("unexpected initial frames: %+v", frames1)
	}

	// 2) Reconnect with Last-Event-ID: 2 — must skip seq <= 2 and resume cleanly at seq 3
	rec2 := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/iv-sse/events/stream?follow=false", nil)
	req2.Header.Set("Last-Event-ID", "2")
	server.Handler().ServeHTTP(rec2, req2)

	if rec2.Code != http.StatusOK {
		t.Fatalf("resume status = %d, body = %s", rec2.Code, rec2.Body.String())
	}
	frames2 := parseSSEFrames(rec2.Body.String())
	if len(frames2) != 2 {
		t.Fatalf("expected 1 resumed event + 1 replay_complete = 2 frames, got %d: %+v", len(frames2), frames2)
	}
	if frames2[0].ID != "3" || frames2[0].Event != "interview_event" {
		t.Fatalf("expected resumed event id=3, got %+v", frames2[0])
	}
	var summary interview.SessionEventSummary
	if err := json.Unmarshal([]byte(frames2[0].Data), &summary); err != nil {
		t.Fatalf("decode resumed event: %v", err)
	}
	if summary.EventID != "ev-3" || summary.Sequence != 3 {
		t.Fatalf("unexpected resumed summary: %+v", summary)
	}
}

func TestInterviewEventsSSELiveTailAndCompletion(t *testing.T) {
	origPoll := ssePollInterval
	origHeartbeat := sseHeartbeatInterval
	ssePollInterval = 15 * time.Millisecond
	sseHeartbeatInterval = 30 * time.Millisecond
	defer func() {
		ssePollInterval = origPoll
		sseHeartbeatInterval = origHeartbeat
	}()

	now := time.Now().UTC()
	stub := &sseRecoveryStub{
		events: []interview.SessionEventSummary{
			{EventID: "ev-1", Sequence: 1, Type: "interview.started", CreatedAt: now},
		},
	}
	server := newTestServer(t, Config{ModelConfigured: true}, stub)

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/iv-sse/events/stream?follow=true", nil).WithContext(ctx)
	req.Header.Set("Last-Event-ID", "1")

	done := make(chan struct{})
	go func() {
		defer close(done)
		server.Handler().ServeHTTP(rec, req)
	}()

	// Append a live event + terminal event while stream is open
	time.Sleep(45 * time.Millisecond)
	stub.appendEvent(interview.SessionEventSummary{EventID: "ev-2", Sequence: 2, Type: "answer.recorded", CreatedAt: time.Now().UTC()})
	time.Sleep(30 * time.Millisecond)
	stub.appendEvent(interview.SessionEventSummary{EventID: "ev-3", Sequence: 3, Type: "interview.completed", CreatedAt: time.Now().UTC()})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for SSE stream to complete after terminal event")
	}

	raw := rec.Body.String()
	if !strings.Contains(raw, ": keepalive") {
		t.Fatalf("expected at least one keepalive heartbeat comment, got:\n%s", raw)
	}
	frames := parseSSEFrames(raw)
	var ids []string
	var sawComplete bool
	for _, f := range frames {
		if f.Event == "interview_event" {
			ids = append(ids, f.ID)
		}
		if f.Event == "stream_complete" {
			sawComplete = true
		}
	}
	if strings.Join(ids, ",") != "2,3" || !sawComplete {
		t.Fatalf("expected live ids [2,3] and stream_complete, got ids=%v complete=%v raw=\n%s", ids, sawComplete, raw)
	}
}

func TestInterviewEventsSSERejectsInvalidLastEventIDAndUnknownSession(t *testing.T) {
	stub := &sseRecoveryStub{}
	server := newTestServer(t, Config{ModelConfigured: true}, stub)

	badCursor := httptest.NewRecorder()
	req1 := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/iv-sse/events/stream", nil)
	req1.Header.Set("Last-Event-ID", "not-a-number")
	server.Handler().ServeHTTP(badCursor, req1)
	if badCursor.Code != http.StatusBadRequest {
		t.Fatalf("bad cursor status = %d, want 400", badCursor.Code)
	}

	notFound := httptest.NewRecorder()
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/interviews/missing-session/events/stream?follow=false", nil)
	server.Handler().ServeHTTP(notFound, req2)
	if notFound.Code != http.StatusNotFound {
		t.Fatalf("missing session status = %d, want 404", notFound.Code)
	}
}
