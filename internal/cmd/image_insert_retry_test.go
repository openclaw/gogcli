package cmd

import (
	"context"
	"errors"
	"testing"
	"time"

	gapi "google.golang.org/api/googleapi"
)

func TestRetryImageInsert(t *testing.T) {
	original := imageInsertRetryDelays
	t.Cleanup(func() { imageInsertRetryDelays = original })
	imageInsertRetryDelays = []time.Duration{0, 0}
	loading := &gapi.Error{Code: 400, Message: "error retrieving the image"}
	serverError := &gapi.Error{Code: 503, Message: "error retrieving the image"}
	invalid := &gapi.Error{Code: 400, Message: "invalid request"}
	for _, tc := range []struct {
		name     string
		failures []error
		want     error
	}{
		{"image loading", []error{loading, nil}, nil},
		{"server error stops", []error{serverError}, serverError},
		{"loading then server error", []error{loading, serverError}, serverError},
		{"permanent", []error{invalid}, invalid},
		{"exhausted", []error{loading, loading, loading}, loading},
	} {
		t.Run(tc.name, func(t *testing.T) {
			attempts := 0
			err := retryImageInsert(t.Context(), func() error {
				if attempts >= len(tc.failures) {
					t.Fatal("unexpected retry")
				}
				attempts++
				return tc.failures[attempts-1]
			})
			if attempts != len(tc.failures) || !errors.Is(err, tc.want) {
				t.Fatalf("got %d attempts and %v, want %d and %v", attempts, err, len(tc.failures), tc.want)
			}
		})
	}
}

func TestImageInsertRetryCancellation(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := waitImageInsertRetry(ctx, time.Minute); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait: %v", err)
	}
}
