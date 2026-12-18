package web

import (
	"encoding/json"
	"sync"

	store "github.com/lubanAgent/luban/internal/app/mysql"
	runtime "github.com/lubanAgent/luban/internal/app/run"
	sdk "github.com/lubanAgent/luban/sdk"
)

const maxProgressActions = 30

type progressEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	DisplayName string `json:"display_name,omitempty"`
	Kind        string `json:"kind"`
	Status      string `json:"status"`
	Round       int    `json:"round,omitempty"`
}

type taskProgress struct {
	Mode    string          `json:"mode"`
	Attempt int             `json:"attempt"`
	Version uint64          `json:"version"`
	Round   int             `json:"round,omitempty"`
	Steps   []progressEntry `json:"steps,omitempty"`
	Actions []progressEntry `json:"actions,omitempty"`
}

func initialTaskProgress(definition store.Definition, attempt int) taskProgress {
	progress := taskProgress{Mode: definition.Mode, Attempt: attempt, Version: 1}
	if definition.Mode == "workflow" {
		for _, step := range definition.Flow {
			progress.Steps = append(progress.Steps, progressEntry{Name: step.Name, Kind: step.Type, Status: "pending"})
		}
	}
	return progress
}

type progressTracker struct {
	mu          sync.Mutex
	state       taskProgress
	nodeIndices map[int]int
	toolNames   map[string]string
}

func (p *progressTracker) reset(definition store.Definition, attempt int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state = initialTaskProgress(definition, attempt)
	p.nodeIndices = runtime.WorkflowNodeIndices(definition.Flow)
}

func (p *progressTracker) setToolNames(names map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.toolNames = names
}

func (p *progressTracker) observe(event sdk.ProgressEvent) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.state.Mode == "workflow" {
		index, authored := p.nodeIndices[event.FlowIndex]
		if !authored || (event.Kind != "agent" && event.Kind != "function") {
			return
		}
		step := &p.state.Steps[index]
		step.ID, step.Status = event.SpanID, event.Status
		p.state.Version++
		return
	}
	switch event.Kind {
	case "model", "tool", "skill":
	default:
		return
	}
	for i := len(p.state.Actions) - 1; i >= 0; i-- {
		if action := &p.state.Actions[i]; action.ID == event.SpanID {
			action.Status = event.Status
			p.state.Version++
			return
		}
	}
	if event.Status != "running" {
		return
	}
	if event.Kind == "model" {
		p.state.Round++
	}
	if len(p.state.Actions) >= maxProgressActions {
		copy(p.state.Actions, p.state.Actions[1:])
		p.state.Actions = p.state.Actions[:maxProgressActions-1]
	}
	action := progressEntry{ID: event.SpanID, Name: event.Name, Kind: event.Kind, Status: event.Status, Round: p.state.Round}
	if event.Kind == "tool" && p.toolNames[event.Name] != event.Name {
		action.DisplayName = p.toolNames[event.Name]
	}
	p.state.Actions = append(p.state.Actions, action)
	p.state.Version++
}

func (p *progressTracker) snapshot(after uint64) (json.RawMessage, uint64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.state.Version <= after {
		return nil, after
	}
	payload, _ := json.Marshal(p.state)
	return payload, p.state.Version
}
