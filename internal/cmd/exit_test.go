package cmd

import (
	"errors"
	"fmt"
	"testing"
)

func TestExitErrorErrorAndUnwrap(t *testing.T) {
	var nilErr *ExitError
	if got := nilErr.Error(); got != "" {
		t.Fatalf("expected empty error for nil receiver, got %q", got)
	}

	if got := nilErr.Unwrap(); got != nil {
		t.Fatalf("expected nil unwrap for nil receiver, got %v", got)
	}

	err := &ExitError{}
	if got := err.Error(); got != "" {
		t.Fatalf("expected empty error for nil Err, got %q", got)
	}

	baseErr := errors.New("boom")
	err.Err = baseErr
	if got := err.Error(); got != "boom" {
		t.Fatalf("expected boom, got %q", got)
	}

	if !errors.Is(err, baseErr) {
		t.Fatalf("expected base err, got %v", err.Unwrap())
	}
}

func TestExitCode(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{nil, 0},
		{errors.New("boom"), 1},
		{&ExitError{Code: -1}, 1},
		{&ExitError{Code: 0}, 0},
		{&ExitError{Code: 3}, 3},
		{fmt.Errorf("wrapped: %w", &ExitError{Code: 5}), 5},
	} {
		if got := ExitCode(tc.err); got != tc.want {
			t.Errorf("ExitCode(%#v)=%d, want %d", tc.err, got, tc.want)
		}
	}
}
