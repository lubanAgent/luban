package mysql

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/google/uuid"
	"github.com/lubanAgent/luban/internal/app/skill"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"strings"
)

func lock(db *gorm.DB) *gorm.DB { return db.Clauses(clause.Locking{Strength: "UPDATE"}) }

type ownerRow struct {
	ID, OwnerID, HeadNo uint64
	Enabled, Deleted    bool
	ResourceKey         string
}

func lockedResource(tx *gorm.DB, k Catalog, id uint64) (ownerRow, error) {
	var r ownerRow
	cols := "id, owner_id, enabled, " + k.Singular + "_key AS resource_key"
	if k.Singular != "tool" {
		cols += ", head_no, is_deleted AS deleted"
	}
	err := lock(tx.Table(k.Table)).Select(cols).Where("id = ?", id).Take(&r).Error
	return r, err
}
func editable(tx *gorm.DB, k Catalog, m Member, id uint64) (ownerRow, error) {
	r, err := lockedResource(tx, k, id)
	if err != nil {
		return r, err
	}
	if r.Deleted {
		return r, gorm.ErrRecordNotFound
	}
	if !m.Admin() && m.ID != r.OwnerID {
		return r, Forbidden
	}
	return r, nil
}
func SetEnabled(db *gorm.DB, k Catalog, m Member, id uint64, on bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if _, err := editable(tx, k, m, id); err != nil {
			return err
		}
		return tx.Table(k.Table).Where("id = ?", id).Update("enabled", on).Error
	})
}

// SetExecutionRevision updates only the selected revision pointer. Saving a new
// revision changes head_no independently.
func SetExecutionRevision(db *gorm.DB, m Member, agentID, revisionNo uint64) error {
	return SetExecutionIfCurrent(db, m, agentID, revisionNo, nil)
}
func SetExecutionIfCurrent(db *gorm.DB, m Member, agentID, revisionNo uint64, epoch *uint64) error {
	k := catalog["agents"]
	return db.Transaction(func(tx *gorm.DB) error {
		if _, err := editable(tx, k, m, agentID); err != nil {
			return err
		}
		var selected struct{ ID uint64 }
		if err := tx.Table("tblLubanAgentRevision").Select("id").
			Where("agent_id=? AND revision_no=?", agentID, revisionNo).Take(&selected).Error; err != nil {
			return err
		}
		q := tx.Table(k.Table).Where("id=?", agentID)
		if epoch != nil {
			q = q.Where("execution_epoch=? AND enabled=1", *epoch)
		}
		updated := q.Updates(map[string]any{"trial_revision_id": selected.ID, "execution_epoch": gorm.Expr("execution_epoch+1")})
		if updated.Error == nil && updated.RowsAffected != 1 {
			return Conflict
		}
		return updated.Error
	})
}

