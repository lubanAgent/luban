package luban

import (
	"reflect"

	"github.com/gin-gonic/gin"
)

// FlowEvent describes a value at an execution boundary, before system or tool
// messages are added. Value is borrowed; observers must copy before retaining.
type FlowEvent struct {
	FlowIndex     int
	SpanID, State string
	HasValue      bool
	Value         any
	HasSharedData bool
}

// RunOptions are scoped to one invocation, including concurrent calls sharing
// the same Runtime. A projected flow keeps its original SDK indices.
type RunOptions struct {
	FlowOffset    int
	SkipArtifacts bool
	Initialize    func(*gin.Context) error
	Observe       func(*gin.Context, FlowEvent) error
	Function      func(*gin.Context, int, string, any, reflect.Type, func() (any, error)) (any, error)
}

// RunObserved executes a compiled flow with optional synchronous boundary hooks.
func (rt *Runtime) RunObserved(c *gin.Context, key string, input any, opts RunOptions) (any, error) {
	return rt.runFrom(c, key, "", false, input, opts)
}

func (opts RunOptions) report(ctx *gin.Context, index int, spanID, state string, v nodeValue) error {
	event := FlowEvent{FlowIndex: index, SpanID: spanID, State: state, Value: v.Value, HasValue: v.HasValue}
	if data := dataFromGin(ctx); data != nil {
		data.mu.RLock()
		event.HasSharedData = len(data.values) > 0
		data.mu.RUnlock()
	}
	return opts.Observe(ctx, event)
}
