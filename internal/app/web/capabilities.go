package web

import (
	"github.com/lubanAgent/luban/internal/app/mcpclient"
	"github.com/lubanAgent/luban/internal/app/mcpconfig"
	"net/http"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"gorm.io/gorm"
)

func (p *Platform) mcpClient() mcpclient.Config {
	return mcpclient.Config{Hosts: p.MCPHosts, RequestConfig: p.readMCPConfig}
}
func (p *Platform) mountCapabilities(api *gin.RouterGroup) {
	mountCapability(p, api.Group("/functions"), store.ListWorkflowFunctions, func(c *gin.Context, id uint64) (store.WorkflowFunction, error) {
		return store.GetWorkflowFunction(p.db(c), member(c), id)
	},
		func(c *gin.Context, id uint64, input store.WorkflowFunction) (store.WorkflowFunction, error) {
			return store.SaveWorkflowFunction(p.db(c), member(c), id, input)
		}, store.SetWorkflowFunctionEnabled)
	mountCapability(p, api.Group("/mcp-connections"), func(db *gorm.DB, actor store.Member) ([]mcpConnectionView, error) {
		rows, err := store.ListMCPConnections(db, actor)
		views := make([]mcpConnectionView, 0, len(rows))
		for _, row := range rows {
			views = append(views, mcpView(row, mcpconfig.Stored{}))
		}
		return views, err
	}, p.mcpConnectionDetail, p.saveMCPConnection, store.SetMCPConnectionEnabled)
	api.DELETE("/functions/:id", p.deleteResource(store.DeleteWorkflowFunction))
	api.DELETE("/mcp-connections/:id", p.deleteResource(store.DeleteMCPConnection))
	api.POST("/mcp-connections/import-preview", p.mcpImportPreview)
	api.GET("/functions/:id/references", func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		rows, err := store.ListFunctionReferences(p.db(c), member(c), id)
		capabilityResult(c, rows, err, http.StatusOK)
	})
	api.GET("/mcp-connections/:id/references", func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		rows, err := store.ListMCPReferences(p.db(c), member(c), id)
		capabilityResult(c, rows, err, http.StatusOK)
	})

}

func mountCapability[T, Input any](p *Platform, group *gin.RouterGroup,
	list func(*gorm.DB, store.Member) ([]T, error), get func(*gin.Context, uint64) (T, error),
	save func(*gin.Context, uint64, Input) (T, error), setEnabled func(*gorm.DB, store.Member, uint64, bool) error,
) {
	group.GET("", func(c *gin.Context) {
		rows, err := list(p.db(c), member(c))
		capabilityResult(c, rows, err, http.StatusOK)
	})
	group.GET("/:id", func(c *gin.Context) {
		if id, ok := number(c, "id"); ok {
			row, err := get(c, id)
			capabilityResult(c, row, err, http.StatusOK)
		}
	})
	saveInput := func(c *gin.Context, id uint64, status int) {
		var input Input
		if body(c, &input) {
			row, err := save(c, id, input)
			capabilityResult(c, row, err, status)
		}
	}
	group.POST("", func(c *gin.Context) { saveInput(c, 0, http.StatusCreated) })
	group.PATCH("/:id", func(c *gin.Context) {
		if id, ok := number(c, "id"); ok {
			saveInput(c, id, http.StatusOK)
		}
	})
	group.PUT("/:id/enabled", func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		var input struct {
			Enabled *bool `json:"enabled"`
		}
		if !body(c, &input) {
			return
		}
		if input.Enabled == nil {
			fail(c, store.Invalid("请指定启用状态"))
			return
		}
		if err := setEnabled(p.db(c), member(c), id, *input.Enabled); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func capabilityResult(c *gin.Context, value any, err error, status int) {
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(status, value)
}
