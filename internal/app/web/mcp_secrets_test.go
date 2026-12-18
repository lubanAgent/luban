package web

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/lubanAgent/luban/internal/app/mcpconfig"
	store "github.com/lubanAgent/luban/internal/app/mysql"
)

func TestMCPDatabaseRequestConfig(t *testing.T) {
	const token = "fixture-cookie"
	_, cfg, err := mcpconfig.Parse(`"example_search":{"url":"https://mcp.example.com","type":"http","headers":{"Cookie":"${COOKIE}"},"env_http_headers":{"cookie":"COOKIE"}}`)
	if err != nil {
		t.Fatal(err)
	}
	p := &Platform{ModelKeyPath: filepath.Join(t.TempDir(), "model.key")}
	row := store.MCPConnection{ConnectionKey: "example_search", Endpoint: cfg.URL}
	if err := p.storeMCPConfig(&row, mcpconfig.Stored{Config: cfg, Values: map[string]string{"COOKIE": token}}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(row.RequestConfig, []byte(token)) {
		t.Fatal("plaintext cookie in database value")
	}
	decoded, err := p.readMCPConfig(row)
	if err != nil {
		t.Fatal(err)
	}
	headers, _, err := decoded.Resolve()
	if err != nil || headers.Get("Cookie") != token || len(decoded.Names()) != 1 {
		t.Fatal("expected one variable and the resolved cookie")
	}
	data, err := json.Marshal(mcpView(row, decoded))
	if err != nil || bytes.Contains(data, []byte(token)) || !bytes.Contains(data, []byte(`"configured":true`)) {
		t.Fatal("expected only variable state in management responses")
	}
	row.Endpoint += "/different"
	if _, err := p.readMCPConfig(row); err == nil {
		t.Fatal("cannot decrypt for a different endpoint")
	}
}
