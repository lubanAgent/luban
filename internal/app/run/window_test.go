package run

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/lubanAgent/luban/internal/runworkspace"
	sdk "github.com/lubanAgent/luban/sdk"
)

func windowFixture(t *testing.T) store.Definition {
	t.Helper()
	var d store.Definition
	if err := json.Unmarshal([]byte(`{"mode":"workflow","key":"demo","input_schema":{"type":"string"},"flow":[
 {"name":"A","type":"function","func":"first","node_uid":"n1"},
 {"name":"B","type":"function","func":"edit","node_uid":"n2"},
 {"name":"C","type":"function","func":"format","node_uid":"n3"},
 {"name":"D","type":"function","func":"write","node_uid":"n4"}
 ]}`), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestWindowExecution(t *testing.T) {
	for _, tc := range []struct{ scope, want string }{{"single", "B"}, {"suffix", "BCD"}, {"prefix", "AB"}, {"full", "ABCD"}} {
		t.Run(tc.scope, func(t *testing.T) {
			d := windowFixture(t)
			var calls string
			type args struct {
				Count int64 `json:"count"`
			}
			fn := map[string]any{
				"first":  func(*gin.Context) args { calls += "A"; return args{2} },
				"edit":   func(c *gin.Context, v args) int64 { calls += "B"; return v.Count + 1 },
				"format": func(c *gin.Context, v int64) int64 { calls += "C"; return v },
				"write":  func(c *gin.Context, v int64) int64 { calls += "D"; return v },
			}
			w, err := PlanWindow(d, tc.scope, "n2", "")
			if err != nil {
				t.Fatal(err)
			}
			if len(w.Definition.Flow) != len(tc.want) {
				t.Fatalf("compiled %d nodes, expected %s", len(w.Definition.Flow), tc.want)
			}
			rt, err := Build(w.Definition, nil, "", nil, nil, TrialToolSet{}, fn, 0)
			if err != nil {
				t.Fatal(err)
			}
			raw := json.RawMessage(`"go"`)
			if tc.scope == "single" || tc.scope == "suffix" {
				raw = json.RawMessage(`{"count":2}`)
			}
			in, err := w.Input(raw, fn)
			if err != nil {
				t.Fatal(err)
			}
			var events []NodeEvent
			w.Observe = func(e NodeEvent) error { events = append(events, e); return nil }
			out, err := w.Execute(&gin.Context{}, rt, d.Key, in)
			if err != nil || calls != tc.want || out != int64(3) || len(events) != len(calls)*2 {
				t.Fatalf("ran %v output %v events %v err %v", calls, out, events, err)
			}
			var seen bool
			for _, e := range events {
				if e.NodeUID == "n2" && e.StepNo == 2 && e.State == "entered" && e.TraceRunID != "" && string(e.Input) == `{"count":2}` {
					seen = true
				}
			}
			if !seen {
				t.Fatal(events)
			}
		})
	}
}

func TestWindowMockFunction(t *testing.T) {
	d := windowFixture(t)
	w, err := PlanWindow(d, "single", "n4", "")
	if err != nil {
		t.Fatal(err)
	}
	fn := map[string]any{"write": func(c *gin.Context, v int64) int64 { t.Error("real dispatch"); return v }}
	rt, err := Build(w.Definition, nil, "", nil, nil, TrialToolSet{}, fn, 0)
	if err != nil {
		t.Fatal(err)
	}
	in, err := w.Input(json.RawMessage("2"), fn)
	if err != nil {
		t.Fatal(err)
	}
	w.Authorize = func(_ context.Context, a Action, call func() (any, error)) (any, error) {
		if a.Kind != "function" || a.NodeUID != "n4" || string(a.Input) != "2" {
			t.Error(a)
		}
		return json.RawMessage("5"), nil
	}
	out, err := w.Execute(&gin.Context{}, rt, d.Key, in)
	if err != nil || out != int64(5) {
		t.Fatalf("got %v err %v", out, err)
	}
}

type publishingTool struct{ calls int }

func (t *publishingTool) Name() string        { return "publish" }
func (t *publishingTool) Description() string { return "send external message" }
func (t *publishingTool) Input() any {
	return struct {
		Text string `json:"text"`
	}{}
}
func (t *publishingTool) Invoke(c *gin.Context, arg any) (any, error) { t.calls++; return "sent", nil }

func TestWindowSecondModelBlocksWrite(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if len(req.Messages) < 2 || req.Messages[0].Content != "new rule" || req.Messages[1].Content != "old text" {
			t.Error(req)
		}
		for _, m := range req.Messages {
			if m.Role == "tool" {
				if !strings.Contains(m.Content, "preview") {
					t.Errorf("real output %q", m.Content)
				}
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"finished"},"finish_reason":"stop"}]}`)
				return
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"write","type":"function","function":{"name":"publish","arguments":"{\"text\":\"hi\"}"}}]},"finish_reason":"tool_calls"}]}`)
	}))
	defer gateway.Close()
	d := store.Definition{Key: "demo", Mode: "workflow", BaseURL: gateway.URL, Flow: []store.FlowStep{
		{Name: "old", Type: "model", Model: "missing", NodeUID: "A", Prompt: "old", Tools: []uint64{7}, MCPConnections: []uint64{19}},
		{Name: "new", Type: "model", Model: "mock", NodeUID: "B", Prompt: "new rule", Tools: []uint64{8}},
	}}
	w, err := PlanWindow(d, "single", "B", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Definition.Tools) != 1 || len(w.Definition.MCPConnections) != 0 {
		t.Fatal(w.Definition)
	}
	tool := &publishingTool{}
	tools := TrialToolSet{boundLocalTools: 1, localTools: map[uint64]string{8: "publish"}, runnable: []sdk.Tool{tool}}
	rt, err := Build(w.Definition, []store.Model{{Name: "mock", Type: "openai"}}, "test", nil, nil, tools, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	input, err := w.Input(json.RawMessage(`{"messages":[{"role":"user","content":[{"type":"text","text":"old text"}]}]}`), nil)
	if err != nil {
		t.Fatal(err)
	}
	authorized := 0
	w.Authorize = func(_ context.Context, a Action, call func() (any, error)) (any, error) {
		if a.Kind != "tool" || a.NodeUID != "B" || a.StepNo != 2 || a.Name != "publish" || string(a.Input) != `{"text":"hi"}` {
			t.Error(a)
		}
		authorized++
		return json.RawMessage(`"preview"`), nil
	}
	out, err := w.Execute(&gin.Context{}, rt, d.Key, input)
	if err != nil || out != "finished" || tool.calls != 0 || authorized != 1 {
		t.Fatalf("output %v err %v real %d authorized %d", out, err, tool.calls, authorized)
	}
}

