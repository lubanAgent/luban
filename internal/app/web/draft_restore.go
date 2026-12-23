package web

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
)

type recoveryTicket struct {
	Expected store.SkillRecovery
	Expires  int64
}

func (p *Platform) restoreSkill(c *gin.Context) {
	var input struct {
		SkillID   uint64 `json:"skill_id"`
		PlanToken string `json:"plan_token"`
	}
	agent, ok := number(c, "id")
	if !ok || !body(c, &input) {
		return
	}
	db, actor, runID := p.db(c), member(c), c.Param("run")
	if _, err := checkParent(db, actor, agent, 0); err != nil {
		fail(c, err)
		return
	}
	plan, err := p.thaw(db, actor, agent, 0, runID)
	if err != nil {
		fail(c, err)
		return
	}
	if !plan.Row.ExpiresAt.After(time.Now()) {
		fail(c, expiredMaterial)
		return
	}
	var doc store.TrialSkill
	for _, v := range plan.Config.Skills {
		if v.SkillID == input.SkillID {
			doc = v
			break
		}
	}
	if doc.SkillID == 0 {
		fail(c, store.Missing)
		return
	}
	preview, err := store.PreviewSkillRecovery(db, actor, doc)
	if err != nil {
		fail(c, err)
		return
	}
	scope := fmt.Sprintf("restore-skill:%d:%d:%d:%s", actor.ID, agent, doc.SkillID, runID)
	if input.PlanToken == "" {
		plain, err := json.Marshal(recoveryTicket{Expected: preview, Expires: time.Now().Add(10 * time.Minute).Unix()})
		if err != nil {
			fail(c, err)
			return
		}
		ticket, err := p.sealMaterial(scope, plain, false)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, struct {
			store.SkillRecovery
			Source      gin.H        `json:"source"`
			Attachments []store.File `json:"attachments"`
			PlanToken   string       `json:"plan_token"`
		}{preview, gin.H{"name": doc.Name, "description": doc.Description, "instructions": doc.Instructions}, doc.Files, base64.RawURLEncoding.EncodeToString(ticket)})
		return
	}
	var ticket recoveryTicket
	cipher, err := base64.RawURLEncoding.DecodeString(input.PlanToken)
	if err != nil || p.openMaterial(scope, cipher, &ticket) != nil || ticket.Expected != preview || ticket.Expires <= time.Now().Unix() {
		fail(c, store.Conflict)
		return
	}
	for _, f := range doc.Files {
		if _, err := store.VerifiedFile(c.Request.Context(), p.Objects, f); err != nil {
			fail(c, err)
			return
		}
	}
	d, err := store.RestoreSkill(db, actor, doc, preview)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, d)
}
