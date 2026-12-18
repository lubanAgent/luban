package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestCallPinnedSchema(t *testing.T) {
	type arguments struct {
		Slug string `json:"slug"`
	}
	backend := mcp.NewServer(&mcp.Implementation{Name: "test", Version: "1"}, nil)
	count := 0
	schema := json.RawMessage(`{"type":"object","properties":{"slug":{"type":"string"}},"required":["slug"]}`)
	mcp.AddTool(backend, &mcp.Tool{Name: "get_page", Description: "Read a page", InputSchema: schema, Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}}, func(_ context.Context, _ *mcp.CallToolRequest, in arguments) (*mcp.CallToolResult, arguments, error) {
		count++
		return nil, in, nil
	})
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return backend }, nil))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cfg := Config{Hosts: []string{u.Host}}
	conn := store.MCPConnection{Endpoint: srv.URL, ConnectionKey: "example_search"}
	ctx := context.Background()
	mcp.AddTool(backend, &mcp.Tool{Name: "write_page", InputSchema: schema}, func(_ context.Context, _ *mcp.CallToolRequest, in arguments) (*mcp.CallToolResult, arguments, error) {
		t.Error("a tool without a read-only declaration was called")
		return nil, in, nil
	})
	discovered, err := cfg.Discover(ctx, conn)
	if err != nil || len(discovered) != 1 || discovered[0].Name != "get_page" {
		t.Fatalf("discovered: %+v, %v", discovered, err)
	}
	if result := cfg.Call(ctx, conn, ToolSpec{Name: "write_page", Input: schema}, json.RawMessage(`{"slug":"sample"}`)); result.Status != "schema_changed" {
		t.Fatal(result)
	}
	d := discovered[0]
	input := json.RawMessage(`{"slug":"sample"}`)
	if result := cfg.Call(ctx, conn, d, input); result.Status != "ok" || result.Connection != "example_search" {
		t.Fatal(result)
	}
	if result := cfg.Call(ctx, conn, d, json.RawMessage(`{"slug":17}`)); result.Status != "invalid" {
		t.Fatal(result)
	}
	d.Input = json.RawMessage(`{"type":"object"}`)
	if result := cfg.Call(ctx, conn, d, input); result.Status != "schema_changed" {
		t.Fatal(result)
	}
	if count != 1 {
		t.Fatalf("unexpected calls %d", count)
	}
	if result := (Config{}).Call(ctx, conn, d, input); result.Status != "unavailable" || !strings.Contains(result.Message, "mcp_allowed_hosts") {
		t.Fatal("unlisted host reached")
	}
}

func TestStructuredTraceRedaction(t *testing.T) {
	raw := json.RawMessage(`{"arguments":"{\"apiKey\":\"testprivate\",\"page\":\"demo\"}","input_tokens":8,"headers":{"Authorization":"Bearer testprivate"}}`)
	out := string(Redact(raw))
	if strings.Contains(out, "testprivate") || !strings.Contains(out, "demo") || !strings.Contains(out, "input_tokens") {
		t.Fatal(out)
	}
}

func TestRemoteDeniesAccess(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	cfg := Config{Hosts: []string{u.Host}}
	conn := store.MCPConnection{Endpoint: srv.URL, ConnectionKey: "example_search"}
	result := cfg.Call(context.Background(), conn, ToolSpec{Name: "get_page"}, json.RawMessage(`{}`))
	if result.Status != "denied" || result.Data != nil || result.Connection != "example_search" {
		t.Fatal(result)
	}
}
