package router_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/lubanAgent/luban/router"
)

func TestRegisterSubmissionUsesOnlyConfiguredRoute(t *testing.T) {
	type exportRequest struct {
		Document string `json:"document" binding:"required"`
	}
	engine := gin.New()
	var queued []string
	router.RegisterSubmission(engine, "/exports", func(_ *gin.Context, request exportRequest) (int, error) {
		queued = append(queued, request.Document)
		return len(queued), nil
	}, func(ctx *gin.Context, output any, err error) {
		if err != nil {
			ctx.Status(http.StatusBadRequest)
			return
		}
		ctx.JSON(http.StatusAccepted, gin.H{"job": output})
	})
	for _, tc := range []struct {
		path, body string
		status     int
	}{
		{"/unknown", `{"document":"other"}`, http.StatusNotFound},
		{"/exports", `{}`, http.StatusBadRequest},
		{"/exports", `{"document":"notes"}`, http.StatusAccepted},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		engine.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("POST %s returned %d, want %d", tc.path, rec.Code, tc.status)
		}
	}
	if len(queued) != 1 || queued[0] != "notes" {
		t.Fatalf("unexpected submissions: %v", queued)
	}
}
