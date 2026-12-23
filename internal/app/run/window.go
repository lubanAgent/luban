package run

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	sdk "github.com/lubanAgent/luban/sdk"
)

// NodeEvent contains the value at one visible boundary, not the rendered
// model prompt or a (possibly truncated) Trace payload.
type NodeEvent struct {
	TraceRunID, NodeUID, SpanID, State, Reason string
	StepNo                                     int
	Input, Output                              json.RawMessage
}

// Action is an actual attempted dispatch, after the arguments have been decoded.
type Action struct {
	TraceRunID, NodeUID, Kind, Name string
	StepNo                          int
	Input                           json.RawMessage
}

// Window compiles just the dependencies needed for the selected interval.
// All public step numbers refer to the original, one-based editor positions.
type Window struct {
	Definition        store.Definition
	Observe           func(NodeEvent) error
	Authorize         func(context.Context, Action, func() (any, error)) (any, error)
	ReadOnlyFunctions map[string]bool
	TrustedEntry      bool
	ReplayPolicies    map[string]ReplayPolicy
	steps             []store.FlowStep
	indices           map[int]int
	offset            int
	resume, partial   bool
	prepare           int
}

func PlanWindow(d store.Definition, scope, uid, prepare string) (*Window, error) {
	steps := d.Steps()
	if len(steps) == 0 || len(steps) > 64 {
		return nil, store.Invalid("请配置 1 至 64 个节点")
	}
	target, first, last := -1, 0, len(steps)-1
	ids := map[string]bool{}
	for i, s := range steps {
		if s.NodeUID == "" {
			continue
		}
		if ids[s.NodeUID] {
			return nil, store.Invalid("节点标识重复")
		}
		ids[s.NodeUID] = true
		if s.NodeUID == uid {
			target = i
		}
	}
	if scope != "" && scope != "full" && target < 0 {
		return nil, store.Invalid("找不到调试节点，请重新选择")
	}
	switch scope {
	case "", "full":
	case "single":
		first, last = target, target
	case "suffix":
		first = target
	case "prefix":
		last = target
	default:
		return nil, store.Invalid("无效的调试范围")
	}
	if prepare != "" && (scope != "prefix" || last+1 >= len(steps) || steps[last+1].NodeUID != prepare) {
		return nil, store.Invalid("只能为相邻的下一步准备输入")
	}
	w := &Window{
		steps:             steps,
		indices:           WorkflowNodeIndices(steps),
		prepare:           -1,
		resume:            scope == "single" || scope == "suffix",
		partial:           scope == "single" || scope == "prefix",
		ReadOnlyFunctions: map[string]bool{},
		ReplayPolicies:    map[string]ReplayPolicy{},
	}
	if prepare != "" {
		w.prepare = last + 1
	}
	for index, i := range w.indices {
		if i == first {
			w.offset = index
			break
		}
	}
	d.Flow = slices.Clone(steps[first : last+1])
	if w.partial {
		d.Artifacts = nil
		d.OutputSchema = nil
	}
	d.Skills, d.Tools, d.MCPConnections = nil, nil, nil
	refs := map[uint64]store.SkillBinding{}
	for i, node := range d.Flow {
		valid := false
		switch node.Type {
		case "function":
			valid = node.Func != "" && node.Func != "hosted_text_to_request" && node.Model == "" && len(node.Tools)+len(node.MCPConnections)+len(node.Skills) == 0
		case "model":
			valid = node.Func == "" && strings.TrimSpace(node.Model) != "" && strings.TrimSpace(node.Prompt) != ""
		}
		if !valid {
			return nil, store.Invalid(fmt.Sprintf("请核对第 %d 步的节点配置", first+i+1))
		}
		for _, b := range node.Skills {
			if prev, ok := refs[b.ID]; ok {
				if prev != b {
					return nil, store.Invalid("当前范围引用了不同版本的同一 Skill")
				}
				continue
			}
			refs[b.ID] = b
			d.Skills = append(d.Skills, b)
		}
		for _, id := range node.Tools {
			if !slices.Contains(d.Tools, id) {
				d.Tools = append(d.Tools, id)
			}
		}
		for _, id := range node.MCPConnections {
			if !slices.Contains(d.MCPConnections, id) {
				d.MCPConnections = append(d.MCPConnections, id)
			}
		}
	}
	if len(d.Flow) > 1 || d.Flow[0].Type != "model" {
		d.Mode = "workflow"
	}
	w.Definition = d
	return w, nil
}

