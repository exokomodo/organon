// Package engine implements Organon's directed cyclic work-graph engine, cycle validator,
// native isolation policy enforcement, checkpoint/rollback subsystem, and 14-tool service layer.
package engine

import (
	"errors"
	"fmt"
)

// Canonical Organon error codes (Design 0002 Section 3.1).
const (
	ErrInvalidSchema           = "ERR_INVALID_SCHEMA"
	ErrUnboundedCycle          = "ERR_UNBOUNDED_CYCLE"
	ErrInvalidCondition        = "ERR_INVALID_CONDITION"
	ErrNotFound                = "ERR_NOT_FOUND"
	ErrRevisionConflict        = "ERR_REVISION_CONFLICT"
	ErrNodeNotReady            = "ERR_NODE_NOT_READY"
	ErrLeaseExpired            = "ERR_LEASE_EXPIRED"
	ErrLeaseMismatch           = "ERR_LEASE_MISMATCH"
	ErrStateConflict           = "ERR_STATE_CONFLICT"
	ErrCycleBudgetExhausted    = "ERR_CYCLE_BUDGET_EXHAUSTED"
	ErrGateOpen                = "ERR_GATE_OPEN"
	ErrIsolationViolation      = "ERR_ISOLATION_VIOLATION"
	ErrCleanRoomTaintViolation = "ERR_CLEAN_ROOM_TAINT_VIOLATION"
	ErrTopologyLocked          = "ERR_TOPOLOGY_LOCKED"
)

// ErrorPayload is the structured error body serialized inside ErrorEnvelope.
type ErrorPayload struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

// ErrorEnvelope is the canonical JSON error wire format for CLI, MCP, and HTTP responses.
type ErrorEnvelope struct {
	Error ErrorPayload `json:"error"`
}

// Error is a structured domain error returned by engine service methods.
type Error struct {
	Code    string
	Message string
	Details map[string]any
}

// Error implements the error interface.
func (e *Error) Error() string {
	return fmt.Sprintf("%s: %s", e.Code, e.Message)
}

// Envelope wraps the engine error in the canonical ErrorEnvelope.
func (e *Error) Envelope() ErrorEnvelope {
	return ErrorEnvelope{
		Error: ErrorPayload{
			Code:    e.Code,
			Message: e.Message,
			Details: e.Details,
		},
	}
}

// NewError creates a new structured engine Error.
func NewError(code, message string, details map[string]any) *Error {
	return &Error{
		Code:    code,
		Message: message,
		Details: details,
	}
}

// AsError extracts a structured engine Error from err if present.
func AsError(err error) (*Error, bool) {
	var target *Error
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

// EnvelopeFromError converts any error into an ErrorEnvelope.
func EnvelopeFromError(err error) ErrorEnvelope {
	if engErr, ok := AsError(err); ok {
		return engErr.Envelope()
	}
	return ErrorEnvelope{
		Error: ErrorPayload{
			Code:    ErrInvalidSchema,
			Message: err.Error(),
		},
	}
}
