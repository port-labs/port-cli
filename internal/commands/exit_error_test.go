package commands

import (
	"errors"
	"fmt"
	"testing"
)

func TestExitError_FoundThroughWrapping(t *testing.T) {
	err := fmt.Errorf("context: %w", &ExitError{Code: 3, Message: "workflow run wfr_x completed with result CANCELLED"})

	var exitErr *ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected errors.As to find an *ExitError in %v", err)
	}
	if exitErr.Code != 3 {
		t.Errorf("expected code 3, got %d", exitErr.Code)
	}
	if err.Error() != "context: workflow run wfr_x completed with result CANCELLED" {
		t.Errorf("expected the message to be the error text, got %q", err.Error())
	}
}
