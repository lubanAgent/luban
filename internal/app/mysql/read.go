package mysql

import (
	"encoding/json"

	"time"

	"gorm.io/gorm"
)

func scope(db *gorm.DB, m Member) *gorm.DB {
	if m.Admin() {
		return db
	}
	return db.Where("r.owner_id = ?", m.ID)
}
func resources(db *gorm.DB, k Catalog, m Member, extraColumns ...string) *gorm.DB {
	query := db.Table(k.Table + " AS r").Joins("JOIN tblLubanMember owner ON owner.id=r.owner_id")
	cols := "r.id, r." + k.Singular + "_key AS resource_key, r.owner_id, owner.login_name AS owner, r.enabled, "
	if k.Singular == "tool" {
		cols += "r.name, 0 AS head_no"
	} else {
		query = query.Joins("LEFT JOIN tblLubanWorkspaceDraft draft ON draft.resource_kind=? AND draft.resource_id=r.id", k.Singular)
		query = query.Joins("LEFT JOIN " + k.Table + "Revision rev ON rev." + k.Singular + "_id=r.id AND rev.revision_no=r.head_no")
		cols += "COALESCE(rev.name,draft.name,'') AS name, r.head_no, draft.draft_id, draft.lock_version AS draft_version"
		cols += ", r.is_deleted AS deleted"
		if k.Singular == "agent" {
			query = query.Joins("LEFT JOIN tblLubanAgentRevision execution ON execution.id=r.trial_revision_id AND execution.agent_id=r.id")
			cols += ", r.execution_epoch, COALESCE(execution.revision_no, 0) AS execution_revision"
		}
	}
	query = query.Select(append([]string{cols}, extraColumns...))
	if k.Singular == "tool" && !m.Admin() {
		return query.Where("(r.owner_id=? OR (r.kind='system' AND r.tool_key IN ?))", m.ID, systemToolKeys)
	}
	return scope(query, m)
}
func List(db *gorm.DB, k Catalog, m Member) ([]Resource, error) {
	rows := []Resource{}
	query := resources(db, k, m)
	if k.Singular != "tool" {
		query = query.Where("r.is_deleted = 0")
	}
	err := query.Order("r.id DESC").Find(&rows).Error
	return rows, err
}
func get(db *gorm.DB, k Catalog, m Member, id uint64) (Resource, error) {
	var r Resource
	err := resources(db, k, m).Where("r.id = ?", id).Take(&r).Error
	return r, err
}

type RevisionSummary struct {
	ChangeNote string    `json:"change_note,omitempty"`
	RevisionNo uint64    `json:"revision"`
	Name       string    `json:"name"`
	Author     string    `json:"author"`
	CreatedAt  time.Time `json:"created_at"`
}

func ListRevisions(db *gorm.DB, k Catalog, m Member, id uint64) ([]RevisionSummary, error) {
	if _, err := get(db, k, m, id); err != nil {
		return nil, err
	}
	rows := []RevisionSummary{}
	err := db.Table(k.Table+"Revision AS rev").
		Select("rev.revision_no, rev.name, rev.change_note, rev.created_at, COALESCE(author.login_name, '') AS author").
		Joins("LEFT JOIN tblLubanMember author ON author.id = rev.created_by").
		Where("rev."+k.Singular+"_id = ?", id).
		Order("rev.revision_no DESC").Scan(&rows).Error
	return rows, err
}

type revision struct {
	ID                                     uint64
	RevisionNo                             uint64
	Name, Description, Instructions        string
	InputSchema, OutputSchema, AgentConfig []byte
}
type Detail struct {
	ManagedTool bool `json:"managed_tool,omitempty"`
	Resource
	Definition  Definition  `json:"definition"`
	Revision    uint64      `json:"revision"`
	Attachments []File      `json:"attachments"`
	References  []Reference `json:"references"`
}
type Reference struct {
	ID           uint64 `json:"id"`
	Key          string `json:"key"`
	Name         string `json:"name"`
	Revision     uint64 `json:"revision"`
	AgentDeleted bool   `json:"agent_deleted,omitempty"`
}

type SkillReference struct {
	Reference
	SkillRevision uint64 `json:"skill_revision"`
	Latest        bool   `json:"latest"`
}

const referenceColumns = "r.id, r.agent_key AS `key`, v.name, v.revision_no AS revision"

func agentReferenceQuery(db *gorm.DB, k Catalog, m Member) *gorm.DB {
	link := "tblLubanAgentRevisionTool"
	if k.Singular == "skill" {
		link = "tblLubanAgentRevisionSkill"
	}
	query := db.Table("tblLubanAgent AS r").
		Joins("JOIN tblLubanAgentRevision v ON v.agent_id = r.id").
		Joins("JOIN " + link + " b ON b.agent_revision_id = v.id")
	if k.Singular == "skill" {
		query = query.Joins("JOIN tblLubanSkillRevision sr ON sr.id = b.skill_revision_id AND sr.skill_id = b.skill_id")
	}
	return scope(query, m)
}

func ListSkillReferences(db *gorm.DB, m Member, id uint64) ([]SkillReference, error) {
	k := catalog["skills"]
	if _, err := get(db, k, m, id); err != nil {
		return nil, err
	}
	rows := []SkillReference{}
	err := agentReferenceQuery(db, k, m).
		Where("b.skill_id = ?", id).Order("r.id, v.revision_no DESC").
		Select(referenceColumns + ", sr.revision_no AS skill_revision, (v.revision_no = r.head_no) AS latest, r.is_deleted AS agent_deleted").
		Scan(&rows).Error
	return rows, err
}

