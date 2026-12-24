package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"offerpilot/backend/internal/assessment"
)

func (s *Server) handleAssessmentTopics(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	topics, err := s.assessment.Topics(request.Context())
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, map[string]any{"topics": topics})
}

func (s *Server) handleAssessmentToday(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	result, err := s.assessment.Today(request.Context(), assessment.TodayRequest{
		ClientSessionID: strings.TrimSpace(request.URL.Query().Get("clientSessionId")),
		Date:            strings.TrimSpace(request.URL.Query().Get("date")),
		TopicID:         strings.TrimSpace(request.URL.Query().Get("topicId")),
	})
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentInsights(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	result, err := s.assessment.Insights(request.Context(), strings.TrimSpace(request.URL.Query().Get("clientSessionId")))
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentAutomation(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	result, err := s.assessment.Automation(
		request.Context(),
		strings.TrimSpace(request.URL.Query().Get("clientSessionId")),
		strings.TrimSpace(request.URL.Query().Get("date")),
	)
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentSchedule(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	var input assessment.ConfigureScheduleRequest
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		writeReadError(response, err)
		return
	}
	result, err := s.assessment.ConfigureSchedule(request.Context(), input)
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentScheduleRun(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	var input struct {
		ClientSessionID string `json:"clientSessionId"`
		Date            string `json:"date"`
	}
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		writeReadError(response, err)
		return
	}
	result, err := s.assessment.RunDailyNow(request.Context(), input.ClientSessionID, input.Date)
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentNotificationAck(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	var input struct {
		ClientSessionID string `json:"clientSessionId"`
	}
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		writeReadError(response, err)
		return
	}
	result, err := s.assessment.AcknowledgeNotification(request.Context(), input.ClientSessionID, request.PathValue("notificationId"))
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentCreate(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil || !s.config.ModelConfigured {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment model is not configured", true, "")
		return
	}
	var input assessment.StartRequest
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		return
	}
	result, err := s.assessment.Start(request.Context(), input)
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusCreated, result)
}

func (s *Server) handleAssessmentAnswer(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil || !s.config.ModelConfigured {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment model is not configured", true, "")
		return
	}
	var input struct {
		QuestionID     string `json:"questionId"`
		ClientAnswerID string `json:"clientAnswerId"`
		Answer         struct {
			Text string `json:"text"`
		} `json:"answer"`
	}
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		return
	}
	result, err := s.assessment.Answer(request.Context(), assessment.AnswerRequest{
		AssessmentID: request.PathValue("assessmentId"), QuestionID: input.QuestionID,
		ClientAnswerID: input.ClientAnswerID, Answer: input.Answer.Text,
	})
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentSnapshot(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment is not configured", true, "")
		return
	}
	result, err := s.assessment.Snapshot(request.Context(), request.PathValue("assessmentId"))
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func (s *Server) handleAssessmentReview(response http.ResponseWriter, request *http.Request) {
	if s.assessment == nil || !s.config.ModelConfigured {
		writeAPIError(response, http.StatusServiceUnavailable, string(assessment.CodeUnavailable), "Knowledge assessment model is not configured", true, "")
		return
	}
	var input struct {
		ClientReviewID string `json:"clientReviewId"`
		Answer         struct {
			Text string `json:"text"`
		} `json:"answer"`
	}
	if err := readJSON(response, request, s.config.MaxJSONBodyBytes, &input); err != nil {
		return
	}
	result, err := s.assessment.Review(request.Context(), assessment.ReviewRequest{
		AssessmentID: request.PathValue("assessmentId"), QuestionID: request.PathValue("questionId"),
		ClientReviewID: input.ClientReviewID, Answer: input.Answer.Text,
	})
	if err != nil {
		writeAssessmentError(response, err)
		return
	}
	writeJSON(response, http.StatusOK, result)
}

func writeAssessmentError(response http.ResponseWriter, err error) {
	var domainError *assessment.DomainError
	if !errors.As(err, &domainError) {
		writeAPIError(response, http.StatusInternalServerError, string(assessment.CodeInternal), "Knowledge assessment failed", true, "")
		return
	}
	status := http.StatusInternalServerError
	retryable := false
	switch domainError.Code {
	case assessment.CodeValidation:
		status = http.StatusBadRequest
	case assessment.CodeNotFound:
		status = http.StatusNotFound
	case assessment.CodeConflict:
		status = http.StatusConflict
	case assessment.CodeGrounding:
		status = http.StatusUnprocessableEntity
	case assessment.CodeUnavailable:
		status = http.StatusServiceUnavailable
		retryable = true
	case assessment.CodeInternal:
		retryable = true
	}
	writeAPIError(response, status, string(domainError.Code), domainError.Message, retryable, domainError.Field)
}