func TestWindowDraftSkill(t *testing.T) {
	ref := store.SkillBinding{ID: 10, DraftID: "frozen-1"}
	d := store.Definition{Key: "demo", Mode: "loop", BaseURL: "http://localhost", Flow: []store.FlowStep{
		{Name: "note", Type: "model", Model: "mock", NodeUID: "A", Prompt: "new", Skills: []store.SkillBinding{ref}},
	}}
	w, err := PlanWindow(d, "single", "A", "")
	if err != nil {
		t.Fatal(err)
	}
	docs := []store.TrialSkill{{DraftID: ref.DraftID, SkillID: 10, Key: "brief", Name: "Brief", Instructions: "be concise"}}
	if _, err := Build(w.Definition, []store.Model{{Name: "mock", Type: "openai"}}, "test", w.Skills(docs), nil, TrialToolSet{}, nil, 0); err != nil {
		t.Error(err)
	}
}

func TestWindowRestoreDeclaredState(t *testing.T) {
	d := windowFixture(t)
	d.Flow = d.Flow[:2]
	var entry json.RawMessage
	policy := ReplayPolicy{Version: "v1", Data: map[string]reflect.Type{"item": reflect.TypeFor[int64]()}, Files: []string{"note.md"}}
	fn := map[string]any{
		"first": func(c *gin.Context) (string, error) {
			if err := sdk.Set(c, "item", int64(7)); err != nil {
				return "", err
			}
			err := runworkspace.From(c).Use(sdk.RunID(c), func(dir string, _ *os.File) error {
				return os.WriteFile(filepath.Join(dir, "note.md"), []byte("private notes"), 0600)
			})
			return "visible", err
		},
		"edit": func(c *gin.Context, in string) (string, error) {
			n, ok := sdk.Get(c, "item")
			if !ok || n != int64(7) {
				return "", fmt.Errorf("missing declared key")
			}
			err := runworkspace.From(c).Use(sdk.RunID(c), func(dir string, _ *os.File) error {
				got, err := os.ReadFile(filepath.Join(dir, "note.md"))
				if string(got) != "private notes" {
					return fmt.Errorf("expected private notes")
				}
				return err
			})
			return in + "!", err
		},
	}
	for _, scope := range []string{"prefix", "single"} {
		w, err := PlanWindow(d, scope, "n2", "")
		if err != nil {
			t.Fatal(err)
		}
		w.ReplayPolicies["edit"] = policy
		w.Observe = func(e NodeEvent) error {
			if e.StepNo == 2 && e.State == "entered" {
				if e.Reason != "" {
					return fmt.Errorf("entry unavailable: %s", e.Reason)
				}
				entry = e.Input
			}
			return nil
		}
		rt, err := Build(w.Definition, nil, "", nil, nil, TrialToolSet{}, fn, 0, sdk.Options{WorkspaceRoot: privateWorkspace(t)})
		if err != nil {
			t.Fatal(err)
		}
		raw := json.RawMessage(`"begin"`)
		if scope == "single" {
			if string(EntryValue(entry)) != `"visible"` {
				t.Fatal("private envelope not removed")
			}
			if _, err := w.Input(entry, fn); err == nil {
				t.Fatal("unencrypted custom input restored state")
			}
			w.TrustedEntry = true
			raw = entry
		}
		in, err := w.Input(raw, fn)
		if err != nil {
			t.Fatal(err)
		}
		out, err := w.Execute(&gin.Context{}, rt, d.Key, in)
		if err != nil || out != "visible!" {
			t.Fatal(out, err)
		}
	}
}