func Get(db *gorm.DB, k Catalog, m Member, id, no uint64) (Detail, error) {
	r, err := get(db, k, m, id)
	if err != nil {
		return Detail{}, err
	}
	return resourceDetail(db, k, m, r, no)
}

// GetAgentResource authorizes an agent lookup without loading its revision configuration.
func GetAgentResource(db *gorm.DB, m Member, id uint64) (Resource, error) {
	return get(db, catalog["agents"], m, id)
}

func GetExecutionAgent(db *gorm.DB, m Member, id uint64) (Detail, error) {
	k := catalog["agents"]
	r, err := get(db, k, m, id)
	if err != nil {
		return Detail{}, err
	}
	if !r.Enabled || r.Deleted {
		return Detail{}, Invalid("此智能体已停用或删除")
	}
	if r.ExecutionRevision == 0 {
		return Detail{}, Problem{Status: 409, Message: "尚未指定执行版本，请在智能体版本页选择"}
	}
	return resourceDetail(db, k, m, r, r.ExecutionRevision)
}

func resourceDetail(db *gorm.DB, k Catalog, m Member, r Resource, no uint64) (Detail, error) {
	id := r.ID
	var err error
	out := Detail{Resource: r, Definition: Definition{Key: r.ResourceKey, Name: r.Name}}
	d := &out.Definition
	if k.Singular == "tool" {

		out.ManagedTool = isSystemKey(r.ResourceKey)
		var row struct {
			Description, Kind, ImplRef, AccessMode string
			InputSchema                            []byte
		}
		if err = db.Table(k.Table).Where("id = ?", id).Take(&row).Error; err != nil {
			return out, err
		}
		d.Description, d.Kind, d.ImplRef, d.AccessMode = row.Description, row.Kind, row.ImplRef, row.AccessMode
		d.InputSchema = row.InputSchema
	} else {
		if no == 0 {
			no = r.HeadNo
		}
		if no == 0 {
			return out, nil
		}
		var rev revision
		if err = db.Table(k.Table+"Revision").Where(k.Singular+"_id = ? AND revision_no = ?", id, no).Take(&rev).Error; err != nil {
			return out, err
		}
		out.Name = rev.Name
		out.Revision = no
		d.Base = no
		d.Name = rev.Name
		d.Description = rev.Description
		if k.Singular == "skill" {
			d.Instructions = rev.Instructions
			if err = db.Table("tblLubanSkillFile").Where("skill_revision_id = ?", rev.ID).Order("relative_path").Find(&out.Attachments).Error; err != nil {
				return out, err
			}
		} else {
			var cfg agentSettings
			if err = json.Unmarshal(rev.AgentConfig, &cfg); err != nil {
				return out, err
			}
			d.Mode, d.Flow = cfg.Mode, cfg.Flow
			d.ProjectKey = cfg.ProjectKey
			d.SourceAppKey = cfg.SourceAppKey
			d.BaseURL, d.ModelKeyCipher, d.HasModelKey = cfg.BaseURL, cfg.ModelKeyCipher, cfg.ModelKeyCipher != ""
			d.Artifacts = cfg.Artifacts
			if d.Mode == "" {
				d.Mode = "loop"
			}
			d.InputSchema, d.OutputSchema = rev.InputSchema, rev.OutputSchema
			if err = db.Table("tblLubanAgentRevisionTool").Where("agent_revision_id = ?", rev.ID).Order("tool_id").Pluck("tool_id", &d.Tools).Error; err != nil {
				return out, err
			}
			if err = db.Table(agentRevisionMCPTable).Where("agent_revision_id = ?", rev.ID).Order("connection_id").Pluck("connection_id", &d.MCPConnections).Error; err != nil {
				return out, err
			}
			err = db.Table("tblLubanAgentRevisionSkill b").Select("b.skill_id AS id, s.revision_no AS revision").Joins("JOIN tblLubanSkillRevision s ON s.id=b.skill_revision_id").Where("b.agent_revision_id = ?", rev.ID).Order("b.skill_id").Scan(&d.Skills).Error
			if err == nil && d.Mode == "loop" {
				if len(d.Flow) == 0 {
					d.Model, d.Prompt, d.ReasoningEffort, d.MaxLoopCount = cfg.Model, cfg.Prompt, cfg.ReasoningEffort, cfg.MaxLoopCount
					d.Flow = d.Steps()
				}
				d.projectLoop()
			}
			if err == nil && d.Mode == "workflow" {
				var bindings []functionBinding
				err = db.Table("tblLubanAgentRevisionFunction").Where("agent_revision_id = ?", rev.ID).Find(&bindings).Error
				for _, b := range bindings {
					if b.StepNo > 0 && b.StepNo <= len(d.Flow) {
						d.Flow[b.StepNo-1].FunctionID = b.FunctionID
					}
				}
			}
			if err == nil {
				setLegacyIDs(d.Flow, id, rev.ID)
			}
			return out, err
		}
	}
	cols := referenceColumns
	query := agentReferenceQuery(db, k, m).
		Where("b."+k.Singular+"_id = ?", id).Order("r.id, v.revision_no DESC")
	if k.Singular == "skill" {
		query = query.Where("sr.revision_no = ?", out.Revision)
		cols += ", r.is_deleted AS agent_deleted"
	}
	query = query.Select(cols)
	err = query.Scan(&out.References).Error
	return out, err
}
