package xerror

import (
	"errors"
	"testing"
)

func TestWithCause(t *testing.T) {
	cause := errors.New("deadlock detected")
	err := WithCause(InternalServerError, cause)

	if err.Error() != InternalServerError.Error() {
		t.Errorf("Error() = %q, must be the client-facing text only", err.Error())
	}
	var e *Error
	if !errors.As(err, &e) || e != InternalServerError {
		t.Errorf("errors.As must find the client error, got %v", e)
	}
	if !errors.Is(err, cause) || !errors.Is(err, InternalServerError) {
		t.Error("errors.Is must see both the client error and the cause")
	}
	var c *CausedError
	if !errors.As(err, &c) || c.Cause() != cause {
		t.Error("the cause must be reachable")
	}
	if WithCause(DatabaseError, nil) != error(DatabaseError) {
		t.Error("a nil cause must return the client error itself")
	}
}
