package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/errfmt"
)

func gmailBatchLimitServer(t *testing.T, failOn int) (*httptest.Server, *[][]string) {
	t.Helper()
	var requests [][]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/users/me/labels"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"labels": []map[string]any{{"id": "INBOX", "name": "INBOX", "type": "system"}},
			})
		case r.Method == http.MethodPost && strings.Contains(r.URL.Path, "/messages/batchModify"):
			var body struct {
				IDs []string `json:"ids"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			if len(body.IDs) > 1000 {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":400,"message":"Invalid ids: too many (max 1000)"}}`))
				return
			}
			if len(requests)+1 == failOn {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":500,"message":"backend down"}}`))
				return
			}
			requests = append(requests, body.IDs)
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

func manyMessageIDs(n int) []string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("msg%d", i)
	}
	return ids
}

func assertGmailBatchChunks(t *testing.T, got [][]string, ids []string, wantSizes ...int) {
	t.Helper()
	if len(got) != len(wantSizes) {
		t.Fatalf("got %d requests, want %d", len(got), len(wantSizes))
	}
	var flat []string
	for i, req := range got {
		if len(req) != wantSizes[i] {
			t.Fatalf("request %d has %d IDs, want %d", i, len(req), wantSizes[i])
		}
		flat = append(flat, req...)
	}
	if strings.Join(flat, ",") != strings.Join(ids, ",") {
		t.Fatal("chunks do not cover all IDs exactly once, in order")
	}
}

func TestGmailBatchModifyCmd_ChunksAt1000(t *testing.T) {
	for _, tc := range []struct {
		n     int
		sizes []int
	}{
		{1000, []int{1000}},
		{1001, []int{1000, 1}},
		{2500, []int{1000, 1000, 500}},
	} {
		t.Run(fmt.Sprint(tc.n), func(t *testing.T) {
			srv, requests := gmailBatchLimitServer(t, 0)
			ids := manyMessageIDs(tc.n)
			args := append([]string{"--json", "--account", "a@b.com", "gmail", "batch", "modify"}, ids...)
			args = append(args, "--remove", "INBOX")

			result := executeWithGmailTestService(t, args, newGmailServiceFromServer(t, srv))
			if result.err != nil {
				t.Fatalf("execute: %v\nstderr=%q", result.err, result.stderr)
			}
			assertGmailBatchChunks(t, *requests, ids, tc.sizes...)

			var parsed struct {
				Modified []string `json:"modified"`
				Count    int      `json:"count"`
			}
			if err := json.Unmarshal([]byte(result.stdout), &parsed); err != nil {
				t.Fatalf("json parse: %v", err)
			}
			if parsed.Count != tc.n || len(parsed.Modified) != tc.n {
				t.Fatalf("count=%d modified=%d, want %d", parsed.Count, len(parsed.Modified), tc.n)
			}
		})
	}
}

func TestGmailBatchModifyCmd_LaterChunkFailureReportsOffset(t *testing.T) {
	srv, requests := gmailBatchLimitServer(t, 2)
	args := append([]string{"--json", "--account", "a@b.com", "gmail", "batch", "modify"}, manyMessageIDs(1500)...)
	args = append(args, "--remove", "INBOX")

	result := executeWithGmailTestService(t, args, newGmailServiceFromServer(t, srv))
	if result.err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(errfmt.Format(result.err), "offset 1000") || !strings.Contains(errfmt.Format(result.err), "backend down") {
		t.Fatalf("unexpected error: %v", result.err)
	}
	for _, hint := range []string{"first 1000 IDs already applied", "retry only the remaining IDs"} {
		if !strings.Contains(errfmt.Format(result.err), hint) {
			t.Fatalf("missing recovery hint %q: %v", hint, result.err)
		}
	}
	if len(*requests) != 1 {
		t.Fatalf("got %d accepted requests, want 1", len(*requests))
	}
	if strings.Contains(result.stdout, `"modified"`) {
		t.Fatalf("success output on failure: %q", result.stdout)
	}
}

func TestGmailBatchModifyCmd_FirstChunkFailureKeepsError(t *testing.T) {
	srv, _ := gmailBatchLimitServer(t, 1)
	result := executeWithGmailTestService(
		t,
		[]string{"--json", "--account", "a@b.com", "gmail", "batch", "modify", "msg1", "--remove", "INBOX"},
		newGmailServiceFromServer(t, srv),
	)
	if result.err == nil || strings.Contains(result.err.Error(), "offset") {
		t.Fatalf("want the bare API error, got: %v", result.err)
	}
}

func TestGmailBatchModifyQuery(t *testing.T) {
	var writes [][]string
	var pages int
	last := "b"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		q := r.URL.Query()
		switch {
		case strings.HasSuffix(r.URL.Path, "/labels"):
			_, _ = w.Write([]byte(`{"labels":[{"id":"INBOX","name":"INBOX"}]}`))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			pages++
			if q.Get("fields") != "messages(id),nextPageToken" || q.Get("q") != "is:unread" {
				t.Error("unexpected message request")
			}
			if q.Get("pageToken") == "" {
				if q.Get("maxResults") != "2" {
					t.Error("wrong first limit")
				}
				_, _ = w.Write([]byte(`{"messages":[{"id":"a"}],"nextPageToken":"p"}`))
			} else {
				if q.Get("maxResults") != "1" || q.Get("pageToken") != "p" {
					t.Error("wrong last limit")
				}
				_, _ = fmt.Fprintf(w, `{"messages":[{"id":%q}],"nextPageToken":"unused"}`, last)
			}
		case strings.HasSuffix(r.URL.Path, "/messages/batchModify"):
			var req struct {
				IDs []string `json:"ids"`
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			writes = append(writes, req.IDs)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected request")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	svc := newGmailServiceFromServer(t, srv)
	base := []string{"--account", "a@b.com", "--json", "gmail", "batch", "modify", "--remove", "INBOX"}
	for _, args := range [][]string{{"-q", "all"}, {"-q", "all", "--max", "0"}, {"id", "--query", "all", "--max", "1"}, {"id", "--apply", "wrong"}, {"--max", "1"}, {"--query", " ", "--max", "10"}} {
		if result := executeWithGmailTestService(t, append(base, args...), svc); result.err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	args := append(slices.Clone(base), "-q", "is:unread", "--max", "2")
	preview := executeWithGmailTestService(t, args, svc)
	var result struct {
		Checksum   string
		MessageIDs []string
	}
	if preview.err != nil || json.Unmarshal([]byte(preview.stdout), &result) != nil || result.Checksum == "" || strings.Join(result.MessageIDs, ",") != "a,b" || len(writes) != 0 || pages != 2 {
		t.Fatalf("preview: %v %s", preview.err, preview.stdout)
	}
	apply := append(slices.Clone(args), "--apply", result.Checksum)
	last = "c"
	if r := executeWithGmailTestService(t, apply, svc); r.err == nil || len(writes) != 0 {
		t.Fatal("selection changed")
	}
	last = "b"
	if r := executeWithGmailTestService(t, append(apply, "--add", "STARRED"), svc); r.err == nil || len(writes) != 0 {
		t.Fatal("labels changed")
	}
	if r := executeWithGmailTestService(t, apply, svc); r.err != nil {
		t.Fatal(r.err)
	}
	assertGmailBatchChunks(t, writes, []string{"a", "b"}, 2)
}
