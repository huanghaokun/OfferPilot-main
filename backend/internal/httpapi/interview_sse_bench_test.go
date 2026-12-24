package httpapi

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"offerpilot/backend/internal/interview"
)

// countingRecoveryStub wraps sseRecoveryStub to count every SessionEvents DB read.
type countingRecoveryStub struct {
	sseRecoveryStub
	reads atomic.Int64
}

func (s *countingRecoveryStub) SessionEvents(ctx context.Context, interviewID string, after int64, limit int) (interview.SessionEventPage, error) {
	s.reads.Add(1)
	return s.sseRecoveryStub.SessionEvents(ctx, interviewID, after, limit)
}

// pushHybridStub adds an EventBroker on top of countingRecoveryStub to model
// Pull-Push hybrid SSE delivery while sharing the exact same event ledger.
type pushHybridStub struct {
	countingRecoveryStub
	broker *interview.EventBroker
}

func (s *pushHybridStub) SubscribeEvents(interviewID string) (<-chan interview.SessionEventSummary, func()) {
	return s.broker.Subscribe(interviewID)
}

func (s *pushHybridStub) appendAndPublish(ev interview.SessionEventSummary) {
	s.appendEvent(ev)
	s.broker.Publish("iv-sse", ev)
}

func percentileDuration(samples []time.Duration, p float64) time.Duration {
	if len(samples) == 0 {
		return 0
	}
	ordered := append([]time.Duration(nil), samples...)
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	idx := int(float64(len(ordered)-1) * (p / 100.0))
	if idx < 0 {
		idx = 0
	}
	if idx >= len(ordered) {
		idx = len(ordered) - 1
	}
	return ordered[idx]
}

