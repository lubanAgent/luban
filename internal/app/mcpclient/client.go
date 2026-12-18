// Package mcpclient implements deployment-approved remote MCP tool connections.
package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"sync/atomic"
	"time"

	js "github.com/google/jsonschema-go/jsonschema"
	"github.com/lubanAgent/luban/internal/app/mcpconfig"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Config struct {
	Hosts         []string
	RequestConfig func(store.MCPConnection) (mcpconfig.Stored, error)
}
type ToolSpec struct {
	Name        string
	Description string
	Input       json.RawMessage
}
type Result struct {
	Connection string          `json:"connection"`
	Tool       string          `json:"tool"`
	Status     string          `json:"status"`
	Message    string          `json:"message,omitempty"`
	Data       json.RawMessage `json:"data,omitempty"`
}

type transport struct {
	headers         http.Header
	denied          *atomic.Bool
	handshakeStatus *atomic.Int32
	handshakeHTML   *atomic.Bool
}
type boundedBody struct {
	io.Reader
	io.Closer
}

func (t transport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	for name, values := range t.headers {
		req.Header[name] = slices.Clone(values)
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		if req.Method == http.MethodPost {
			t.handshakeStatus.Store(int32(resp.StatusCode))
			mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
			t.handshakeHTML.Store(mediaType == "text/html")
			if resp.StatusCode == 401 || resp.StatusCode == 403 {
				t.denied.Store(true)
			}
		}
		resp.Body = boundedBody{io.LimitReader(resp.Body, 2<<20), resp.Body}
	}
	return resp, err
}

func (cfg Config) open(ctx context.Context, conn store.MCPConnection, denied *atomic.Bool) (*mcp.ClientSession, []string, error) {
	endpoint := conn.Endpoint
	headers := make(http.Header)
	var secrets []string
	if len(conn.RequestConfig) > 0 {
		if cfg.RequestConfig == nil {
			return nil, nil, errors.New("MCP 凭据存储未初始化")
		}
		stored, err := cfg.RequestConfig(conn)
		if err != nil {
			return nil, nil, err
		}
		endpoint, err = stored.Endpoint()
		if err != nil {
			return nil, nil, err
		}
		headers, secrets, err = stored.Resolve()
		if err != nil {
			return nil, nil, err
		}
	}

	u, err := url.Parse(endpoint)
	if err != nil || u.User != nil || !slices.Contains(cfg.Hosts, u.Host) || (u.Scheme != "https" && !(u.Scheme == "http" && net.ParseIP(u.Hostname()).IsLoopback())) {
		return nil, nil, errors.New("连接地址须由部署配置 mcp_allowed_hosts 授权，远程服务需要 HTTPS")
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "luban", Version: "1"}, nil)
	var handshakeStatus atomic.Int32
	var handshakeHTML atomic.Bool
	httpClient := &http.Client{Transport: transport{headers: headers, denied: denied, handshakeStatus: &handshakeStatus, handshakeHTML: &handshakeHTML}, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err != nil {
		if code := handshakeStatus.Load(); code > 0 {
			if handshakeHTML.Load() {
				return nil, nil, fmt.Errorf("MCP 网关返回 HTML 页面（HTTP %d），请核对登录状态和服务地址", code)
			}
			return nil, nil, fmt.Errorf("MCP 握手失败（HTTP %d），请核对网关是否返回 MCP 初始化响应", code)
		}
		return nil, nil, errors.New("MCP 握手未收到 HTTP 响应，请核对网关可达性")
	}
	return session, secrets, nil
}

// list only exposes capabilities affirmatively declared read-only by the service.
func list(ctx context.Context, session *mcp.ClientSession, secrets []string) ([]ToolSpec, error) {
	tools := []ToolSpec{}
	seen := map[string]bool{}
	count := 0
	for tool, err := range session.Tools(ctx, nil) {
		count++
		if err != nil || count > 512 {
			return nil, errors.New("MCP 工具发现失败或清单超限")
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint ||
			(tool.Annotations.DestructiveHint != nil && *tool.Annotations.DestructiveHint) {
			continue
		}
		input, err := json.Marshal(tool.InputSchema)
		if err != nil {
			return nil, errors.New("工具输入声明无效")
		}
		metadata, _ := json.Marshal([]string{tool.Name, tool.Description, string(input)})
		if tool.Name == "" || len(tool.Name) > 256 || len(tool.Description) > 4096 ||
			len(input) > 32<<10 || containsCredential(metadata, secrets) || containsCredential(input, secrets) {
			continue
		}
		if seen[tool.Name] || len(tools) >= 64 {
			return nil, errors.New("MCP 只读工具重名或数量超限")
		}
		seen[tool.Name] = true
		tools = append(tools, ToolSpec{Name: tool.Name, Description: tool.Description, Input: input})
	}
	return tools, nil
}

func (cfg Config) Discover(ctx context.Context, conn store.MCPConnection) ([]ToolSpec, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var denied atomic.Bool
	session, secrets, err := cfg.open(ctx, conn, &denied)
	if err != nil {
		return nil, err
	}
	defer session.Close()
	return list(ctx, session, secrets)
}

func (cfg Config) Call(ctx context.Context, conn store.MCPConnection, tool ToolSpec, input json.RawMessage) (r Result) {
	r = Result{Connection: conn.ConnectionKey, Tool: tool.Name, Status: "unavailable"}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var denied atomic.Bool
	defer func() {
		if denied.Load() {
			r.Status = "denied"
			r.Message = "MCP 服务拒绝访问，请核对凭据及远端工具授权"
			r.Data = nil
		}
	}()
	session, secrets, err := cfg.open(ctx, conn, &denied)
	if err != nil {
		r.Message = err.Error()
		return r
	}
	defer session.Close()
	available, err := list(ctx, session, secrets)
	if err != nil {
		r.Message = err.Error()
		return r
	}
	var selected *ToolSpec
	for i := range available {
		if available[i].Name == tool.Name {
			selected = &available[i]
			break
		}
	}
	var saved, actual any
	if selected == nil || json.Unmarshal(tool.Input, &saved) != nil || json.Unmarshal(selected.Input, &actual) != nil || !reflect.DeepEqual(saved, actual) {
		r.Status = "schema_changed"
		r.Message = "远端工具已停用、未声明只读或输入已改变，请重新提交任务"
		return r
	}
	var schema js.Schema
	var args map[string]any
	if json.Unmarshal(input, &args) != nil || args == nil || json.Unmarshal(selected.Input, &schema) != nil {
		r.Status = "invalid"
		return r
	}
	resolved, err := schema.Resolve(nil)
	if err != nil || resolved.Validate(args) != nil {
		r.Status = "invalid"
		r.Message = "参数不符合工具输入声明"
		return r
	}
	out, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool.Name, Arguments: input})
	if err != nil {
		r.Message = "远端工具请求失败，请核对服务权限或连接状态"
		return r
	}
	raw, err := json.Marshal(struct {
		Content    []mcp.Content `json:"content"`
		Structured any           `json:"structuredContent,omitempty"`
	}{out.Content, out.StructuredContent})
	if err != nil || len(raw) > 256<<10 || containsCredential(raw, secrets) {
		r.Message = "返回内容超限或含连接凭据，已省略"
		return r
	}
	r.Status = "ok"
	if out.IsError {
		r.Status = "tool_error"
	}
	r.Data = Redact(raw)
	return r
}

func containsCredential(raw []byte, secrets []string) bool {
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		escaped, _ := json.Marshal(secret)
		if bytes.Contains(raw, escaped[1:len(escaped)-1]) {
			return true
		}
	}
	return false
}
