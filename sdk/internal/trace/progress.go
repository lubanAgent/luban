package trace

import "context"

// ProgressEvent contains only lifecycle metadata. Inputs, outputs, and errors
// belong to the completed Trace event.
type ProgressEvent struct {
	SpanID    string
	Kind      string
	Name      string
	FlowIndex int
	Status    string
}

type progressKey struct{}

func ObserveProgress(ctx context.Context, observer func(ProgressEvent)) context.Context {
	return context.WithValue(ctx, progressKey{}, observer)
}

func HasProgressObserver(ctx context.Context) bool {
	observer, _ := ctx.Value(progressKey{}).(func(ProgressEvent))
	return observer != nil
}

func (s *Span) reportProgress(status string) {
	observer, _ := s.ctx.Value(progressKey{}).(func(ProgressEvent))
	if observer == nil {
		return
	}
	index := -1
	if s.event.FlowIndex != nil {
		index = *s.event.FlowIndex
	}
	defer func() { _ = recover() }()
	observer(ProgressEvent{SpanID: s.event.SpanID, Kind: s.event.Type, Name: s.event.Name, FlowIndex: index, Status: status})
}