// TestSSETradeoffComparisonPollingVsPullPushHybrid runs a real HTTP loopback
// comparison between:
//   - Approach A: 500ms Polling SSE (no EventBroker)
//   - Approach B: Pull-Push Hybrid SSE (SQLite replay + EventBroker wakeup)
// and prints exact delivery latency (P50/P95) and idle DB-read query counts.
func TestSSETradeoffComparisonPollingVsPullPushHybrid(t *testing.T) {
	origPoll := ssePollInterval
	origReconcile := sseReconcileInterval
	origHeartbeat := sseHeartbeatInterval
	ssePollInterval = 500 * time.Millisecond
	sseReconcileInterval = 30 * time.Second
	sseHeartbeatInterval = 15 * time.Second
	defer func() {
		ssePollInterval = origPoll
		sseReconcileInterval = origReconcile
		sseHeartbeatInterval = origHeartbeat
	}()

	now := time.Now().UTC()

	// --- 1. End-to-end delivery latency comparison ---
	measureDeliveryLatency := func(useBroker bool, eventsCount int) ([]time.Duration, int64) {
		var (
			srv          *httptest.Server
			emit         func(seq int64)
			getReadCount func() int64
		)
		if useBroker {
			stub := &pushHybridStub{
				countingRecoveryStub: countingRecoveryStub{
					sseRecoveryStub: sseRecoveryStub{
						events: []interview.SessionEventSummary{
							{EventID: "ev-1", Sequence: 1, Type: "interview.started", CreatedAt: now},
						},
					},
				},
				broker: interview.NewEventBroker(),
			}
			api := newTestServer(t, Config{ModelConfigured: true}, stub)
			srv = httptest.NewServer(api.Handler())
			emit = func(seq int64) {
				stub.appendAndPublish(interview.SessionEventSummary{
					EventID: fmt.Sprintf("ev-%d", seq), Sequence: seq, Type: "answer.recorded", CreatedAt: time.Now().UTC(),
				})
			}
			getReadCount = func() int64 { return stub.reads.Load() }
		} else {
			stub := &countingRecoveryStub{
				sseRecoveryStub: sseRecoveryStub{
					events: []interview.SessionEventSummary{
						{EventID: "ev-1", Sequence: 1, Type: "interview.started", CreatedAt: now},
					},
				},
			}
			api := newTestServer(t, Config{ModelConfigured: true}, stub)
			srv = httptest.NewServer(api.Handler())
			emit = func(seq int64) {
				stub.appendEvent(interview.SessionEventSummary{
					EventID: fmt.Sprintf("ev-%d", seq), Sequence: seq, Type: "answer.recorded", CreatedAt: time.Now().UTC(),
				})
			}
			getReadCount = func() int64 { return stub.reads.Load() }
		}
		defer srv.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/interviews/iv-sse/events/stream?follow=true", nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Last-Event-ID", "1")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()

		scanner := bufio.NewScanner(resp.Body)
		// Wait until replay_complete is received
		for scanner.Scan() {
			if strings.Contains(scanner.Text(), "event: replay_complete") {
				break
			}
		}

		latencies := make([]time.Duration, 0, eventsCount)
		for i := 0; i < eventsCount; i++ {
			seq := int64(2 + i)
			if !useBroker {
				// Stagger emission relative to the 500ms ticker to reflect realistic arrival phase.
				time.Sleep(time.Duration(30+(i*73)%320) * time.Millisecond)
			} else {
				time.Sleep(5 * time.Millisecond)
			}
			sentAt := time.Now()
			emit(seq)

			targetID := fmt.Sprintf("id: %d", seq)
			for scanner.Scan() {
				if scanner.Text() == targetID {
					latencies = append(latencies, time.Since(sentAt))
					break
				}
			}
		}
		cancel()
		return latencies, getReadCount()
	}

	pollLatencies, pollReads := measureDeliveryLatency(false, 5)
	hybridLatencies, hybridReads := measureDeliveryLatency(true, 10)

	if len(pollLatencies) != 5 || len(hybridLatencies) != 10 {
		t.Fatalf("incomplete samples: poll=%d hybrid=%d", len(pollLatencies), len(hybridLatencies))
	}

	pollP50 := percentileDuration(pollLatencies, 50)
	pollP95 := percentileDuration(pollLatencies, 95)
	hybridP50 := percentileDuration(hybridLatencies, 50)
	hybridP95 := percentileDuration(hybridLatencies, 95)

	// --- 2. Idle DB read pressure under 20 concurrent SSE connections for 1.1s ---
	measureIdleDBReads := func(useBroker bool) int64 {
		var (
			srv      *httptest.Server
			readLoad func() int64
		)
		if useBroker {
			stub := &pushHybridStub{
				countingRecoveryStub: countingRecoveryStub{
					sseRecoveryStub: sseRecoveryStub{
						events: []interview.SessionEventSummary{{EventID: "ev-1", Sequence: 1, Type: "interview.started", CreatedAt: now}},
					},
				},
				broker: interview.NewEventBroker(),
			}
			api := newTestServer(t, Config{ModelConfigured: true}, stub)
			srv = httptest.NewServer(api.Handler())
			readLoad = func() int64 { return stub.reads.Load() }
		} else {
			stub := &countingRecoveryStub{
				sseRecoveryStub: sseRecoveryStub{
					events: []interview.SessionEventSummary{{EventID: "ev-1", Sequence: 1, Type: "interview.started", CreatedAt: now}},
				},
			}
			api := newTestServer(t, Config{ModelConfigured: true}, stub)
			srv = httptest.NewServer(api.Handler())
			readLoad = func() int64 { return stub.reads.Load() }
		}
		defer srv.Close()

		const conns = 20
		ctx, cancel := context.WithTimeout(context.Background(), 1100*time.Millisecond)
		defer cancel()

		var wg sync.WaitGroup
		for i := 0; i < conns; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, _ := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+"/api/v1/interviews/iv-sse/events/stream?follow=true", nil)
				req.Header.Set("Last-Event-ID", "1")
				resp, err := srv.Client().Do(req)
				if err != nil {
					return
				}
				defer resp.Body.Close()
				sc := bufio.NewScanner(resp.Body)
				for sc.Scan() {
				}
			}()
		}
		wg.Wait()
		// Subtract the 20 initial handshake/replay reads to isolate idle tail DB reads.
		return readLoad() - conns
	}

	pollIdleReads := measureIdleDBReads(false)
	hybridIdleReads := measureIdleDBReads(true)

	t.Logf("SSE Delivery Latency -> Polling(500ms): P50=%v P95=%v (reads=%d) | Pull-Push Hybrid: P50=%v P95=%v (reads=%d)",
		pollP50.Round(time.Microsecond), pollP95.Round(time.Microsecond), pollReads,
		hybridP50.Round(time.Microsecond), hybridP95.Round(time.Microsecond), hybridReads,
	)
	t.Logf("Idle SQLite Reads (20 concurrent SSE connections, 1.1s) -> Polling(500ms): %d | Pull-Push Hybrid: %d",
		pollIdleReads, hybridIdleReads,
	)

	if hybridP95 >= 50*time.Millisecond {
		t.Fatalf("expected Pull-Push Hybrid P95 < 50ms, got %v", hybridP95)
	}
	if hybridIdleReads != 0 {
		t.Fatalf("expected 0 idle DB reads in Pull-Push Hybrid mode, got %d", hybridIdleReads)
	}
	if pollIdleReads <= 0 {
		t.Fatalf("expected polling mode to perform idle DB reads, got %d", pollIdleReads)
	}
}

