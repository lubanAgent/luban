package mysql

import (
	"net/http"

	"gorm.io/gorm"
)

func DeleteAgent(db *gorm.DB, actor Member, id uint64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		agents := catalog["agents"]
		if _, err := editable(tx, agents, actor, id); err != nil {
			return err
		}
		if err := removeDraft(tx, agents, id); err != nil {
			return err
		}
		return tx.Table(agents.Table).Where("id = ?", id).Updates(map[string]any{
			"enabled": false, "is_deleted": true,
		}).Error
	})
}

func blockDeletionWhenReferenced(query *gorm.DB, message string) error {
	var count int64
	if err := query.Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return Problem{Status: http.StatusConflict, Message: message}
	}
	return nil
}

func DeleteTool(db *gorm.DB, actor Member, id uint64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		tools := catalog["tools"]
		row, err := editable(tx, tools, actor, id)
		if err != nil {
			return err
		}

		if isSystemKey(row.ResourceKey) {
			return Invalid("该 Tool 随平台初始化，可在详情页停用")
		}
		if err := blockDeletionWhenReferenced(tx.Table("tblLubanAgentRevisionTool").Where("tool_id = ?", id), "此工具仍被 Agent 当前或历史版本引用，无法删除"); err != nil {
			return err
		}
		if err := protectDraft(tx, "tool", id, ""); err != nil {
			return err
		}
		return tx.Exec("DELETE FROM tblLubanTool WHERE id = ?", id).Error
	})
}

func DeleteWorkflowFunction(db *gorm.DB, actor Member, id uint64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var row WorkflowFunction
		if err := lockedCapability(tx, functionTable, id, actor, &row); err != nil {
			return err
		}
		if err := blockDeletionWhenReferenced(tx.Table("tblLubanAgentRevisionFunction").Where("function_id = ?", id), "此函数仍被 Workflow 当前或历史版本引用，无法删除"); err != nil {
			return err
		}
		if err := protectDraft(tx, "function", id, ""); err != nil {
			return err
		}
		return tx.Exec("DELETE FROM tblLubanWorkflowFunction WHERE id = ?", id).Error
	})
}

func DeleteMCPConnection(db *gorm.DB, actor Member, id uint64) error {
	if !actor.Admin() {
		return Forbidden
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var row MCPConnection
		if err := lockedCapability(tx, connectionTable, id, actor, &row); err != nil {
			return err
		}
		refs := tx.Table(agentRevisionMCPTable).Where("connection_id = ?", id)
		if err := blockDeletionWhenReferenced(refs, "此连接仍被智能体当前或历史版本引用，无法删除"); err != nil {
			return err
		}
		if err := protectDraft(tx, "mcp", id, ""); err != nil {
			return err
		}
		return tx.Exec("DELETE FROM tblLubanMCPConnection WHERE id = ?", id).Error
	})
}
