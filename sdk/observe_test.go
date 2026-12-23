package luban

import (
	"errors"
	"reflect"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRunObservedCapturesBeforeInvoke(t *testing.T) {
	var calls int
	rt := newBusinessRuntime(t, []NodeConfig{{Func: "Write"}}, map[string]any{
		"Write": func(c *gin.Context, in int) int { calls++; return in + 1 },
	})
	sentinel := errors.New("checkpoint unavailable")
	var events []FlowEvent
	observe := func(c *gin.Context, e FlowEvent) error {
		if RunID(c) == "" {
			t.Error("no run id")
		}
		events = append(events, e)
		if e.State == "entered" {
			return sentinel
		}
		return nil
	}
	_, err := rt.RunObserved(&gin.Context{}, "test", 3, RunOptions{Observe: observe, FlowOffset: 2})
	if err == nil || calls != 0 || len(events) == 0 || events[0].FlowIndex != 2 || events[0].Value != 3 || !events[0].HasValue {
		t.Fatalf("call despite entry failure: calls %d, events %v, error %v", calls, events, err)
	}
	events = nil
	got, err := rt.RunObserved(&gin.Context{}, "test", 3, RunOptions{Observe: func(c *gin.Context, e FlowEvent) error { events = append(events, e); return nil }, Function: func(c *gin.Context, index int, name string, input any, output reflect.Type, call func() (any, error)) (any, error) {
		if index != 0 || name != "Write" || input != 3 || output != reflect.TypeFor[int]() {
			t.Error("wrong intercept")
		}
		return 9, nil
	}})
	if err != nil || calls != 0 || got != 9 || len(events) != 2 || events[1].State != "success" || events[1].Value != 9 {
		t.Fatalf("mock: got %v calls %d events %v error %v", got, calls, events, err)
	}
}

func TestObserverDoesNotReportSuccessWhenPolicyPanics(t *testing.T) {
	rt := newBusinessRuntime(t, []NodeConfig{{Func: "Write"}}, map[string]any{"Write": func(*gin.Context) string { return "written" }})
	var states []string
	_, err := rt.RunObserved(&gin.Context{}, "test", "input", RunOptions{
		Observe: func(c *gin.Context, e FlowEvent) error { states = append(states, e.State); return nil },
		Function: func(*gin.Context, int, string, any, reflect.Type, func() (any, error)) (any, error) {
			panic("unexpected policy error")
		},
	})
	if err == nil || !reflect.DeepEqual(states, []string{"entered", "error"}) {
		t.Fatalf("states %v, error %v", states, err)
	}
}
