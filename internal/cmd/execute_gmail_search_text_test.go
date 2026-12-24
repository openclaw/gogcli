package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExecute_GmailSearch_Text(t *testing.T) {
	srv := httptest.NewServer(gmailSearchTestHandler())
	defer srv.Close()

	result := executeWithGmailTestService(
		t,
		[]string{"--plain", "--account", "a@b.com", "gmail", "search", "newer_than:7d", "--max", "1"},
		newGmailServiceFromServer(t, srv),
	)
	if result.err != nil {
		t.Fatalf("Execute: %v\nstderr=%q", result.err, result.stderr)
	}
	if !strings.Contains(result.stdout, "ID") || !strings.Contains(result.stdout, "Hello") {
		t.Fatalf("unexpected output: %q", result.stdout)
	}
}

func TestExecute_GmailSearch_Text_NoResults(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "/users/me/threads") && !strings.Contains(path, "/users/me/threads/"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{},
			})
			return
		case strings.Contains(path, "/users/me/labels"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"labels": []map[string]any{},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	result := executeWithGmailTestService(
		t,
		[]string{"--plain", "--account", "a@b.com", "gmail", "search", "newer_than:7d"},
		newGmailServiceFromServer(t, srv),
	)
	if result.err != nil {
		t.Fatalf("Execute: %v\nstderr=%q", result.err, result.stderr)
	}
	if !strings.Contains(result.stderr, "No results") {
		t.Fatalf("unexpected stderr: %q", result.stderr)
	}
}

func TestExecute_GmailSearch_AppliesSystemLabelFilters(t *testing.T) {
	var gotQuery string
	var gotLabels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "/users/me/threads") && !strings.Contains(path, "/users/me/threads/"):
			gotQuery = r.URL.Query().Get("q")
			gotLabels = r.URL.Query()["labelIds"]
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	result := executeWithGmailTestService(
		t,
		[]string{"--plain", "--account", "a@b.com", "gmail", "search", "in:spam is:unread", "--max", "1000"},
		newGmailServiceFromServer(t, srv),
	)
	if result.err != nil {
		t.Fatalf("Execute: %v\nstderr=%q", result.err, result.stderr)
	}

	if gotQuery != "in:spam is:unread" {
		t.Fatalf("unexpected query: %q", gotQuery)
	}
	assertSameStrings(t, gotLabels, []string{"SPAM", "UNREAD"})
}

func TestExecute_GmailSearch_LeavesNegatedSystemLabelsToGmail(t *testing.T) {
	var gotQuery string
	var gotLabels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch {
		case strings.Contains(path, "/users/me/threads") && !strings.Contains(path, "/users/me/threads/"):
			gotQuery = r.URL.Query().Get("q")
			gotLabels = r.URL.Query()["labelIds"]
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"threads": []map[string]any{},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	result := executeWithGmailTestService(
		t,
		[]string{"--plain", "--account", "a@b.com", "gmail", "search", "in:sent NOT in:inbox", "--max", "1000"},
		newGmailServiceFromServer(t, srv),
	)
	if result.err != nil {
		t.Fatalf("Execute: %v\nstderr=%q", result.err, result.stderr)
	}

	if gotQuery != "in:sent NOT in:inbox" {
		t.Fatalf("unexpected query: %q", gotQuery)
	}
	assertSameStrings(t, gotLabels, []string{"SENT"})
}

func TestExecute_GmailSearch_ThreadLabels(t *testing.T) {
	runSearch := func(t *testing.T, handler http.HandlerFunc, args ...string) string {
		t.Helper()
		srv := httptest.NewServer(handler)
		defer srv.Close()
		res := executeWithGmailTestService(t, args, newGmailServiceFromServer(t, srv))
		if res.err != nil {
			t.Fatalf("Execute %v: %v\nstderr=%q", args, res.err, res.stderr)
		}
		return res.stdout
	}

	t.Run("merges later message labels in first-seen order", func(t *testing.T) {
		handler := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/gmail/v1/users/me/labels":
				_, _ = w.Write([]byte(`{"labels":[{"id":"SENT","name":"SENT"},{"id":"INBOX","name":"INBOX"},{"id":"UNREAD","name":"UNREAD"},{"id":"Label_a","name":"FollowUp"},{"id":"Label_A","name":"Escalated"}]}`))
			case "/gmail/v1/users/me/threads":
				_, _ = w.Write([]byte(`{"threads":[{"id":"t1"}]}`))
			case "/gmail/v1/users/me/threads/t1":
				_, _ = w.Write([]byte(`{"id":"t1","messages":[{"id":"m1","internalDate":"1704103200000","labelIds":["SENT","Label_a"],"payload":{"headers":[{"name":"From","value":"me@example.com"},{"name":"Subject","value":"Hello"},{"name":"Date","value":"Mon, 01 Jan 2024 10:00:00 +0000"}]}},{"id":"m2","internalDate":"1704189600000","labelIds":["SENT","INBOX","UNREAD","Label_A"],"payload":{"headers":[{"name":"From","value":"reply@example.com"},{"name":"Subject","value":"Re: Hello"},{"name":"Date","value":"Tue, 02 Jan 2024 10:00:00 +0000"}]}}]}`))
			default:
				http.NotFound(w, r)
			}
		}

		want := []string{"SENT", "FollowUp", "INBOX", "UNREAD", "Escalated"}

		jsonOut := runSearch(t, handler, "--json", "--account", "a@b.com", "gmail", "search", "is:unread", "--timezone", "UTC")
		var parsed struct {
			Threads []threadItem `json:"threads"`
		}
		if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
			t.Fatalf("json parse: %v\nout=%q", err, jsonOut)
		}
		if len(parsed.Threads) != 1 {
			t.Fatalf("expected 1 thread, got %#v", parsed.Threads)
		}
		assertSameStrings(t, parsed.Threads[0].Labels, want)

		plainOut := runSearch(t, handler, "--plain", "--account", "a@b.com", "gmail", "search", "is:unread", "--timezone", "UTC")
		if !strings.Contains(plainOut, strings.Join(want, ",")) {
			t.Fatalf("plain output missing merged labels %q:\n%s", strings.Join(want, ","), plainOut)
		}
	})

	t.Run("includes reply labels when first message has none", func(t *testing.T) {
		handler := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch r.URL.Path {
			case "/gmail/v1/users/me/labels":
				_, _ = w.Write([]byte(`{"labels":[]}`))
			case "/gmail/v1/users/me/threads":
				_, _ = w.Write([]byte(`{"threads":[{"id":"t2"}]}`))
			case "/gmail/v1/users/me/threads/t2":
				_, _ = w.Write([]byte(`{"id":"t2","messages":[{"id":"m1","internalDate":"1704103200000"},{"id":"m2","internalDate":"1704189600000","labelIds":["INBOX","UNREAD"]}]}`))
			default:
				http.NotFound(w, r)
			}
		}

		out := runSearch(t, handler, "--json", "--account", "a@b.com", "gmail", "search", "is:unread", "--timezone", "UTC")
		var parsed struct {
			Threads []threadItem `json:"threads"`
		}
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("json parse: %v\nout=%q", err, out)
		}
		if len(parsed.Threads) != 1 {
			t.Fatalf("expected 1 thread, got %#v", parsed.Threads)
		}
		assertSameStrings(t, parsed.Threads[0].Labels, []string{"INBOX", "UNREAD"})
	})
}
