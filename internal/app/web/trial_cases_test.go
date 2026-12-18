package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	store "github.com/lubanAgent/luban/internal/app/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestCaseMaterialBoundToAgentAndVersion(t *testing.T) {
	p := Platform{ModelKeyPath: t.TempDir() + "/key"}
	row := trialCase{ID: uuid.NewString(), AgentID: 8, Version: 2}
	data := []byte(`{"input":"sensitive-example","context":"test context"}`)
	sealed, err := p.sealMaterial(row.scope(), data, true)
	if err != nil || bytes.Contains(sealed, []byte("sensitive-example")) {
		t.Fatalf("sealing case: %v", err)
	}
	var got caseMaterial
	if err := p.openMaterial(row.scope(), sealed, &got); err != nil || string(got.Input) != `"sensitive-example"` {
		t.Fatalf("open case: %v", err)
	}
	other := row
	other.Version++
	if p.openMaterial(other.scope(), sealed, &got) == nil {
		t.Fatal("accepted another version")
	}
	other = row
	other.AgentID++
	if p.openMaterial(other.scope(), sealed, &got) == nil {
		t.Fatal("accepted another agent")
	}
}

// Same opt-in database convention as the management tests. Never commit fixtures.
func TestCaseRoutes(t *testing.T) {
	dsn := os.Getenv("LUBAN_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("requires migrated test MySQL")
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{TranslateError: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	tx := db.Begin()
	defer tx.Rollback()
	var owner store.Member
	if err = tx.Table("tblLubanMember").Where("role_code='admin'").Take(&owner).Error; err != nil {
		t.Fatal(err)
	}
	model, err := store.SaveModel(tx, owner, 0, store.Model{Name: uuid.NewString(), Type: "openai"})
	if err != nil {
		t.Fatal(err)
	}
	owner.RoleCode = "member"
	k, _ := store.Kind("agents")
	def := store.Definition{Key: uuid.NewString(), Name: "用例测试", Model: model.Name, Prompt: "测试"}
	id, err := store.Save(tx, nil, k, owner, 0, def)
	if err != nil {
		t.Fatal(err)
	}
	agentPath := fmt.Sprintf("/agents/%d/cases", id)
	p := Platform{DB: tx, ModelKeyPath: t.TempDir() + "/key"}
	actor := owner
	router := gin.New()
	g := router.Group("/")
	g.Use(func(c *gin.Context) { c.Set("member", actor) })
	p.mountTrialCases(g)
	call := func(method, suffix, body string, want int) string {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, agentPath+suffix, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, suffix, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	payload := `{"name":"示例","revision":1,"context":"private","input":"test input"}`
	call("POST", "", `{"name":"错误类型","revision":1,"input":{"arg":"a"}}`, 400)
	var saved trialCase
	if err = json.Unmarshal([]byte(call("POST", "", payload, 200)), &saved); err != nil || saved.ID == "" {
		t.Fatal(err)
	}
	call("POST", "", payload, 400)
	suffix := "/" + saved.ID
	if strings.Contains(call("GET", "", "", 200), "private") {
		t.Fatal("case list exposed context")
	}
	actor.ID++
	call("GET", "", "", 404)
	call("GET", suffix, "", 404)
	call("DELETE", suffix, `{"version":1}`, 404)
	actor = owner
	def.Base = 1
	if _, err = store.Save(tx, nil, k, owner, id, def); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(call("GET", suffix, "", 200), "test input") {
		t.Fatal("case missing after revision change")
	}
	update := `{"version":1,"name":"新版","revision":2,"input":"updated"}`
	call("PUT", suffix, update, 200)
	call("PUT", suffix, update, 409)
	call("DELETE", suffix, `{"version":1}`, 409)
	call("DELETE", suffix, `{"version":2}`, 204)
	call("GET", suffix, "", 404)
}