func TestWindowNestedInputRedaction(t *testing.T) {
	sample := json.RawMessage(`{"messages":[{"role":"user","content":[{"type":"image","url":"https://host.example/img?signature=private"}]}]}`)
	payload := json.RawMessage(`{"url":"https://host.example/img?signature=private"}`)
	if got := string(RedactInputURLs(sample, payload)); got != `{"url":"https://host.example/img"}` {
		t.Errorf("URL leaked in replay Trace: %s", got)
	}
}

func TestWindowReservedBridgeCannotBypass(t *testing.T) {
	d := windowFixture(t)
	d.Flow[1].Func = "hosted_text_to_request"
	if _, err := PlanWindow(d, "single", "n2", ""); err == nil {
		t.Fatal("reserved bridge accepted as authored function")
	}
}

func TestWindowRejectsIncompleteInputs(t *testing.T) {
	d := windowFixture(t)
	w, err := PlanWindow(d, "single", "n2", "")
	if err != nil {
		t.Fatal(err)
	}
	type form struct {
		Total int    `json:"total"`
		Note  string `json:"note,omitempty"`
	}
	fn := map[string]any{"edit": func(*gin.Context, form) string { return "done" }}
	for _, bad := range []string{`{}`, `{"total":null}`, `{"total":"2"}`, `{"unknown":true}`} {
		if _, err := w.Input(json.RawMessage(bad), fn); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
	if _, err := w.Input(json.RawMessage(`{"total":0}`), fn); err != nil {
		t.Fatal(err)
	}
}

func TestWindowAuthorizationExecutesOnce(t *testing.T) {
	d := windowFixture(t)
	w, err := PlanWindow(d, "single", "n4", "")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	fn := map[string]any{"write": func(c *gin.Context, v int64) int64 { calls++; return v }}
	rt, err := Build(w.Definition, nil, "", nil, nil, TrialToolSet{}, fn, 0)
	if err != nil {
		t.Fatal(err)
	}
	w.Authorize = func(_ context.Context, a Action, call func() (any, error)) (any, error) {
		if _, err := call(); err != nil {
			return nil, err
		}
		return call()
	}
	_, _ = w.Execute(&gin.Context{}, rt, d.Key, int64(3))
	if calls != 1 {
		t.Errorf("one authorization invoked %d writes", calls)
	}
}

func TestWindowPrepareRebuildsBridgeAndSkipsTarget(t *testing.T) {
	calls := 0
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"only upstream"},"finish_reason":"stop"}]}`)
	}))
	defer gateway.Close()
	d := store.Definition{Key: "demo", Mode: "workflow", BaseURL: gateway.URL, InputSchema: json.RawMessage(`{"type":"string"}`), Flow: []store.FlowStep{
		{NodeUID: "a", Type: "model", Name: "first", Model: "fixture", Prompt: "first rule"},
		{NodeUID: "b", Type: "model", Name: "second", Model: "fixture", Prompt: "old rule"},
	}}
	w, err := PlanWindow(d, "prefix", "a", "b")
	if err != nil {
		t.Fatal(err)
	}
	var events []NodeEvent
	w.Observe = func(e NodeEvent) error { events = append(events, e); return nil }
	rt, err := Build(w.Definition, []store.Model{{Name: "fixture", Type: "openai"}}, "test", nil, nil, TrialToolSet{}, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	in, err := w.Input(json.RawMessage(`"input"`), nil)
	if err != nil {
		t.Fatal(err)
	}
	result, err := w.Execute(&gin.Context{}, rt, d.Key, in)
	if err != nil || calls != 1 || result != "only upstream" || len(events) != 3 {
		t.Fatalf("ran target %d %v %v, err %v", calls, result, events, err)
	}
	got := events[2]
	if got.State != "prepared" || got.NodeUID != "b" || got.StepNo != 2 || strings.Contains(string(got.Input), "rule") {
		t.Fatal(got)
	}
	retry, err := PlanWindow(d, "single", "b", "")
	if err != nil {
		t.Fatal(err)
	}
	restored, err := retry.Input(got.Input, nil)
	if err != nil || !reflect.DeepEqual(restored, request("only upstream")) {
		t.Fatalf("prepared %v, err %v", restored, err)
	}
}

func TestWindowRetainsFailedNodeEntry(t *testing.T) {
	d := windowFixture(t)
	w, err := PlanWindow(d, "single", "n2", "")
	if err != nil {
		t.Fatal(err)
	}
	var events []NodeEvent
	w.Observe = func(e NodeEvent) error { events = append(events, e); return nil }
	fn := map[string]any{"edit": func(_ *gin.Context, x string) error { return fmt.Errorf("expected failure") }}
	rt, err := Build(w.Definition, nil, "", nil, nil, TrialToolSet{}, fn, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = w.Execute(&gin.Context{}, rt, d.Key, "original")
	if err == nil || len(events) != 2 || string(events[0].Input) != `"original"` || events[1].State != "error" {
		t.Fatalf("events %v err %v", events, err)
	}
}

func TestReplayFunctionWithRegisteredCodec(t *testing.T) {
	type input struct{ n int }
	d := windowFixture(t)
	d.Flow = d.Flow[:2]
	fn := map[string]any{
		"first": func(*gin.Context) input { return input{5} },
		"edit":  func(_ *gin.Context, v input) int { return v.n },
	}
	policy := ReplayPolicy{
		Version: "v1",
		Encode:  func(x any) (json.RawMessage, error) { return json.Marshal(x.(input).n) },
		Decode: func(raw json.RawMessage) (any, error) {
			var v int
			err := json.Unmarshal(raw, &v)
			return input{v}, err
		},
	}
	var captured json.RawMessage
	for _, scope := range []string{"prefix", "single"} {
		w, err := PlanWindow(d, scope, "n2", "")
		if err != nil {
			t.Fatal(err)
		}
		w.ReplayPolicies["edit"] = policy
		w.Observe = func(e NodeEvent) error {
			if e.State == "entered" && e.NodeUID == "n2" {
				if e.Reason != "" {
					return fmt.Errorf("unavailable %s", e.Reason)
				}
				captured = e.Input
			}
			return nil
		}
		raw := json.RawMessage(`"start"`)
		if scope == "single" {
			w.TrustedEntry = true
			raw = captured
		}
		arg, err := w.Input(raw, fn)
		if err != nil {
			t.Fatal(err)
		}
		rt, err := Build(w.Definition, nil, "", nil, nil, TrialToolSet{}, fn, 0)
		if err != nil {
			t.Fatal(err)
		}
		out, err := w.Execute(&gin.Context{}, rt, d.Key, arg)
		if err != nil || out != 5 {
			t.Fatal(out, err)
		}
	}
}