func skillBinding(doc store.TrialSkill) store.SkillBinding {
	return store.SkillBinding{ID: doc.SkillID, Revision: doc.Revision, DraftID: doc.DraftID}
}

func (w *Window) Skills(all []store.TrialSkill) []store.TrialSkill {
	var out []store.TrialSkill
	for _, doc := range all {
		if slices.Contains(w.Definition.Skills, skillBinding(doc)) {
			out = append(out, doc)
		}
	}
	return out
}

// Only decode into a type known from the server's own registration.
func (w *Window) businessInput(raw json.RawMessage, functions map[string]any) (any, error) {
	node := w.Definition.Flow[0]
	target := reflect.TypeFor[sdk.Request]()
	if node.Type == "function" {
		fn := reflect.TypeOf(functions[node.Func])
		if fn == nil || fn.Kind() != reflect.Func || fn.NumIn() < 1 || fn.NumIn() > 2 {
			return nil, store.Invalid("函数输入签名不可用")
		}
		if fn.NumIn() == 1 {
			return nil, nil
		}
		target = fn.In(1)
	}
	if target == reflect.TypeFor[sdk.Request]() {
		var text string
		if json.Unmarshal(raw, &text) == nil && strings.TrimSpace(text) != "" {
			return request(text), nil
		}
	}
	v, err := decodeValue(raw, target)
	if err != nil {
		return nil, store.Invalid("节点输入不兼容，请核对字段或从上游重跑：" + err.Error())
	}
	if r, ok := v.(sdk.Request); ok {
		if len(r.Messages) == 0 {
			return nil, store.Invalid("请提供模型消息或文本")
		}
		for _, msg := range r.Messages {
			if msg.Role != sdk.RoleUser && msg.Role != sdk.RoleAssistant || len(msg.Content) == 0 {
				return nil, store.Invalid("请仅提供用户和助手消息")
			}
		}
	}
	return v, nil
}

func nullable(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice:
		return true
	}
	return false
}

func decodeValue(raw json.RawMessage, target reflect.Type) (any, error) {
	if !json.Valid(raw) {
		return nil, fmt.Errorf("需要合法 JSON")
	}
	if target == nil {
		return nil, nil
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) && !nullable(target) {
		return nil, fmt.Errorf("类型 %s 不接受 null", target)
	}
	v := reflect.New(target)
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	if err := dec.Decode(v.Interface()); err != nil {
		return nil, err
	}
	if target.Kind() == reflect.Struct {
		// A silent zero value is not an acceptable substitute for a missing
		// required input, particularly for arguments of a write operation.
		var obj map[string]json.RawMessage
		if json.Unmarshal(raw, &obj) == nil {
			for i := 0; i < target.NumField(); i++ {
				f := target.Field(i)
				name, flags, _ := strings.Cut(f.Tag.Get("json"), ",")
				if !f.IsExported() || name == "-" || f.Anonymous && name == "" || slices.Contains(strings.Split(flags, ","), "omitempty") || slices.Contains(strings.Split(flags, ","), "omitzero") {
					continue
				}
				if name == "" {
					name = f.Name
				}
				if _, exists := obj[name]; !exists {
					return nil, fmt.Errorf("缺少字段 %s", name)
				}
				if bytes.Equal(bytes.TrimSpace(obj[name]), []byte("null")) && !nullable(f.Type) {
					return nil, fmt.Errorf("字段 %s 不接受 null", name)
				}
			}
		}
	}
	return v.Elem().Interface(), nil
}

const windowKey = "__luban_active_window"

