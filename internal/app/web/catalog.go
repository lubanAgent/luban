package web

import (
	"errors"
	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	runtime "github.com/lubanAgent/luban/internal/app/run"

	"github.com/lubanAgent/luban/internal/app/skill"
	sdk "github.com/lubanAgent/luban/sdk"

	"gorm.io/gorm"
	"maps"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Platform struct {
	ReplayPolicies       map[string]runtime.ReplayPolicy
	WorkspaceRoot        string
	ModelHTTP            sdk.HTTPDoer
	WorkflowFunctions    map[string]any
	WorkflowTools        map[string]sdk.Tool
	WorkflowModelTimeout time.Duration
	DB                   *gorm.DB
	Objects              skill.Objects
	LocalToken           string
	ModelKeyPath         string
	ModelMasterKey       []byte
	GatewayHosts         []string
	MCPHosts             []string
}

func fail(c *gin.Context, err error) {
	status, msg := store.Status(err)
	c.AbortWithStatusJSON(status, gin.H{"error": msg})
}
func member(c *gin.Context) store.Member       { return c.MustGet("member").(store.Member) }
func (p *Platform) db(c *gin.Context) *gorm.DB { return p.DB.WithContext(c.Request.Context()) }

// Workbench requests use a server-held credential on their configured listener.
// Explicit API credentials win.
func (p *Platform) requestToken(r *http.Request) string {
	if auth := r.Header.Get("Authorization"); auth != "" {
		if secret, ok := strings.CutPrefix(auth, "Bearer "); ok {
			return secret
		}
		return ""
	}
	if p.LocalToken == "" || r.Header.Get("X-Luban-Workbench") != "1" {
		return ""
	}
	remote, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return ""
	}
	for key := range r.Header {
		key = strings.ToLower(key)
		if key == "forwarded" || key == "x-real-ip" || strings.HasPrefix(key, "x-forwarded-") {
			return ""
		}
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		return ""
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+r.Host {
		return ""
	}
	host := &url.URL{Host: r.Host}
	addr, _ := netip.ParseAddr(host.Hostname())
	client := remote.Addr().Unmap()
	if client.IsLoopback() && (host.Hostname() == "localhost" || addr.IsLoopback()) {
		return p.LocalToken
	}

	return ""
}

func (p *Platform) auth(c *gin.Context) {
	secret := p.requestToken(c.Request)
	if secret == "" {
		c.AbortWithStatusJSON(401, gin.H{"error": "当前访问缺少工作台成员身份"})
		return
	}
	m, err := store.Authenticate(p.db(c), secret)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.AbortWithStatusJSON(401, gin.H{"error": "凭证无效或成员已停用"})
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Set("member", m)
	c.Next()
}
func number(c *gin.Context, name string) (uint64, bool) {
	n, err := strconv.ParseUint(c.Param(name), 10, 64)
	if err != nil || n == 0 {
		fail(c, store.Invalid("无效的资源或修订编号"))
		return 0, false
	}
	return n, true
}
func body(c *gin.Context, v any) bool {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 24<<20)
	if err := c.ShouldBindJSON(v); err != nil {
		fail(c, store.Invalid("请求内容无效或超过大小限制"))
		return false
	}
	return true
}
func (p *Platform) mount(api *gin.RouterGroup) {
	api.Use(p.auth)
	api.POST("/skills/markdown-preview", p.markdownPreview)
	api.GET("/me", func(c *gin.Context) {
		c.JSON(200, gin.H{"member": member(c), "attachments": p.Objects != nil, "go_tools": slices.Sorted(maps.Keys(p.WorkflowTools)), "go_functions": slices.Sorted(maps.Keys(p.WorkflowFunctions))})
	})
	p.mountDrafts(api)
	p.mountRuns(api)
	p.mountTrialCases(api)
	p.mountModels(api)
	p.mountCapabilities(api)
	api.POST("/skills/import-preview", func(c *gin.Context) {
		var input struct {
			Markdown string `json:"markdown"`
		}
		if !body(c, &input) {
			return
		}
		draft, err := skill.ParseMarkdown(input.Markdown)
		if err != nil {
			fail(c, store.Invalid(err.Error()))
			return
		}
		c.JSON(200, draft)
	})

	for _, name := range []string{"agents", "skills", "tools"} {
		k, _ := store.Kind(name)
		g := api.Group("/" + name)
		g.GET("", func(c *gin.Context) {
			db, actor := p.db(c), member(c)
			var items any
			var err error
			switch {
			case c.Query("view") == "management" && name == "agents":
				items, err = store.ListAgentCatalog(db, actor)
			case c.Query("view") == "management" && name == "skills":
				items, err = store.ListSkillCatalog(db, actor)
			case c.Query("view") == "management" && name == "tools":
				items, err = store.ListToolCatalog(db, actor)
			default:
				items, err = store.List(db, k, actor)
			}
			if err != nil {
				fail(c, err)
				return
			}
			c.JSON(200, items)
		})
		g.GET("/:id", p.detail(k))
		g.POST("", p.save(k))
		if name == "tools" {
			g.PATCH("/:id", p.save(k))
		} else {
			g.GET("/:id/revisions", p.revisions(k))
			g.GET("/:id/revisions/:rev", p.detail(k))
			g.POST("/:id/revisions", p.save(k))
		}
		g.PUT("/:id/enabled", func(c *gin.Context) {
			id, ok := number(c, "id")
			if !ok {
				return
			}
			var in struct {
				Enabled *bool `json:"enabled"`
			}
			if !body(c, &in) {
				return
			}
			if in.Enabled == nil {
				fail(c, store.Invalid("请指定启用状态"))
				return
			}
			if err := store.SetEnabled(p.db(c), k, member(c), id, *in.Enabled); err != nil {
				fail(c, err)
				return
			}
			c.Status(204)
		})
	}
	api.DELETE("/skills/:id", p.deleteResource(store.DeleteSkill))
	api.DELETE("/tools/:id", p.deleteResource(store.DeleteTool))
	api.DELETE("/agents/:id", p.deleteResource(store.DeleteAgent))
	api.GET("/skills/:id/revisions/:rev/file", p.download)
	api.GET("/skills/:id/references", func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		rows, err := store.ListSkillReferences(p.db(c), member(c), id)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, rows)
	})
}

