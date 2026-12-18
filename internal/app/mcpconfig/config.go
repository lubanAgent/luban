package mcpconfig

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/http/httpguts"
)

type Config struct {
	URL        string            `json:"url"`
	Type       string            `json:"type"`
	Headers    map[string]string `json:"headers,omitempty"`
	EnvHeaders map[string]string `json:"env_http_headers,omitempty"`
	Source     json.RawMessage   `json:"source,omitempty"`
}

type Stored struct {
	Config
	Values map[string]string `json:"values,omitempty"`
}

type Variable struct {
	Name       string `json:"name"`
	Configured bool   `json:"configured"`
}

var placeholder = regexp.MustCompile(`\$\{([^{}$=\x00-\x20\x7f]{1,128})\}`)
var variableName = regexp.MustCompile(`^[^{}$=\x00-\x20\x7f]{1,128}$`)

type Inspection struct {
	Name        string
	Config      Config
	Connections []string
	Issue       string
}

func Parse(raw string, selected ...string) (string, Config, error) {
	name := ""
	if len(selected) > 0 {
		name = selected[0]
	}
	info, err := Inspect(raw, name)
	if err != nil {
		return "", Config{}, err
	}
	if info.Issue != "" {
		return "", Config{}, fmt.Errorf("%s", info.Issue)
	}
	return info.Name, info.Config, nil
}

// Inspect scans a JSON template independently of the transport and field validation.
func Inspect(raw, selected string) (Inspection, error) {
	if len(raw) > 32<<10 {
		return Inspection{}, fmt.Errorf("MCP JSON 超过 32 KiB")
	}
	raw = strings.TrimSpace(raw)
	if !json.Valid([]byte(raw)) {
		raw = "{" + raw + "}"
		if !json.Valid([]byte(raw)) {
			return Inspection{}, fmt.Errorf("请输入有效的 JSON")
		}
	}
	data := json.RawMessage(raw)
	var fields map[string]json.RawMessage
	_ = json.Unmarshal(data, &fields)
	info := Inspection{}
	candidates := make(map[string]json.RawMessage)
	wrapped := false
	for _, key := range []string{"mcpServers", "servers"} {
		if outer, ok := fields[key]; ok {
			if err := json.Unmarshal(outer, &candidates); err == nil && len(candidates) > 0 {
				wrapped = true
				break
			}
			candidates = make(map[string]json.RawMessage)
		}
	}
	if !wrapped && !hasConnectionFields(fields) {
		for key, value := range fields {
			var child map[string]json.RawMessage
			if json.Unmarshal(value, &child) == nil && hasConnectionFields(child) {
				candidates[key] = value
			}
		}
	}
	for key := range candidates {
		info.Connections = append(info.Connections, key)
	}
	slices.Sort(info.Connections)
	if len(candidates) == 1 && selected == "" {
		selected = info.Connections[0]
	}
	if len(candidates) > 0 {
		var ok bool
		data, ok = candidates[selected]
		if !ok {
			info.Config.Source = json.RawMessage(raw)
			info.Issue = "请选择要保存的 MCP 连接"
			return info, nil
		}
		info.Name = selected
	}
	info.Config.Source = data
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		info.Issue = "服务地址、传输类型与请求头须使用 MCP 配置对应的格式"
		return info, nil
	}
	c.Source = data
	c, err := normalize(c)
	info.Config = c
	if err != nil {
		info.Issue = err.Error()
	}
	return info, nil
}

func hasConnectionFields(fields map[string]json.RawMessage) bool {
	for _, key := range []string{"url", "type", "command", "headers", "env_http_headers"} {
		if _, ok := fields[key]; ok {
			return true
		}
	}
	return false
}

func normalize(c Config) (Config, error) {
	c.URL = strings.TrimSpace(c.URL)
	if c.Type == "" || c.Type == "streamable-http" {
		c.Type = "http"
	}
	if c.Type != "http" {
		return c, fmt.Errorf("此配置的传输方式为 %s，当前工作台支持远程 Streamable HTTP", c.Type)
	}
	if err := ValidateEndpointTemplate(c.URL); err != nil {
		return c, err
	}
	headers := make(map[string]string, len(c.Headers)+len(c.EnvHeaders))
	for key, value := range c.Headers {
		if err := validHeader(key, value); err != nil {
			return c, err
		}
		key = http.CanonicalHeaderKey(key)
		if _, duplicate := headers[key]; duplicate {
			return c, fmt.Errorf("请求头 %s 重复", key)
		}
		headers[key] = value
	}
	for key, variable := range c.EnvHeaders {
		if name, wrapped := strings.CutPrefix(variable, "${"); wrapped {
			if name, closed := strings.CutSuffix(name, "}"); closed {
				variable = name
			}
		}
		if !variableName.MatchString(variable) {
			return c, fmt.Errorf("env_http_headers 的 %s 须填写变量名或 ${VARIABLE_NAME}", key)
		}
		value := "${" + variable + "}"
		if err := validHeader(key, value); err != nil {
			return c, err
		}
		key = http.CanonicalHeaderKey(key)
		if old, exists := headers[key]; exists && old != value {
			return c, fmt.Errorf("请求头 %s 在两个字段中的配置冲突", key)
		}
		headers[key] = value
	}
	if len(headers) > 24 {
		return c, fmt.Errorf("最多配置 24 个请求头")
	}
	c.Headers, c.EnvHeaders = headers, nil
	return c, nil
}

