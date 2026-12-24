package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/gmail/v1"
)

func TestGmailNewestSearchPaging(t *testing.T) {
	svc, cleanup := newGmailServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/messages") {
			t.Errorf("unexpected URL: %s", r.URL)
			http.NotFound(w, r)
			return
		}
		if r.URL.Query().Get("q") != "in:inbox" {
			t.Errorf("missing query: %s", r.URL)
		}
		switch r.URL.Query().Get("pageToken") {
		case "":
			io.WriteString(w, `{"messages":[{"id":"reply-a","threadId":"a"}],"nextPageToken":"p1"}`)
		case "p1":
			io.WriteString(w, `{"messages":[{"id":"old-a","threadId":"a"}],"nextPageToken":"p2"}`)
		case "p2":
			io.WriteString(w, `{"messages":[{"id":"new-b","threadId":"b"}]}`)
		default:
			t.Errorf("unexpected cursor: %s", r.URL)
		}
	})
	defer cleanup()
	first, selected, page, err := newestMatchingThreads(context.Background(), svc, "me@example.com", "in:inbox", "", 1)
	if err != nil || len(first) != 1 || first[0].Id != "a" || selected["a"] != "reply-a" || page == "" {
		t.Fatalf("first=%v selected=%v page=%q err=%v", first, selected, page, err)
	}
	if _, _, _, err = newestMatchingThreads(context.Background(), svc, "other@example.com", "in:inbox", page, 1); err == nil {
		t.Fatal("cross-account cursor accepted")
	}
	if _, _, _, err = newestMatchingThreads(context.Background(), svc, "me@example.com", "different", page, 1); err == nil {
		t.Fatal("changed query accepted")
	}
	if _, _, _, err = newestMatchingThreads(context.Background(), svc, "me@example.com", "in:inbox", "invalid-token", 1); err == nil {
		t.Fatal("malformed cursor accepted")
	}
	all, _, err := loadPagedItems("", true, func(cursor string) ([]*gmail.Thread, string, error) {
		items, _, next, fetchErr := newestMatchingThreads(context.Background(), svc, "me@example.com", "in:inbox", cursor, 1)
		return items, next, fetchErr
	})
	if err != nil || len(all) != 2 || all[0].Id != "a" || all[1].Id != "b" {
		t.Fatalf("all=%v err=%v", all, err)
	}
	second, selected, last, err := newestMatchingThreads(context.Background(), svc, "me@example.com", "in:inbox", page, 1)
	if err != nil || len(second) != 1 || second[0].Id != "b" || selected["b"] != "new-b" || last != "" {
		t.Fatalf("second=%v selected=%v last=%q err=%v", second, selected, last, err)
	}
}

func TestGmailNewestSearchUsesMatchingDate(t *testing.T) {
	svc, cleanup := newGmailServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/messages"):
			io.WriteString(w, `{"messages":[{"id":"matched","threadId":"a"}]}`)
		case strings.HasSuffix(r.URL.Path, "/labels"):
			io.WriteString(w, `{"labels":[]}`)
		case strings.HasSuffix(r.URL.Path, "/threads/a"):
			json.NewEncoder(w).Encode(&gmail.Thread{Id: "a", Messages: []*gmail.Message{
				{Id: "matched", InternalDate: 1000, Payload: &gmail.MessagePart{Headers: []*gmail.MessagePartHeader{{Name: "Date", Value: "Mon, 01 Jan 2024 10:00:00 +0000"}}}},
				{Id: "unmatched", InternalDate: 2000, Payload: &gmail.MessagePart{Headers: []*gmail.MessagePartHeader{{Name: "Date", Value: "Tue, 02 Jan 2024 10:00:00 +0000"}}}},
			}})
		default:
			t.Errorf("unexpected URL %s", r.URL)
			http.NotFound(w, r)
		}
	})
	defer cleanup()
	var output bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &output, io.Discard), svc)
	if err := runKong(t, &GmailSearchCmd{}, []string{"in:inbox", "--newest", "--max", "1", "--timezone", "UTC"}, ctx, &RootFlags{Account: "me@example.com"}); err != nil {
		t.Fatal(err)
	}
	var result struct {
		Threads []threadItem `json:"threads"`
	}
	if err := json.Unmarshal(output.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Threads) != 1 || result.Threads[0].InternalDateISO != time.Unix(1, 0).UTC().Format(time.RFC3339) {
		t.Fatalf("result: %s", output.String())
	}
}

