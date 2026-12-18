package mysql

import (
	"time"

	"gorm.io/gorm"
)

type AgentListItem struct {
	Resource
	Description string           `json:"description"`
	CreatedBy   string           `json:"created_by"`
	CreatedAt   time.Time        `json:"created_at"`
	RevisionID  uint64           `json:"-"`
	Skills      []CatalogBinding `gorm:"-" json:"skills"`
	Tools       []CatalogBinding `gorm:"-" json:"tools"`
}

type CatalogBinding struct {
	ID              uint64 `json:"id"`
	Name            string `json:"name"`
	Revision        uint64 `json:"revision,omitempty"`
	AgentRevisionID uint64 `json:"-"`
	OwnerID         uint64 `json:"-"`
}

func ListAgentCatalog(db *gorm.DB, m Member) ([]AgentListItem, error) {
	rows := []AgentListItem{}
	err := resources(db, catalog["agents"], m, "COALESCE(rev.description, '') AS description",
		"rev.id AS revision_id", "r.created_at", "COALESCE(creator.login_name, '') AS created_by").
		Joins("LEFT JOIN tblLubanAgentRevision first_rev ON first_rev.agent_id = r.id AND first_rev.revision_no = 1").
		Joins("LEFT JOIN tblLubanMember creator ON creator.id = first_rev.created_by").
		Where("r.is_deleted = 0").Order("r.id DESC").Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	revisions := make([]uint64, 0, len(rows))
	byRevision := make(map[uint64]*AgentListItem, len(rows))
	for i := range rows {
		row := &rows[i]
		revisions = append(revisions, row.RevisionID)
		byRevision[row.RevisionID] = row
		row.Skills, row.Tools = []CatalogBinding{}, []CatalogBinding{}
	}

	var skills, tools []CatalogBinding
	err = db.Table("tblLubanAgentRevisionSkill b").
		Select("b.agent_revision_id, b.skill_id AS id, sr.name, sr.revision_no AS revision, s.owner_id").
		Joins("JOIN tblLubanSkill s ON s.id = b.skill_id").
		Joins("JOIN tblLubanSkillRevision sr ON sr.id = b.skill_revision_id AND sr.skill_id = b.skill_id").
		Where("b.agent_revision_id IN ?", revisions).Order("b.skill_id").Scan(&skills).Error
	if err != nil {
		return nil, err
	}
	err = db.Table("tblLubanAgentRevisionTool b").
		Select("b.agent_revision_id, b.tool_id AS id, t.name, t.owner_id").
		Joins("JOIN tblLubanTool t ON t.id = b.tool_id").
		Where("b.agent_revision_id IN ?", revisions).Order("b.tool_id").Scan(&tools).Error
	if err != nil {
		return nil, err
	}
	for _, skill := range skills {
		if !m.Admin() && skill.OwnerID != m.ID {
			skill.Name = ""
		}
		row := byRevision[skill.AgentRevisionID]
		row.Skills = append(row.Skills, skill)
	}
	for _, tool := range tools {
		if !m.Admin() && tool.OwnerID != m.ID {
			tool.Name = ""
		}
		row := byRevision[tool.AgentRevisionID]
		row.Tools = append(row.Tools, tool)
	}
	return rows, nil
}

type SkillListItem struct {
	Resource
	Description string           `json:"description"`
	References  []SkillListAgent `gorm:"-" json:"references"`
}

type SkillListAgent struct {
	SkillID      uint64 `json:"-"`
	ID           uint64 `json:"id"`
	Name         string `json:"name"`
	Revision     uint64 `json:"revision"`
	Latest       bool   `json:"latest"`
	AgentDeleted bool   `json:"agent_deleted,omitempty"`
}

func ListSkillCatalog(db *gorm.DB, m Member) ([]SkillListItem, error) {
	k := catalog["skills"]
	rows := []SkillListItem{}
	err := resources(db, k, m, "COALESCE(rev.description, '') AS description").
		Where("r.is_deleted = 0").Order("r.id DESC").Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return rows, err
	}
	ids := make([]uint64, 0, len(rows))
	byID := make(map[uint64]*SkillListItem, len(rows))
	for i := range rows {
		row := &rows[i]
		ids = append(ids, row.ID)
		byID[row.ID] = row
		row.References = []SkillListAgent{}
	}
	var refs []SkillListAgent
	err = agentReferenceQuery(db, k, m).
		Joins("JOIN tblLubanAgentRevision current_rev ON current_rev.agent_id = r.id AND current_rev.revision_no = r.head_no").
		Select("b.skill_id, r.id, current_rev.name, MAX(v.revision_no) AS revision, (MAX(v.revision_no) = r.head_no) AS latest, r.is_deleted AS agent_deleted").
		Where("b.skill_id IN ?", ids).Group("b.skill_id, r.id, current_rev.name, r.head_no, r.is_deleted").
		Order("latest DESC, r.id DESC").Scan(&refs).Error
	if err != nil {
		return nil, err
	}
	for _, ref := range refs {
		row := byID[ref.SkillID]
		row.References = append(row.References, ref)
	}
	return rows, nil
}

type ToolListItem struct {
	Resource
	Description string    `json:"description"`
	Kind        string    `json:"kind"`
	AccessMode  string    `json:"access_mode"`
	CreatedAt   time.Time `json:"created_at"`
	AgentCount  int       `json:"agent_count"`
}

func ListToolCatalog(db *gorm.DB, m Member) ([]ToolListItem, error) {
	k := catalog["tools"]
	query := resources(db, k, m, "COALESCE(r.description, '') AS description", "r.kind", "r.access_mode", "r.created_at")
	rows := []ToolListItem{}
	if err := query.Order("r.id DESC").Scan(&rows).Error; err != nil || len(rows) == 0 {
		return rows, err
	}
	ids := make([]uint64, 0, len(rows))
	byID := make(map[uint64]*ToolListItem, len(rows))
	for i := range rows {
		ids = append(ids, rows[i].ID)
		byID[rows[i].ID] = &rows[i]
	}
	var refs []struct {
		ToolID     uint64
		AgentCount int
	}
	err := agentReferenceQuery(db, k, m).Select("b.tool_id, COUNT(DISTINCT r.id) AS agent_count").
		Where("b.tool_id IN ?", ids).Group("b.tool_id").Scan(&refs).Error
	for _, ref := range refs {
		byID[ref.ToolID].AgentCount = ref.AgentCount
	}
	return rows, err
}

func ListMCPReferences(db *gorm.DB, actor Member, id uint64) ([]Reference, error) {
	if _, err := GetMCPConnection(db, actor, id); err != nil {
		return nil, err
	}
	refs := []Reference{}
	err := db.Table("tblLubanAgent AS r").
		Joins("JOIN tblLubanAgentRevision v ON v.agent_id = r.id").
		Joins("JOIN "+agentRevisionMCPTable+" b ON b.agent_revision_id = v.id").
		Select(referenceColumns+", r.is_deleted AS agent_deleted").
		Where("b.connection_id = ?", id).Order("r.id, v.revision_no DESC").Scan(&refs).Error
	return refs, err
}
