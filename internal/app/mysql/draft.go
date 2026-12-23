package mysql

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	driver "github.com/go-sql-driver/mysql"
	"github.com/google/uuid"
	"github.com/lubanAgent/luban/internal/app/skill"
	"gorm.io/gorm"
)

const draftTable = "tblLubanWorkspaceDraft"

type Draft struct {
	Detail
	LockVersion    uint64    `json:"lock_version"`
	BaseRevision   uint64    `json:"base_revision"`
	BaseRevisionID uint64    `json:"-"`
	BaseHeadNo     uint64    `json:"base_head_no"`
	UpdatedBy      uint64    `json:"updated_by"`
	UpdatedAt      time.Time `json:"updated_at"`
}

type draftRow struct {
	ResourceKind                                                   string
	ResourceID, BaseRevisionID, BaseHeadNo, LockVersion, UpdatedBy uint64
	DraftID                                                        string
	Body, SecretCipher                                             []byte
	UpdatedAt                                                      time.Time
}

// Never decode the private manifest or encrypted key from browser input.
type draftBody struct {
	Format     int
	Definition Definition
	Manifest   []FrozenFile
}

func draftScope(db *gorm.DB, k Catalog, id uint64) *gorm.DB {
	return db.Table(draftTable).Where("resource_kind=? AND resource_id=?", k.Singular, id)
}

func unpackDraft(row draftRow, r Resource) (Draft, error) {
	var b draftBody
	if err := json.Unmarshal(row.Body, &b); err != nil || b.Format != 1 {
		return Draft{}, Invalid("草稿格式无法识别，请检查版本")
	}
	r.DraftID, r.DraftVersion = row.DraftID, row.LockVersion
	r.Name = b.Definition.Name
	b.Definition.ModelKeyCipher = string(row.SecretCipher)
	b.Definition.HasModelKey = len(row.SecretCipher) > 0
	return Draft{
		Detail:         Detail{Resource: r, Definition: b.Definition, Revision: b.Definition.Base, Attachments: ThawFiles(b.Manifest)},
		BaseRevisionID: row.BaseRevisionID, BaseRevision: b.Definition.Base, BaseHeadNo: row.BaseHeadNo,
		LockVersion: row.LockVersion, UpdatedBy: row.UpdatedBy, UpdatedAt: row.UpdatedAt,
	}, nil
}

func ReadDraft(db *gorm.DB, k Catalog, m Member, id uint64) (Draft, error) {
	r, err := get(db, k, m, id)
	if err != nil {
		return Draft{}, err
	}
	if r.Deleted {
		return Draft{}, Missing
	}
	var row draftRow
	if err = draftScope(db, k, id).Take(&row).Error; err != nil {
		return Draft{}, err
	}
	return unpackDraft(row, r)
}

// ResolveSkills loads exactly the requested node set, including private object
// references. The caller freezes this content before enqueuing a task.
func ResolveSkills(db *gorm.DB, m Member, d Definition) ([]TrialSkill, error) {
	k := catalog["skills"]
	docs := make([]TrialSkill, 0, len(d.Skills))
	seen := map[uint64]bool{}
	for _, b := range d.Skills {
		if seen[b.ID] || b.ID == 0 || (b.DraftID == "") != (b.Revision > 0) {
			return nil, Invalid("Skill 来源无效或重复")
		}
		seen[b.ID] = true
		var detail Detail
		var err error
		if b.DraftID != "" {
			draft, e := ReadDraft(db, k, m, b.ID)
			if e != nil {
				return nil, e
			}
			if draft.DraftID != b.DraftID {
				return nil, Conflict
			}
			detail = draft.Detail
		} else {
			detail, err = Get(db, k, m, b.ID, b.Revision)
			if err != nil {
				return nil, err
			}
		}
		if detail.Deleted || !detail.Enabled || strings.TrimSpace(detail.Definition.Instructions) == "" {
			return nil, Invalid("绑定的 Skill 已停用、删除或缺少正文")
		}
		doc := TrialSkill{SkillID: b.ID, Revision: b.Revision, DraftID: b.DraftID, Key: detail.ResourceKey, OwnerID: detail.OwnerID, Enabled: true,
			Name: detail.Definition.Name, Description: detail.Definition.Description, Instructions: detail.Definition.Instructions,
			HasAttachments: len(detail.Attachments) > 0, Files: detail.Attachments}
		if b.DraftID != "" {
			doc.DraftVersion = detail.DraftVersion
		}
		docs = append(docs, doc)
	}
	return docs, nil
}

