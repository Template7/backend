package t7Error

import (
	"errors"
	"fmt"
	"net/http"
)

type Code int
type Type int

type Error struct {
	Code    Code   `json:"code" example:"1024"`
	Message string `json:"message" example:"token unauthorized"`
	Detail  string `json:"detail" example:"empty token"`
	Type    Type   `json:"type" example:"32"`
	status  int
}

// Error includes the detail, so logs show the underlying cause. The detail is
// never sent to clients (see response.Error).
func (e Error) Error() string {
	if e.Detail == "" {
		return fmt.Sprintf("error code: %d, message: %s", e.Code, e.Message)
	}
	return fmt.Sprintf("error code: %d, message: %s, detail: %s", e.Code, e.Message, e.Detail)
}

func (e Error) WithDetail(d string) *Error {
	e.Detail = d
	return &e
}

// GetStatus returns the HTTP status; an error without one is a server error.
func (e Error) GetStatus() int {
	if e.status == 0 {
		return http.StatusInternalServerError
	}
	return e.status
}

func ToT7Error(err error) (*Error, bool) {
	var t7Err *Error
	if errors.As(err, &t7Err) {
		return t7Err, true
	}
	return nil, false
}
