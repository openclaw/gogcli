package googleapi

import (
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSingleMutationAtRetryBoundary(t *testing.T) {
	for _, code := range []int{200, 429, 503} {
		var attempt SingleMutation
		ctx := WithSingleMutation(t.Context(), &attempt)
		base := &mockTransport{responses: []*http.Response{{StatusCode: code, Body: io.NopCloser(strings.NewReader(""))}}}
		tr := NewRetryTransport(responseLimitedTransportFromContext(ctx, base))

		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://example.invalid/events", strings.NewReader("test"))
		if err != nil {
			t.Fatal(err)
		}

		resp, err := tr.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()

		if attempted, status := attempt.Result(); !attempted || status != code || base.calls != 1 {
			t.Fatalf("attempted=%v status=%d calls=%d", attempted, status, base.calls)
		}

		second, err := http.NewRequestWithContext(ctx, http.MethodDelete, "https://example.invalid/events/e", nil)
		if err != nil {
			t.Fatal(err)
		}

		resp, err = tr.RoundTrip(second)
		if resp != nil {
			_ = resp.Body.Close()
		}

		if err == nil || base.calls != 1 {
			t.Fatal("second write allowed")
		}
	}
}

func TestSingleMutationRecordsOversizedResponse(t *testing.T) {
	var attempt SingleMutation
	ctx := WithResponseByteLimit(WithSingleMutation(t.Context(), &attempt), 10)
	base := &mockTransport{responses: []*http.Response{{StatusCode: 200, ContentLength: 11, Body: io.NopCloser(strings.NewReader("hello world"))}}}

	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, "https://example.invalid/events", nil)
	if err != nil {
		t.Fatal(err)
	}

	resp, err := responseLimitedTransportFromContext(ctx, base).RoundTrip(req)
	if resp != nil {
		_ = resp.Body.Close()
	}

	if !errors.Is(err, ErrResponseTooLarge) {
		t.Fatal(err)
	}

	if attempted, code := attempt.Result(); !attempted || code != 200 {
		t.Fatalf("attempted=%v status=%d", attempted, code)
	}
}
