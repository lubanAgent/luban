package mysql

import "gorm.io/gorm"

const agentRevisionMCPTable = "tblLubanAgentRevisionMCP"

func bindMCPConnections(tx *gorm.DB, revisionID uint64, actor Member, d Definition) error {
	if len(d.MCPConnections) == 0 {
		return nil
	}
	if !actor.Admin() {
		return Forbidden
	}
	if len(d.MCPConnections) > 8 {
		return Invalid("每个修订最多绑定 8 个 MCP 连接")
	}
	seen := make(map[uint64]bool, len(d.MCPConnections))
	for _, id := range d.MCPConnections {
		if seen[id] {
			return Invalid("MCP 连接重复绑定")
		}
		seen[id] = true
		var conn MCPConnection
		if err := lockedCapability(tx, connectionTable, id, actor, &conn); err != nil {
			return err
		}
		if !conn.Enabled {
			return Invalid("MCP 连接已停用：" + conn.ConnectionKey)
		}
		if err := tx.Table(agentRevisionMCPTable).Create(map[string]any{
			"agent_revision_id": revisionID, "connection_id": id,
		}).Error; err != nil {
			return err
		}
	}
	return nil
}
