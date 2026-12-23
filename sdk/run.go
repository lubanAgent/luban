package luban

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/logging"
	"github.com/lubanAgent/luban/internal/runworkspace"
	internaleino "github.com/lubanAgent/luban/sdk/internal/eino"
	"github.com/lubanAgent/luban/sdk/internal/executor"
	internaltrace "github.com/lubanAgent/luban/sdk/internal/trace"
)

var errStopCurrentFlow = errors.New("luban: stop current flow")

type nodeValue = internaleino.NodeValue

type runState struct {
	active   atomic.Bool
	stopped  atomic.Bool
	stopNode nodeValue
}

// Only the currently executing flow function receives an active permission.
// Gin copies may retain this pointer, so clearing the original Gin key alone
// would not revoke a previous function's ability to stop later steps.
type stopPermission struct {
	state  *runState
	active atomic.Bool
}

// Stop requests that the current flow ends after the calling business function
// returns. The function must return normally; an error or cancellation wins.
// Calling Stop from a Tool is an execution error, not a successful flow stop.
// Outside an active Run, Stop does nothing.
func Stop(ctx *gin.Context) {
	if ctx == nil {
		return
	}
	if err := internaleino.RejectToolStop(ctx); err != nil {
		panic(err)
	}
	value, exists := ctx.Get(runStateGinKey)
	if !exists {
		return
	}
	state, ok := value.(*runState)
	if !ok || state == nil || !state.active.Load() {
		return
	}
	value, _ = ctx.Get(stopPermissionGinKey)
	permission, _ := value.(*stopPermission)
	if permission == nil || permission.state != state || !permission.active.Load() {
		panic(fmt.Errorf("luban: Stop is only allowed inside the current flow business function"))
	}
	state.stopped.Store(true)
}

const runStateGinKey = "__luban_runtime_state_v1"
const stopPermissionGinKey = "__luban_stop_permission_v1"

// Run executes the Agent identified by appKey. The initial input is passed to
// the first flow node; later nodes receive the preceding node's business
// output.
func (rt *Runtime) Run(ctx *gin.Context, appKey string, input any) (result any, resultErr error) {
	return rt.runFrom(ctx, appKey, "", false, input, RunOptions{})
}

// RunFrom executes the Agent identified by appKey beginning at the registered
// business-function node named startFunc. The selected node and every
// following node execute in their configured order. This is useful when one
// Agent flow has multiple external entry points, such as a user conversation
// that stops while awaiting confirmation and a later confirmed-generation
// request that starts at a downstream business node.
//
// startFunc must identify exactly one function node in the Agent flow. The
// caller supplies that node's input; RunFrom does not restore or retain any
// state from an earlier Run.
func (rt *Runtime) RunFrom(ctx *gin.Context, appKey, startFunc string, input any) (result any, resultErr error) {
	return rt.runFrom(ctx, appKey, startFunc, true, input, RunOptions{})
}