func (p *Platform) deleteResource(remove func(*gorm.DB, store.Member, uint64) error) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		if err := remove(p.db(c), member(c), id); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	}
}

func (p *Platform) revisions(k store.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		rows, err := store.ListRevisions(p.db(c), k, member(c), id)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, rows)
	}
}
func (p *Platform) save(k store.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		var id uint64
		if c.Param("id") != "" {
			var ok bool
			id, ok = number(c, "id")
			if !ok {
				return
			}
		}
		var input struct {
			store.Definition
			APIKey string `json:"apiKey"`
		}
		if !body(c, &input) {
			return
		}
		d := input.Definition
		if k.Singular == "agent" {
			if err := p.prepareGateway(&d, input.APIKey); err != nil {
				fail(c, err)
				return
			}
		}
		objects, done := p.trackSkillUploads(p.db(c))
		defer done()
		id, err := store.Save(p.db(c), objects, k, member(c), id, d)
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(200, gin.H{"id": id})
	}
}
func (p *Platform) detail(k store.Catalog) gin.HandlerFunc {
	return func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		var rev uint64
		if c.Param("rev") != "" {
			rev, ok = number(c, "rev")
			if !ok {
				return
			}
		}
		out, err := store.Get(p.db(c), k, member(c), id, rev)
		if err != nil {
			fail(c, err)
			return
		}
		if k.Singular == "agent" && c.Query("view") == "configuration" {
			bindings, err := store.ListAgentBindings(p.db(c), member(c), out.Definition)
			if err != nil {
				fail(c, err)
				return
			}
			c.JSON(http.StatusOK, struct {
				store.Detail
				Bindings store.AgentBindings `json:"bindings"`
			}{out, bindings})
			return
		}
		c.JSON(200, out)
	}
}
func (p *Platform) download(c *gin.Context) {
	id, ok := number(c, "id")
	if !ok {
		return
	}
	rev, ok := number(c, "rev")
	if !ok {
		return
	}
	k, _ := store.Kind("skills")
	out, err := store.Get(p.db(c), k, member(c), id, rev)
	if err != nil {
		fail(c, err)
		return
	}
	p.downloadFile(c, out.Attachments)
}
func (p *Platform) downloadFile(c *gin.Context, files []store.File) {
	for _, f := range files {
		if f.RelativePath == c.Query("path") {
			if p.Objects == nil {
				fail(c, store.Invalid("当前实例尚未配置 COS"))
				return
			}
			if c.Query("format") == "text" {
				text, err := store.ReadReferenceText(c.Request.Context(), p.Objects, f)
				if err != nil {
					fail(c, err)
					return
				}
				c.JSON(200, gin.H{"text": text})
				return
			}
			url, err := p.Objects.Download(c.Request.Context(), f.Bucket, f.ObjectKey)
			if err != nil {
				fail(c, err)
				return
			}
			c.JSON(200, gin.H{"url": url})
			return
		}
	}
	fail(c, store.Missing)
}
