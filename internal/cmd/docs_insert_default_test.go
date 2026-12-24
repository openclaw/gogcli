package cmd

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

// docBodyWithEndIndex returns a Get-response payload whose body endIndex matches
// the provided value, so tests can assert that the insert path resolved
// end-of-doc correctly when --index is omitted.
func docBodyWithEndIndex(end int64) map[string]any {
	return map[string]any{
		"documentId": "doc1",
		"body": map[string]any{
			"content": []any{
				map[string]any{"startIndex": 0, "endIndex": end},
			},
		},
	}
}

func TestDocsInsertCmd_DefaultsToEndOfDoc(t *testing.T) {
	t.Parallel()

	docSvc, capture := newDocsBatchUpdateTestService(t, docBodyWithEndIndex(42))

	flags := &RootFlags{Account: "a@b.com"}
	ctx := withDocsTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), docSvc)

	if err := runKong(t, &DocsInsertCmd{}, []string{"doc1", "hello"}, ctx, flags); err != nil {
		t.Fatalf("insert: %v", err)
	}

	if capture.GetCalls != 1 {
		t.Fatalf("expected 1 GET to resolve end-index, got %d", capture.GetCalls)
	}
	if len(capture.Requests) != 1 || len(capture.Requests[0]) != 1 || capture.Requests[0][0].InsertText == nil {
		t.Fatalf("unexpected requests: %#v", capture.Requests)
	}
	loc := capture.Requests[0][0].InsertText.Location
	if loc == nil {
		t.Fatalf("expected Location, got nil")
	}
	// endIndex = 42 -> docsedit.AppendIndex(42) = 41.
	if loc.Index != 41 {
		t.Fatalf("expected insert at end-1 (41), got %d", loc.Index)
	}
}

func TestDocsInsertCmd_ExplicitIndexSkipsGet(t *testing.T) {
	t.Parallel()

	docSvc, capture := newDocsBatchUpdateTestService(t, docBodyWithEndIndex(42))

	flags := &RootFlags{Account: "a@b.com"}
	ctx := withDocsTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), docSvc)

	if err := runKong(t, &DocsInsertCmd{}, []string{"doc1", "hello", "--index", "7"}, ctx, flags); err != nil {
		t.Fatalf("insert: %v", err)
	}

	if capture.GetCalls != 0 {
		t.Fatalf("explicit --index should not GET the doc, but GET was called %d times", capture.GetCalls)
	}
	if got := capture.Requests[0][0].InsertText.Location; got.Index != 7 {
		t.Fatalf("expected explicit index 7, got %d", got.Index)
	}
}

func TestDocsInsertCmd_ExplicitIndexBelowOneRejected(t *testing.T) {
	t.Parallel()

	docSvc := newDocsServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		http.NotFound(w, r)
	})

	flags := &RootFlags{Account: "a@b.com"}
	ctx := withDocsTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), docSvc)

	err := runKong(t, &DocsInsertCmd{}, []string{"doc1", "hello", "--index", "0"}, ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "--index must be >= 1") {
		t.Fatalf("expected --index >= 1 validation error, got %v", err)
	}
}