// TestSQLiteStoreSSEPullPushHybridEndToEnd verifies the real SQLiteStore +
// EventBroker integration: live instant push + Last-Event-ID resume from disk.
func TestSQLiteStoreSSEPullPushHybridEndToEnd(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "sse-hybrid.db")
	store, err := interview.OpenSQLiteStore(dbPath)
	if err != nil {
		t.Fatalf("open sqlite store: %v", err)
	}
	defer store.Close()

	ctx := context.Background()
	session := interview.InterviewSession{
		ID:        "iv-real-sqlite",
		State:     interview.StateAwaitingAnswer,
		StartedAt: time.Now().UTC(),
	}
	if err := store.Create(ctx, session); err != nil {
		t.Fatalf("create session: %v", err)
	}
	if _, _, err := store.AppendSessionEvent(ctx, interview.SessionEventSpec{
		EventID:   "ev-init",
		SessionID: session.ID,
		Type:      "interview.started",
		Payload:   []byte(`{"step":"init"}`),
	}); err != nil {
		t.Fatalf("append init event: %v", err)
	}

	svc := interview.NewService(interview.Dependencies{Store: store})
	api := newTestServer(t, Config{ModelConfigured: true}, svc)
	srv := httptest.NewServer(api.Handler())
	defer srv.Close()

	streamCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	req, _ := http.NewRequestWithContext(streamCtx, http.MethodGet, srv.URL+"/api/v1/interviews/iv-real-sqlite/events/stream?follow=true", nil)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer resp.Body.Close()

	scanner := bufio.NewScanner(resp.Body)
	var sawPushHybrid bool
	for scanner.Scan() {
		line := scanner.Text()
		if strings.Contains(line, `"deliveryMode":"push_hybrid"`) {
			sawPushHybrid = true
			break
		}
	}
	if !sawPushHybrid {
		t.Fatal("expected SQLiteStore-backed stream to negotiate deliveryMode=push_hybrid")
	}

	started := time.Now()
	if _, _, err := store.AppendSessionEvent(ctx, interview.SessionEventSpec{
		EventID:   "ev-live",
		SessionID: session.ID,
		Type:      "interview.completed",
		Payload:   []byte(`{"step":"done"}`),
	}); err != nil {
		t.Fatalf("append live event: %v", err)
	}

	var gotID2 bool
	for scanner.Scan() {
		if scanner.Text() == "id: 2" {
			gotID2 = true
			t.Logf("Real SQLite AppendSessionEvent -> SSE client received id: 2 in %v", time.Since(started).Round(time.Microsecond))
			break
		}
	}
	if !gotID2 {
		t.Fatal("did not receive live pushed event id: 2 from SQLiteStore EventBroker")
	}
}
