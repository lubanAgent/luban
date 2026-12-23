package mysql

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lubanAgent/luban/internal/app/mcpconfig"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const functionTable = "tblLubanWorkflowFunction"
const connectionTable = "tblLubanMCPConnection"

type WorkflowFunction struct {
	ID          uint64    `json:"id"`
	FunctionKey string    `json:"function_key"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	ImplRef     string    `json:"impl_ref"`
	Signature   string    `json:"signature"`
	OwnerID     uint64    `json:"owner_id"`
	Owner       string    `json:"owner"`
	Enabled     bool      `json:"enabled"`
	CreatedAt   time.Time `json:"created_at"`
}

type MCPConnection struct {
	ID                    uint64    `json:"id"`
	ConnectionKey         string    `json:"connection_key"`
	Endpoint              string    `json:"endpoint"`
	RequestConfig         []byte    `json:"-"`
	PreviousRequestConfig []byte    `json:"-" gorm:"-"`
	HasCredential         bool      `json:"has_credential" gorm:"->"`
	OwnerID               uint64    `json:"owner_id"`
	Owner                 string    `json:"owner"`
	Enabled               bool      `json:"enabled"`
	CreatedAt             time.Time `json:"created_at"`
}

func capabilityRows(db *gorm.DB, table string, m Member) *gorm.DB {
	return scope(db.Table(table+" AS r").
		Joins("JOIN tblLubanMember owner ON owner.id = r.owner_id").
		Select("r.*, owner.login_name AS owner"), m)
}

func ListWorkflowFunctions(db *gorm.DB, m Member) ([]WorkflowFunction, error) {
	rows := []WorkflowFunction{}
	err := capabilityRows(db, functionTable, m).Order("r.id DESC").Find(&rows).Error
	return rows, err
}

func GetWorkflowFunction(db *gorm.DB, m Member, id uint64) (WorkflowFunction, error) {
	var row WorkflowFunction
	err := capabilityRows(db, functionTable, m).Where("r.id = ?", id).Take(&row).Error
	return row, err
}

func SaveWorkflowFunction(db *gorm.DB, m Member, id uint64, d WorkflowFunction) (WorkflowFunction, error) {
	d.FunctionKey = strings.TrimSpace(d.FunctionKey)
	d.Name, d.ImplRef, d.Signature = strings.TrimSpace(d.Name), strings.TrimSpace(d.ImplRef), strings.TrimSpace(d.Signature)
	if !validKey.MatchString(d.FunctionKey) {
		return WorkflowFunction{}, Invalid("请填写有效的函数标识")
	}
	if d.Name == "" {
		return WorkflowFunction{}, Invalid("请填写函数显示名称")
	}
	if d.ImplRef == "" {
		d.ImplRef = d.FunctionKey
	}
	if utf8.RuneCountInString(d.Name) > 160 || len(d.Description) > 60000 ||
		utf8.RuneCountInString(d.ImplRef) > 255 || utf8.RuneCountInString(d.Signature) > 512 {
		return WorkflowFunction{}, Invalid("名称、用途、实现标识或签名过长")
	}
	err := db.Transaction(func(tx *gorm.DB) error {
		values := map[string]any{"name": d.Name, "description": d.Description, "impl_ref": d.ImplRef, "signature": d.Signature}
		if id == 0 {
			values["function_key"] = d.FunctionKey
			values["owner_id"] = m.ID
			if err := tx.Table(functionTable).Create(values).Error; err != nil {
				return err
			}
			var row struct{ ID uint64 }
			err := tx.Table(functionTable).Select("id").Where("function_key = ?", d.FunctionKey).
				Take(&row).Error
			id = row.ID
			return err
		}
		var old WorkflowFunction
		if err := lockedCapability(tx, functionTable, id, m, &old); err != nil {
			return err
		}
		if old.FunctionKey != d.FunctionKey {
			return Invalid("函数标识登记后固定")
		}
		if old.ImplRef != d.ImplRef || (old.Signature != "" && old.Signature != d.Signature) {
			if err := protectDraft(tx, "function", id, ""); err != nil {
				return err
			}
			var refs int64
			if err := tx.Table("tblLubanAgentRevisionFunction").Where("function_id = ?", id).Count(&refs).Error; err != nil {
				return err
			}
			if refs > 0 {
				return Invalid("函数已被引用，请登记新的函数标识后切换")
			}
		}
		return tx.Table(functionTable).Where("id = ?", id).Updates(values).Error
	})
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return WorkflowFunction{}, Invalid("此函数标识已登记")
	}
	if err != nil {
		return WorkflowFunction{}, err
	}
	return GetWorkflowFunction(db, m, id)
}

func ListMCPConnections(db *gorm.DB, m Member) ([]MCPConnection, error) {
	if !m.Admin() {
		return nil, Forbidden
	}
	rows := []MCPConnection{}
	err := mcpConnectionRows(db, m).Order("r.connection_key").Find(&rows).Error
	return rows, err
}

func GetMCPConnection(db *gorm.DB, m Member, id uint64) (MCPConnection, error) {
	if !m.Admin() {
		return MCPConnection{}, Forbidden
	}
	var row MCPConnection
	err := mcpConnectionRows(db, m).Where("r.id = ?", id).Take(&row).Error
	return row, err
}

func mcpConnectionRows(db *gorm.DB, m Member) *gorm.DB {
	return capabilityRows(db, connectionTable, m).
		Select("r.*, owner.login_name AS owner, (r.request_config IS NOT NULL) AS has_credential")
}

func SaveMCPConnection(db *gorm.DB, m Member, id uint64, d MCPConnection) (MCPConnection, error) {
	if !m.Admin() {
		return MCPConnection{}, Forbidden
	}
	d.ConnectionKey = strings.TrimSpace(d.ConnectionKey)
	d.Endpoint = strings.TrimSpace(d.Endpoint)
	if !validKey.MatchString(d.ConnectionKey) {
		return MCPConnection{}, Invalid("请填写连接名称，支持字母、数字、点、横线或下划线")
	}
	if err := mcpconfig.ValidateEndpointTemplate(d.Endpoint); err != nil ||
		utf8.RuneCountInString(d.Endpoint) > 1024 || strings.Contains(d.Endpoint, "${") && len(d.RequestConfig) == 0 && id == 0 {
		return MCPConnection{}, Invalid("请填写有效的 HTTP MCP 服务地址")
	}
	var result MCPConnection
	err := db.Transaction(func(tx *gorm.DB) error {
		values := map[string]any{"endpoint": d.Endpoint}
		if len(d.RequestConfig) > 0 {
			values["request_config"] = d.RequestConfig
		}
		if id == 0 {
			values["connection_key"], values["owner_id"] = d.ConnectionKey, m.ID
			if err := tx.Table(connectionTable).Create(values).Error; err != nil {
				return err
			}
			return mcpConnectionRows(tx, m).Where("r.connection_key = ?", d.ConnectionKey).Take(&result).Error
		}
		var old MCPConnection
		if err := lockedCapability(tx, connectionTable, id, m, &old); err != nil {
			return err
		}
		if old.ConnectionKey != d.ConnectionKey {
			return Invalid("连接名称创建后不可修改")
		}
		if len(old.RequestConfig) > 0 && old.Endpoint != d.Endpoint && len(d.RequestConfig) == 0 {
			return Invalid("修改 MCP 地址时请重新填写该地址的密钥")
		}
		if len(d.RequestConfig) > 0 && !bytes.Equal(old.RequestConfig, d.PreviousRequestConfig) {
			return Invalid("MCP 配置已更新，请刷新后重试")
		}
		if err := tx.Table(connectionTable).Where("id = ?", id).Updates(values).Error; err != nil {
			return err
		}
		var err error
		result, err = GetMCPConnection(tx, m, id)
		return err
	})
	if err != nil {
		return MCPConnection{}, err
	}
	return result, nil
}

func lockedCapability(tx *gorm.DB, table string, id uint64, m Member, dest any) error {
	return scope(tx.Table(table+" AS r"), m).Where("r.id = ?", id).
		Clauses(clause.Locking{Strength: "UPDATE"}).Take(dest).Error
}

func setCapabilityEnabled(db *gorm.DB, table string, m Member, id uint64, enabled bool) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var row struct{ ID uint64 }
		if err := lockedCapability(tx, table, id, m, &row); err != nil {
			return err
		}
		return tx.Table(table).Where("id = ?", id).Update("enabled", enabled).Error
	})
}

func SetWorkflowFunctionEnabled(db *gorm.DB, m Member, id uint64, enabled bool) error {
	return setCapabilityEnabled(db, functionTable, m, id, enabled)
}

func SetMCPConnectionEnabled(db *gorm.DB, m Member, id uint64, enabled bool) error {
	if !m.Admin() {
		return Forbidden
	}
	return setCapabilityEnabled(db, connectionTable, m, id, enabled)
}

type FunctionReference struct {
	Reference
	StepNo uint64 `json:"step_no"`
}

func ListFunctionReferences(db *gorm.DB, m Member, id uint64) ([]FunctionReference, error) {
	if _, err := GetWorkflowFunction(db, m, id); err != nil {
		return nil, err
	}
	rows := []FunctionReference{}
	err := scope(db.Table("tblLubanAgent AS r"), m).
		Joins("JOIN tblLubanAgentRevision v ON v.agent_id = r.id").
		Joins("JOIN tblLubanAgentRevisionFunction b ON b.agent_revision_id = v.id").
		Select(referenceColumns+", b.step_no").Where("b.function_id = ?", id).
		Order("r.id DESC, v.revision_no DESC, b.step_no").Scan(&rows).Error
	return rows, err
}

type functionBinding struct {
	StepNo     int
	FunctionID uint64
}

func bindFunctions(tx *gorm.DB, revisionID uint64, m Member, flow []FlowStep) error {
	for i, step := range flow {
		if step.FunctionID == 0 {
			continue
		}
		var fn WorkflowFunction
		err := lockedCapability(tx, functionTable, step.FunctionID, m, &fn)
		if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && (!fn.Enabled || fn.FunctionKey != step.Func)) {
			return Invalid(fmt.Sprintf("第 %d 步的函数已停用、不可用或标识不匹配", i+1))
		}
		if err != nil {
			return err
		}
		if err := tx.Table("tblLubanAgentRevisionFunction").
			Create(map[string]any{"agent_revision_id": revisionID, "step_no": i + 1, "function_id": fn.ID}).Error; err != nil {
			return err
		}
	}
	return nil
}
