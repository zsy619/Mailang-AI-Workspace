// Package apperr defines the transport-agnostic error type used by services.
package apperr

import (
	"errors"
	"fmt"
	"net/http"
)

type Error struct {
	Status  int
	Code    int
	Message string
}

func (e *Error) Error() string { return e.Message }

func New(status, code int, message string) *Error {
	return &Error{Status: status, Code: code, Message: message}
}

func BadRequest(message string) *Error {
	return New(http.StatusBadRequest, 40001, message)
}

func Unauthorized(message string) *Error {
	return New(http.StatusUnauthorized, 40101, message)
}

func Forbidden(message string) *Error {
	return New(http.StatusForbidden, 40301, message)
}

func NotFound(message string) *Error {
	return New(http.StatusNotFound, 40401, message)
}

func Conflict(message string) *Error {
	return New(http.StatusConflict, 40901, message)
}

func Internal(message string) *Error {
	return New(http.StatusInternalServerError, 50001, message)
}

// Wrap converts an arbitrary error into an *Error, defaulting to 500.
func Wrap(err error, fallbackMessage string) *Error {
	if err == nil {
		return nil
	}
	var appErr *Error
	if errors.As(err, &appErr) {
		return appErr
	}
	if fallbackMessage == "" {
		fallbackMessage = err.Error()
	}
	return New(http.StatusInternalServerError, 50001, fmt.Sprintf("%s: %v", fallbackMessage, err))
}
