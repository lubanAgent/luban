package run

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lubanAgent/luban/internal/app/mcpclient"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	sdk "github.com/lubanAgent/luban/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func privateWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestFunctionOnlyAgent(t *testing.T) {
	d := store.Definition{Key: "only", Mode: "workflow", Flow: []store.FlowStep{{Type: "function", Func: "echo", Name: "echo"}}}
	functions := map[string]any{"echo": func(c *gin.Context, in sdk.Request) string { return in.Messages[0].Content[0].Text }}
	rt, err := Build(d, nil, "", nil, nil, TrialToolSet{}, functions, 0, sdk.Options{WorkspaceRoot: privateWorkspace(t)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := rt.Run(&gin.Context{}, d.Key, request("sample"))
	if err != nil || got != "sample" {
		t.Fatalf("function-only result %v, %v", got, err)
	}
}

// A real local MCP endpoint and a fake model gateway exercise discovery,
// dispatch and the internal bridge between two adjacent model nodes.
func TestWorkflowMCPScopedDiscovery(t *testing.T) {
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires isolated test MySQL")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	defer tx.Rollback()
	var actor store.Member
	if err = tx.Table("tblLubanMember").Where("role_code='admin'").Take(&actor).Error; err != nil {
		t.Fatal(err)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "example", Version: "1"}, nil)
	var calls, requests atomic.Int32
	type args struct {
		Query string `json:"query"`
	}
	mcp.AddTool(server, &mcp.Tool{Name: "lookup", Description: "read an item", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(ctx context.Context, req *mcp.CallToolRequest, a args) (*mcp.CallToolResult, args, error) {
		calls.Add(1)
		return nil, a, nil
	})
	endpoint := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
	defer endpoint.Close()
	u, _ := url.Parse(endpoint.URL)
	conn, err := store.SaveMCPConnection(tx, actor, 0, store.MCPConnection{ConnectionKey: uuid.NewString(), Endpoint: endpoint.URL})
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
			Tools []struct{ Function struct{ Name string } }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		n := requests.Add(1)
		if n < 3 && (len(req.Messages) == 0 || req.Messages[0].Role != "system" || string(req.Messages[0].Content) != `"collect"`) {
			t.Errorf("unexpected MCP prompt: %v", req.Messages)
		}
		var names []string
		for _, tool := range req.Tools {
			if strings.HasSuffix(tool.Function.Name, "_lookup") {
				names = append(names, tool.Function.Name)
			}
		}
		if n < 3 && len(names) != 1 || n == 3 && len(names) != 0 {
			t.Errorf("model request %d sees %v", n, names)
		}
		w.Header().Set("Content-Type", "application/json")
		if n == 1 && len(names) == 1 {
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"look","type":"function","function":{"name":%q,"arguments":"{\"query\":\"test\"}"}}]},"finish_reason":"tool_calls"}]}`, names[0])
			return
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"},"finish_reason":"stop"}]}`)
	}))
	defer gateway.Close()
	d := store.Definition{Key: "sample", Mode: "workflow", BaseURL: gateway.URL, MCPConnections: []uint64{conn.ID}, Flow: []store.FlowStep{
		{Name: "first", Type: "model", Model: "fixture", Prompt: "collect", MCPConnections: []uint64{conn.ID}},
		{Name: "second", Type: "model", Model: "fixture", Prompt: "summarize"},
	}}
	tools, err := TrialTools(tx, actor, d, nil, mcpclient.Config{Hosts: []string{u.Host}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	rt, err := Build(d, []store.Model{{Name: "fixture", Type: "openai"}}, "test", nil, nil, tools, nil, 0, sdk.Options{WorkspaceRoot: privateWorkspace(t)})
	if err != nil {
		t.Fatal(err)
	}
	got, err := rt.Run(&gin.Context{}, d.Key, request("sample"))
	if err != nil || got != "done" || requests.Load() != 3 || calls.Load() != 1 {
		t.Fatalf("got %v (%v), model calls %d MCP calls %d", got, err, requests.Load(), calls.Load())
	}
}
