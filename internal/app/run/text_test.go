package run

import (
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"strings"
	"testing"
)

func TestWorkflowTextInputUnescapesUnicode(t *testing.T) {
	d := store.Definition{Mode: "workflow", InputSchema: []byte(`{"type":"object","properties":{"notice":{"type":"string"}},"required":["notice"]}`)}
	got, err := inputText(d, []byte(`{"notice":"\u660e\u5929"}`))
	if err != nil || !strings.Contains(got, "明天") {
		t.Fatalf("input %q, error %v", got, err)
	}
}

func TestNodeInputIndependentOfMode(t *testing.T) {
	for _, mode := range []string{"loop", "workflow"} {
		d := store.Definition{Mode: mode, InputSchema: []byte(`{"type":"string"}`)}
		if got, e := inputText(d, []byte(`"hello"`)); e != nil || got != "hello" {
			t.Fatal(got, e)
		}
		d.InputSchema = []byte(`{"type":"object","properties":{"uid":{"type":"string"}},"required":["uid"]}`)
		if got, e := inputText(d, []byte(`{"uid":"1"}`)); e != nil || got != `{"uid":"1"}` {
			t.Fatal(got, e)
		}
		if _, e := inputText(d, []byte(`{}`)); e == nil {
			t.Fatal("missing uid")
		}
	}
}

func TestNodeMCPIsolation(t *testing.T) {
	tools := TrialToolSet{localTools: map[uint64]string{4: "local"}, mcpTools: map[uint64][]string{1: {"one", "two"}, 2: {"private"}, 3: nil}, missingMCP: map[uint64]string{3: "disabled"}}
	for _, tc := range []struct {
		ids           []uint64
		want, missing string
	}{
		{nil, "local", ""}, {[]uint64{1}, "local,one,two", ""}, {[]uint64{2, 3}, "local,private", "disabled"},
	} {
		names, missing, err := tools.forNode(store.FlowStep{Tools: []uint64{4}, MCPConnections: tc.ids})
		if err != nil || strings.Join(names, ",") != tc.want || strings.Join(missing, ",") != tc.missing {
			t.Fatalf("unexpected node tools %v %v %v", names, missing, err)
		}
	}
	if _, _, err := tools.forNode(store.FlowStep{MCPConnections: []uint64{9}}); err == nil {
		t.Fatal("unbound MCP")
	}
}
