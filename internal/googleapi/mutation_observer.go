package googleapi

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
)

// SingleMutation records the response at the network boundary, before
// decompression, response limits or JSON parsing can discard it.
type SingleMutation struct {
	attempted atomic.Bool
	status    atomic.Int32
}

type mutationKey struct{}

func WithSingleMutation(ctx context.Context, attempt *SingleMutation) context.Context {
	return context.WithValue(WithoutRetries(ctx), mutationKey{}, attempt)
}

func (m *SingleMutation) Result() (bool, int) { return m.attempted.Load(), int(m.status.Load()) }

var (
	errSecondMutation   = errors.New("second mutation refused")
	errMutationRedirect = errors.New("mutation redirect refused")
)

type mutationTransport struct {
	base    http.RoundTripper
	attempt *SingleMutation
}

//nolint:wrapcheck // preserve the underlying transport error
func (t mutationTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method == http.MethodGet || req.Method == http.MethodHead {
		return t.base.RoundTrip(req)
	}

	if !t.attempt.attempted.CompareAndSwap(false, true) {
		if req.Body != nil {
			_ = req.Body.Close()
		}

		return nil, errSecondMutation
	}

	resp, err := t.base.RoundTrip(req)
	if err == nil && resp != nil {
		t.attempt.status.Store(int32(resp.StatusCode)) //nolint:gosec // HTTP status codes are three digits
		// Never follow a write redirect, including redirects that change POST to GET.
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			if resp.Body != nil {
				_ = resp.Body.Close()
			}

			return nil, errMutationRedirect
		}
	}

	return resp, err
}
