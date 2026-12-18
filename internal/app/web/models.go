package web

import (
	"net/http"

	"github.com/gin-gonic/gin"
	store "github.com/lubanAgent/luban/internal/app/mysql"
)

func (p *Platform) mountModels(api *gin.RouterGroup) {
	api.GET("/models", func(c *gin.Context) {
		models, err := store.ListModels(p.db(c))
		if err != nil {
			fail(c, err)
			return
		}
		c.JSON(http.StatusOK, models)
	})
	api.POST("/models", func(c *gin.Context) {
		p.saveModel(c, 0, http.StatusCreated)
	})
	api.PUT("/models/:id", func(c *gin.Context) {
		if id, ok := number(c, "id"); ok {
			p.saveModel(c, id, http.StatusOK)
		}
	})
	api.DELETE("/models/:id", func(c *gin.Context) {
		id, ok := number(c, "id")
		if !ok {
			return
		}
		if err := store.DeleteModel(p.db(c), member(c), id); err != nil {
			fail(c, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func (p *Platform) saveModel(c *gin.Context, id uint64, status int) {
	var input store.Model
	if !body(c, &input) {
		return
	}
	model, err := store.SaveModel(p.db(c), member(c), id, input)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(status, model)
}
