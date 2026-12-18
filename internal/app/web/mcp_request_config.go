package web

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/app/mcpconfig"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"golang.org/x/net/http/httpguts"
)

type mcpConnectionView struct {
	store.MCPConnection
	Type          string               `json:"type"`
	Headers       []string             `json:"header_names"`
	Variables     []mcpconfig.Variable `json:"variables"`
	Connections   []string             `json:"connections,omitempty"`
	Issue         string               `json:"connection_issue,omitempty"`
	Selected      string               `json:"config_name,omitempty"`
	ConfigJSON    map[string]any       `json:"config_json,omitempty"`
	TemplateSaved bool                 `json:"template_saved"`
}

func mcpView(conn store.MCPConnection, cfg mcpconfig.Stored) mcpConnectionView {
	view := mcpConnectionView{MCPConnection: conn, Type: "http", TemplateSaved: len(conn.RequestConfig) > 0}
	for name := range cfg.Headers {
		view.Headers = append(view.Headers, name)
	}
	slices.Sort(view.Headers)
	for _, name := range cfg.Names() {
		view.Variables = append(view.Variables, mcpconfig.Variable{Name: name, Configured: cfg.Values[name] != ""})
	}
	return view
}

func mcpConfigBinding(conn store.MCPConnection) []byte {
	return []byte("mcp-request-config\x00\x00" + conn.ConnectionKey + "\x00" + conn.Endpoint)
}

func (p *Platform) readMCPConfig(conn store.MCPConnection) (mcpconfig.Stored, error) {
	var cfg mcpconfig.Stored
	if len(conn.RequestConfig) == 0 {
		return cfg, nil
	}
	aead, err := p.modelCipher(false)
	if err != nil || len(conn.RequestConfig) < aead.NonceSize() {
		return cfg, store.Invalid("无法读取 MCP 配置，请核对部署主密钥")
	}
	n := aead.NonceSize()
	raw, err := aead.Open(nil, conn.RequestConfig[:n], conn.RequestConfig[n:], mcpConfigBinding(conn))
	if err != nil || json.Unmarshal(raw, &cfg) != nil {
		return cfg, store.Invalid("无法解密 MCP 配置，请核对部署主密钥")
	}
	return cfg, nil
}

