package mysql

import (
	"slices"
	"testing"
)

func TestNodeExecutionMode(t *testing.T) {
	model := FlowStep{Type: "model", Name: "草拟", Model: "test-model", Prompt: "完成任务", Tools: []uint64{8}, MCPConnections: []uint64{17}}
	fn := FlowStep{Type: "function", Name: "准备", Func: "prepare", FunctionID: 9}
	for _, tc := range []struct {
		name      string
		steps     []FlowStep
		mode      string
		usesModel bool
	}{
		{"one model", []FlowStep{model}, "loop", true},
		{"one function", []FlowStep{fn}, "workflow", false},
		{"two models", []FlowStep{model, model}, "workflow", true},
		{"mixed", []FlowStep{fn, model}, "workflow", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := Definition{Key: "case", Name: "case", Mode: "loop", Flow: tc.steps, Tools: []uint64{99}, MCPConnections: []uint64{99}}
			if err := d.validate("agents"); err != nil {
				t.Fatal(err)
			}
			if d.Mode != tc.mode || d.NeedsModel() != tc.usesModel || !TrialTextSchema(d.InputSchema) {
				t.Fatalf("mode=%s model=%t schema=%s", d.Mode, d.NeedsModel(), d.InputSchema)
			}
			if tc.usesModel && (!slices.Equal(d.MCPConnections, []uint64{17}) || !slices.Equal(d.Tools, []uint64{8})) {
				t.Fatal("expected union of selected bindings")
			}
			if !tc.usesModel && len(d.Tools)+len(d.MCPConnections) != 0 {
				t.Fatal("stale bindings")
			}
		})
	}
	d := Definition{Key: "case", Name: "case", Flow: []FlowStep{model}, Mode: "workflow", InputSchema: []byte(`{"type":"object","properties":{"uid":{"type":"string"}}}`)}
	if err := d.validate("agents"); err != nil || d.Mode != "loop" || d.TextLoop() || d.Prompt != model.Prompt {
		t.Fatalf("form loop: %v, %+v", err, d)
	}
	for _, bad := range [][]FlowStep{{}, {{Type: "function", Name: "prep", Func: "prep", MCPConnections: []uint64{10}}}, {{Type: "model", Name: "ask", Model: "m", Prompt: "p", MCPConnections: []uint64{1, 1}}}} {
		invalid := Definition{Flow: bad}
		if invalid.validateAgent() == nil {
			t.Errorf("accepted invalid nodes %+v", bad)
		}
	}
}
