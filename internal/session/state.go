package session

import (
	"errors"
	"fmt"
)

type State string

const (
	Discovered     State = "DISCOVERED"
	Requested      State = "REQUESTED"
	Authorized     State = "AUTHORIZED"
	OfferSent      State = "OFFER_SENT"
	AnswerReceived State = "ANSWER_RECEIVED"
	ICEChecking    State = "ICE_CHECKING"
	P2PConnected   State = "P2P_CONNECTED"
	Active         State = "ACTIVE"
	RelayPending   State = "RELAY_PENDING"
	Closing        State = "CLOSING"
	Closed         State = "CLOSED"
	Rejected       State = "REJECTED"
	Expired        State = "EXPIRED"
	Failed         State = "FAILED"
)

var ErrInvalidTransition = errors.New("invalid session state transition")

var transitions = map[State]map[State]struct{}{
	Discovered:     set(Requested, Expired, Rejected, Failed),
	Requested:      set(Authorized, Closing, Rejected, Expired, Failed),
	Authorized:     set(OfferSent, Closing, Expired, Failed),
	OfferSent:      set(AnswerReceived, Closing, Expired, Failed),
	AnswerReceived: set(ICEChecking, Closing, Expired, Failed),
	ICEChecking:    set(P2PConnected, RelayPending, Closing, Expired, Failed),
	RelayPending:   set(Active, Closing, Expired, Failed),
	P2PConnected:   set(Active, Closing, Failed),
	Active:         set(Closing, Failed),
	Closing:        set(Closed, Failed),
}

func set(states ...State) map[State]struct{} {
	result := make(map[State]struct{}, len(states))
	for _, state := range states {
		result[state] = struct{}{}
	}
	return result
}

func CanTransition(from, to State) bool {
	_, ok := transitions[from][to]
	return ok
}

func Transition(from, to State) (State, error) {
	if !CanTransition(from, to) {
		return from, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, from, to)
	}
	return to, nil
}
