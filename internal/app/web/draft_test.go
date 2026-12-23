package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	driver "gorm.io/driver/mysql"
	"gorm.io/gorm"
	"net/http/httptest"
	"os"
	"testing"
)

func TestDraftRoutes(t *testing.T) {
	g := gin.New()
	(&Platform{}).mount(g.Group("/api"))
	have := map[string]bool{}
	for _, route := range g.Routes() {
		have[route.Method+" "+route.Path] = true
	}
	if !have["POST /api/agents/:id/runs/:run/restore-skill"] {
		t.Fatal("missing snapshot restore endpoint")
	}
	for _, kind := range []string{"agents", "skills"} {
		base := "/api/" + kind
		for _, route := range []string{"POST " + base + "/drafts", "GET " + base + "/:id/draft", "POST " + base + "/:id/draft", "PUT " + base + "/:id/draft", "DELETE " + base + "/:id/draft", "POST " + base + "/:id/version-preview", "POST " + base + "/:id/version-commits"} {
			if !have[route] {
				t.Errorf("缺失入口 %s", route)
			}
		}
	}
}

type payload = map[string]any

func testWorkbench(t *testing.T) (*gorm.DB, string, func(string, string, payload, int) payload) {
	t.Helper()
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("set LUBAN_TEST_MYSQL_DSN")
	}
	db, err := gorm.Open(driver.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pool.Close() })
	secret := uuid.NewString()
	h := sha256.Sum256([]byte(secret))
	tx := db.Begin()
	t.Cleanup(func() { tx.Rollback() })
	if err := tx.Exec("INSERT INTO tblLubanMember(login_name,role_code,token_digest) VALUES(?,?,?)", secret, "admin", fmt.Sprintf("%x", h)).Error; err != nil {
		t.Fatal(err)
	}
	handler := New(&Platform{DB: tx, ModelMasterKey: make([]byte, 32)})
	call := func(method, url string, in payload, status int) payload {
		t.Helper()
		b, _ := json.Marshal(in)
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(method, "/api/hosted/v1"+url, bytes.NewReader(b))
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(rec, req)
		if rec.Code != status {
			t.Fatalf("%s %s => %d want %d %s", method, url, rec.Code, status, rec.Body.String())
		}
		var result payload
		if rec.Code == 200 || rec.Code == 202 {
			if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
				t.Fatal(err)
			}
		}
		return result
	}
	return tx, secret, call
}

func TestDraftLifecycle(t *testing.T) {
	tx, secret, call := testWorkbench(t)
	d := call("POST", "/agents/drafts", payload{"name": "draft"}, 200)
	path := fmt.Sprintf("/agents/%.0f", d["id"])
	if d["head_no"] != float64(0) {
		t.Fatal("draft should have no revision")
	}
	s := call("POST", "/skills/drafts", payload{"key": "skill-" + secret, "name": "notes", "instructions": "content"}, 200)
	model := "model-" + secret
	if err := tx.Exec("INSERT INTO tblLubanModel(model_name) VALUES (?)", model).Error; err != nil {
		t.Fatal(err)
	}
	req := payload{"draft_id": d["draft_id"], "lock_version": d["lock_version"], "name": "summary", "flow": []payload{{"name": "test", "type": "model", "modelName": model, "systemPrompt": "summary", "skills": []payload{{"id": s["id"], "draft_id": s["draft_id"]}}}}}
	d = call("PUT", path+"/draft", req, 200)
	call("PUT", path+"/draft", req, 409)
	call("DELETE", fmt.Sprintf("/skills/%.0f", s["id"]), nil, 409)
	scope := payload{"draft_id": d["draft_id"], "lock_version": d["lock_version"]}
	plan := call("POST", path+"/version-preview", scope, 200)
	scope["plan_token"] = plan["plan_token"]
	for i := 0; i < 2; i++ {
		saved := call("POST", path+"/version-commits", scope, 200)
		if saved["revision"] != float64(1) {
			t.Fatal(saved)
		}
	}
	call("GET", path+"/draft", nil, 404)
	detail := call("GET", path+"/revisions/1", nil, 200)
	if detail["execution_revision"] != nil {
		t.Fatal("publish should not switch")
	}
	call("PUT", path+"/execution-revision", payload{"revision": 1, "execution_epoch": 0}, 204)
	call("PUT", path+"/execution-revision", payload{"revision": 1, "execution_epoch": 0}, 409)
}
