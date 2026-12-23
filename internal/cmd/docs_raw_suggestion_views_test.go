package cmd

import (
	"net/http"
	"testing"
)

func TestDocsRawSuggestionViews(t *testing.T) {
	t.Parallel()
	for _, view := range []struct{ flag, api string }{
		{"inline", docsSuggestionsInline}, {"without", "PREVIEW_WITHOUT_SUGGESTIONS"}, {"accepted", "PREVIEW_SUGGESTIONS_ACCEPTED"},
	} {
		t.Run(view.flag, func(t *testing.T) {
			t.Parallel()
			args := []string{"doc1", "--all-tabs", "--suggestions-view=" + view.flag}
			server := newDocsRawTestServerWithRequest(t, 0, fullDocResponse("doc1"), func(r *http.Request) {
				q := r.URL.Query()
				if q.Get("suggestionsViewMode") != view.api || q.Get("commentsViewMode") != "" || q.Get("includeTabsContent") != "true" {
					t.Errorf("unexpected query: %v", q)
				}
			})
			t.Cleanup(server.Close)
			ctx, _ := docsRawTestContext(t, newMockDocsService(t, server))
			if err := runKong(t, &DocsRawCmd{}, args, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
				t.Fatal(err)
			}
		})
	}
}
