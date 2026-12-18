package run

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/internal/app/mcpclient"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	sdk "github.com/lubanAgent/luban/sdk"
	"gorm.io/gorm"
)

type remoteTool struct {
	spec   mcpclient.ToolSpec
	conn   store.MCPConnection
	actor  store.Member
	db     *gorm.DB
	config mcpclient.Config
}

var nameChars = regexp.MustCompile("[^a-zA-Z0-9_-]")

func (t remoteTool) Name() string {
	label := nameChars.ReplaceAllString(t.spec.Name, "_")
	digest := sha256.Sum256([]byte(t.spec.Name))
	prefix := fmt.Sprintf("mcp_%d_%x_", t.conn.ID, digest[:8])
	if len(prefix)+len(label) > 64 {
		label = label[:64-len(prefix)]
	}
	return prefix + label
}

func (t remoteTool) Description() string {
	return strings.TrimSpace(t.conn.ConnectionKey + " / " + t.spec.Name + " " + t.spec.Description)
}

func (t remoteTool) Input() any { return t.spec.Input }

func (t remoteTool) Invoke(c *gin.Context, input any) (any, error) {
	ctx := sdk.Context(c)
	conn, err := store.GetMCPConnection(t.db.WithContext(ctx), t.actor, t.conn.ID)
	if err != nil || !conn.Enabled || conn.Endpoint != t.conn.Endpoint ||
		!bytes.Equal(conn.RequestConfig, t.conn.RequestConfig) {
		return map[string]string{"status": "unavailable", "message": "MCP 连接已停用或配置已更新"}, nil
	}
	return t.config.Call(ctx, conn, t.spec, input.(json.RawMessage)), nil
}

type mcpTrace struct{ sdk.TraceWriter }

func (w mcpTrace) WriteTrace(c *gin.Context, event sdk.TraceEvent) {
	event.Input = mcpclient.Redact(event.Input)
	event.Output = mcpclient.Redact(event.Output)
	w.TraceWriter.WriteTrace(c, event)
}
