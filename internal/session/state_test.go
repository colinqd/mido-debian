package session

import (
	"errors"
	"testing"
)

func TestValidSessionTransitions(t *testing.T) {
	steps := []State{Discovered, Requested, Authorized, OfferSent, AnswerReceived, ICEChecking, P2PConnected, Active, Closing, Closed}
	current := steps[0]
	for _, next := range steps[1:] {
		got, err := Transition(current, next)
		if err != nil {
			t.Fatalf("Transition(%s, %s): %v", current, next, err)
		}
		current = got
	}
	if current != Closed {
		t.Fatalf("final state = %s, want %s", current, Closed)
	}
}

func TestRejectsResurrectionAndSkippedStates(t *testing.T) {
	if _, err := Transition(Closed, Active); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected invalid transition, got %v", err)
	}
	if _, err := Transition(Requested, P2PConnected); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected skipped state to fail, got %v", err)
	}
}

func TestICECanFallBackToRelay(t *testing.T) {
	got, err := Transition(ICEChecking, RelayPending)
	if err != nil || got != RelayPending {
		t.Fatalf("ICE relay transition = %s, %v", got, err)
	}
}
