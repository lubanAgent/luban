package mysql

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/gorm"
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
		result := db.Table(modelTable).Where("id = ?", id).Updates(map[string]any{"model_name": name, "model_type": model.Type})
		err = result.Error
		if err == nil && result.RowsAffected == 0 {
			err = db.Table(modelTable).Where("id = ?", id).Take(&model).Error
		}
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
	result := db.Table(modelTable).Where("id = ?", id).Delete(&Model{})
	if result.Error != nil {
		return result.Error
	}
	if result.RowsAffected == 0 {
		return Missing
	}
	return nil
}
