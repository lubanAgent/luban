package mysql

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Both paths must lock the same record. A shared lock on a covering
// secondary index does not prevent a concurrent primary-key FOR UPDATE.
func TestAgentHoldsModelPrimaryLock(t *testing.T) {
	db := managementDB(t)
	var model Model
	err := db.Table(modelTable).Take(&model).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		t.Skip("requires a registered model")
	}
	if err != nil {
		t.Fatal(err)
	}
	writer := db.Begin()
	defer writer.Rollback()
	if err := lockAgentModels(writer, []FlowStep{{Type: "model", Model: model.Name}}); err != nil {
		t.Fatal(err)
	}
	admin := db.Begin()
	defer admin.Rollback()
	if admin.Error != nil {
		t.Fatal(admin.Error)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	var current Model
	err = lock(admin.WithContext(ctx).Table(modelTable)).Where("id=?", model.ID).Take(&current).Error
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("model change should wait for revision commit, got %v", err)
	}
}

func TestRevisionModelProtection(t *testing.T) {
	tx := managementTx(t)
	var owner Member
	if err := tx.Table("tblLubanMember").Where("role_code='admin'").Take(&owner).Error; err != nil {
		t.Fatal(err)
	}
	add := func(name string) Model {
		t.Helper()
		m, err := SaveModel(tx, owner, 0, Model{Name: name, Type: "openai"})
		if err != nil {
			t.Fatal(err)
		}
		return m
	}
	first := add("case-" + uuid.NewString() + `-%_"甲`)
	second := add(uuid.NewString())
	unused := add(strings.ToUpper(first.Name))
	kind := catalog["agents"]
	count := 7
	d := Definition{Key: uuid.NewString(), Name: "test", Model: first.Name, Prompt: "use " + unused.Name, ReasoningEffort: "off", MaxLoopCount: &count}
	id, err := Save(tx, nil, kind, owner, 0, d)
	if err != nil {
		t.Fatal(err)
	}
	load := func(no uint64) Definition {
		t.Helper()
		item, err := Get(tx, kind, owner, id, no)
		if err != nil {
			t.Fatal(err)
		}
		return item.Definition
	}
	checkLoop := func() {
		t.Helper()
		loop := load(1)
		if len(loop.Flow) != 1 || loop.Flow[0].Model != first.Name || loop.Model != first.Name ||
			loop.Prompt != d.Prompt || loop.ReasoningEffort != "off" ||
			loop.MaxLoopCount == nil || *loop.MaxLoopCount != count {
			t.Fatal("loop settings lost")
		}
	}
	checkLoop()
	var raw struct{ AgentConfig []byte }
	row := tx.Table("tblLubanAgentRevision").Where("agent_id=? AND revision_no=1", id)
	if err := row.Session(&gorm.Session{}).Take(&raw).Error; err != nil {
		t.Fatal(err)
	}
	var config map[string]json.RawMessage
	if err := json.Unmarshal(raw.AgentConfig, &config); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"model", "prompt", "reasoningEffort", "maxLoopCount"} {
		if _, ok := config[key]; ok {
			t.Fatalf("duplicate field %s", key)
		}
	}
	blocked := func(m Model) {
		t.Helper()
		if _, err := SaveModel(tx, owner, m.ID, m); err != nil {
			t.Fatal("unchanged model", err)
		}
		renamed := m
		renamed.Name = uuid.NewString()
		switched := m
		switched.Type = "anthropic"
		_, renameErr := SaveModel(tx, owner, m.ID, renamed)
		_, typeErr := SaveModel(tx, owner, m.ID, switched)
		for _, err := range []error{renameErr, typeErr, DeleteModel(tx, owner, m.ID)} {
			if status, message := Status(err); status != 409 || !strings.Contains(message, "引用") {
				t.Fatalf("expected reference conflict, got %v", err)
			}
		}
	}
	blocked(first)
	// A name in a prompt or with different case is not a model reference.
	unused.Type = "anthropic"
	unused.Name = uuid.NewString()
	if _, err := SaveModel(tx, owner, unused.ID, unused); err != nil {
		t.Fatal(err)
	}
	if err := DeleteModel(tx, owner, unused.ID); err != nil {
		t.Fatal(err)
	}

	// Simulate a revision created by an older flat Loop client.
	legacy, err := json.Marshal(agentSettings{Model: d.Model, Prompt: d.Prompt, ReasoningEffort: "off", MaxLoopCount: &count})
	if err != nil {
		t.Fatal(err)
	}
	if err := row.Update("agent_config", string(legacy)).Error; err != nil {
		t.Fatal(err)
	}
	checkLoop()
	d.Base = 1
	third := add(uuid.NewString())
	d.Flow = []FlowStep{
		{Name: "a", Type: "model", Model: third.Name, Prompt: "a"},
		{Name: "b", Type: "model", Model: second.Name, Prompt: "b"},
	}
	if _, err := Save(tx, nil, kind, owner, id, d); err != nil {
		t.Fatal(err)
	}
	blocked(first) // referenced only by the legacy history
	blocked(second)
	blocked(third)
	d.Base = 2
	d.Flow[1].Model = uuid.NewString()
	if _, err := Save(tx, nil, kind, owner, id, d); err == nil || !strings.Contains(err.Error(), "模型未登记") {
		t.Fatalf("accepted unregistered model: %v", err)
	}
	if got := load(0); got.Base != 2 || len(got.Flow) != 2 || got.Flow[1].Model != second.Name {
		t.Fatal("failed save changed revision")
	}
}
