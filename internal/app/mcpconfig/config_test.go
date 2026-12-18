package mcpconfig

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseEnvHeaderVariable(t *testing.T) {
	const name = "EXAMPLE_COOKIE"
	const template = "${EXAMPLE_COOKIE}"
	for _, tc := range []struct {
		name, env, wantErr string
	}{
		{"bare", name, ""},
		{"wrapped", template, ""},
		{"conflict", "${ANOTHER_COOKIE}", "配置冲突"},
		{"mixed", "Cookie=${EXAMPLE_COOKIE}", "须填写变量名"},
		{"malformed", "${EXAMPLE_COOKIE", "须填写变量名"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := json.Marshal(map[string]Config{"example_search": {
				URL: "https://mcp.example.com/mcp/example_search", Type: "http",
				Headers:    map[string]string{"Cookie": template},
				EnvHeaders: map[string]string{"Cookie": tc.env},
			}})
			if err != nil {
				t.Fatal(err)
			}
			_, cfg, err := Parse(string(raw))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("expected %q, got %v", tc.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if names := cfg.Names(); len(names) != 1 || names[0] != name || cfg.Headers["Cookie"] != template {
				t.Fatalf("expected one Cookie variable, got %v with headers %v", names, cfg.Headers)
			}
		})
	}
}

func TestInspectGeneralJSON(t *testing.T) {
	const raw = `{"mcpServers":{"remote":{"type":"http","url":"${HOST_URL}/mcp","headers":{"Cookie":"${cookie-value}"},"extra":{"args":["${optional.path}",{"${label}":true}],"password":"fixture-private"}},"local":{"type":"stdio","command":"${LOCAL_BIN}","args":["--mode","${RUN_MODE}"]}}}`
	all, err := Inspect(raw, "")
	if err != nil || len(all.Connections) != 2 || len(all.Config.Names()) != 6 {
		t.Fatalf("expected all entries and variables, got %+v: %v", all, err)
	}
	local, err := Inspect(raw, "local")
	if err != nil || !strings.Contains(local.Issue, "stdio") || strings.Join(local.Config.Names(), ",") != "LOCAL_BIN,RUN_MODE" {
		t.Fatalf("expected variable preview and transport issue, got %+v: %v", local, err)
	}
	_, cfg, err := Parse(raw, "remote")
	if err != nil {
		t.Fatal(err)
	}
	stored := Stored{Config: cfg, Values: map[string]string{"HOST_URL": "https://mcp.example.com", "cookie-value": "fixture-cookie"}}
	url, err := stored.Endpoint()
	if err != nil || url != "https://mcp.example.com/mcp" {
		t.Fatalf("unexpected resolved address %s, %v", url, err)
	}
	headers, _, err := stored.Resolve()
	if err != nil || headers.Get("Cookie") != "fixture-cookie" {
		t.Fatalf("unexpected HTTP headers: %v", err)
	}
	display, err := json.Marshal(cfg.Display())
	if err != nil || strings.Contains(string(display), "fixture-private") || !strings.Contains(string(display), "${optional.path}") {
		t.Fatalf("expected literal redaction and placeholder display: %v", err)
	}
}

func TestRestoreDisplayedJSON(t *testing.T) {
	_, original, err := Parse(`{"url":"https://mcp.example.com/mcp","type":"http","headers":{"X-Token":"fixture-private","Cookie":"${SESSION}"}}`)
	if err != nil {
		t.Fatal(err)
	}
	shown := original.Display()
	headers := shown["headers"].(map[string]any)
	if headers["X-Token"] != hidden || headers["Cookie"] != "${SESSION}" || !original.HasMaskedHeaders() {
		t.Fatal("expected original JSON with credentials masked")
	}
	headers["X-Workspace"] = "example"
	parseShown := func() Config {
		t.Helper()
		b, err := json.Marshal(shown)
		if err != nil {
			t.Fatal(err)
		}
		_, cfg, err := Parse(string(b))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}
	restored, ok, err := parseShown().RestoreDisplay(original)
	if err != nil || !ok || restored.Headers["X-Token"] != "fixture-private" || restored.Headers["X-Workspace"] != "example" {
		t.Fatalf("expected edit to retain the previous value at the same header: %v", err)
	}
	headers["X-Another-Token"] = headers["X-Token"]
	if _, _, err := parseShown().RestoreDisplay(original); err == nil {
		t.Fatal("a masked value must belong to its original field")
	}
	delete(headers, "X-Another-Token")
	shown["url"] = "https://other.example.com/mcp"
	if _, _, err := parseShown().RestoreDisplay(original); err == nil {
		t.Fatal("a masked value must belong to its original endpoint")
	}
}
