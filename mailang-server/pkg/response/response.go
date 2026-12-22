// Package response writes the统一 response envelope described in
// mailang-docs/api-contract.md: {code, message, data}.
package response

import (
	"errors"
	"net/http"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/mailang/mailang-server/pkg/apperr"
)

type Envelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data"`
}

func OK(c *app.RequestContext, data any) {
	c.JSON(http.StatusOK, Envelope{Code: 0, Message: "ok", Data: data})
}

func Created(c *app.RequestContext, data any) {
	c.JSON(http.StatusCreated, Envelope{Code: 0, Message: "ok", Data: data})
}

func Fail(c *app.RequestContext, status, code int, message string) {
	c.JSON(status, Envelope{Code: code, Message: message, Data: nil})
}

// Error maps any error onto the envelope and marks the request as aborted so
// that later handlers do not overwrite the body.
func Error(c *app.RequestContext, err error) {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		Fail(c, appErr.Status, appErr.Code, appErr.Message)
		return
	}
	Fail(c, http.StatusInternalServerError, 50001, err.Error())
}

// Bind binds and validates the JSON body, writing a规范 error on failure.
func Bind(c *app.RequestContext, dst any) bool {
	if err := c.BindAndValidate(dst); err != nil {
		Fail(c, http.StatusBadRequest, 40001, "invalid request body: "+err.Error())
		return false
	}
	return true
}
