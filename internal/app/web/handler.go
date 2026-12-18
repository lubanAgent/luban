// Package web serves the hosted catalog and its management API.
package web

import (
	"embed"
	"github.com/google/uuid"
	"github.com/lubanAgent/luban/internal/logging"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	traceviewer "github.com/lubanAgent/luban/sdk/trace-viewer"
)

//go:embed static/*
var assets embed.FS

func Handler() http.Handler { return New(nil) }
func New(p *Platform) http.Handler {
	router := gin.New()
	router.Use(func(c *gin.Context) {
		start := time.Now()
		id := uuid.NewString()
		ctx := logging.WithRequestID(c.Request.Context(), id)
		c.Request = c.Request.WithContext(ctx)
		c.Header("X-Request-ID", id)
		defer func() {
			if recover() != nil {
				logging.Emit(ctx, slog.LevelError, "http.panic")
				if !c.Writer.Written() {
					c.AbortWithStatusJSON(500, gin.H{"error": "服务内部错误"})
				} else {
					c.Abort()
				}
			}
			logging.Emit(ctx, slog.LevelInfo, "http.access", slog.String("method", c.Request.Method), slog.String("route", c.FullPath()), slog.Int("status", c.Writer.Status()), logging.Duration(start))
		}()
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "no-store")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		c.Next()
	})
	router.HandleMethodNotAllowed = true
	router.GET("/ready", func(c *gin.Context) { c.String(200, "success") })
	root, _ := fs.Sub(assets, "static")
	router.StaticFS("/assets", http.FS(root))
	router.StaticFS("/trace", http.FS(traceviewer.Assets))
	router.GET("/", func(c *gin.Context) {
		data, _ := assets.ReadFile("static/index.html")
		c.Data(200, "text/html; charset=utf-8", data)
	})
	api := router.Group("/api/hosted/v1")
	if p == nil {
		api.Any("/*path", func(c *gin.Context) { c.JSON(503, gin.H{"error": "请在部署配置中填写 MySQL 连接并重启"}) })
	} else {
		p.mount(api)
	}
	return router
}
