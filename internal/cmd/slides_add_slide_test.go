package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/slides/v1"
)

func slidesPresGetResponse(slideID string) map[string]any {
	pages := []*slides.Page{{ObjectId: "existing_slide_1", SlideProperties: &slides.SlideProperties{NotesPage: &slides.Page{}}}}
	if slideID != "" {
		pages = append(pages, &slides.Page{ObjectId: slideID, SlideProperties: &slides.SlideProperties{
			NotesPage: &slides.Page{NotesProperties: &slides.NotesProperties{SpeakerNotesObjectId: "notes_body_1"}},
		}})
	}
	return map[string]any{
		"presentationId": "pres1",
		"pageSize": map[string]any{
			"width":  map[string]any{"magnitude": 9144000, "unit": "EMU"},
			"height": map[string]any{"magnitude": 5143500, "unit": "EMU"},
		},
		"slides": pages,
	}
}

func newTestImage(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte("fake-image-data"), 0o644); err != nil {
		t.Fatalf("write test image: %v", err)
	}
	return path
}

func TestSlidesAddSlide(t *testing.T) {
	const fileText = "# Slide Notes\n\nMultiline markdown notes.\n"
	for _, tc := range []struct {
		name, image, notes, wantNotes string
		json                          bool
	}{
		{"no notes", "test.png", "", "", false},
		{"inline notes", "slide.jpg", "Hello speaker notes", "Hello speaker notes", false},
		{"file overrides inline", "slide.png", "ignored", fileText, false},
		{"JSON", "test.gif", "", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var slideID string
			var inserted *slides.InsertTextRequest
			var batches int
			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch {
				case strings.HasSuffix(r.URL.Path, ":batchUpdate") && r.Method == http.MethodPost:
					batches++
					var req slides.BatchUpdatePresentationRequest
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						t.Errorf("decode batch: %v", err)
						http.Error(w, "invalid batch", http.StatusBadRequest)
						return
					}
					for _, op := range req.Requests {
						if op.CreateSlide != nil {
							slideID = op.CreateSlide.ObjectId
						}
						if op.InsertText != nil {
							inserted = op.InsertText
						}
					}
					_, _ = io.WriteString(w, `{"presentationId":"pres1","replies":[]}`)
				case strings.Contains(r.URL.Path, "/presentations/pres1") && r.Method == http.MethodGet:
					_ = json.NewEncoder(w).Encode(slidesPresGetResponse(slideID))
				default:
					http.NotFound(w, r)
				}
			})
			svc, closeServer := newGoogleTestService(t, handler, slides.NewService)
			t.Cleanup(closeServer)
			var deleted bool
			driveSvc := newSlidesImageDriveTestService(t, "img_123", &deleted)
			var out bytes.Buffer
			ctx := newCmdRuntimeOutputContext(t, &out, io.Discard)
			if tc.json {
				ctx = newCmdRuntimeJSONOutputContext(t, &out, io.Discard)
			}
			ctx = withSlidesAndDriveTestServices(ctx, svc, driveSvc)
			cmd := SlidesAddSlideCmd{PresentationID: "pres1", Image: newTestImage(t, tc.image), Notes: tc.notes}
			if tc.wantNotes == fileText {
				cmd.NotesFile = filepath.Join(t.TempDir(), "notes.md")
				if err := os.WriteFile(cmd.NotesFile, []byte(fileText), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := cmd.Run(ctx, &RootFlags{Account: "a@b.com"}); err != nil {
				t.Fatal(err)
			}
			if !deleted || slideID == "" {
				t.Fatalf("slide ID %q, temporary file deleted %t", slideID, deleted)
			}
			if tc.wantNotes == "" {
				if batches != 1 || inserted != nil {
					t.Fatalf("unexpected notes request, batches %d", batches)
				}
			} else if batches != 2 || inserted == nil || inserted.ObjectId != "notes_body_1" || inserted.Text != tc.wantNotes {
				t.Fatalf("notes request %+v, batches %d", inserted, batches)
			}
			const link = "https://docs.google.com/presentation/d/pres1/edit"
			if tc.json {
				var result struct {
					SlideNumber                         int
					PresentationID, SlideObjectID, Link string
				}
				if err := json.Unmarshal(out.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if result.SlideNumber != 2 || result.PresentationID != "pres1" || result.SlideObjectID != slideID || result.Link != link {
					t.Errorf("unexpected JSON: %s", &out)
				}
			} else if !strings.Contains(out.String(), "slide\t2") || !strings.Contains(out.String(), "link\t"+link) {
				t.Errorf("unexpected slide output: %s", &out)
			}
		})
	}
}

