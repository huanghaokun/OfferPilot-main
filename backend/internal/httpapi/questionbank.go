package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"offerpilot/backend/internal/questionbank"
)

func (s *Server) handleQuestionBankSync(response http.ResponseWriter, request *http.Request) {
	if s.questionBank == nil {
		writeAPIError(response, http.StatusServiceUnavailable, "question_bank_sync_unavailable", "Question bank synchronization is not configured", false, "")
		return
	}
	var input questionbank.SyncRequest
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		writeReadError(response, err)
		return
	}
	for index := range input.SourceIDs {
		input.SourceIDs[index] = strings.TrimSpace(input.SourceIDs[index])
	}
	status, err := s.questionBank.Start(input, "api")
	switch {
	case err == nil:
		writeJSON(response, http.StatusAccepted, status)
	case errors.Is(err, questionbank.ErrSyncRunning):
		writeAPIError(response, http.StatusConflict, "question_bank_sync_running", "A question bank synchronization is already running", true, "")
	case errors.Is(err, questionbank.ErrNoSources):
		writeAPIError(response, http.StatusUnprocessableEntity, "question_bank_sources_missing", "No enabled question source matched the request", false, "sourceIds")
	default:
		writeAPIError(response, http.StatusBadRequest, "question_bank_sync_invalid", err.Error(), false, "sourceIds")
	}
}

func (s *Server) handleQuestionBankStatus(response http.ResponseWriter, _ *http.Request) {
	if s.questionBank == nil {
		writeAPIError(response, http.StatusServiceUnavailable, "question_bank_sync_unavailable", "Question bank synchronization is not configured", false, "")
		return
	}
	writeJSON(response, http.StatusOK, s.questionBank.Status())
}