type DraftVersion struct {
	DraftID     string `json:"draft_id"`
	LockVersion uint64 `json:"lock_version"`
}

func (v DraftVersion) matches(d Draft) bool {
	return v.DraftID == d.DraftID && v.LockVersion == d.LockVersion && v.LockVersion > 0
}

func withDraftTx(db *gorm.DB, fn func(*gorm.DB) error) error {
	// Retry only known, rolled-back deadlocks, never a lost commit response.
	for attempts := 0; ; attempts++ {
		err := db.Transaction(fn, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
		var cause *driver.MySQLError
		if attempts >= 2 || !errors.As(err, &cause) || cause.Number != 1213 {
			return err
		}
		if err = db.Statement.Context.Err(); err != nil {
			return err
		}
	}
}

func (d *Definition) normalizeDraft() error {
	if len(d.Flow) > 64 {
		return Invalid("最多 64 个节点")
	}
	if d.Flow == nil && d.Mode != "workflow" {
		d.Mode = "loop"
		d.Flow = d.Steps()
	}
	d.Mode = "workflow"
	if len(d.Flow) == 1 && d.Flow[0].Type == "model" {
		d.Mode = "loop"
		d.projectLoop()
	}
	if len(d.InputSchema) == 0 || string(d.InputSchema) == "null" {
		d.InputSchema = json.RawMessage(`{"type":"string"}`)
	}
	d.Skills, d.Tools, d.MCPConnections = nil, nil, nil
	seen := map[uint64]SkillBinding{}
	if err := ensureNodeIDs(d.Flow); err != nil {
		return err
	}
	for i := range d.Flow {
		step := &d.Flow[i]
		for _, b := range step.Skills {
			if b.ID == 0 || (b.DraftID == "") != (b.Revision > 0) {
				return Invalid("请选择已保存的 Skill 版本或草稿")
			}
			if prior, ok := seen[b.ID]; ok {
				if prior != b {
					return Invalid("各节点使用同一 Skill 时必须选择同一个版本或草稿")
				}
			} else {
				d.Skills = append(d.Skills, b)
				seen[b.ID] = b
			}
		}
		for _, id := range step.Tools {
			if !slices.Contains(d.Tools, id) {
				d.Tools = append(d.Tools, id)
			}
		}
		for _, id := range step.MCPConnections {
			if !slices.Contains(d.MCPConnections, id) {
				d.MCPConnections = append(d.MCPConnections, id)
			}
		}
	}
	return nil
}

func draftValues(d Definition, files []File, m Member) (map[string]any, error) {
	d.Files = nil
	body, err := json.Marshal(draftBody{1, d, FreezeFiles(files)})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(append(append([]byte(nil), body...), d.ModelKeyCipher...))
	return map[string]any{"body": string(body), "secret_cipher": []byte(d.ModelKeyCipher), "content_hash": sum[:], "name": d.Name, "updated_by": m.ID}, nil
}

func replaceDraft(tx *gorm.DB, k Catalog, prior Draft, m Member, d Definition, files []File) error {
	values, err := draftValues(d, files, m)
	if err != nil {
		return err
	}
	values["lock_version"] = prior.LockVersion + 1
	result := draftScope(tx, k, prior.ID).Where("draft_id=? AND lock_version=?", prior.DraftID, prior.LockVersion).Updates(values)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected != 1 {
		return Conflict
	}
	return nil
}

// SaveDraft accepts incomplete definitions. Files are prepared before the
// transaction and only server-owned immutable objects may be reused.
func SaveDraft(db *gorm.DB, objects skill.Objects, k Catalog, m Member, id uint64, in Definition, expected *DraftVersion) (Draft, error) {
	var prior Draft
	var files []File
	var source Detail
	var err error
	if id == 0 {
		if k.Singular == "agent" && in.Key == "" {
			in.Key = "agent-" + uuid.NewString()
		}
		in.Base = 0
	} else if expected == nil {
		source, err = Get(db, k, m, id, in.Base)
		if err != nil {
			return Draft{}, err
		}
		if source.Deleted || source.Revision == 0 {
			return Draft{}, Missing
		}
		in, files = source.Definition, source.Attachments
	} else {
		prior, err = ReadDraft(db, k, m, id)
		if err != nil {
			return Draft{}, err
		}
		if !expected.matches(prior) {
			return Draft{}, Conflict
		}
		if in.Key == "" {
			in.Key = prior.ResourceKey
		}
		if in.Key != prior.ResourceKey {
			return Draft{}, Invalid("资源标识创建后不可修改")
		}
		in.Base = prior.BaseRevision
		files = prior.Attachments
		if in.ModelKeyCipher == "" && in.BaseURL == prior.Definition.BaseURL {
			in.ModelKeyCipher = prior.Definition.ModelKeyCipher
		}
	}
	if !validKey.MatchString(in.Key) {
		return Draft{}, Invalid("资源标识格式无效")
	}
	if utf8.RuneCountInString(in.Name) > 160 || len(in.Description) > 60000 {
		return Draft{}, Invalid("名称或说明过长")
	}
	if k.Singular == "agent" {
		if err = in.normalizeDraft(); err != nil {
			return Draft{}, err
		}
		in.HasModelKey = in.ModelKeyCipher != ""
	} else if in.Files != nil {
		if err = validateSkillFiles(in.Files); err != nil {
			return Draft{}, err
		}
		files, err = prepareFiles(db.Statement.Context, objects, in, files)
		if err != nil {
			return Draft{}, err
		}
	}
	var result Draft
	originalID := id
	err = withDraftTx(db, func(tx *gorm.DB) error {
		id := originalID
		if k.Singular == "agent" {
			var old Definition
			if expected != nil {
				old = prior.Definition
			}
			if err := lockReferences(tx, m, in, old, true); err != nil {
				return err
			}
		}
		var head uint64
		if id == 0 {
			if err := tx.Table(k.Table).Create(map[string]any{k.Singular + "_key": in.Key, "owner_id": m.ID}).Error; err != nil {
				return err
			}
			if err := tx.Table(k.Table).Select("id").Where(k.Singular+"_key=?", in.Key).Take(&id).Error; err != nil {
				return err
			}
		} else {
			r, e := editable(tx, k, m, id)
			if e != nil {
				return e
			}
			head = r.HeadNo
		}
		if expected != nil {
			if err := replaceDraft(tx, k, prior, m, in, files); err != nil {
				return err
			}
		} else {
			if err := insertDraft(tx, k, m, id, head, in, files); err != nil {
				return err
			}
		}
		result, err = ReadDraft(tx, k, m, id)
		return err
	})
	return result, err
}

func removeDraft(tx *gorm.DB, k Catalog, id uint64) error {
	return draftScope(tx, k, id).Delete(&draftRow{}).Error
}
func DiscardDraft(db *gorm.DB, k Catalog, m Member, id uint64, v DraftVersion) error {
	return withDraftTx(db, func(tx *gorm.DB) error {
		r, err := editable(tx, k, m, id)
		if err != nil {
			return err
		}
		d, err := ReadDraft(tx, k, m, id)
		if err != nil {
			return err
		}
		if !v.matches(d) {
			return Conflict
		}
		if k.Singular == "skill" {
			if err := protectDraft(tx, "skill", id, d.DraftID); err != nil {
				return err
			}
		}
		if err := removeDraft(tx, k, id); err != nil {
			return err
		}
		if r.HeadNo == 0 {
			return tx.Table(k.Table).Where("id=?", id).Updates(map[string]any{"enabled": false, "is_deleted": true}).Error
		}
		return nil
	})
}

func insertDraft(tx *gorm.DB, k Catalog, m Member, id, head uint64, in Definition, files []File) error {
	values, e := draftValues(in, files, m)
	if e != nil {
		return e
	}
	if in.Base > 0 {
		var rev revision
		if err := tx.Table(k.Table+"Revision").Select("id").Where(k.Singular+"_id=? AND revision_no=?", id, in.Base).Take(&rev).Error; err != nil {
			return err
		}
		values["base_revision_id"] = rev.ID
	}
	values["draft_id"] = uuid.NewString()
	values["resource_id"], values["resource_kind"] = id, k.Singular
	values["base_head_no"], values["created_by"] = head, m.ID
	if err := tx.Table(draftTable).Create(values).Error; err != nil {
		if errors.Is(err, gorm.ErrDuplicatedKey) {
			return Conflict
		}
		return err
	}
	return nil
}

func ensureNodeIDs(flow []FlowStep) error {
	ids := map[string]bool{}
	for i := range flow {
		step := &flow[i]
		if step.NodeUID == "" {
			step.NodeUID = uuid.NewString()
		}
		if u, err := uuid.Parse(step.NodeUID); err != nil || u.String() != step.NodeUID || ids[step.NodeUID] {
			return Invalid("节点标识无效或重复")
		}
		ids[step.NodeUID] = true

	}
	return nil
}
