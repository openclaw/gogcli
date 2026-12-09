package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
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
