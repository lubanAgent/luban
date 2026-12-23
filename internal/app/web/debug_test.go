package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

func TestWorkbenchRoutes(t *testing.T) {
	r := New(&Platform{})
	for _, path := range []string{"/agents/1/debug/tasks", "/agents/1/debug/plan", "/skills/1/debug/tasks", "/agents/1/runs/test/stop", "/agents/1/runs/test/actions/test/decision"} {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/hosted/v1"+path, nil))
		if w.Code != http.StatusUnauthorized {
			t.Errorf("%s requires a member, got %d", path, w.Code)
		}
	}
}

func TestDebugSnapshotLifecycle(t *testing.T) {
	tx, seed, call := testWorkbench(t)
	model := "test-" + seed
	if err := tx.Exec("INSERT INTO tblLubanModel(model_name) VALUES (?)", model).Error; err != nil {
		t.Fatal(err)
	}
	key := uuid.NewString()
	node := payload{"name": "outline", "type": "model", "modelName": model, "systemPrompt": "before"}
	draft := payload{"name": "snapshot", "baseUrl": "https://example.com/v1", "apiKey": key, "flow": []payload{node}}
	d := call("POST", "/agents/drafts", draft, 200)
	path := fmt.Sprintf("/agents/%.0f", d["id"])
	input := payload{"source": "custom", "value": "sample"}
	req := payload{"scope": "full", "input": input, "config": payload{"source": "draft", "draft_id": d["draft_id"], "lock_version": d["lock_version"]}}
	plan := call("POST", path+"/debug/plan", req, 200)
	req["plan_token"], req["request_id"] = plan["plan_token"], uuid.NewString()
	input["value"] = "tampered"
	call("POST", path+"/debug/tasks", req, 409)
	input["value"] = "sample"
	id := call("POST", path+"/debug/tasks", req, 202)["run_id"].(string)
	node["systemPrompt"] = "after"
	draft["draft_id"], draft["lock_version"] = d["draft_id"], d["lock_version"]
	call("PUT", path+"/draft", draft, 200)
	if call("POST", path+"/debug/tasks", req, 202)["run_id"] != id {
		t.Fatal("retry created another run")
	}
	req["request_id"] = uuid.NewString()
	call("POST", path+"/debug/tasks", req, 409)
	run := path + "/runs/" + id
	data, _ := json.Marshal(call("GET", run+"/snapshot", nil, 200))
	if strings.Contains(string(data), key) || strings.Contains(string(data), "modelKeyCipher") || !strings.Contains(string(data), "before") {
		t.Fatal("snapshot lost isolation")
	}
	other := call("POST", "/agents/drafts", payload{"name": "another"}, 200)
	call("GET", fmt.Sprintf("/agents/%.0f/runs/%s/snapshot", other["id"], id), nil, 404)
	t.Run("action approval is single use and expires with the lease", func(t *testing.T) {
		var task taskRun
		if err := tx.Table(taskTable).Where("run_id=?", id).Take(&task).Error; err != nil {
			t.Fatal(err)
		}
		lease := uuid.NewString()
		action := pendingAction{Kind: "action", State: "pending", ID: uuid.NewString(), TraceID: uuid.NewString(), NodeUID: uuid.NewString(), Expires: time.Now().Add(time.Minute).Unix()}
		cp := checkpoint{RunID: id, MemberID: task.MemberID, AgentID: task.AgentID, NodeUID: action.NodeUID, TraceRunID: action.TraceID, StepNo: 1, VisitNo: 1, NodeState: "entered", ContractHash: digest(1), UpstreamHash: digest(2), ExpiresAt: time.Now().Add(time.Hour), Meta: encode(payload{})}
		if err := tx.Table(checkpointTable).Create(&cp).Error; err != nil {
			t.Fatal(err)
		}
		update := func(changes payload) {
			t.Helper()
			if err := tx.Table(taskTable).Where("id=?", task.ID).Updates(changes).Error; err != nil {
				t.Fatal(err)
			}
		}
		update(payload{"status": "running", "lease_token": lease, "lease_until": time.Now().Add(time.Minute).UTC(), "request_json": encode(action)})
		task.LeaseToken = lease
		decision := run + "/actions/" + action.ID + "/decision"
		call("POST", run+"/supplement", payload{"turn": 1, "input": "approve"}, 409)
		call("POST", decision, payload{"decision": "approve"}, 200)
		call("POST", decision, payload{"decision": "approve"}, 409)
		action.ID = uuid.NewString()
		update(payload{"request_json": encode(action)})
		call("POST", decision, payload{"decision": "approve"}, 409)
		action.State = "dispatching"
		update(payload{"request_json": encode(action), "lease_until": time.Now().UTC().Add(-time.Minute)})
		if err := withLease(tx, task, func(*gorm.DB) error { t.Fatal("expired worker wrote back"); return nil }); err == nil {
			t.Fatal("expired lease accepted")
		}
		p := &Platform{DB: tx}
		if err := p.expireTasks(tx); err != nil {
			t.Fatal(err)
		}
		var interrupted taskRun
		if err := tx.Table(taskTable).Where("id=?", task.ID).Take(&interrupted).Error; err != nil || interrupted.Status != "interrupted" || !strings.Contains(interrupted.ErrorMsg, "结果未知") {
			t.Fatalf("interrupted: %v %s", err, interrupted.Status)
		}
	})
	for i := 0; i < 2; i++ {
		call("POST", run+"/stop", nil, 200)
	}
	if err := tx.Table(snapshotTable).Where("run_id=?", id).Update("expires_at", "2001-01-01 00:00:00").Error; err != nil {
		t.Fatal(err)
	}
	call("GET", run+"/snapshot", nil, 410)
	platform := Platform{DB: tx}
	if err := platform.purgeMaterials(tx); err != nil {
		t.Fatal(err)
	}
	var row taskRun
	if err := tx.Table(taskTable).Where("run_id=?", id).Take(&row).Error; err != nil || len(row.InputCipher) > 0 || row.InputPreview != "" {
		t.Fatal("retained expired node material")
	}
	result := call("GET", run+"/result", nil, 200)
	if result["input_expired"] != true || result["input"] != "" {
		t.Fatal("expected historical result without input")
	}
}

func TestDebugInputPrivacyAndLimits(t *testing.T) {
	raw := json.RawMessage(`{"nested":{"api_key":"fixture-value","count":9007199254740993}}`)
	if s := taskPreview(raw); strings.Contains(s, "fixture-value") || !strings.Contains(s, "9007199254740993") {
		t.Fatal(s)
	}
	p := Platform{ModelMasterKey: make([]byte, 32)}
	m := taskMaterial{Input: json.RawMessage(`"` + strings.Repeat("a", maxTaskInput) + `"`)}
	if _, err := p.sealTask("test", m); err == nil {
		t.Fatal("oversized full task accepted")
	}
	if _, err := p.sealTaskInput("test", m, true); err != nil {
		t.Fatal(err)
	}
}

func TestValidationPreservesLargeIdentifiers(t *testing.T) {
	if checkOutput(`{"id":9007199254740993}`, `{"id":9007199254740992}`) != "不通过" {
		t.Fatal("rounded large identifier")
	}
	if checkOutput(`{"id":1,"extra":"ok"}`, `{"id":1}`) != "通过" || checkOutput("ok", "") != "待人工判断" {
		t.Fatal("incorrect case result")
	}
}
