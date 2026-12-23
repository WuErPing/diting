package engine

import (
	"errors"
	"testing"
	"time"
)

func TestReconnectStatusSurvivesFinalSegmentAndPreservesErrors(t *testing.T) {
	started := time.Now()
	e := &Engine{
		status: Status{State: StateRunning, StartedAt: &started},
		events: make(chan Event, 8),
	}
	e.setReconnecting(true)
	e.segmentSaved()
	if s := e.Status(); !s.Reconnecting || s.SegmentCount != 1 || s.StartedAt != &started {
		t.Fatalf("flushing the old segment changed capture health: %+v", s)
	}
	e.setError(errors.New("save failed"))
	e.setReconnecting(false)
	if s := e.Status(); s.Reconnecting || s.LastError != "save failed" {
		t.Fatalf("recovery lost an unrelated error: %+v", s)
	}
	close(e.events)
	for _, want := range []bool{true, false} {
		event := <-e.events
		if event.Type != "status" || event.Status.Reconnecting != want {
			t.Fatalf("missing status transition: %+v", event)
		}
		if want {
			<-e.events // save error
		}
	}
}