func TestSlidesAddSlide_RetriesImageFetchAndUsesDownloadURL(t *testing.T) {
	origRetryDelays := imageInsertRetryDelays
	t.Cleanup(func() {
		imageInsertRetryDelays = origRetryDelays
	})
	imageInsertRetryDelays = []time.Duration{0}

	var batchUpdateCount int
	var createImageURL string

	slidesSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.HasSuffix(r.URL.Path, ":batchUpdate") && r.Method == http.MethodPost:
			batchUpdateCount++
			var req slides.BatchUpdatePresentationRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
				for _, rr := range req.Requests {
					if rr.CreateImage != nil {
						createImageURL = rr.CreateImage.Url
					}
				}
			}
			if batchUpdateCount == 1 {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error": map[string]any{
						"code":    http.StatusBadRequest,
						"message": "Invalid requests[1].createImage: There was a problem retrieving the image.",
					},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"presentationId": "pres1",
				"replies":        []any{},
			})
		case strings.Contains(r.URL.Path, "/presentations/pres1") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(slidesPresGetResponse(""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer slidesSrv.Close()

	driveSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.Contains(r.URL.Path, "/upload/") && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "img_retry"})
		case strings.Contains(r.URL.Path, "/files/img_retry/permissions") && r.Method == http.MethodPost:
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "perm1"})
		case strings.Contains(r.URL.Path, "/files/img_retry") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	defer driveSrv.Close()

	slidesSvc := newSlidesServiceFromServer(t, slidesSrv)

	driveSvc := driveServiceFromServer(t, driveSrv)
	ctx := withSlidesAndDriveTestServices(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), slidesSvc, driveSvc)

	cmd := &SlidesAddSlideCmd{
		PresentationID: "pres1",
		Image:          newTestImage(t, "test.png"),
	}
	if err := cmd.Run(ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if batchUpdateCount != 2 {
		t.Fatalf("expected retry after image retrieval failure, got %d batchUpdates", batchUpdateCount)
	}
	if createImageURL != driveImageDownloadURL("img_retry") {
		t.Fatalf("CreateImage URL = %q, want %q", createImageURL, driveImageDownloadURL("img_retry"))
	}
}

func TestSlidesAddSlide_Before(t *testing.T) {
	var insertionIndex *int64
	pres := slidesPresGetResponse("")
	pres["slides"] = []*slides.Page{{ObjectId: "slide_a"}, {ObjectId: "slide_b"}, {ObjectId: "slide_c"}}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.HasSuffix(r.URL.Path, ":batchUpdate") && r.Method == http.MethodPost:
			var batch struct {
				Requests []struct {
					CreateSlide *struct {
						InsertionIndex *int64
					}
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
				t.Errorf("decode batch: %v", err)
				http.Error(w, "invalid batch", http.StatusBadRequest)
				return
			}
			for _, req := range batch.Requests {
				if req.CreateSlide != nil {
					insertionIndex = req.CreateSlide.InsertionIndex
				}
			}
			_, _ = io.WriteString(w, `{"presentationId":"pres1","replies":[]}`)
		case strings.Contains(r.URL.Path, "/presentations/pres1") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(pres)
		default:
			http.NotFound(w, r)
		}
	})
	svc, closeServer := newGoogleTestService(t, handler, slides.NewService)
	t.Cleanup(closeServer)
	driveSvc := newSlidesImageDriveTestService(t, "img_before", nil)
	for i, id := range []string{"slide_a", "slide_b"} {
		insertionIndex = nil
		var out bytes.Buffer
		ctx := withSlidesAndDriveTestServices(newCmdRuntimeOutputContext(t, &out, io.Discard), svc, driveSvc)
		cmd := SlidesAddSlideCmd{PresentationID: "pres1", Image: newTestImage(t, "test.png"), Before: id}
		if err := cmd.Run(ctx, &RootFlags{Account: "a@b.com"}); err != nil {
			t.Fatal(err)
		}
		if insertionIndex == nil || *insertionIndex != int64(i) {
			t.Errorf("before %s must send insertionIndex %d", id, i)
		}
		if !strings.Contains(out.String(), fmt.Sprintf("slide\t%d", i+1)) {
			t.Errorf("before %s output: %s", id, &out)
		}
	}
}

func TestSlidesAddSlide_BeforeNotFound(t *testing.T) {
	slidesSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch {
		case strings.Contains(r.URL.Path, "/presentations/pres1") && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(slidesPresGetResponse(""))
		default:
			http.NotFound(w, r)
		}
	}))
	defer slidesSrv.Close()

	driveSvc := newSlidesImageDriveTestService(t, "img_nf", nil)
	slidesSvc := newSlidesServiceFromServer(t, slidesSrv)

	imgPath := newTestImage(t, "test.png")
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withSlidesAndDriveTestServices(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), slidesSvc, driveSvc)

	cmd := &SlidesAddSlideCmd{
		PresentationID: "pres1",
		Image:          imgPath,
		Before:         "nonexistent_slide",
	}
	err := cmd.Run(ctx, flags)
	if err == nil || !strings.Contains(err.Error(), `slide "nonexistent_slide" not found`) {
		t.Fatalf("expected slide-not-found error, got: %v", err)
	}
}

func TestSlidesAddSlide_UnsupportedFormat(t *testing.T) {
	// Services should not be called for a format error
	slidesFactory := func(context.Context, string) (*slides.Service, error) {
		t.Fatal("slides service should not be created")
		return nil, context.Canceled
	}
	driveFactory := func(context.Context, string) (*drive.Service, error) {
		t.Fatal("drive service should not be created")
		return nil, context.Canceled
	}

	imgPath := newTestImage(t, "test.bmp")
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withSlidesTestServiceFactory(
		withDriveTestServiceFactory(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), driveFactory),
		slidesFactory,
	)

	cmd := &SlidesAddSlideCmd{
		PresentationID: "pres1",
		Image:          imgPath,
	}
	err := cmd.Run(ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "unsupported image format") {
		t.Fatalf("expected unsupported format error, got: %v", err)
	}
	if got := ExitCode(err); got != 2 {
		t.Fatalf("expected usage exit code 2, got %d (err=%v)", got, err)
	}
}
