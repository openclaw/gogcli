package cmd

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/api/docs/v1"
	gapi "google.golang.org/api/googleapi"
	"google.golang.org/api/slides/v1"

	"github.com/openclaw/gogcli/internal/googleapi"
)

func TestImageInsertThroughRetryTransport(t *testing.T) {
	original := imageInsertRetryDelays
	t.Cleanup(func() { imageInsertRetryDelays = original })
	imageInsertRetryDelays = []time.Duration{0, 0}

	for service, resource := range map[string]string{"docs": "documents", "slides": "presentations"} {
		for _, code := range []int{http.StatusServiceUnavailable, http.StatusBadRequest} {
			t.Run(service+"/"+http.StatusText(code), func(t *testing.T) {
				var calls atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodPost || r.URL.Path != "/v1/"+resource+"/id:batchUpdate" {
						t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
					}
					w.Header().Set("Content-Type", "application/json")
					if calls.Add(1) == 1 {
						w.WriteHeader(code)
						fmt.Fprintf(w, `{"error":{"code":%d,"message":"error retrieving the image"}}`, code)
						return
					}
					fmt.Fprint(w, "{}")
				}))
				defer server.Close()

				ctx, err := googleapi.WithAPIBaseURL(t.Context(), server.URL)
				if err != nil {
					t.Fatal(err)
				}
				if service == "docs" {
					svc, e := googleapi.NewDocs(ctx, "test@example.com")
					if e != nil {
						t.Fatal(e)
					}
					err = batchUpdateImageInsertRequests(ctx, svc, "id", []*docs.Request{{InsertInlineImage: &docs.InsertInlineImageRequest{Uri: "https://example.com/image.png"}}})
				} else {
					svc, e := googleapi.NewSlides(ctx, "test@example.com")
					if e != nil {
						t.Fatal(e)
					}
					err = batchUpdateSlidesImageRequests(ctx, svc, "id", &slides.BatchUpdatePresentationRequest{Requests: []*slides.Request{{CreateImage: &slides.CreateImageRequest{Url: "https://example.com/image.png"}}}})
				}

				if code == http.StatusBadRequest {
					if calls.Load() != 2 || err != nil {
						t.Fatalf("got %d calls, %v; want 2 and success", calls.Load(), err)
					}
					return
				}
				var apiErr *gapi.Error
				if calls.Load() != 1 || !errors.As(err, &apiErr) || apiErr.Code != code {
					t.Fatalf("got %d calls, %v; want 1 and HTTP %d", calls.Load(), err, code)
				}
			})
		}
	}
}
