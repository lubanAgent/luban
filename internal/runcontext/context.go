// Package runcontext shares cancellation between SDK calls and built-in tools.
package runcontext

import (
	"context"
	"fmt"

	"github.com/gin-gonic/gin"
)

const taskContextGinKey = "__luban_task_context_v1"

// BindContext supplies cancellation for a non-HTTP task without fabricating an
// HTTP request. HTTP Runs use their real Request.Context instead.
func BindContext(ctx *gin.Context, parent context.Context) error {
	if ctx == nil || parent == nil {
		return fmt.Errorf("luban: task Gin context and standard context must not be nil")
	}
	ctx.Set(taskContextGinKey, parent)
	return nil
}

// Context returns the request/task cancellation context of a Gin invocation.
func Context(ctx *gin.Context) context.Context {
	if ctx != nil {
		if ctx.Request != nil {
			return ctx.Request.Context()
		}
		if value, ok := ctx.Get(taskContextGinKey); ok {
			if parent, ok := value.(context.Context); ok {
				return parent
			}
		}
	}
	return context.Background()
}