func (rt *Runtime) runFrom(ctx *gin.Context, appKey, startFunc string, requireStartFunc bool, input any, opts RunOptions) (result any, resultErr error) {
	var data *runData
	if ctx != nil {
		clearGinKey(ctx, artifactsGinKey)
	}
	defer func() {
		// Run's final trace callback may still read the data. Cleanup happens
		// after that callback and invalidates all retained Gin copies.
		if data != nil {
			data.close()
			clearGinKey(ctx, sharedDataGinKey)
		}
	}()
	var runSpan *internaltrace.Span
	runStopped := false
	defer func() {
		if runSpan == nil {
			return
		}
		status := ""
		if runStopped && resultErr == nil {
			status = "stopped"
		}
		runSpan.End(result, status, resultErr)
	}()
	activeNode := "Run setup"
	defer func() {
		if recovered := recover(); recovered != nil {
			var panicErr error
			if recoveredErr, ok := recovered.(error); ok {
				panicErr = fmt.Errorf("luban: appKey %q %s panicked: %w", appKey, activeNode, recoveredErr)
			} else {
				panicErr = fmt.Errorf("luban: appKey %q %s panicked: %v", appKey, activeNode, recovered)
			}
			if ctx != nil {
				if cancelErr := Context(ctx).Err(); cancelErr != nil {
					panicErr = errors.Join(panicErr, cancelErr)
				}
			}
			result = nil
			resultErr = panicErr
		}
	}()
	if ctx == nil {
		return nil, fmt.Errorf("luban: Gin context must not be nil")
	}
	data = &runData{values: make(map[string]any)}
	if rt != nil {
		data.databases = rt.databases
		data.resources = rt.resources
		data.skills = rt.skillsFor(appKey)
	}
	ctx.Set(sharedDataGinKey, data)
	runIDBytes := make([]byte, 16)
	if _, err := rand.Read(runIDBytes); err != nil {
		return nil, fmt.Errorf("luban: generate run ID: %w", err)
	}
	ctx.Set(runIDGinKey, "run_"+hex.EncodeToString(runIDBytes))
	stdCtx, err := contextForGin(ctx)
	if err != nil {
		return nil, err
	}
	started := time.Now()
	runID := slog.String("run_id", RunID(ctx))
	logging.Emit(stdCtx, slog.LevelDebug, "run.started", runID)
	defer func() {
		logging.Emit(stdCtx, slog.LevelDebug, "run.finished", runID, logging.Duration(started), slog.Bool("ok", resultErr == nil))
	}()
	var writeTrace func(context.Context, internaltrace.Event)
	if rt != nil && !isNilInterface(rt.traceWriter) {
		writeTrace = func(current context.Context, event internaltrace.Event) {
			ginCtx, lookupErr := ginContextFrom(current)
			if lookupErr == nil {
				rt.traceWriter.WriteTrace(ginCtx, event)
			}
		}
	}
	if writeTrace != nil || internaltrace.HasProgressObserver(stdCtx) {
		stdCtx = internaltrace.Begin(stdCtx, RunID(ctx), writeTrace)
		stdCtx, runSpan = internaltrace.Start(stdCtx, "run", appKey, nil, "",
			traceNodeValue(nodeValue{Value: input, HasValue: true}))
	}
	if appKey == "" {
		return nil, fmt.Errorf("luban: appKey must not be empty")
	}
	if requireStartFunc && startFunc == "" {
		return nil, fmt.Errorf("luban: start function must not be empty")
	}
	if err := stdCtx.Err(); err != nil {
		return nil, err
	}
	if rt == nil {
		return nil, fmt.Errorf("luban: Runtime must not be nil")
	}
	snapshot, err := rt.loadSnapshot(appKey)
	if err != nil {
		return nil, err
	}
	// Keep ordinary in-memory SDK runs independent of filesystem access.
	var workspace *runworkspace.Workspace
	if rt.workspaceRoot != "" || rt.artifactStore != nil || len(snapshot.config.Artifacts) > 0 {
		workspace, err = runworkspace.Open(rt.workspaceRoot, RunID(ctx))
		if err != nil {
			return nil, fmt.Errorf("luban: create execution workspace: %w", err)
		}
		defer func() {
			if err := workspace.Close(); err != nil {
				resultErr = errors.Join(resultErr, fmt.Errorf("luban: clean execution workspace: %w", err))
			}
		}()
		runworkspace.Bind(ctx, workspace)
		defer runworkspace.Bind(ctx, nil)
	}
	if err := stdCtx.Err(); err != nil {
		return nil, err
	}
	if err := rt.validateAgentFlowSignatures(appKey, snapshot.config.Flow); err != nil {
		return nil, fmt.Errorf("luban: appKey %q flow: %w", appKey, err)
	}
	startIndex := 0
	if startFunc != "" {
		matches := 0
		for index, node := range snapshot.config.Flow {
			if node.Func != startFunc {
				continue
			}
			startIndex = index
			matches++
		}
		switch {
		case matches == 0:
			return nil, fmt.Errorf("luban: appKey %q start function %q was not found in flow", appKey, startFunc)
		case matches > 1:
			return nil, fmt.Errorf("luban: appKey %q start function %q appears %d times in flow", appKey, startFunc, matches)
		}
	}

	if opts.Initialize != nil {
		if err := opts.Initialize(ctx); err != nil {
			return nil, err
		}
	}

	state := &runState{}
	state.active.Store(true)
	defer state.active.Store(false)
	ctx.Set(runStateGinKey, state)
	defer clearGinKey(ctx, runStateGinKey)
	clearGinKey(ctx, selectedSubAgentGinKey)
	defer clearGinKey(ctx, selectedSubAgentGinKey)

	steps := make([]internaleino.Step, 0, len(snapshot.config.Flow)-startIndex)
	for index := startIndex; index < len(snapshot.config.Flow); index++ {
		node := snapshot.config.Flow[index]
		index, node := index+opts.FlowOffset, node
		steps = append(steps, func(current context.Context, incoming nodeValue) (returned nodeValue, returnedErr error) {
			activeNode = fmt.Sprintf("flow[%d]", index)
			kind, name := "function", node.Func
			if node.Func == "" {
				kind, name = "agent", node.ModelName
			}
			traceCtx, span := internaltrace.Start(current, kind, name, &index, "", traceNodeValue(incoming), node.Description)
			skipped := false
			defer func() {
				if recovered := recover(); recovered != nil {
					span.End(nil, "", fmt.Errorf("node panicked: %v", recovered))
					panic(recovered)
				}
				status := ""
				if state.stopped.Load() && returnedErr != nil && errors.Is(returnedErr, errStopCurrentFlow) {
					status = "stopped"
					span.End(traceNodeValue(state.stopNode), status, nil)
					return
				}
				if skipped && returnedErr == nil {
					span.EndSkipped(traceNodeValue(returned), "empty_input")
					return
				}
				span.End(traceNodeValue(returned), status, returnedErr)
			}()
			current = traceCtx
			if err := current.Err(); err != nil {
				return nodeValue{}, err
			}
			ginCtx, err := ginContextFrom(current)
			if err != nil {
				return nodeValue{}, err
			}

			if opts.Observe != nil {
				entry := incoming
				if node.Func != "" && !rt.functionsFor(appKey)[node.Func].HasInput {
					entry = nodeValue{}
				}
				if err := opts.report(ginCtx, index, span.ID(), "entered", entry); err != nil {
					return nodeValue{}, err
				}
				defer func() {
					if recover() != nil {
						// Eino would otherwise turn this into a node panic with a
						// stack trace while the boundary observer reports success.
						returnedErr = fmt.Errorf("luban: flow[%d] node callback panicked", index)
					}
					status, v := "success", returned
					if state.stopped.Load() && errors.Is(returnedErr, errStopCurrentFlow) {
						status, v = "stopped", state.stopNode
					} else if returnedErr != nil {
						status = "error"
					} else if skipped {
						status = "skipped"
					}
					if err := opts.report(ginCtx, index, span.ID(), status, v); err != nil && (returnedErr == nil || status == "stopped") {
						returnedErr = err
					}
				}()
			}

			var output nodeValue
			var callbackErr error
			nodeName := node.Func
			if node.Func == "" {
				nodeName = node.ModelName
				output, callbackErr = rt.runAgentNode(current, ginCtx, appKey, index, node, incoming)
			} else if opts.Function != nil {
				fn := rt.functionsFor(appKey)[node.Func]
				arg := incoming.Value
				if !fn.HasInput {
					arg = nil
				}
				output.HasValue = fn.HasOutput
				output.Value, callbackErr = opts.Function(ginCtx, index, node.Func, arg, fn.OutputType, func() (any, error) {
					v, e := rt.callFlowFunction(state, appKey, index, node.Func, ginCtx, incoming)
					return v.Value, e
				})
			} else {
				output, callbackErr = rt.callFlowFunction(state, appKey, index, node.Func, ginCtx, incoming)
			}
			activeNode = fmt.Sprintf("flow[%d] node %q", index, nodeName)
			if cancelErr := current.Err(); cancelErr != nil {
				if callbackErr != nil {
					return nodeValue{}, errors.Join(
						fmt.Errorf("luban: appKey %q flow[%d] node %q: %w", appKey, index, nodeName, callbackErr),
						cancelErr,
					)
				}
				return nodeValue{}, cancelErr
			}
			if callbackErr != nil {
				return nodeValue{}, fmt.Errorf("luban: appKey %q flow[%d] node %q: %w", appKey, index, nodeName, callbackErr)
			}
			if node.Func == "" {
				switch input := incoming.Value.(type) {
				case Request:
					skipped = len(input.Messages) == 0
				case Batch:
					skipped = len(input.Items) == 0
				}
			}
			if state.stopped.Load() {
				state.stopNode = output
				return nodeValue{}, errStopCurrentFlow
			}
			return output, nil
		})
	}

	output, runErr := internaleino.RunChain(stdCtx, nodeValue{Value: input, HasValue: true}, steps)
	if cancelErr := stdCtx.Err(); cancelErr != nil {
		if errors.Is(runErr, errStopCurrentFlow) {
			return nil, fmt.Errorf("luban: appKey %q: %w", appKey, cancelErr)
		}
		if runErr != nil && !errors.Is(runErr, cancelErr) {
			return nil, fmt.Errorf("luban: appKey %q: %w", appKey, errors.Join(runErr, cancelErr))
		}
		if runErr != nil {
			return nil, fmt.Errorf("luban: appKey %q: %w", appKey, runErr)
		}
		return nil, fmt.Errorf("luban: appKey %q: %w", appKey, cancelErr)
	}
	if errors.Is(runErr, errStopCurrentFlow) {
		runStopped = true
		output, runErr = state.stopNode, nil
	}
	if runErr != nil {
		return nil, fmt.Errorf("luban: appKey %q: %w", appKey, runErr)
	}
	if workspace != nil && !opts.SkipArtifacts {
		refs, err := deliverArtifacts(stdCtx, workspace, RunID(ctx), rt.artifactStore, snapshot.config.Artifacts)
		if err != nil {
			workspace.Keep()
			return nil, fmt.Errorf("产物交付失败: %w", err)
		}
		ctx.Set(artifactsGinKey, refs)
	}
	if !output.HasValue {
		return map[string]any{}, nil
	}
	return output.Value, nil
}

