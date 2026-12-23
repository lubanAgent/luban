package mysql

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"

	"github.com/eino-contrib/jsonschema"
	"github.com/lubanAgent/luban/internal/app/skill"

	"github.com/lubanAgent/luban/tools/skillfile"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

var systemToolKeys = []string{skillfile.Name}

func isSystemKey(key string) bool { return key == skillfile.Name }

// SeedTools owns only reserved contracts. Restarts preserve enabled and owner.
func SeedTools(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var admin Member
		if err := tx.Table("tblLubanMember").Where("role_code=?", "admin").Order("id").Take(&admin).Error; err != nil {
			return err
		}
		key := skillfile.Name
		r := jsonschema.Reflector{DoNotReference: true}
		schema := r.Reflect(skillfile.Request{})
		schema.Version = ""
		input, err := json.Marshal(schema)
		if err != nil {
			return err
		}
		row := toolValues(Definition{Name: key, Description: skillfile.Description, Kind: "system", ImplRef: key, AccessMode: "read", InputSchema: input})
		row["tool_key"] = key
		row["owner_id"] = admin.ID
		if err = tx.Table("tblLubanTool").Clauses(clause.OnConflict{DoUpdates: clause.AssignmentColumns([]string{"tool_key"})}).Create(row).Error; err != nil {
			return err
		}
		var exists int64
		if err = tx.Table("tblLubanTool").Where("tool_key=? AND kind=? AND impl_ref=?", key, "system", key).Count(&exists).Error; err != nil {
			return err
		}
		if exists != 1 {
			return errors.New("系统工具标识已被已有工具占用：" + key)
		}

		return nil
	})
}

func ReadReferenceText(ctx context.Context, objects skill.Objects, f File) (string, error) {
	data, err := VerifiedFile(ctx, objects, f)
	if err != nil {
		return "", err
	}
	if !skillfile.ValidText(data) {
		return "", Invalid("该文档不支持文本读取")
	}
	return string(data), nil
}

func VerifiedFile(ctx context.Context, objects skill.Objects, f File) ([]byte, error) {
	if objects == nil {
		return nil, Invalid("当前实例尚未配置 COS")
	}
	data, err := objects.Read(ctx, f.Bucket, f.ObjectKey)
	if err != nil {
		return nil, Problem{502, "无法从 COS 读取该版文档"}
	}
	sum := sha256.Sum256(data)
	if len(data) != f.SizeBytes || hex.EncodeToString(sum[:]) != f.SHA256 {
		return nil, Problem{502, "文档与该修订的校验值不符"}
	}
	return data, nil
}
