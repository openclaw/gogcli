package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/drive/v3"
	"google.golang.org/api/slides/v1"
)

func TestSlidesInfoCmd_IncludesNativeMetadata(t *testing.T) {
	driveSvc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/files/pres1") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":           "pres1",
				"name":         "Deck",
				"mimeType":     driveMimeGoogleSlides,
				"parents":      []string{"folder1", "folder2"},
				"webViewLink":  "https://example.com/deck",
				"createdTime":  "2025-12-01T00:00:00Z",
				"modifiedTime": "2025-12-02T00:00:00Z",
			})
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(closeDrive)

	slidesSvc, closeSlides := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/presentations/pres1") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"presentationId": "pres1",
				"title":          "Deck",
				"locale":         "en-US",
				"revisionId":     "rev1",
				"pageSize": map[string]any{
					"width":  map[string]any{"magnitude": 12192000, "unit": "EMU"},
					"height": map[string]any{"magnitude": 6858000, "unit": "EMU"},
				},
				"slides": []any{map[string]any{"objectId": "slide1"}, map[string]any{"objectId": "slide2"}},
				"masters": []any{map[string]any{
					"objectId":         "master1",
					"masterProperties": map[string]any{"displayName": "Simple Light"},
					"pageProperties": map[string]any{"colorScheme": map[string]any{"colors": []any{
						map[string]any{"type": "ACCENT1", "color": map[string]any{"red": 1.0, "green": 0.5, "blue": 0.0}},
					}}},
				}},
				"layouts": []any{map[string]any{
					"objectId": "layout1",
					"layoutProperties": map[string]any{
						"name": "TITLE_AND_BODY", "displayName": "Title and body", "masterObjectId": "master1",
					},
				}},
			})
			return
		}
		http.NotFound(w, r)
	}), slides.NewService)
	t.Cleanup(closeSlides)

	var out bytes.Buffer
	ctx := newCmdRuntimeJSONOutputContext(t, &out, io.Discard)
	ctx = withDriveTestService(ctx, driveSvc)
	ctx = withSlidesTestService(ctx, slidesSvc)
	require.NoError(t, (&SlidesInfoCmd{PresentationID: "pres1"}).Run(ctx, &RootFlags{Account: "a@b.com"}))

	var result struct {
		File         drive.File             `json:"file"`
		Presentation slidesPresentationInfo `json:"presentation"`
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &result))
	assert.Equal(t, "pres1", result.File.Id)
	assert.Equal(t, driveMimeGoogleSlides, result.File.MimeType)
	assert.Equal(t, []string{"folder1", "folder2"}, result.File.Parents)
	assert.Equal(t, 2, result.Presentation.SlideCount)
	require.NotNil(t, result.Presentation.PageSize)
	assert.InDelta(t, 960, result.Presentation.PageSize.Width, 0.001)
	assert.InDelta(t, 540, result.Presentation.PageSize.Height, 0.001)
	require.Len(t, result.Presentation.Masters, 1)
	require.Len(t, result.Presentation.Masters[0].ThemeColors, 1)
	assert.Equal(t, "#FF8000", result.Presentation.Masters[0].ThemeColors[0].RGB)
	require.Len(t, result.Presentation.Layouts, 1)
	assert.Equal(t, "TITLE_AND_BODY", result.Presentation.Layouts[0].Name)

	out.Reset()
	ctx = withDriveTestService(newCmdRuntimeOutputContext(t, &out, io.Discard), driveSvc)
	ctx = withSlidesTestService(ctx, slidesSvc)
	require.NoError(t, (&SlidesInfoCmd{PresentationID: "pres1"}).Run(ctx, &RootFlags{Account: "a@b.com"}))
	assert.True(t, strings.HasPrefix(out.String(), strings.Join([]string{
		"id\tpres1", "name\tDeck", "mime\t" + driveMimeGoogleSlides, "link\thttps://example.com/deck",
		"created\t2025-12-01T00:00:00Z", "modified\t2025-12-02T00:00:00Z", "parents\tfolder1,folder2",
		"locale\ten-US", "slides\t2", "",
	}, "\n")), "unexpected output: %q", out.String())
}

func TestSlidesInfoRejectsWrongMimeBeforeSlidesRequest(t *testing.T) {
	svc, closeDrive := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "true", r.URL.Query().Get("supportsAllDrives"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"id1","mimeType":"application/pdf"}`)
	}))
	defer closeDrive()
	ctx := withDriveTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	err := (&SlidesInfoCmd{PresentationID: "id1"}).Run(ctx, &RootFlags{Account: "a@b.com"})
	require.EqualError(t, err, `file is not a Google Slides presentation (mimeType="application/pdf")`)
}