func traceNodeValue(value nodeValue) any {
	if !value.HasValue {
		return map[string]any{"_traceNoBusinessValue": true}
	}
	switch item := value.Value.(type) {
	case Request:
		output := ""
		if item.Output != nil && item.Output.goType != nil {
			output = item.Output.goType.String()
		}
		return map[string]any{"messages": item.Messages, "outputType": output}
	case Batch:
		output := ""
		if item.Output != nil && item.Output.goType != nil {
			output = item.Output.goType.String()
		}
		return map[string]any{"items": item.Items, "concurrency": item.Concurrency, "outputType": output}
	default:
		return item
	}
}

func (rt *Runtime) validateAgentFlowSignatures(appKey string, flow []NodeConfig) error {
	functions := rt.functionsFor(appKey)
	for index := 0; index+1 < len(flow); index++ {
		current, next := flow[index], flow[index+1]
		if current.Func == "" {
			continue
		}
		out := functions[current.Func]
		if next.Func == "" {
			if !out.HasOutput {
				return fmt.Errorf("flow[%d] function %q has no output for Agent input at flow[%d]",
					index, current.Func, index+1)
			}
			if out.OutputType.Kind() == reflect.Interface {
				continue
			}
			if out.OutputType != reflect.TypeFor[Request]() && out.OutputType != reflect.TypeFor[Batch]() {
				return fmt.Errorf("flow[%d] function %q output %v is not Request or Batch required by Agent at flow[%d]",
					index, current.Func, out.OutputType, index+1)
			}
			continue
		}
		in := functions[next.Func]
		if !in.HasInput {
			continue
		}
		if !out.HasOutput {
			return fmt.Errorf("flow[%d] function %q has no output for input of flow[%d] function %q",
				index, current.Func, index+1, next.Func)
		}
		if out.OutputType.Kind() == reflect.Interface {
			continue
		}
		if !out.OutputType.AssignableTo(in.InputType) {
			return fmt.Errorf("flow[%d] function %q output %v is not assignable to flow[%d] function %q input %v",
				index, current.Func, out.OutputType, index+1, next.Func, in.InputType)
		}
	}
	return nil
}

