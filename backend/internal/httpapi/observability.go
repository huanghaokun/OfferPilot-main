package httpapi

import (
	"net/http"
	"strconv"
)

func (s *Server) handleObservabilityTraces(response http.ResponseWriter, request *http.Request) {
	limit := 100
	if raw := request.URL.Query().Get("limit"); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil && parsed > 0 && parsed <= 512 {
			limit = parsed
		}
	}
	traceID := request.URL.Query().Get("traceId")
	spans := s.observability.Snapshot(limit, traceID)
	writeJSON(response, http.StatusOK, map[string]any{
		"service": s.observability.ServiceName(),
		"count":   len(spans),
		"spans":   spans,
	})
}
