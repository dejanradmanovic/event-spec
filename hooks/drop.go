package hooks

import "errors"

// ErrDropped matches, under errors.Is, every error a Before hook returns to drop an event on
// purpose, such as for a missing consent, bot traffic or a test account. A dropped call is not
// a failure: Track returns nil, its DispatchResult reports the drop and its reason, no
// provider is called, and Complete hooks receive the drop error.
var ErrDropped = errors.New("event dropped")

// DropError is the error Drop returns. Reason says why the event was dropped.
type DropError struct {
	Reason string
}

// Drop returns the error a Before hook returns to drop the event, with the reason.
func Drop(reason string) error {
	return &DropError{Reason: reason}
}

func (e *DropError) Error() string {
	if e.Reason == "" {
		return ErrDropped.Error()
	}
	return ErrDropped.Error() + ": " + e.Reason
}

// Is makes every DropError match ErrDropped.
func (e *DropError) Is(target error) bool {
	return target == ErrDropped
}

// DropReason reports whether err drops an event, and its reason: a DropError's Reason, or ""
// for ErrDropped itself or another error that matches it.
func DropReason(err error) (string, bool) {
	if !errors.Is(err, ErrDropped) {
		return "", false
	}
	var de *DropError
	if errors.As(err, &de) {
		return de.Reason, true
	}
	return "", true
}
