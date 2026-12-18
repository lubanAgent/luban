package web

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"gorm.io/gorm"
)

const trialCasesTable = "tblLubanTrialCase"

type trialCase struct {
	ID         string `json:"id"`
	AgentID    uint64 `json:"-"`
	Name       string `json:"name"`
	RevisionNo uint64 `json:"revision" gorm:"column:revision_no"`
	Version    uint64 `json:"version"`
	Material   []byte `json:"-"`
}

type caseMaterial struct {
	Context string          `json:"context"`
	Input   json.RawMessage `json:"input"`
}

func (row trialCase) scope() string {
	return fmt.Sprintf("trial-case:%d:%s:%d", row.AgentID, row.ID, row.Version)
}

func (p *Platform) mountTrialCases(api *gin.RouterGroup) {
	g := api.Group("/agents/:id/cases")
	g.GET("", p.listCases)
	g.GET("/:case", p.readCase)
	g.POST("", p.saveCase)
	g.PUT("/:case", p.saveCase)
	g.DELETE("/:case", p.deleteCase)
}

// Cases belong to the agent, not one of its immutable revisions. Always
// authorize the parent first and constrain every query by the same ID.
func (p *Platform) caseRows(c *gin.Context) *gorm.DB {
	id, ok := number(c, "id")
	if !ok {
		return nil
	}
	agent, err := store.GetAgentResource(p.db(c), member(c), id)
	if err != nil {
		fail(c, err)
		return nil
	}
	if agent.Deleted {
		fail(c, store.Missing)
		return nil
	}
	rows := p.db(c).Table(trialCasesTable).Where("agent_id=?", id)
	if key := c.Param("case"); key != "" {
		rows = rows.Where("id=?", key)
	}
	return rows
}

func (p *Platform) listCases(c *gin.Context) {
	rows := p.caseRows(c)
	if rows == nil {
		return
	}
	list := []trialCase{}
	if err := rows.Omit("material").Order("created_at,id").Find(&list).Error; err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, list)
}

func (p *Platform) readCase(c *gin.Context) {
	rows := p.caseRows(c)
	if rows == nil {
		return
	}
	var row trialCase
	if err := rows.Take(&row).Error; err != nil {
		fail(c, err)
		return
	}
	var material caseMaterial
	if err := p.openMaterial(row.scope(), row.Material, &material); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, struct {
		trialCase
		caseMaterial
	}{row, material})
}

func (p *Platform) saveCase(c *gin.Context) {
	var payload struct {
		Name     string `json:"name"`
		Revision uint64 `json:"revision"`
		Version  uint64 `json:"version"`
		caseMaterial
	}
	if !body(c, &payload) {
		return
	}
	if payload.Revision == 0 {
		fail(c, store.Invalid("请选择校验用的智能体版本"))
		return
	}
	agent, ok := p.trialAgent(c, payload.Revision)
	if !ok {
		return
	}
	if agent.Deleted {
		fail(c, store.Missing)
		return
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		fail(c, store.Invalid("用例名称须为 1 到 100 个字符"))
		return
	}
	missing, err := taskRequirements(agent.Definition, payload.Input)
	if err != nil {
		fail(c, err)
		return
	}
	if len(missing) > 0 {
		fail(c, store.Invalid("请填写预设输入："+missing[0].Title))
		return
	}
	raw, err := json.Marshal(payload.caseMaterial)
	if err != nil || len(raw) > maxTaskInput {
		fail(c, store.Invalid("用例上下文和输入合计不能超过 128 KiB"))
		return
	}
	row := trialCase{AgentID: agent.ID, ID: c.Param("case"), Name: name, RevisionNo: agent.Revision, Version: 1}
	create := row.ID == ""
	if create {
		row.ID = uuid.NewString()
	} else {
		row.Version = payload.Version + 1
	}
	row.Material, err = p.sealMaterial(row.scope(), raw, create)
	if err != nil {
		fail(c, err)
		return
	}
	db := p.db(c).Table(trialCasesTable)
	if create {
		err = db.Create(&row).Error
	} else {
		result := db.Where("agent_id=? AND id=? AND version=?", agent.ID, row.ID, payload.Version).
			Updates(map[string]any{"name": name, "material": row.Material, "revision_no": row.RevisionNo, "version": row.Version})
		err = caseMutationError(result)
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		err = store.Invalid("该智能体已有同名用例")
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, row)
}

func caseMutationError(result *gorm.DB) error {
	if result.Error == nil && result.RowsAffected == 0 {
		return store.Problem{Status: 409, Message: "用例已变更或删除，请刷新后重试"}
	}
	return result.Error
}

func (p *Platform) deleteCase(c *gin.Context) {
	rows := p.caseRows(c)
	if rows == nil {
		return
	}
	var payload struct {
		Version uint64 `json:"version"`
	}
	if !body(c, &payload) {
		return
	}
	if err := caseMutationError(rows.Where("version=?", payload.Version).Delete(&trialCase{})); err != nil {
		fail(c, err)
		return
	}
	c.Status(http.StatusNoContent)
}
