// Package util provides utility functions and common error types.
package util

import (
	"errors"
	"fmt"
	"strings"
)

// Sentinel errors for precondition failures
var (
	ErrNotConnected       = errors.New("device not connected")
	ErrPermissionDenied   = errors.New("permission denied")
	ErrPreconditionFailed = errors.New("precondition not met")
	ErrValidationFailed   = errors.New("validation failed")
	ErrDeviceLocked       = errors.New("device is locked by another process")
	ErrDeviceZombieIntent = errors.New("device has a zombie operation from a crashed process — inspect with 'device zombie', then rollback or clear before proceeding")
	ErrConflict           = errors.New("conflict: referenced by other entities")
)

// NotFoundError reports that a named resource does not exist — a VLAN, VRF, or
// LAG looked up by name, a zone or topology entry. It is the internal packages'
// not-found: they cannot import the public newtron package, whose own
// NotFoundError the public wrappers translate this into (404).
//
// A missing resource is a precondition failure (DESIGN_PRINCIPLES_NEWTRON §13,
// "Two kinds of refusal"), so it unwraps to ErrPreconditionFailed: a caller that
// tells "missing" from "in use" (ConflictError) sees it as missing.
//
// A spec missing from the loaded specs is spec.NotFoundError instead: replay
// skips an intent that names one (an orphaned intent).
type NotFoundError struct {
	Resource string // resource kind, e.g. "VLAN", "zone"
	Name     string // the name that did not resolve
}

func (e *NotFoundError) Error() string {
	return fmt.Sprintf("%s '%s' not found", e.Resource, e.Name)
}

func (e *NotFoundError) Unwrap() error {
	return ErrPreconditionFailed
}

// ConflictError indicates a requested mutation would violate an invariant
// because of references from other entities. Examples: deleting a topology
// device that has links still wired to it; deleting a profile that one or
// more topology devices still reference; deleting a device record — a VLAN, a
// VRF — while other intent records still depend on it. Operators resolve by removing the
// referring entities first, or by passing force=true to cascade-delete them
// along with the target (per DESIGN_PRINCIPLES §15 operational symmetry:
// cascade is explicit, never implicit).
//
// References names the entities that block the mutation — operator can read
// them off the error and act on each.
//
// Force reports whether passing force=true would cascade past the conflict.
// It is true only for the deletes that actually support a cascade (profile,
// topology-device); spec deletes and existence collisions leave it false, so
// the message and the wire payload never advertise a force that doesn't exist.
// The json tags are the §46 structured wire shape the API serializes into the
// error envelope's Data (resource / name / references[] / force_available).
type ConflictError struct {
	Resource   string   `json:"resource"`        // resource kind being deleted ("topology-device", "profile", a spec kind)
	Name       string   `json:"name"`            // its name
	References []string `json:"references"`      // referring entity descriptions, human-readable
	Force      bool     `json:"force_available"` // true when force=true would cascade the delete
}

func (e *ConflictError) Error() string {
	var msg string
	if len(e.References) == 1 {
		msg = fmt.Sprintf("%s '%s' has 1 reference: %s", e.Resource, e.Name, e.References[0])
	} else {
		msg = fmt.Sprintf("%s '%s' has %d references: %s",
			e.Resource, e.Name, len(e.References), strings.Join(e.References, ", "))
	}
	if e.Force {
		msg += " — pass force=true to cascade"
	}
	return msg
}

func (e *ConflictError) Unwrap() error {
	return ErrConflict
}

// PreconditionError represents a failed precondition check with context
type PreconditionError struct {
	Operation    string
	Resource     string
	Precondition string
	Details      string
}

func (e *PreconditionError) Error() string {
	msg := fmt.Sprintf("precondition failed for %s on %s: %s", e.Operation, e.Resource, e.Precondition)
	if e.Details != "" {
		msg += " (" + e.Details + ")"
	}
	return msg
}

func (e *PreconditionError) Unwrap() error {
	return ErrPreconditionFailed
}

// NewPreconditionError creates a new precondition error
func NewPreconditionError(operation, resource, precondition, details string) *PreconditionError {
	return &PreconditionError{
		Operation:    operation,
		Resource:     resource,
		Precondition: precondition,
		Details:      details,
	}
}

// ValidationError represents one or more validation failures. Field, when set,
// names the request field the failure is attributable to (wire name, e.g.
// "peer_as") — the API layer serializes the error into the response envelope's
// data so clients can attribute the rejection without parsing the message
// (DESIGN_PRINCIPLES_NEWTRON §46).
type ValidationError struct {
	Field  string   `json:"field,omitempty"`
	Errors []string `json:"errors"`
}

func (e *ValidationError) Error() string {
	if len(e.Errors) == 1 {
		return "validation failed: " + e.Errors[0]
	}
	return fmt.Sprintf("validation failed:\n  - %s", strings.Join(e.Errors, "\n  - "))
}

func (e *ValidationError) Unwrap() error {
	return ErrValidationFailed
}

// NewValidationError creates a validation error from messages
func NewValidationError(messages ...string) *ValidationError {
	return &ValidationError{Errors: messages}
}

// ValidationBuilder helps accumulate validation errors
type ValidationBuilder struct {
	errors []string
}

// Add adds an error message if condition is false. Used by the
// spec loader to express required-field checks as a fluent chain.
func (v *ValidationBuilder) Add(condition bool, message string) *ValidationBuilder {
	if !condition {
		v.errors = append(v.errors, message)
	}
	return v
}

// AddErrorf adds a formatted error message
func (v *ValidationBuilder) AddErrorf(format string, args ...interface{}) *ValidationBuilder {
	v.errors = append(v.errors, fmt.Sprintf(format, args...))
	return v
}

// Build returns the validation error or nil if no errors
func (v *ValidationBuilder) Build() error {
	if len(v.errors) == 0 {
		return nil
	}
	return &ValidationError{Errors: v.errors}
}