func (p *Platform) storeMCPConfig(conn *store.MCPConnection, cfg mcpconfig.Stored) error {
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	aead, err := p.modelCipher(true)
	if err != nil {
		return fmt.Errorf("无法初始化 MCP 凭据存储")
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	conn.RequestConfig = aead.Seal(nonce, nonce, raw, mcpConfigBinding(*conn))
	return nil
}

const legacyMCPVariable = "MCP_BEARER_TOKEN"

func legacyMCPConfig(endpoint string) mcpconfig.Config {
	return mcpconfig.Config{URL: endpoint, Type: "http", Headers: map[string]string{"Authorization": "Bearer ${" + legacyMCPVariable + "}"}}
}

func (p *Platform) mcpConnectionDetail(c *gin.Context, id uint64) (mcpConnectionView, error) {
	row, err := store.GetMCPConnection(p.db(c), member(c), id)
	if err != nil {
		return mcpConnectionView{}, err
	}
	cfg, err := p.readMCPConfig(row)
	if err != nil {
		return mcpConnectionView{}, err
	}
	view := mcpView(row, cfg)
	if cfg.URL == "" {
		cfg.URL, cfg.Type = row.Endpoint, "http"
	}
	view.ConfigJSON = cfg.Display()
	return view, nil
}

func (p *Platform) mcpImportPreview(c *gin.Context) {
	if !member(c).Admin() {
		fail(c, store.Forbidden)
		return
	}
	var input struct {
		JSON       string `json:"config_json"`
		ConfigName string `json:"config_name"`
	}
	if !body(c, &input) {
		return
	}
	info, err := mcpconfig.Inspect(input.JSON, input.ConfigName)
	if err != nil {
		fail(c, store.Invalid(err.Error()))
		return
	}
	view := mcpView(store.MCPConnection{ConnectionKey: info.Name, Endpoint: info.Config.URL}, mcpconfig.Stored{Config: info.Config})
	view.Connections, view.Issue, view.Selected = info.Connections, info.Issue, info.Name
	c.JSON(http.StatusOK, view)
}

func (p *Platform) saveMCPConnection(c *gin.Context, id uint64, input mcpConnectionInput) (mcpConnectionView, error) {
	actor := member(c)
	if !actor.Admin() {
		return mcpConnectionView{}, store.Forbidden
	}
	conn := input.MCPConnection
	conn.ConnectionKey, conn.Endpoint = strings.TrimSpace(conn.ConnectionKey), strings.TrimSpace(conn.Endpoint)
	var old store.MCPConnection
	if id != 0 {
		var err error
		old, err = store.GetMCPConnection(p.db(c), actor, id)
		if err != nil {
			return mcpConnectionView{}, err
		}
	}
	cfg, err := p.readMCPConfig(old)
	prior := cfg
	if err != nil && strings.TrimSpace(input.JSON) == "" && input.Secret == "" {
		return mcpConnectionView{}, err
	}
	if strings.TrimSpace(input.JSON) != "" && input.Secret != "" {
		return mcpConnectionView{}, store.Invalid("请在 JSON 请求头变量中填写认证信息")
	}
	var restored bool
	update := input.Secret != "" || strings.TrimSpace(input.JSON) != "" || len(input.Values) > 0
	switch {
	case strings.TrimSpace(input.JSON) != "":
		name, template, err := mcpconfig.Parse(input.JSON, input.ConfigName)
		if err != nil {
			return mcpConnectionView{}, store.Invalid(err.Error())
		}
		if conn.ConnectionKey == "" {
			conn.ConnectionKey = name
		}
		template, restored, err = template.RestoreDisplay(cfg.Config)
		if err != nil {
			return mcpConnectionView{}, store.Invalid(err.Error())
		}
		conn.Endpoint = template.URL
		cfg.Config = template
	case input.Secret != "":
		if strings.TrimSpace(input.Secret) == "" {
			return mcpConnectionView{}, store.Invalid("请输入有效的 Bearer Token")
		}
		input.Values = map[string]string{legacyMCPVariable: strings.TrimSpace(input.Secret)}
		cfg = mcpconfig.Stored{Config: legacyMCPConfig(conn.Endpoint)}
	case len(input.Values) > 0 && conn.Endpoint != old.Endpoint:
		return mcpConnectionView{}, store.Invalid("更换服务地址时请重新导入 JSON 并填写变量")
	}
	if update {
		names := cfg.Names()
		values := make(map[string]string, len(names))
		for _, name := range names {
			if conn.Endpoint == old.Endpoint && cfg.Values[name] != "" {
				values[name] = cfg.Values[name]
			}
			if value := input.Values[name]; value != "" {
				if len(value) > 8192 || !httpguts.ValidHeaderFieldValue(value) {
					return mcpConnectionView{}, store.Invalid("变量 " + name + " 必须是 8192 字节以内的单行文本")
				}
				values[name] = value
			}
		}
		for name := range input.Values {
			if !slices.Contains(names, name) {
				return mcpConnectionView{}, store.Invalid("变量不在 MCP 连接模板中")
			}
		}
		cfg.Values = values
		if strings.Contains(conn.Endpoint, "${") && len(prior.Values) > 0 {
			previousURL, _ := prior.Endpoint()
			nextURL, _ := cfg.Endpoint()
			if nextURL != previousURL {
				if restored || (strings.TrimSpace(input.JSON) == "" && cfg.HasMaskedHeaders()) {
					return mcpConnectionView{}, store.Invalid("服务地址已更换，请重新填写 JSON 中遮罩的值")
				}
				for name := range cfg.Values {
					if input.Values[name] == "" {
						delete(cfg.Values, name)
					}
				}
			}
		}
		conn.PreviousRequestConfig = old.RequestConfig
		if err := p.storeMCPConfig(&conn, cfg); err != nil {
			return mcpConnectionView{}, err
		}
	}
	row, err := store.SaveMCPConnection(p.db(c), actor, id, conn)
	return mcpView(row, cfg), err
}

type mcpConnectionInput struct {
	ConfigName string `json:"config_name"`
	store.MCPConnection
	Secret string            `json:"secret"`
	JSON   string            `json:"config_json"`
	Values map[string]string `json:"variables"`
}