func validHeader(name, value string) error {
	if !httpguts.ValidHeaderFieldName(name) || !httpguts.ValidHeaderFieldValue(value) || len(value) > 8192 {
		return fmt.Errorf("请求头名称或值格式无效")
	}
	switch strings.ToLower(name) {
	case "host", "connection", "proxy-connection", "proxy-authorization", "transfer-encoding",
		"upgrade", "keep-alive", "te", "trailer", "content-length", "content-type", "accept-encoding",
		"accept", "expect", "mcp-session-id", "mcp-protocol-version", "last-event-id":
		return fmt.Errorf("请求头 %s 由 MCP 客户端管理", name)
	}
	if strings.Contains(placeholder.ReplaceAllString(value, ""), "${") {
		return fmt.Errorf("请求头 %s 的变量格式无效，请使用 ${VARIABLE_NAME}", name)
	}
	return nil
}

func collectNames(value any, names map[string]bool) {
	switch v := value.(type) {
	case string:
		for _, match := range placeholder.FindAllStringSubmatch(v, -1) {
			if variableName.MatchString(match[1]) {
				names[match[1]] = true
			}
		}
	case []any:
		for _, item := range v {
			collectNames(item, names)
		}
	case map[string]any:
		for key, item := range v {
			collectNames(key, names)
			collectNames(item, names)
		}
	}
}

func sortedNames(set map[string]bool) []string {
	names := make([]string, 0, len(set))
	for name := range set {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func (c Config) Names() []string {
	set := make(map[string]bool)
	var root any
	if json.Unmarshal(c.Source, &root) == nil {
		collectNames(root, set)
	}
	collectNames(c.URL, set)
	for _, value := range c.Headers {
		collectNames(value, set)
	}
	return sortedNames(set)
}

func ValidateEndpointTemplate(endpoint string) error {
	if placeholder.MatchString(endpoint) {
		literal := placeholder.ReplaceAllString(endpoint, "")
		if !strings.ContainsAny(literal, "?#@") && !strings.Contains(literal, "${") {
			return nil
		}
	} else if validEndpoint(endpoint) {
		return nil
	}
	return fmt.Errorf("请提供有效的 HTTP MCP 地址，凭据请配置在请求头")
}

func validEndpoint(endpoint string) bool {
	u, err := url.ParseRequestURI(endpoint)
	return err == nil && u.Hostname() != "" && u.User == nil && u.RawQuery == "" && !u.ForceQuery &&
		!strings.Contains(endpoint, "#") && (u.Scheme == "http" || u.Scheme == "https")
}

func (s Stored) render(template string) (string, error) {
	names := make(map[string]bool)
	collectNames(template, names)
	for _, name := range sortedNames(names) {
		if s.Values[name] == "" {
			return "", fmt.Errorf("请填写 MCP 变量 %s", name)
		}
	}
	return placeholder.ReplaceAllStringFunc(template, func(ref string) string {
		return s.Values[ref[2:len(ref)-1]]
	}), nil
}

func (s Stored) Endpoint() (string, error) {
	endpoint, err := s.render(s.URL)
	if err != nil {
		return "", err
	}
	if !validEndpoint(endpoint) || strings.Contains(endpoint, "${") {
		return "", fmt.Errorf("变量替换后的 MCP 地址无效")
	}
	return endpoint, nil
}

func (s Stored) Resolve() (http.Header, []string, error) {
	secrets := make([]string, 0, len(s.Values)+len(s.Headers))
	for _, value := range s.Values {
		secrets = append(secrets, value)
	}
	headers := make(http.Header, len(s.Headers))
	for name, template := range s.Headers {
		value, err := s.render(template)
		if err != nil {
			return nil, nil, err
		}
		if !httpguts.ValidHeaderFieldValue(value) || len(value) > 8192 {
			return nil, nil, fmt.Errorf("请求头 %s 的值无效，须为 8192 字节以内的单行文本", name)
		}
		if name == "Cookie" {
			for _, item := range strings.Split(value, ";") {
				if _, token, ok := strings.Cut(strings.TrimSpace(item), "="); ok {
					secrets = append(secrets, token)
				}
			}
		}
		if name == "Authorization" {
			if _, token, ok := strings.Cut(value, " "); ok {
				secrets = append(secrets, token)
			}
		}
		headers.Set(name, value)
		secrets = append(secrets, value)
	}
	return headers, secrets, nil
}
