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
	"github.com/lubanAgent/luban/internal/app/run"
	"gorm.io/gorm"
)

const trialCasesTable = "tblLubanTrialCase"

type trialCase struct {
	OwnerID      uint64 `json:"owner_id"`
	NodeUID      string `json:"node_uid"`
	ContractHash []byte `json:"-"`
	SourceRunID  string `json:"source_run_id,omitempty"`
	ID           string `json:"id"`
	AgentID      uint64 `json:"-"`
	Name         string `json:"name"`
	RevisionNo   uint64 `json:"revision" gorm:"column:revision_no"`
	Version      uint64 `json:"version"`
	Material     []byte `json:"-"`
}

type caseMaterial struct {
	Expected string          `json:"expected,omitempty"`
	Context  string          `json:"context"`
	Input    json.RawMessage `json:"input"`
}

func (row trialCase) scope() string {
	if row.OwnerID != 0 || row.NodeUID != "" {
		return fmt.Sprintf("case2:%d:%d:%s:%s:%d", row.AgentID, row.OwnerID, row.NodeUID, row.ID, row.Version)
	}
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
	rows := p.db(c).Table(trialCasesTable).Where("agent_id=? AND owner_id IN ?", id, []uint64{0, member(c).ID})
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
	if err := rows.Where("node_uid=?", c.Query("node_uid")).Omit("material").Order("created_at,id").Find(&list).Error; err != nil {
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
		DraftID     string `json:"draft_id"`
		LockVersion uint64 `json:"lock_version"`
		NodeUID     string `json:"node_uid"`
		Shared      *bool  `json:"shared"`
		SourceRunID string `json:"source_run_id"`
		Name        string `json:"name"`
		Revision    uint64 `json:"revision"`
		Version     uint64 `json:"version"`
		caseMaterial
	}
	if !body(c, &payload) {
		return
	}
	id, ok := number(c, "id")
	if !ok {
		return
	}
	sel := configChoice{Source: "revision", Revision: payload.Revision}
	if payload.DraftID != "" {
		sel = configChoice{Source: "draft", DraftID: payload.DraftID, LockVersion: payload.LockVersion}
	}
	agent, _, err := p.resolveConfig(p.db(c), member(c), id, sel)
	if err != nil {
		fail(c, err)
		return
	}
	name := strings.TrimSpace(payload.Name)
	if name == "" || utf8.RuneCountInString(name) > 100 {
		fail(c, store.Invalid("用例名称须为 1 到 100 个字符"))
		return
	}
	var contract []byte
	if payload.NodeUID != "" {
		contract, _ = nodeContract(agent.Definition, payload.NodeUID)
		if contract == nil {
			fail(c, store.Invalid("请选择当前配置中的节点"))
			return
		}
		w, e := run.PlanWindow(agent.Definition, "single", payload.NodeUID, "")
		if e != nil {
			fail(c, e)
			return
		}
		fn, e := p.functionsFor(p.db(c), member(c), w)
		if e != nil {
			fail(c, e)
			return
		}
		if _, e = w.Input(payload.Input, fn); e != nil {
			fail(c, e)
			return
		}
	} else {
		missing, err := taskRequirements(agent.Definition, payload.Input)
		if err != nil {
			fail(c, err)
			return
		}
		if len(missing) > 0 {
			fail(c, store.Invalid("请填写预设输入："+missing[0].Title))
			return
		}
	}
	if payload.SourceRunID != "" {
		var count int64
		if e := p.db(c).Table(snapshotTable).Where("run_id=? AND member_id=? AND agent_id=?", payload.SourceRunID, member(c).ID, id).Count(&count).Error; e != nil || count == 0 {
			fail(c, store.Missing)
			return
		}
	}
	raw, err := json.Marshal(payload.caseMaterial)
	if err != nil || len(raw) > maxTaskInput {
		fail(c, store.Invalid("用例上下文和输入合计不能超过 128 KiB"))
		return
	}
	owner := member(c).ID
	if payload.Shared != nil && *payload.Shared {
		owner = 0
	}
	row := trialCase{OwnerID: owner, ContractHash: contract, NodeUID: payload.NodeUID, SourceRunID: payload.SourceRunID, AgentID: agent.ID, ID: c.Param("case"), Name: name, RevisionNo: agent.Revision, Version: 1}
	create := row.ID == ""
	if create {
		row.ID = uuid.NewString()
	} else {
		rows := p.caseRows(c)
		if rows == nil {
			return
		}
		var old trialCase
		if e := rows.Omit("material").Take(&old).Error; e != nil {
			fail(c, e)
			return
		}
		if old.NodeUID != row.NodeUID {
			fail(c, store.Conflict)
			return
		}
		row.OwnerID = old.OwnerID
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
		result := db.Where("agent_id=? AND id=? AND version=? AND owner_id=?", agent.ID, row.ID, payload.Version, row.OwnerID).
			Updates(map[string]any{"name": name, "material": row.Material, "contract_hash": row.ContractHash, "source_run_id": row.SourceRunID, "revision_no": row.RevisionNo, "version": row.Version})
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
