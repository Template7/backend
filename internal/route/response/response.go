// Package response writes the JSON envelope shared by every endpoint and is
// the one place request errors are logged.
package response

import (
	"errors"
	"net/http"

	"github.com/Template7/backend/api/types"
	"github.com/Template7/backend/internal/t7Error"
	"github.com/Template7/common/logger"
	"github.com/gin-gonic/gin"
)

// HeaderRequestId carries the server-generated request id on every response.
const HeaderRequestId = "X-Request-Id"

// ctxKeyRequestId holds the request id on the gin context.
const ctxKeyRequestId = "requestId"

// SetRequestId assigns id to the request: it goes in the response header and
// in every response body.
func SetRequestId(c *gin.Context, id string) {
	c.Set(ctxKeyRequestId, id)
	c.Header(HeaderRequestId, id)
}

// RequestId returns the id assigned to the current request.
func RequestId(c *gin.Context) string {
	return c.GetString(ctxKeyRequestId)
}

// Ok returns the success envelope; embed it in endpoint-specific response types.
func Ok(c *gin.Context) types.HttpRespBase {
	return types.HttpRespBase{
		RequestId: RequestId(c),
		Code:      types.HttpRespCodeOk,
		Message:   types.HttpRespMsgOk,
	}
}

// JSON writes a 200 response with the given body.
func JSON(c *gin.Context, body interface{}) {
	c.JSON(http.StatusOK, body)
}

// Error aborts the request with the status and code of err. Errors that are not
// *t7Error.Error become 500 Unknown. The error, including its detail, is logged
// here, once: 5xx as Error, 4xx as Info. The detail is never sent to the client.
func Error(c *gin.Context, err error) {
	t7Err, ok := t7Error.ToT7Error(err)
	if !ok {
		t7Err = t7Error.Unknown
	}
	status := t7Err.GetStatus()

	log := logger.GetLogger().WithContext(c).
		WithService("http").
		With("method", c.Request.Method).
		With("path", c.FullPath()).
		With("status", status).
		With("code", t7Err.Code).
		WithError(err)
	if status >= http.StatusInternalServerError {
		log.Error("request failed")
	} else {
		log.Info("request rejected")
	}

	c.AbortWithStatusJSON(status, types.HttpRespBase{
		RequestId: RequestId(c),
		Code:      int(t7Err.Code),
		Message:   t7Err.Message,
	})
}

// BadRequest aborts with InvalidBody; detail is logged but not returned.
func BadRequest(c *gin.Context, detail string) {
	Error(c, t7Error.InvalidBody.WithDetail(detail))
}

// BindError aborts for a failed request bind: 413 if the body was over the size
// limit, otherwise 400 InvalidBody.
func BindError(c *gin.Context, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		Error(c, t7Error.PayloadTooLarge)
		return
	}
	BadRequest(c, err.Error())
}
