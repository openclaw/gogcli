package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/app"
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
	setTestConfigHome(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/gmail/v1/users/me/labels":
			_, _ = w.Write([]byte(`{"labels":[{"id":"Label_a","name":"FollowUp"},{"id":"Label_A","name":"Escalated"}]}`))
		case "/gmail/v1/users/me/threads":
			_, _ = w.Write([]byte(`{"threads":[{"id":"t1"},{"id":"t2"}]}`))
		case "/gmail/v1/users/me/messages":
			_, _ = w.Write([]byte(`{"messages":[{"id":"m2","threadId":"t1"},{"id":"m4","threadId":"t2"}]}`))
		case "/gmail/v1/users/me/threads/t1":
			_, _ = w.Write([]byte(`{"id":"t1","messages":[
				{"id":"m1","threadId":"t1","labelIds":["SENT","Label_a"]},
				{"id":"m2","threadId":"t1","labelIds":["SENT","INBOX","UNREAD","Label_A"]}
			]}`))
		case "/gmail/v1/users/me/threads/t2":
			_, _ = w.Write([]byte(`{"id":"t2","messages":[
				{"id":"m3","threadId":"t2"},
				{"id":"m4","threadId":"t2","labelIds":["INBOX","UNREAD"]}
			]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv("GOG_GOOGLE_API_BASE_URL", srv.URL)
	run := func(flags ...string) string {
		t.Helper()
		args := append([]string{"--account", "fixture@example.invalid", "gmail", "search", "is:unread"}, flags...)
		res := executeWithTestRuntime(t, args, &app.Runtime{ServicesManaged: true})
		if res.err != nil {
			t.Fatalf("Execute %v: %v\nstderr=%q", args, res.err, res.stderr)
		}
		return res.stdout
	}

	want := []string{"SENT", "FollowUp", "INBOX", "UNREAD", "Escalated"}
	for _, flags := range [][]string{{"--json"}, {"--json", "--compact"}, {"--json", "--newest"}, {"--json", "--oldest"}} {
		out := run(flags...)
		var parsed struct {
			Threads []threadItem `json:"threads"`
		}
		if err := json.Unmarshal([]byte(out), &parsed); err != nil {
			t.Fatalf("json parse: %v\nout=%q", err, out)
		}
		if len(parsed.Threads) != 2 || !slices.Equal(parsed.Threads[0].Labels, want) ||
			!slices.Equal(parsed.Threads[1].Labels, []string{"INBOX", "UNREAD"}) {
			t.Errorf("%v: unexpected thread labels: %s", flags, out)
		}
	}
	if out := run("--plain"); !strings.Contains(out, strings.Join(want, ",")) {
		t.Fatalf("plain output missing merged labels %q:\n%s", want, out)
	}
}
