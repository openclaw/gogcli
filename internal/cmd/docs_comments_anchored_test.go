package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"google.golang.org/api/docs/v1"

	"github.com/openclaw/gogcli/internal/app"
)

func TestDocsCommentsAddAnchored(t *testing.T) {
	for _, tc := range []struct {
		name       string
		flags      []string
		start, end int64
		assignee   string
	}{
		{"literal", []string{"--at", "text", "--occurrence", "2", "--match-case", "--assignee", "reviewer@example.invalid"}, 14, 18, "reviewer@example.invalid"},
		{"range", []string{"--range", "2:6"}, 2, 6, ""},
		{"commenter", []string{"--range", "2:6"}, 2, 6, ""},
		{"unsaved", []string{"--range", "2:6"}, 2, 6, ""},
		{"ambiguous", []string{"--at", "text"}, 0, 0, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var posts atomic.Int32
			svc := newDocsServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				switch r.Method + " " + r.URL.Path {
				case "GET /v1/documents/doc1":
					if r.URL.Query().Get("includeTabsContent") != "true" {
						t.Error("missing tabs")
					}
					doc := docsFindRangeDoc(docsFindRangeParagraph(1, "Text text 😀 text\n"))
					revision := "rev"
					if tc.name == "commenter" {
						revision = ""
					}
					_ = json.NewEncoder(w).Encode(&docs.Document{RevisionId: revision, Tabs: []*docs.Tab{{TabProperties: &docs.TabProperties{TabId: "tab1", Title: "Notes"}, DocumentTab: &docs.DocumentTab{Body: doc.Body}}}})
				case "POST /v1/documents/doc1:batchUpdate":
					posts.Add(1)
					var b docs.BatchUpdateDocumentRequest
					if err := json.NewDecoder(r.Body).Decode(&b); err != nil || len(b.Requests) != 1 || b.WriteControl == nil || b.WriteControl.RequiredRevisionId != "rev" {
						t.Errorf("bad batch: %v %#v", err, b)
						return
					}
					req := b.Requests[0].InsertComment
					if req == nil || req.Range == nil || req.Range.StartIndex != tc.start || req.Range.EndIndex != tc.end || req.Range.TabId != "tab1" || req.AssigneeEmailAddress != tc.assignee || req.Content != "Check" {
						t.Errorf("bad comment request: %+v", req)
					}
					state := "ALL_SAVED"
					if tc.name == "unsaved" {
						state = "ALL_FAILED_UNKNOWN_REASON"
					}
					fmt.Fprintf(w, `{"commentUpdateState":"%s","replies":[{"insertComment":{"commentThread":{"commentId":"c1","anchorId":"a1","headPost":{"content":"Check"},"plainTextQuote":"text"}}}]}`, state)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			})
			rt := &app.Runtime{Services: app.Services{Docs: func(context.Context, string) (*docs.Service, error) { return svc, nil }}}
			setTestConfigHome(t)
			result := executeWithTestRuntime(t, append([]string{"--account=test@example.invalid", "--json", "docs", "comments", "add", "doc1", "Check", "--tab", "Notes"}, tc.flags...), rt)
			if tc.name == "commenter" {
				if result.err == nil || !strings.Contains(result.err.Error(), "edit access") || posts.Load() != 0 {
					t.Fatalf("err=%v, posts=%d", result.err, posts.Load())
				}
				return
			}
			if tc.name == "unsaved" {
				if result.err == nil || !strings.Contains(result.err.Error(), "did not confirm") || posts.Load() != 1 || strings.Contains(result.stdout, "c1") {
					t.Fatalf("unconfirmed result %q, err=%v, posts=%d", result.stdout, result.err, posts.Load())
				}
				return
			}
			if tc.start == 0 {
				if result.err == nil || !strings.Contains(result.err.Error(), "ambiguous") || posts.Load() != 0 {
					t.Fatalf("ambiguous anchor: %v, posts %d", result.err, posts.Load())
				}
				return
			}
			if result.err != nil || posts.Load() != 1 || !strings.Contains(result.stdout, `"id": "c1"`) || !strings.Contains(result.stdout, "a1") {
				t.Fatalf("result=%s err=%v posts=%d", result.stdout, result.err, posts.Load())
			}
		})
	}
}

func TestDocsCommentsAddTargetValidation(t *testing.T) {
	setTestConfigHome(t)
	for _, args := range [][]string{{"--range", "0:2"}, {"--range", "4:4"}, {"--at", "x", "--range", "2:3"}, {"--at", "x", "--anchor", "{}"}, {"--range", "1:2", "--quoted", "x"}, {"--occurrence", "1"}, {"--assignee", "x@example.invalid"}, {"--tab", "Notes"}, {"--at", "x", "--assignee", "invalid"}, {"--range", "1:2", "--match-case"}} {
		r := executeWithTestRuntime(t, append([]string{"--dry-run", "docs", "comments", "add", "doc1", "Hello"}, args...), nil)
		if r.err == nil || ExitCode(r.err) != 2 {
			t.Errorf("%v: %v", args, r.err)
		}
	}
	r := executeWithTestRuntime(t, []string{"--dry-run", "--json", "docs", "comments", "add", "doc1", "Hello", "--at", "foo", "--tab", "Notes"}, nil)
	if r.err != nil || !strings.Contains(r.stdout, "foo") {
		t.Fatalf("dry-run %v %s", r.err, r.stdout)
	}
}