func contextForGin(ctx *gin.Context) (context.Context, error) {
	if ctx == nil {
		return nil, fmt.Errorf("luban: Gin context must not be nil")
	}
	parent := Context(ctx)
	return internaleino.WithGinContext(parent, ctx)
}

func ginContextFrom(ctx context.Context) (*gin.Context, error) {
	return internaleino.GinContextFrom(ctx)
}

func clearGinKey(ctx *gin.Context, key string) {
	if ctx == nil {
		return
	}
	ctx.Set(key, nil)
}

func (rt *Runtime) callFlowFunction(state *runState, appKey string, index int, key string, ctx *gin.Context, incoming nodeValue) (nodeValue, error) {
	permission := &stopPermission{state: state}
	permission.active.Store(true)
	ctx.Set(stopPermissionGinKey, permission)
	defer func() {
		permission.active.Store(false)
		clearGinKey(ctx, stopPermissionGinKey)
	}()
	return rt.callFunction(appKey, index, key, ctx, incoming)
}

func (rt *Runtime) callFunction(appKey string, index int, key string, ctx *gin.Context, incoming nodeValue) (out nodeValue, err error) {
	info, exists := rt.functionsFor(appKey)[key]
	if !exists {
		return nodeValue{}, fmt.Errorf("luban: appKey %q flow[%d] function %q was not registered", appKey, index, key)
	}
	result, err := executor.Invoke(key, info, ctx, incoming.Value, incoming.HasValue)
	if err != nil {
		return nodeValue{}, fmt.Errorf("luban: appKey %q flow[%d] function %q: %w", appKey, index, key, err)
	}
	return nodeValue{Value: result.Value, HasValue: result.HasValue}, nil
}
