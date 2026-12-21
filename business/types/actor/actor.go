// Package actor names who made a call, so audit rows and limits can tell a
// person from an agent acting for that person.
package actor

import "uuid"

// Kind is the type of the current actor.
type Kind string

// Actor kinds. Service is a caller with no person behind it.
const (
	Human   Kind = "human"
	Agent   Kind = "agent"
	Service Kind = "service"
)

// Actor is the current actor, the OAuth client it used and its agent run, when known.
type Actor struct {
	Kind       Kind
	ClientID   string
	AgentRunID uuid.UUID
}