func TestGmailNewestEmptyScanPreservesContinuation(t *testing.T) {
	calls := 0
	svc, cleanup := newGmailServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		fmt.Fprintf(w, `{"messages":[{"id":"a","threadId":"a"}],"nextPageToken":"p%d"}`, calls)
	})
	defer cleanup()
	_, _, page, err := newestMatchingThreads(context.Background(), svc, "me@example.com", "in:inbox", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, &stdout, &stderr), svc)
	if err := runKong(t, &GmailSearchCmd{}, []string{"in:inbox", "--newest", "--ids-only", "--page", page}, ctx, &RootFlags{Account: "me@example.com"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), newestCursorPrefix) {
		t.Fatalf("lost continuation: %s", stderr.String())
	}
}

func TestGmailNewestLargeCursorFile(t *testing.T) {
	binding := newestSearchCursor{Page: "next"}
	// Get the same account/query binding used by the search helper.
	svc, cleanup := newGmailServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("pageToken") == "" {
			io.WriteString(w, `{"messages":[{"id":"new","threadId":"new"}],"nextPageToken":"next"}`)
		} else {
			io.WriteString(w, `{"messages":[{"id":"new","threadId":"new"}]}`)
		}
	})
	defer cleanup()
	_, _, token, err := newestMatchingThreads(context.Background(), svc, "me@example.com", "in:inbox", "", 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, newestCursorPrefix))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &binding); err != nil {
		t.Fatal(err)
	}
	binding.Seen = make([]string, 5500)
	for i := range binding.Seen {
		binding.Seen[i] = fmt.Sprintf("%016x", i)
	}
	raw, err = json.Marshal(binding)
	if err != nil {
		t.Fatal(err)
	}
	token = newestCursorPrefix + base64.RawURLEncoding.EncodeToString(raw)
	if len(token) <= 128*1024 {
		t.Fatal("fixture must exceed a Linux argument")
	}
	path := filepath.Join(t.TempDir(), "cursor")
	if err := os.WriteFile(path, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &output, io.Discard), svc)
	if err := runKong(t, &GmailSearchCmd{}, []string{"in:inbox", "--newest", "--ids-only", "--page-file", path}, ctx, &RootFlags{Account: "me@example.com"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(output.String(), `"id": "new"`) {
		t.Fatalf("result: %s", output.String())
	}
}

func TestGmailNewestPageFileBounds(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"empty", " \n"},
		{"oversized", strings.Repeat("x", newestMaxCursorBytes+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cursor")
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := readNewestPageFile(path); err == nil {
				t.Fatal("invalid cursor file accepted")
			}
		})
	}
	for _, args := range [][]string{{"in:inbox", "--page-file", "cursor"}, {"in:inbox", "--newest", "--page", "token", "--page-file", "cursor"}} {
		ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
		if err := runKong(t, &GmailSearchCmd{}, args, ctx, &RootFlags{}); err == nil || !strings.Contains(err.Error(), "--page-file requires") {
			t.Fatalf("args=%v err=%v", args, err)
		}
	}
}

func TestGmailNewestCursorRequiresBinding(t *testing.T) {
	svc, cleanup := newGmailServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unexpected request for invalid cursor: %s", r.URL.Path)
		io.WriteString(w, "{}")
	})
	defer cleanup()

	for _, payload := range []string{`{"p":"next"}`, `{"p":"next","q":null}`} {
		token := newestCursorPrefix + base64.RawURLEncoding.EncodeToString([]byte(payload))
		_, _, _, err := newestMatchingThreads(t.Context(), svc, "me@example.com", "test", token, 1)
		if err == nil || !strings.Contains(err.Error(), "does not match") {
			t.Fatalf("unbound cursor %s returned %v", payload, err)
		}
	}
}

func TestGmailNewestRejectsPageCycle(t *testing.T) {
	calls := 0
	svc, cleanup := newGmailServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		switch r.URL.Query().Get("pageToken") {
		case "":
			io.WriteString(w, `{"messages":[{"id":"m","threadId":"t"}],"nextPageToken":"first"}`)
		case "first":
			io.WriteString(w, `{"nextPageToken":"second"}`)
		default:
			io.WriteString(w, `{"nextPageToken":"first"}`)
		}
	})
	defer cleanup()

	_, _, page, err := newestMatchingThreads(t.Context(), svc, "me@example.com", "test", "", 1)
	if err != nil || page == "" || calls != 1 {
		t.Fatalf("first page got %d requests, cursor %q, error %v", calls, page, err)
	}

	for _, start := range []string{"", page} {
		calls = 0
		want := 3
		if start != "" {
			want = 2
		}
		_, _, next, scanErr := newestMatchingThreads(t.Context(), svc, "me@example.com", "test", start, 2)
		if scanErr == nil || scanErr.Error() != "gmail repeated a message page token" || next != "" || calls != want {
			t.Fatalf("got %d requests, cursor %q, error %v, want cycle error after %d requests", calls, next, scanErr, want)
		}
	}
}
