package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"offerpilot/backend/internal/interview"
)

const (
	defaultSSEBatchLimit        = 200
	defaultSSERetryMS           = 3000
	defaultSSEPollInterval      = 500 * time.Millisecond
	defaultSSEReconcileInterval = 30 * time.Second
	defaultSSEHeartbeatInterval = 15 * time.Second
	defaultSSEMaxStreamDuration = 5 * time.Minute
)

// sseStreamOptions allows tests and benchmarks to tune intervals while keeping
// production defaults conservative.
var (
	ssePollInterval      = defaultSSEPollInterval
	sseReconcileInterval = defaultSSEReconcileInterval
	sseHeartbeatInterval = defaultSSEHeartbeatInterval
	sseMaxStreamDuration = defaultSSEMaxStreamDuration
)

type interviewEventSubscriber interface {
	SubscribeEvents(interviewID string) (<-chan interview.SessionEventSummary, func())
}

// handleInterviewEventsSSE streams sanitized interview ledger events over
// Server-Sent Events (text/event-stream) with Last-Event-ID resumable replay
// and Pull-Push hybrid live delivery.
//
// Architecture trade-off (Pull-Push Hybrid):
//   - Subscribes to the in-process EventBroker BEFORE historical SQLite replay
//     so events committed during catch-up cannot fall through a race gap.
//   - Replays persisted events with sequence > Last-Event-ID from SQLite.
//   - In live tail mode, wakes up instantaneously via EventBroker channel
//     (< 5ms push latency, zero idle SQLite reads) with low-frequency ledger
//     reconciliation as a safety net, or falls back cleanly to polling when no
//     broker is available.
func (s *Server) handleInterviewEventsSSE(response http.ResponseWriter, request *http.Request) {
	recovery, ok := s.interview.(interviewRecoveryService)
	if !ok {
		writeAPIError(response, http.StatusServiceUnavailable, string(interview.CodeUnavailable), "Interview event streaming is not configured", true, "")
		return
	}

	interviewID := strings.TrimSpace(request.PathValue("interviewId"))
	if interviewID == "" {
		writeAPIError(response, http.StatusBadRequest, string(interview.CodeValidation), "interviewId is required", false, "interviewId")
		return
	}

	cursor, err := parseSSECursor(request)
	if err != nil {
		writeAPIError(response, http.StatusBadRequest, string(interview.CodeValidation), err.Error(), false, "Last-Event-ID")
		return
	}

	follow := parseFollowQuery(request)

	// Subscribe before reading SQLite so no event committed during replay is lost.
	var (
		liveCh       <-chan interview.SessionEventSummary
		unsubscribe  func()
		deliveryMode = "poll_fallback"
	)
	if follow {
		if subscriber, ok := s.interview.(interviewEventSubscriber); ok {
			ch, unsub := subscriber.SubscribeEvents(interviewID)
			if ch != nil && unsub != nil {
				liveCh = ch
				unsubscribe = unsub
				deliveryMode = "push_hybrid"
				defer unsubscribe()
			}
		}
	}

	// Validate session & fetch first replay page before switching headers to
	// text/event-stream so 404/400/503 errors remain structured JSON.
	firstPage, err := recovery.SessionEvents(request.Context(), interviewID, cursor, defaultSSEBatchLimit)
	if err != nil {
		writeInterviewError(response, err)
		return
	}

	stream := newSSEWriter(response)
	stream.start()
	stream.retry(defaultSSERetryMS)

	replayed := 0
	emitEvent := func(event interview.SessionEventSummary) bool {
		if event.Sequence <= cursor {
			return false
		}
		stream.sendEvent(strconv.FormatInt(event.Sequence, 10), "interview_event", event)
		cursor = event.Sequence
		return isTerminalLedgerEvent(event.Type)
	}
	emitPage := func(page interview.SessionEventPage) bool {
		reachedTerminal := false
		for _, event := range page.Events {
			if event.Sequence <= cursor {
				continue
			}
			if emitEvent(event) {
				reachedTerminal = true
			}
			replayed++
		}
		if page.NextSequence > cursor {
			cursor = page.NextSequence
		}
		return reachedTerminal
	}

	terminal := emitPage(firstPage)

	// Drain remaining historical pages if the session has more than one batch.
	for len(firstPage.Events) == defaultSSEBatchLimit && request.Context().Err() == nil {
		nextPage, pageErr := recovery.SessionEvents(request.Context(), interviewID, cursor, defaultSSEBatchLimit)
		if pageErr != nil {
			stream.sendEvent("", "error", map[string]any{
				"code":      "stream_unavailable",
				"message":   "Failed to replay interview events",
				"retryable": true,
			})
			return
		}
		if len(nextPage.Events) == 0 {
			break
		}
		if emitPage(nextPage) {
			terminal = true
		}
		firstPage = nextPage
	}

	stream.sendEvent(strconv.FormatInt(cursor, 10), "replay_complete", map[string]any{
		"interviewId":  interviewID,
		"lastSequence": cursor,
		"replayed":     replayed,
		"following":    follow && !terminal,
		"deliveryMode": deliveryMode,
	})

	if !follow || terminal {
		return
	}

	streamCtx, cancel := context.WithTimeout(request.Context(), sseMaxStreamDuration)
	defer cancel()

	heartbeatTicker := time.NewTicker(sseHeartbeatInterval)
	defer heartbeatTicker.Stop()

	// Pull-Push Hybrid mode: event-driven wakeup via EventBroker with rare
	// background reconciliation (zero idle SQLite reads during normal operation).
	if liveCh != nil {
		reconcileTicker := time.NewTicker(sseReconcileInterval)
		defer reconcileTicker.Stop()

		for {
			select {
			case <-streamCtx.Done():
				return
			case <-heartbeatTicker.C:
				stream.comment("keepalive")
			case event, open := <-liveCh:
				if !open {
					return
				}
				// If a sequence gap occurred (e.g. slow consumer dropped a frame),
				// catch up cleanly from SQLite before emitting the new event.
				if event.Sequence > cursor+1 {
					page, catchErr := recovery.SessionEvents(streamCtx, interviewID, cursor, defaultSSEBatchLimit)
					if catchErr == nil && emitPage(page) {
						stream.sendEvent(strconv.FormatInt(cursor, 10), "stream_complete", map[string]any{
							"interviewId":  interviewID,
							"lastSequence": cursor,
						})
						return
					}
				}
				if emitEvent(event) {
					stream.sendEvent(strconv.FormatInt(cursor, 10), "stream_complete", map[string]any{
						"interviewId":  interviewID,
						"lastSequence": cursor,
					})
					return
				}
			case <-reconcileTicker.C:
				page, pollErr := recovery.SessionEvents(streamCtx, interviewID, cursor, defaultSSEBatchLimit)
				if pollErr != nil {
					if streamCtx.Err() != nil {
						return
					}
					continue
				}
				if emitPage(page) {
					stream.sendEvent(strconv.FormatInt(cursor, 10), "stream_complete", map[string]any{
						"interviewId":  interviewID,
						"lastSequence": cursor,
					})
					return
				}
			}
		}
	}

	// Fallback pure polling mode (when underlying store has no in-process broker).
	pollTicker := time.NewTicker(ssePollInterval)
	defer pollTicker.Stop()

	for {
		select {
		case <-streamCtx.Done():
			return
		case <-heartbeatTicker.C:
			stream.comment("keepalive")
		case <-pollTicker.C:
			page, pollErr := recovery.SessionEvents(streamCtx, interviewID, cursor, defaultSSEBatchLimit)
			if pollErr != nil {
				if streamCtx.Err() != nil {
					return
				}
				stream.sendEvent("", "error", map[string]any{
					"code":      "stream_unavailable",
					"message":   "Temporary error polling interview events",
					"retryable": true,
				})
				return
			}
			if emitPage(page) {
				stream.sendEvent(strconv.FormatInt(cursor, 10), "stream_complete", map[string]any{
					"interviewId":  interviewID,
					"lastSequence": cursor,
				})
				return
			}
		}
	}
}

func parseSSECursor(request *http.Request) (int64, error) {
	if raw := strings.TrimSpace(request.Header.Get("Last-Event-ID")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			return 0, &queryValueError{key: "Last-Event-ID"}
		}
		return parsed, nil
	}
	return parseNonNegativeQuery(request, "after", 0)
}

func parseFollowQuery(request *http.Request) bool {
	raw := strings.TrimSpace(request.URL.Query().Get("follow"))
	if raw == "" {
		return true
	}
	parsed, err := strconv.ParseBool(raw)
	if err != nil {
		return true
	}
	return parsed
}

func isTerminalLedgerEvent(eventType string) bool {
	switch strings.ToLower(strings.TrimSpace(eventType)) {
	case "interview.completed", "session.completed", "report.generated":
		return true
	default:
		return false
	}
}
