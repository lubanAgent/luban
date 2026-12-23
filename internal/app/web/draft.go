package web

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
)

func (p *Platform) mountDrafts(api *gin.RouterGroup) {
	api.POST("/agents/:id/runs/:run/restore-skill", p.restoreSkill)
	for _, name := range []string{"agents", "skills"} {
		k, _ := store.Kind(name)
		g := api.Group("/" + name)
		g.POST("/drafts", p.writeDraft(k))
		g.POST("/:id/draft", p.writeDraft(k))
		g.PUT("/:id/draft", p.writeDraft(k))
		g.GET("/:id/draft", func(c *gin.Context) {
			id, ok := number(c, "id")
			if !ok {
				return
			}
			d, err := store.ReadDraft(p.db(c), k, member(c), id)
			if err != nil {
				fail(c, err)
				return
			}
			c.JSON(200, d)
		})
		g.DELETE("/:id/draft", func(c *gin.Context) {
			var expected store.DraftVersion
			id, ok := number(c, "id")
			if !ok || !body(c, &expected) {
				return
			}
			if err := store.DiscardDraft(p.db(c), k, member(c), id, expected); err != nil {
				fail(c, err)
				return
			}
			c.Status(http.StatusNoContent)
		})
		g.POST("/:id/version-preview", p.previewDraft(k))
		g.POST("/:id/version-commits", p.commitDraft(k))
	}
	api.GET("/skills/:id/draft/file", func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		k, _ := store.Kind("skills")
		d, err := store.ReadDraft(p.db(c), k, member(c), id)
		if err != nil {
			fail(c, err)
			return
		}
		p.downloadFile(c, d.Attachments)
	})
}

func (p *Platform) writeDraft(k store.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		var input struct {
			store.Definition
			store.DraftVersion
			APIKey string `json:"apiKey"`
		}
		var id uint64
		if c.Param("id") != "" {
			var ok bool
			id, ok = number(c, "id")
			if !ok {
				return
			}
		}
		if k.Singular == "skill" {
			// 64 x 1 MiB files with base64 overhead plus the root document.
			c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 90<<20)
			if c.ShouldBindJSON(&input) != nil {
				fail(c, store.Invalid("附件无效或超过大小限制"))
				return
			}
		} else if !body(c, &input) {
			return
		}
		var expected *store.DraftVersion
		if c.Request.Method == http.MethodPut {
			expected = &input.DraftVersion
		}
		if k.Singular == "agent" && (id == 0 || expected != nil) {
			if err := p.prepareGateway(&input.Definition, input.APIKey); err != nil {
				fail(c, err)
				return
			}
		}
		objects, done := p.trackSkillUploads(p.db(c))
		defer done()
		d, err := store.SaveDraft(p.db(c), objects, k, member(c), id, input.Definition, expected)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, d)
	}
}

type draftTicket struct {
	Plan    store.VersionPlan
	Expires int64
}

func draftScope(k store.Catalog, m store.Member, id uint64) string {
	return fmt.Sprintf("draft-plan:%s:%d:%d", k.Singular, m.ID, id)
}
func (p *Platform) previewDraft(k store.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := number(c, "id")
		var v store.DraftVersion
		if !ok || !body(c, &v) {
			return
		}
		m := member(c)
		plan, err := store.PreviewVersion(p.db(c), k, m, id, v)
		if err != nil {
			fail(c, err)
			return
		}
		// Read immutable files before the write transaction. Any subsequent edit
		// changes the target generation and invalidates the authenticated plan.
		targets := plan.Skills
		if k.Singular == "skill" {
			targets = []store.VersionTarget{plan.VersionTarget}
		}
		skills, _ := store.Kind("skills")
		for _, target := range targets {
			d, e := store.ReadDraft(p.db(c), skills, m, target.ID)
			if e != nil {
				fail(c, e)
				return
			}
			if d.DraftID != target.DraftID || d.LockVersion != target.LockVersion {
				fail(c, store.Conflict)
				return
			}
			for _, f := range d.Attachments {
				if _, e := store.VerifiedFile(c.Request.Context(), p.Objects, f); e != nil {
					fail(c, e)
					return
				}
			}
		}
		plain, err := json.Marshal(draftTicket{Plan: plan, Expires: time.Now().Add(10 * time.Minute).Unix()})
		if err != nil {
			fail(c, err)
			return
		}
		token, err := p.sealMaterial(draftScope(k, m, id), plain, true)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, struct {
			store.VersionPlan
			PlanToken string `json:"plan_token"`
		}{plan, base64.RawURLEncoding.EncodeToString(token)})
	}
}
func (p *Platform) commitDraft(k store.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in struct {
			store.DraftVersion
			PlanToken  string `json:"plan_token"`
			ChangeNote string `json:"change_note"`
		}
		id, ok := number(c, "id")
		if !ok || !body(c, &in) {
			return
		}
		m := member(c)
		cipher, err := base64.RawURLEncoding.DecodeString(in.PlanToken)
		var ticket draftTicket
		if err != nil || p.openMaterial(draftScope(k, m, id), cipher, &ticket) != nil || ticket.Plan.ID != id || ticket.Plan.DraftVersion != in.DraftVersion {
			fail(c, store.Conflict)
			return
		}
		if err = store.CommitVersion(p.db(c), k, m, ticket.Plan, in.ChangeNote, time.Now().Unix() >= ticket.Expires); err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, ticket.Plan)
	}
}
