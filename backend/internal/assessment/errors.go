package assessment

import (
	"errors"
	"fmt"
)

type ErrorCode string

const (
	CodeValidation  ErrorCode = "assessment_validation"
	CodeNotFound    ErrorCode = "assessment_not_found"
	CodeConflict    ErrorCode = "assessment_conflict"
	CodeGrounding   ErrorCode = "grounding_failed"
	CodeUnavailable ErrorCode = "assessment_unavailable"
	CodeInternal    ErrorCode = "assessment_internal"
)

var (
	ErrNotFound = errors.New("assessment store: not found")
	ErrConflict = errors.New("assessment store: conflict")
)

type DomainError struct {
	Code    ErrorCode `json:"code"`
	Message string    `json:"message"`
	Field   string    `json:"field,omitempty"`
	Cause   error     `json:"-"`
}

func (e *DomainError) Error() string {
	if e.Field != "" {
		return fmt.Sprintf("%s: %s (%s)", e.Code, e.Message, e.Field)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

func (e *DomainError) Unwrap() error { return e.Cause }

func validation(field, message string) error {
	return &DomainError{Code: CodeValidation, Field: field, Message: message}
}

func conflict(message string, cause error) error {
	return &DomainError{Code: CodeConflict, Message: message, Cause: cause}
}

func unavailable(message string, cause error) error {
	return &DomainError{Code: CodeUnavailable, Message: message, Cause: cause}
}
