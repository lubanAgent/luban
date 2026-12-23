package mysql

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const modelTable = "tblLubanModel"

type Model struct {
	ID        uint64 `json:"id"`
	Name      string `gorm:"column:model_name" json:"name"`
	Type      string `gorm:"column:model_type" json:"type"`
	CreatedBy uint64 `json:"-"`
}

func ListModels(db *gorm.DB) ([]Model, error) {
	models := make([]Model, 0)
	err := db.Table(modelTable).Order("model_name").Find(&models).Error
	return models, err
}

func NormalizeModelName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 191 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return "", Invalid("模型名须为 1–191 个字符，不能包含控制字符")
	}
	return name, nil
}

// Share model locks until the revision is committed. A concurrent administrator
// must either see this revision or finish changing the catalog before we validate.
func lockAgentModels(tx *gorm.DB, steps []FlowStep) error { return lockModels(tx, steps, false) }

func lockModels(tx *gorm.DB, steps []FlowStep, allowUnknown bool) error {
	var names []string
	for _, step := range steps {
		if step.Type == "model" {
			names = append(names, step.Model)
		}
	}
	if len(names) == 0 {
		return nil
	}
	slices.Sort(names)
	names = slices.Compact(names)
	// Resolve names without locks, then lock the same primary records as the
	// admin mutation. A covering read on model_name alone can lock only its
	// secondary index, allowing a concurrent DELETE to check references too early.
	var ids []uint64
	if err := tx.Table(modelTable).Where("model_name IN ?", names).Pluck("id", &ids).Error; err != nil {
		return err
	}
	var models []Model
	if len(ids) > 0 {
		if err := tx.Table(modelTable).Clauses(clause.Locking{Strength: "SHARE"}).
			Where("id IN ?", ids).Order("id").Find(&models).Error; err != nil {
			return err
		}
	}
	if len(models) != len(ids) {
		return Conflict
	}
	for _, name := range names {
		if !allowUnknown && !slices.ContainsFunc(models, func(m Model) bool { return m.Name == name }) {
			return Invalid("模型未登记：" + name)
		}
	}
	return nil
}

// Model changes are infrequent. Read only matching metadata, including past
// revisions and flat Loop configurations, without searching prompts or secrets.
func protectModel(tx *gorm.DB, name string) error {
	if err := protectDraft(tx, "model", 0, name); err != nil {
		return err
	}
	var ref struct {
		AgentID    uint64
		RevisionNo uint64
		Name       string
	}
	result := tx.Table("tblLubanAgentRevision").Select("agent_id,revision_no,name").
		Where(`JSON_CONTAINS(agent_config, JSON_QUOTE(?), '$.model') OR
 JSON_CONTAINS(JSON_EXTRACT(agent_config, '$.flow[*].modelName'), JSON_QUOTE(?))`, name, name).
		Order("id DESC").Limit(1).Find(&ref)
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected > 0 {
		return Problem{409, fmt.Sprintf("模型已被智能体「%s」（ID %d，第 %d 版）引用，不能改名、更换协议或删除。请另行登记新模型。", ref.Name, ref.AgentID, ref.RevisionNo)}
	}
	return nil
}

func SaveModel(db *gorm.DB, m Member, id uint64, model Model) (Model, error) {
	if !m.Admin() {
		return Model{}, Forbidden
	}
	name, err := NormalizeModelName(model.Name)
	if err != nil {
		return Model{}, err
	}
	if model.Type != "openai" && model.Type != "anthropic" {
		return Model{}, Invalid("请选择 OpenAI 兼容或 Claude 兼容")
	}
	model = Model{ID: id, Name: name, Type: model.Type, CreatedBy: m.ID}
	if id == 0 {
		err = db.Table(modelTable).Create(&model).Error
	} else {
		err = db.Transaction(func(tx *gorm.DB) error {
			var current Model
			if err := lock(tx.Table(modelTable)).Where("id=?", id).Take(&current).Error; err != nil {
				return err
			}
			if current.Name == model.Name && current.Type == model.Type {
				model = current
				return nil
			}
			if err := protectModel(tx, current.Name); err != nil {
				return err
			}
			return tx.Table(modelTable).Where("id = ?", id).Updates(map[string]any{"model_name": name, "model_type": model.Type}).Error
		})
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return Model{}, Problem{Status: 409, Message: "这个模型名已登记"}
	}
	return model, err
}

func DeleteModel(db *gorm.DB, m Member, id uint64) error {
	if !m.Admin() {
		return Forbidden
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var current Model
		if err := lock(tx.Table(modelTable)).Where("id=?", id).Take(&current).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return Missing
			}
			return err
		}
		if err := protectModel(tx, current.Name); err != nil {
			return err
		}
		return tx.Table(modelTable).Where("id = ?", id).Delete(&Model{}).Error
	})
}