func bindingAllowed(tx *gorm.DB, k Catalog, m Member, id uint64) error {
	r, err := lockedResource(tx, k, id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Invalid("绑定的资源不存在")
	}
	if err != nil {
		return err
	}
	if r.Deleted {
		return Invalid("绑定的资源已删除")
	}
	if !r.Enabled {
		return Invalid("绑定的资源已停用")
	}
	if m.Admin() || m.ID == r.OwnerID || (k.Singular == "tool" && isSystemKey(r.ResourceKey)) {
		return nil
	}
	return Forbidden
}
func bind(tx *gorm.DB, revisionID uint64, m Member, d Definition) error {
	seen := map[uint64]bool{}
	for _, b := range d.Skills {
		if b.DraftID != "" {
			return Invalid("正式版本不可引用草稿")
		}
		if seen[b.ID] {
			return Invalid("同一 Skill 只能选择一个修订")
		}
		seen[b.ID] = true
		if err := bindingAllowed(tx, catalog["skills"], m, b.ID); err != nil {
			return err
		}
		var row struct{ ID uint64 }
		err := tx.Table("tblLubanSkillRevision").Where("skill_id=? AND revision_no=?", b.ID, b.Revision).Take(&row).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return Invalid("Skill 修订不存在")
		}
		if err != nil {
			return err
		}
		if err := tx.Table("tblLubanAgentRevisionSkill").Create(map[string]any{"agent_revision_id": revisionID, "skill_id": b.ID, "skill_revision_id": row.ID}).Error; err != nil {
			return err
		}
	}
	seen = map[uint64]bool{}
	for _, id := range d.Tools {
		if seen[id] {
			return Invalid("工具重复绑定")
		}
		seen[id] = true
		if err := bindingAllowed(tx, catalog["tools"], m, id); err != nil {
			return err
		}
		if err := tx.Table("tblLubanAgentRevisionTool").Create(map[string]any{"agent_revision_id": revisionID, "tool_id": id}).Error; err != nil {
			return err
		}
	}
	return bindMCPConnections(tx, revisionID, m, d)
}
func toolValues(d Definition) map[string]any {
	return map[string]any{"name": d.Name, "description": d.Description, "kind": d.Kind, "impl_ref": d.ImplRef, "access_mode": d.AccessMode, "input_schema": string(d.InputSchema)}
}
func saveFiles(tx *gorm.DB, revisionID uint64, files []File) error {
	for _, f := range files {
		err := tx.Table("tblLubanSkillFile").Create(map[string]any{"skill_revision_id": revisionID, "relative_path": f.RelativePath, "bucket": f.Bucket, "object_key": f.ObjectKey, "size_bytes": f.SizeBytes, "media_type": f.MediaType, "sha256": f.SHA256}).Error
		if err != nil {
			return err
		}
	}
	return nil
}
func prepareFiles(ctx context.Context, objects skill.Objects, d Definition, existing []File) ([]File, error) {
	var result []File
	prior := map[string]File{}
	for _, f := range existing {
		prior[f.RelativePath] = f
	}
	for _, input := range d.Files {
		if input.Content == nil {
			source := input.SourcePath
			if source == "" {
				source = input.Path
			}
			old, ok := prior[source]
			if !ok {
				return nil, Invalid("要保留的附件不在原修订中")
			}
			old.RelativePath = input.Path
			result = append(result, old)
			continue
		}
		if objects == nil {
			return nil, Invalid("当前实例尚未配置 COS")
		}
		bucket, key, media, sum, err := objects.Put(ctx, *input.Content)
		if err != nil {
			return nil, Problem{502, "附件上传失败，请重试"}
		}
		result = append(result, File{RelativePath: input.Path, SizeBytes: len(*input.Content), ObjectKey: key, Bucket: bucket, MediaType: media, SHA256: hex.EncodeToString(sum)})
	}
	return result, nil
}
func Save(db *gorm.DB, objects skill.Objects, k Catalog, m Member, id uint64, d Definition) (uint64, error) {
	if k.Singular == "agent" && id == 0 && d.Key == "" {
		d.Key = "agent-" + uuid.NewString()
	}

	if k.Singular == "tool" && (isSystemKey(d.Key) || d.Kind == "system") {
		return 0, Invalid("系统工具契约由平台维护，可调整启用状态")
	}
	if k.Singular == "tool" && d.Kind == "mcp" {
		return 0, Invalid("MCP 工具由远端服务提供")
	}
	if err := d.validate(k.Singular + "s"); err != nil {
		return 0, err
	}
	var files []File
	if k.Singular == "skill" {
		var prior []File
		if id != 0 {
			old, err := Get(db, k, m, id, 0)
			if err != nil {
				return 0, err
			}
			if old.Deleted {
				return 0, gorm.ErrRecordNotFound
			}
			if !m.Admin() && old.OwnerID != m.ID {
				return 0, Forbidden
			}
			if old.HeadNo != d.Base {
				return 0, Conflict
			}
			prior = old.Attachments
			if d.Files == nil {
				for _, f := range prior {
					d.Files = append(d.Files, FileInput{Path: f.RelativePath})
				}
			}
		}
		var err error
		files, err = prepareFiles(db.Statement.Context, objects, d, prior)
		if err != nil {
			return 0, err
		}
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		if k.Singular == "agent" {
			d.Flow = d.Steps()
			if err := lockReferences(tx, m, d, Definition{}, false); err != nil {
				return err
			}
		}
		var head uint64
		if id == 0 {
			if d.Base != 0 {
				return Conflict
			}
			values := map[string]any{}
			if k.Singular == "tool" {
				values = toolValues(d)
			}
			values["owner_id"] = m.ID
			values[k.Singular+"_key"] = d.Key
			if err := tx.Table(k.Table).Create(values).Error; err != nil {
				return err
			}
			var row struct{ ID uint64 }
			if err := tx.Table(k.Table).Where(k.Singular+"_key=?", d.Key).Take(&row).Error; err != nil {
				return err
			}
			id = row.ID
			if k.Singular == "tool" {
				return nil
			}
		} else {
			r, err := editable(tx, k, m, id)
			if err != nil {
				return err
			}
			if r.ResourceKey != d.Key {
				return Invalid("资源标识创建后不可修改")
			}
			if !r.Enabled {
				return Invalid("请先启用资源")
			}
			head = r.HeadNo
			if k.Singular == "tool" {
				var count int64
				if err := tx.Table("tblLubanAgentRevisionTool").Where("tool_id=?", id).Count(&count).Error; err != nil {
					return err
				}
				draftErr := protectDraft(tx, "tool", id, "")
				if draftErr != nil && !errors.Is(draftErr, draftReferenced) {
					return draftErr
				}
				if count > 0 || draftErr != nil {
					var old struct{ Kind, ImplRef, AccessMode, InputSchema string }
					if err := tx.Table(k.Table).Where("id=?", id).Take(&old).Error; err != nil {
						return err
					}
					if old.Kind != d.Kind || old.ImplRef != d.ImplRef || old.AccessMode != d.AccessMode || !sameJSON(old.InputSchema, d.InputSchema) {
						return Invalid("工具已被引用，变更接口契约请登记新标识")
					}
				}
				return tx.Table(k.Table).Where("id=?", id).Updates(toolValues(d)).Error
			}
		}
		if head != d.Base {
			return Conflict
		}
		return writeRevision(tx, k, m, id, head, d, files, nil)
	})
	return id, err
}
func sameJSON(old string, new json.RawMessage) bool {
	return normalizedJSON(old) == normalizedJSON(string(new))
}

