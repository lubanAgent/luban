package mysql

import "gorm.io/gorm"

type BindingSummary struct {
	ID          uint64 `json:"id"`
	Revision    uint64 `json:"revision,omitempty"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Enabled     bool   `json:"enabled"`
	Deleted     bool   `json:"deleted,omitempty"`
}

type AgentBindings struct {
	Skills []BindingSummary `json:"skills"`
	Tools  []BindingSummary `json:"tools"`
	MCP    []BindingSummary `json:"mcp_connections,omitempty"`
}

// ListAgentBindings reads only the visible resources referenced by this Agent revision.
func ListAgentBindings(db *gorm.DB, actor Member, definition Definition) (AgentBindings, error) {
	result := AgentBindings{Skills: []BindingSummary{}, Tools: []BindingSummary{}}
	skills := make(map[SkillBinding]struct{})
	tools := make(map[uint64]struct{})
	add := func(skillRefs []SkillBinding, toolIDs []uint64) {
		for _, ref := range skillRefs {
			skills[ref] = struct{}{}
		}
		for _, id := range toolIDs {
			tools[id] = struct{}{}
		}
	}
	add(definition.Skills, definition.Tools)
	for _, step := range definition.Flow {
		add(step.Skills, step.Tools)
	}
	if len(skills) > 0 {
		keys := make([][]any, 0, len(skills))
		for ref := range skills {
			keys = append(keys, []any{ref.ID, ref.Revision})
		}
		err := scope(db.Table("tblLubanSkill AS r"), actor).
			Joins("JOIN tblLubanSkillRevision v ON v.skill_id=r.id").
			Select("r.id, v.revision_no AS revision, v.name, COALESCE(v.description, '') AS description, r.enabled, r.is_deleted AS deleted").
			Where("(r.id, v.revision_no) IN ?", keys).Scan(&result.Skills).Error
		if err != nil {
			return result, err
		}
	}
	if len(tools) > 0 {
		ids := make([]uint64, 0, len(tools))
		for id := range tools {
			ids = append(ids, id)
		}
		err := resources(db, catalog["tools"], actor, "COALESCE(r.description, '') AS description").
			Where("r.id IN ?", ids).Scan(&result.Tools).Error
		if err != nil {
			return result, err
		}
	}
	if actor.Admin() && len(definition.MCPConnections) > 0 {
		if err := db.Table(connectionTable).Select("id, connection_key AS name, enabled").
			Where("id IN ?", definition.MCPConnections).Scan(&result.MCP).Error; err != nil {
			return result, err
		}
	}
	return result, nil
}
