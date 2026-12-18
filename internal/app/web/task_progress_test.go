package web

import (
	"encoding/json"
	"fmt"
	"testing"

	store "github.com/lubanAgent/luban/internal/app/mysql"
	sdk "github.com/lubanAgent/luban/sdk"
)

func TestWorkflowProgressTracksOnlyTopLevelSteps(t *testing.T) {
	tracker := &progressTracker{}
	tracker.reset(store.Definition{Mode: "workflow", Flow: []store.FlowStep{
		{Type: "model", Name: "准备输入"}, {Type: "model", Name: "生成报告"},
	}}, 2)
	tracker.observe(sdk.ProgressEvent{SpanID: "prepare", FlowIndex: 0, Kind: "agent", Status: "success"})
	tracker.observe(sdk.ProgressEvent{SpanID: "bridge", FlowIndex: 1, Kind: "function", Status: "success"})
	tracker.observe(sdk.ProgressEvent{SpanID: "node", FlowIndex: 2, Kind: "agent", Status: "running"})
	tracker.observe(sdk.ProgressEvent{SpanID: "inner", FlowIndex: -1, Kind: "model", Status: "running"})
	raw, version := tracker.snapshot(0)
	var snapshot taskProgress
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.Attempt != 2 || len(snapshot.Steps) != 2 || snapshot.Steps[0].Status != "success" ||
		snapshot.Steps[1].Status != "running" || len(snapshot.Actions) != 0 {
		t.Fatalf("unexpected progress %+v", snapshot)
	}
	if next, _ := tracker.snapshot(version); next != nil {
		t.Fatal("unchanged progress should not be written again")
	}
}

func TestLoopProgressKeepsRecentActionsAndUpdatesTheirStatus(t *testing.T) {
	tracker := &progressTracker{}
	tracker.reset(store.Definition{Mode: "loop"}, 1)
	for i := 0; i <= maxProgressActions; i++ {
		event := sdk.ProgressEvent{SpanID: fmt.Sprint(i), Name: "fixture", Kind: "model", Status: "running", FlowIndex: -1}
		tracker.observe(event)
		event.Status = "success"
		if i == maxProgressActions {
			event.Status = "error"
		}
		tracker.observe(event)
	}
	raw, _ := tracker.snapshot(0)
	var snapshot taskProgress
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	actions := snapshot.Actions
	if len(actions) != maxProgressActions || actions[0].ID != "1" || actions[len(actions)-1].Status != "error" ||
		actions[len(actions)-1].Round != maxProgressActions+1 {
		t.Fatalf("unexpected actions %+v", actions)
	}
}