func normalizedJSON(s string) string {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return ""
	}
	b, _ := json.Marshal(v)
	return string(b)
}

type revisionMetadata struct {
	draftID, note         string
	baseID                uint64
	saveHash, contentHash []byte
}

func writeRevision(tx *gorm.DB, k Catalog, m Member, id, head uint64, d Definition, files []File, meta *revisionMetadata) error {
	if k.Singular == "agent" && !TrialTextSchema(d.InputSchema) {
		if workflowFieldsSupported(d.InputSchema) {
			var err error
			d.InputSchema, err = requireWorkflowFields(d.InputSchema)
			if err != nil {
				return err
			}
		} else {
			// A Workflow may carry forward an unchanged historical input format.
			if head == 0 {
				return Invalid("表单字段只支持文本和文件")
			}
			var prior struct{ InputSchema string }
			if err := tx.Table("tblLubanAgentRevision").Select("input_schema").Where("agent_id=? AND revision_no=?", id, head).Take(&prior).Error; err != nil {
				return err
			}
			if !sameJSON(prior.InputSchema, d.InputSchema) {
				return Invalid("表单字段只支持文本和文件")
			}
		}
	}
	foreign := k.Singular + "_id"
	rev := map[string]any{foreign: id, "revision_no": head + 1, "name": d.Name, "description": d.Description, "created_by": m.ID}
	if meta != nil {
		rev["change_note"], rev["base_revision_id"] = meta.note, meta.baseID
		rev["source_draft_id"], rev["save_hash"], rev["content_hash"] = meta.draftID, meta.saveHash, meta.contentHash
	}

	if k.Singular == "skill" {
		rev["instructions"] = d.Instructions
	} else {
		flow := append([]FlowStep(nil), d.Flow...)
		for i := range flow {
			flow[i].FunctionID = 0
		}
		if meta == nil && head > 0 && d.ModelKeyCipher == "" {
			var prior struct{ AgentConfig []byte }
			if err := tx.Table("tblLubanAgentRevision").Select("agent_config").Where("agent_id=? AND revision_no=?", id, head).Take(&prior).Error; err != nil {
				return err
			}
			var old agentSettings
			if err := json.Unmarshal(prior.AgentConfig, &old); err != nil {
				return err
			}
			if d.BaseURL == "" {
				d.BaseURL = old.BaseURL
			}
			if d.BaseURL == old.BaseURL {
				d.ModelKeyCipher = old.ModelKeyCipher
			} else if old.ModelKeyCipher != "" {
				return Invalid("更换网关地址时，请重新填写 API Key")
			}
		}

		cfg, err := json.Marshal(agentSettings{
			BaseURL: d.BaseURL, ModelKeyCipher: d.ModelKeyCipher,
			Artifacts: d.Artifacts, Mode: d.Mode, Flow: flow,
			ProjectKey: d.ProjectKey, SourceAppKey: d.SourceAppKey,
		})
		if err != nil {
			return err
		}
		rev["agent_config"] = string(cfg)
		rev["input_schema"] = string(d.InputSchema)
		if len(d.OutputSchema) > 0 && string(d.OutputSchema) != "null" {
			rev["output_schema"] = string(d.OutputSchema)
		}
	}
	if err := tx.Table(k.Table + "Revision").Create(rev).Error; err != nil {
		return err
	}
	var row struct{ ID uint64 }
	if err := tx.Table(k.Table+"Revision").Where(foreign+"=? AND revision_no=?", id, head+1).Take(&row).Error; err != nil {
		return err
	}
	if k.Singular == "skill" {
		if err := saveFiles(tx, row.ID, files); err != nil {
			return err
		}
	} else {
		if err := bind(tx, row.ID, m, d); err != nil {
			return err
		}
		if err := bindFunctions(tx, row.ID, m, d.Flow); err != nil {
			return err
		}
	}
	return tx.Table(k.Table).Where("id=?", id).Update("head_no", head+1).Error
}