func (w *Window) Execute(c *gin.Context, rt *sdk.Runtime, key string, input any) (any, error) {
	opts := sdk.RunOptions{FlowOffset: w.offset, SkipArtifacts: w.partial}
	if env, ok := input.(*restoredEntry); ok {
		input = env.input
		opts.Initialize = env.restore
	}
	if w.Observe != nil {
		opts.Observe = w.observe
	}
	if w.Authorize != nil {
		opts.Function = w.dispatchFunction
	}
	c.Set(windowKey, w)
	defer c.Set(windowKey, nil)
	return rt.RunObserved(c, key, input, opts)
}

func (w *Window) observe(c *gin.Context, e sdk.FlowEvent) error {
	i, ok := w.indices[e.FlowIndex]
	if !ok {
		return nil
	} // Internal text-to-request bridge.
	n := NodeEvent{TraceRunID: sdk.RunID(c), SpanID: e.SpanID, NodeUID: w.steps[i].NodeUID, StepNo: i + 1, State: e.State}
	if e.State == "entered" {
		n.Input, n.Reason = w.entry(c, e, i)
	} else if e.HasValue {
		n.Output, _ = json.Marshal(e.Value)
	}
	if err := w.Observe(n); err != nil {
		return err
	}
	if e.State == "success" && i+1 == w.prepare {
		if needsTextBridge(w.steps, w.prepare) {
			text, ok := e.Value.(string)
			if !ok {
				return store.Invalid("上一步未返回文本")
			}
			e.Value = request(text)
		}
		n = NodeEvent{TraceRunID: sdk.RunID(c), NodeUID: w.steps[w.prepare].NodeUID, StepNo: w.prepare + 1, State: "prepared"}
		n.Input, n.Reason = w.entry(c, e, w.prepare)
		return w.Observe(n)
	}
	return nil
}

func encodeEntry(e sdk.FlowEvent) (json.RawMessage, string) {
	if !e.HasValue {
		return json.RawMessage("null"), ""
	}
	switch v := e.Value.(type) {
	case sdk.Request:
		if v.Output != nil {
			return nil, "OUTPUT_CONTRACT_REQUIRED"
		}
	case sdk.Batch:
		return nil, "BATCH_REQUIRES_UPSTREAM"
	}
	raw, err := json.Marshal(e.Value)
	if err != nil {
		return nil, "UNSUPPORTED_TYPE"
	}
	if len(raw) > 1<<20 {
		return nil, "INPUT_TOO_LARGE"
	}
	// Reject lossy JSON encodings, such as structs with unexported state.
	if t := reflect.TypeOf(e.Value); t != nil {
		decoded, err := decodeValue(raw, t)
		if err != nil || !reflect.DeepEqual(decoded, e.Value) {
			return nil, "UNSUPPORTED_TYPE"
		}
	}
	return raw, ""
}

func (w *Window) dispatchFunction(c *gin.Context, index int, name string, input any, output reflect.Type, call func() (any, error)) (any, error) {
	if _, visible := w.indices[index]; !visible || w.ReadOnlyFunctions[name] {
		return call()
	}
	result, err := w.dispatch(c, index, "function", name, input, call)
	if raw, ok := result.(json.RawMessage); ok && err == nil {
		return decodeValue(raw, output)
	}
	return result, err
}

func (w *Window) dispatch(c *gin.Context, index int, kind, name string, input any, call func() (any, error)) (any, error) {
	i, ok := w.indices[index]
	if !ok {
		return nil, store.Forbidden
	}
	raw, err := json.Marshal(input)
	if err != nil || len(raw) > 1<<20 {
		return nil, store.Invalid("无法确认调用参数")
	}
	ctx := sdk.Context(c)
	action := Action{TraceRunID: sdk.RunID(c), NodeUID: w.steps[i].NodeUID, StepNo: i + 1, Kind: kind, Name: name, Input: raw}
	// Keep the actual dispatch single-use even if a policy implementation
	// accidentally retries or retains the closure after a timeout.
	var consumed atomic.Bool
	defer consumed.Store(true)
	return w.Authorize(ctx, action, func() (any, error) {
		if !consumed.CompareAndSwap(false, true) {
			return nil, store.Conflict
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return call()
	})
}
