package cmd

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/gmail/v1"

	"github.com/openclaw/gogcli/internal/mailmime"
	"github.com/openclaw/gogcli/internal/outfmt"
)

type gmailQuoteSource struct {
	MessageID  string
	ThreadID   string
	References string
	From       string
	Date       string
	Plain      string
	HTML       string
}

func writeGmailQuoteSource(w http.ResponseWriter, source gmailQuoteSource) {
	parts := []map[string]any{{
		"mimeType": "text/plain",
		"body":     map[string]any{"data": base64.RawURLEncoding.EncodeToString([]byte(source.Plain))},
	}}
	if source.HTML != "" {
		parts = append(parts, map[string]any{
			"mimeType": "text/html",
			"body":     map[string]any{"data": base64.RawURLEncoding.EncodeToString([]byte(source.HTML))},
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": source.MessageID, "threadId": source.ThreadID,
		"payload": map[string]any{
			"mimeType": "multipart/alternative",
			"headers": []map[string]any{
				{"name": "Message-ID", "value": "<" + source.MessageID + "@example.com>"},
				{"name": "References", "value": source.References},
				{"name": "From", "value": source.From},
				{"name": "Date", "value": source.Date},
			},
			"parts": parts,
		},
	})
}

func readGmailDraftRaw(t *testing.T, r *http.Request, wantThreadID string) string {
	t.Helper()
	body, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatalf("ReadAll: %v", err)
	}
	var draft gmail.Draft
	if decodeErr := json.Unmarshal(body, &draft); decodeErr != nil {
		t.Fatalf("unmarshal: %v body=%q", decodeErr, string(body))
	}
	if draft.Message == nil {
		t.Fatal("expected draft message")
	}
	if draft.Message.ThreadId != wantThreadID {
		t.Fatalf("threadId = %q, want %q", draft.Message.ThreadId, wantThreadID)
	}
	raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
	if err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	return string(raw)
}

func writeGmailDraftResponse(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"},
	})
}

func TestGmailDraftsListCmd_TextAndJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"drafts": []map[string]any{
					{"id": "d1", "message": map[string]any{"id": "m1", "threadId": "t1"}},
					{"id": "d2"},
				},
				"nextPageToken": "next",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var textOut bytes.Buffer
	textCtx := withGmailTestService(newCmdRuntimeOutputContext(t, &textOut, io.Discard), svc)
	if err := runKong(t, &GmailDraftsListCmd{}, []string{}, textCtx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(textOut.String(), "ID") || !strings.Contains(textOut.String(), "d1") {
		t.Fatalf("unexpected text: %q", textOut.String())
	}

	var jsonOut bytes.Buffer
	jsonCtx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
	if err := runKong(t, &GmailDraftsListCmd{}, []string{}, jsonCtx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}

	var parsed struct {
		Drafts []struct {
			ID        string `json:"id"`
			MessageID string `json:"messageId"`
			ThreadID  string `json:"threadId"`
		} `json:"drafts"`
		NextPageToken string `json:"nextPageToken"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &parsed); err != nil {
		t.Fatalf("json parse: %v", err)
	}
	if len(parsed.Drafts) != 2 || parsed.Drafts[0].ID != "d1" || parsed.NextPageToken != "next" {
		t.Fatalf("unexpected json: %#v", parsed)
	}
}

func TestGmailDraftsGetCmd_Text(t *testing.T) {
	payloadText := base64.RawURLEncoding.EncodeToString([]byte("Hello"))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id": "m1",
					"payload": map[string]any{
						"mimeType": "multipart/mixed",
						"headers": []map[string]any{
							{"name": "To", "value": "a@example.com"},
							{"name": "Cc", "value": "b@example.com"},
							{"name": "Subject", "value": "Draft"},
						},
						"parts": []map[string]any{
							{"mimeType": "text/plain", "body": map[string]any{"data": payloadText}},
							{
								"filename": "file.txt",
								"mimeType": "text/plain",
								"body":     map[string]any{"attachmentId": "att1", "size": 10},
							},
						},
					},
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var out bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, &out, io.Discard), svc)
	if err := runKong(t, &GmailDraftsGetCmd{}, []string{"d1"}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}

	if !strings.Contains(out.String(), "Draft-ID:") || !strings.Contains(out.String(), "Subject:") {
		t.Fatalf("unexpected output: %q", out.String())
	}
	if !strings.Contains(out.String(), "Attachments:") || !strings.Contains(out.String(), "file.txt") {
		t.Fatalf("expected attachment output: %q", out.String())
	}
	if !strings.Contains(out.String(), "attachment\tfile.txt\t10 B\ttext/plain\tatt1") {
		t.Fatalf("expected attachment line output: %q", out.String())
	}
}

func TestGmailDraftsDeleteCmd_JSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com", Force: true}

	var jsonOut bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
	if err := runKong(t, &GmailDraftsDeleteCmd{}, []string{"d1"}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}

	var parsed struct {
		Deleted bool   `json:"deleted"`
		DraftID string `json:"draftId"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &parsed); err != nil {
		t.Fatalf("json parse: %v", err)
	}
	if !parsed.Deleted || parsed.DraftID != "d1" {
		t.Fatalf("unexpected json: %#v", parsed)
	}
}

func TestGmailDraftsCreateCmd_InvalidHeadersAreUsageErrorsBeforeDryRun(t *testing.T) {
	ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
	flags := &RootFlags{Account: "a@b.com", DryRun: true}

	for _, cmd := range []GmailDraftsCreateCmd{
		{To: "bad\ncc:evil@example.com", Subject: "S", Body: "B"},
		{To: "a@example.com", ReplyTo: "bad\ncc:evil@example.com", Subject: "S", Body: "B"},
		{To: "a@example.com", Subject: "S\nInjected: yes", Body: "B"},
	} {
		err := cmd.Run(ctx, flags)
		if err == nil {
			t.Fatal("expected invalid header error")
		}
		if got := ExitCode(err); got != 2 {
			t.Fatalf("ExitCode = %d, want 2 (err=%v)", got, err)
		}
	}
}

func TestGmailDraftsUpdateCmd_InvalidHeadersAreUsageErrorsBeforeDryRun(t *testing.T) {
	ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
	flags := &RootFlags{Account: "a@b.com", DryRun: true}
	validTo := "a@example.com"
	badTo := "bad\ncc:evil@example.com"

	for _, cmd := range []GmailDraftsUpdateCmd{
		{DraftID: "d1", To: &badTo, Subject: "S", Body: "B"},
		{DraftID: "d1", To: &validTo, ReplyTo: "bad\ncc:evil@example.com", Subject: "S", Body: "B"},
		{DraftID: "d1", To: &validTo, Subject: "S\nInjected: yes", Body: "B"},
	} {
		err := cmd.Run(ctx, flags)
		if err == nil {
			t.Fatal("expected invalid header error")
		}
		if got := ExitCode(err); got != 2 {
			t.Fatalf("ExitCode = %d, want 2 (err=%v)", got, err)
		}
	}
}

func TestGmailDraftsSendCmd_Text(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/send") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m1",
				"threadId": "t1",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var out bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, &out, io.Discard), svc)
	if err := runKong(t, &GmailDraftsSendCmd{}, []string{"d1"}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}

	if !strings.Contains(out.String(), "message_id\tm1") || !strings.Contains(out.String(), "thread_id\tt1") {
		t.Fatalf("unexpected output: %q", out.String())
	}
}

func TestGmailDraftsCreateCmd_JSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id": "m1",
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var jsonOut bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
	if err := runKong(t, &GmailDraftsCreateCmd{}, []string{"--to", "a@example.com", "--subject", "S", "--body", "Hello"}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}

	var parsed struct {
		DraftID  string `json:"draftId"`
		ThreadID string `json:"threadId"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &parsed); err != nil {
		t.Fatalf("json parse: %v", err)
	}
	if parsed.DraftID != "d1" {
		t.Fatalf("unexpected json: %#v", parsed)
	}
}

func TestGmailDraftsCreateCmd_JSON_ResultsOnlyPreservesCompleteAttachmentResult(t *testing.T) {
	attachmentPath := filepath.Join(t.TempDir(), "fixture.txt")
	if err := os.WriteFile(attachmentPath, []byte("fixture"), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "m1",
					"threadId": "t1",
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	run := func(resultsOnly bool) []byte {
		t.Helper()
		svc := newGmailServiceFromServer(t, srv)
		flags := &RootFlags{Account: "synthetic@example.com"}
		var jsonOut bytes.Buffer
		ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
		if resultsOnly {
			ctx = outfmt.WithJSONTransform(ctx, outfmt.JSONTransform{ResultsOnly: true})
		}
		if err := runKong(t, &GmailDraftsCreateCmd{}, []string{
			"--to", "recipient@example.com",
			"--subject", "Synthetic subject",
			"--body", "Synthetic body",
			"--attach", attachmentPath,
		}, ctx, flags); err != nil {
			t.Fatalf("execute: %v", err)
		}
		return jsonOut.Bytes()
	}

	baseline := run(false)
	got := run(true)
	var wantValue any
	if err := json.Unmarshal(baseline, &wantValue); err != nil {
		t.Fatalf("baseline json parse: %v", err)
	}
	var gotValue any
	if err := json.Unmarshal(got, &gotValue); err != nil {
		t.Fatalf("results-only json parse: %v", err)
	}
	if !reflect.DeepEqual(gotValue, wantValue) {
		t.Fatalf("--results-only changed the complete Gmail draft-create result:\ngot:\n%s\nwant:\n%s", got, baseline)
	}

	parsed, ok := gotValue.(map[string]any)
	if !ok {
		t.Fatalf("expected complete Gmail draft-create object, got %T: %s", gotValue, got)
	}
	expectedKeys := []string{
		"draftId",
		"message",
		"threadId",
		"attachments",
		"inReplyTo",
		"references",
		"replyContextSource",
	}
	for _, key := range expectedKeys {
		if _, ok := parsed[key]; !ok {
			t.Fatalf("synthetic pre-transform shape is missing %q: %s", key, got)
		}
	}
	if len(parsed) != len(expectedKeys) {
		t.Fatalf("unexpected synthetic pre-transform keys: %s", got)
	}
}

func TestGmailDraftsCreateCmd_BodyHTMLFile(t *testing.T) {
	htmlPath := filepath.Join(t.TempDir(), "body.html")
	if err := os.WriteFile(htmlPath, []byte("<h1>Hello</h1>\n<p>from file</p>"), 0o600); err != nil {
		t.Fatalf("write html: %v", err)
	}

	rawCreated := captureDraftCreateRaw(t, []string{
		"--to", "a@example.com",
		"--subject", "Hello",
		"--body-html-file", htmlPath,
	})

	if !strings.Contains(rawCreated, "Content-Type: text/html") ||
		!strings.Contains(rawCreated, "<h1>Hello</h1>") {
		t.Fatalf("expected HTML file body in created draft, got:\n%s", rawCreated)
	}
}

func TestGmailDraftsCreateCmd_BodyHTMLFileConflict(t *testing.T) {
	cmd := &GmailDraftsCreateCmd{
		To:           "a@example.com",
		Subject:      "Hello",
		BodyHTML:     "<p>inline</p>",
		BodyHTMLFile: "/tmp/body.html",
	}

	err := cmd.Run(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), &RootFlags{Account: "a@b.com"})
	if err == nil {
		t.Fatalf("expected conflict error")
	}
	if !strings.Contains(err.Error(), "--body-html") || !strings.Contains(err.Error(), "--body-html-file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGmailDraftsCreateCmd_NoTo(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			var draft gmail.Draft
			if unmarshalErr := json.Unmarshal(body, &draft); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v body=%q", unmarshalErr, string(body))
			}
			if draft.Message == nil {
				t.Fatalf("expected message in create")
			}
			raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			s := string(raw)
			if strings.Contains(s, "\r\nTo:") {
				t.Fatalf("unexpected To header in raw:\n%s", s)
			}
			if !strings.Contains(s, "Subject: S\r\n") {
				t.Fatalf("missing Subject in raw:\n%s", s)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id": "m1",
				},
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsCreateCmd{}, []string{"--subject", "S", "--body", "Hello"}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func TestGmailDraftsCreateCmd_WithFromAndReply(t *testing.T) {
	attachPath := filepath.Join(t.TempDir(), "Note, final.txt")
	if err := os.WriteFile(attachPath, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write attach: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/settings/sendAs/alias@example.com") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sendAsEmail":        "alias@example.com",
				"displayName":        "Alias",
				"verificationStatus": "accepted",
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m1") && r.Method == http.MethodGet:
			if got := r.URL.Query().Get("format"); got != gmailFormatMetadata {
				t.Fatalf("expected format=%s, got %q", gmailFormatMetadata, got)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m1",
				"threadId": "t1",
				"payload": map[string]any{
					"headers": []map[string]any{
						{"name": "Message-ID", "value": "<msg@id>"},
						{"name": "References", "value": "<ref@id>"},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id": "m2",
				},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	var jsonOut bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
	if err := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--to", "a@example.com",
		"--subject", "S",
		"--body", "Hello",
		"--from", "alias@example.com",
		"--reply-to-message-id", "m1",
		"--attach", attachPath,
		"--attach=",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
	var parsed struct {
		Attachments []mailmime.AttachmentMetadata `json:"attachments"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &parsed); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "Note, final.txt" || parsed.Attachments[0].Size != 5 {
		t.Fatalf("unexpected attachment metadata: %#v", parsed.Attachments)
	}
}

func TestGmailDraftsCreateCmd_WithQuote(t *testing.T) {
	t.Setenv("GOG_TIMEZONE", "UTC")
	originalPlain := "Original plain line"
	originalHTML := "<p>Original <b>HTML</b></p>"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m1") && r.Method == http.MethodGet:
			writeGmailQuoteSource(w, gmailQuoteSource{
				MessageID: "m1", ThreadID: "t1", References: "<ref@id>",
				From: "Alice <alice@example.com>", Date: "Mon, 1 Jan 2024 00:00:00 +0000",
				Plain: originalPlain, HTML: originalHTML,
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost:
			s := readGmailDraftRaw(t, r, "t1")
			if !strings.Contains(s, "Hello reply") {
				t.Fatalf("missing body in raw:\n%s", s)
			}
			if plain := rawTextPart(t, s, "text/plain"); !strings.Contains(plain, "On Mon, Jan 1, 2024 at 12:00\u202fAM Alice <alice@example.com> wrote:") {
				t.Fatalf("missing quoted attribution in text/plain part:\n%s", plain)
			}
			if htmlPart := rawTextPart(t, s, "text/html"); !strings.Contains(htmlPart, gmailQuoteOpen+"On "+isolatedHTML("Mon, Jan 1, 2024 at 12:00\u202fAM")+" "+isolatedHTML("Alice")+" "+quoteAddressHTML("alice@example.com")+" wrote:</div>") {
				t.Fatalf("missing quoted HTML block with linked attribution in text/html part:\n%s", htmlPart)
			}
			if !strings.Contains(s, "> Original plain line") {
				t.Fatalf("missing quoted plain body in raw:\n%s", s)
			}
			writeGmailDraftResponse(w)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--to", "a@example.com",
		"--subject", "S",
		"--body", "Hello reply",
		"--reply-to-message-id", "m1",
		"--quote",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func TestGmailDraftsCreateCmd_WithFromWorkspaceAliasNoVerificationStatus(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/settings/sendAs/workspace-alias@example.com") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sendAsEmail": "workspace-alias@example.com",
				"displayName": "Workspace Alias",
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			var draft gmail.Draft
			if unmarshalErr := json.Unmarshal(body, &draft); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v body=%q", unmarshalErr, string(body))
			}
			if draft.Message == nil {
				t.Fatalf("expected message in create draft request")
			}
			raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			if !strings.Contains(string(raw), "From: \"Workspace Alias\" <workspace-alias@example.com>\r\n") {
				t.Fatalf("missing workspace alias From header in raw:\n%s", string(raw))
			}

			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d-workspace",
				"message": map[string]any{
					"id": "m-workspace",
				},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--to", "a@example.com",
		"--subject", "S",
		"--body", "Hello",
		"--from", "workspace-alias@example.com",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func TestGmailDraftsUpdateCmd_JSON(t *testing.T) {
	attData := []byte("attachment")
	attachPath := filepath.Join(t.TempDir(), "Note, revised.txt")
	if err := os.WriteFile(attachPath, attData, 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m1", "threadId": "t1"},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			if got := r.URL.Query().Get("format"); got != gmailFormatMetadata {
				t.Fatalf("expected format=%s, got %q", gmailFormatMetadata, got)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id":       "m1",
						"threadId": "t1",
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m1@example.com>"},
							},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			var draft gmail.Draft
			if unmarshalErr := json.Unmarshal(body, &draft); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v body=%q", unmarshalErr, string(body))
			}
			if draft.Message == nil {
				t.Fatalf("expected message in update")
			}
			raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			s := string(raw)
			if !strings.Contains(s, "From: a@b.com\r\n") {
				t.Fatalf("missing From in raw:\n%s", s)
			}
			if !strings.Contains(s, "To: a@example.com\r\n") {
				t.Fatalf("missing To in raw:\n%s", s)
			}
			if !strings.Contains(s, "Cc: cc@example.com\r\n") {
				t.Fatalf("missing Cc in raw:\n%s", s)
			}
			if !strings.Contains(s, "Bcc: bcc@example.com\r\n") {
				t.Fatalf("missing Bcc in raw:\n%s", s)
			}
			if !strings.Contains(s, "Subject: Updated\r\n") {
				t.Fatalf("missing Subject in raw:\n%s", s)
			}
			if !strings.Contains(s, "Reply-To: reply@example.com\r\n") {
				t.Fatalf("missing Reply-To in raw:\n%s", s)
			}
			if !strings.Contains(s, "Hello") {
				t.Fatalf("missing body in raw:\n%s", s)
			}
			if !strings.Contains(s, "Content-Disposition: attachment; filename=\"Note, revised.txt\"") {
				t.Fatalf("missing attachment header in raw:\n%s", s)
			}
			if !strings.Contains(s, base64.StdEncoding.EncodeToString(attData)) {
				t.Fatalf("missing attachment data in raw:\n%s", s)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var jsonOut bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &jsonOut, io.Discard), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", "a@example.com",
		"--cc", "cc@example.com",
		"--bcc", "bcc@example.com",
		"--subject", "Updated",
		"--body", "Hello",
		"--reply-to", "reply@example.com",
		"--attach", attachPath,
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}

	var parsed struct {
		DraftID     string                        `json:"draftId"`
		ThreadID    string                        `json:"threadId"`
		Attachments []mailmime.AttachmentMetadata `json:"attachments"`
	}
	if err := json.Unmarshal(jsonOut.Bytes(), &parsed); err != nil {
		t.Fatalf("json parse: %v", err)
	}
	if parsed.DraftID != "d1" || parsed.ThreadID != "t1" {
		t.Fatalf("unexpected json: %#v", parsed)
	}
	if len(parsed.Attachments) != 1 || parsed.Attachments[0].Filename != "Note, revised.txt" || parsed.Attachments[0].Size != int64(len(attData)) {
		t.Fatalf("unexpected attachment metadata: %#v", parsed.Attachments)
	}
}

// newDraftUpdateCaptureServer builds an httptest server for the drafts-update
// path: GET draft/d1 returns a thread-bound draft (with existingTo as its To
// header when non-empty), GET threads/t1 returns the thread's Message-ID, and
// PUT draft/d1 captures the Raw of the updated message into the returned
// pointer. It is the shared mock for update tests that only assert on the PUT
// body.
func newDraftUpdateCaptureServer(t *testing.T, existingTo string) (*httptest.Server, *string) {
	t.Helper()
	rawUpdated := new(string)
	message := map[string]any{"id": "m1", "threadId": "t1"}
	if existingTo != "" {
		message["payload"] = map[string]any{
			"headers": []map[string]any{{"name": "To", "value": existingTo}},
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": message,
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id":       "m1",
						"threadId": "t1",
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m1@example.com>"},
							},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			var draft gmail.Draft
			if err := json.NewDecoder(r.Body).Decode(&draft); err != nil {
				t.Fatalf("decode draft: %v", err)
			}
			if draft.Message == nil {
				t.Fatalf("expected message in update")
			}
			raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			*rawUpdated = string(raw)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	return srv, rawUpdated
}

func TestGmailDraftsUpdateCmd_BodyHTMLFileFromStdin(t *testing.T) {
	srv, rawUpdatedPtr := newDraftUpdateCaptureServer(t, "")
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	ctx := withGmailTestService(
		newCmdRuntimeIOContext(t, strings.NewReader("<h1>Updated</h1>\n<p>from stdin</p>"), io.Discard, io.Discard),
		svc,
	)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", "a@example.com",
		"--subject", "Updated",
		"--body-html-file", "-",
	}, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatalf("execute: %v", err)
	}

	if !strings.Contains(*rawUpdatedPtr, "Content-Type: text/html") ||
		!strings.Contains(*rawUpdatedPtr, "<h1>Updated</h1>") {
		t.Fatalf("expected HTML stdin body in updated draft, got:\n%s", *rawUpdatedPtr)
	}
}

func TestGmailDraftsUpdateCmd_BodyHTMLFileConflict(t *testing.T) {
	validTo := "a@example.com"
	cmd := &GmailDraftsUpdateCmd{
		DraftID:      "d1",
		To:           &validTo,
		Subject:      "Hello",
		BodyHTML:     "<p>inline</p>",
		BodyHTMLFile: "/tmp/body.html",
	}

	err := cmd.Run(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), &RootFlags{Account: "a@b.com"})
	if err == nil {
		t.Fatalf("expected conflict error")
	}
	if !strings.Contains(err.Error(), "--body-html") || !strings.Contains(err.Error(), "--body-html-file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGmailDraftsUpdateCmd_PreservesToWhenNotProvided(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "m1",
					"threadId": "t1",
					"payload": map[string]any{
						"headers": []map[string]any{
							{"name": "To", "value": "keep@example.com"},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id":       "m1",
						"threadId": "t1",
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m1@example.com>"},
							},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			var draft gmail.Draft
			if unmarshalErr := json.Unmarshal(body, &draft); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v body=%q", unmarshalErr, string(body))
			}
			if draft.Message == nil {
				t.Fatalf("expected message in update")
			}
			raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			s := string(raw)
			if !strings.Contains(s, "To: keep@example.com\r\n") {
				t.Fatalf("expected preserved To in raw:\n%s", s)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Hello",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func newRichDraftUpdateServer(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "m1",
					"threadId": "t1",
					"payload": map[string]any{
						"mimeType": "multipart/alternative",
						"headers": []map[string]any{
							{"name": "To", "value": "keep@example.com"},
						},
						"parts": []map[string]any{
							{"mimeType": "text/plain", "body": map[string]any{"size": 10}},
							{"mimeType": "text/html", "body": map[string]any{"size": 20}},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
}

func TestDraftHasHTMLBodyPart_IgnoresAttachmentSubtrees(t *testing.T) {
	payload := &gmail.MessagePart{
		MimeType: "multipart/mixed",
		Parts: []*gmail.MessagePart{
			{MimeType: "text/plain"},
			{
				MimeType: "message/rfc822",
				Filename: "attached.eml",
				Parts: []*gmail.MessagePart{
					{MimeType: "text/html"},
				},
			},
		},
	}

	if draftHasHTMLBodyPart(payload) {
		t.Fatal("HTML nested inside an attached message must not count as the draft body")
	}
}

func TestGmailDraftsUpdateCmd_WarnsWhenPlainBodyReplacesHTMLDraft(t *testing.T) {
	srv := newRichDraftUpdateServer(t)
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var stderr bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, &stderr), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Hello",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(stderr.String(), "replaces it with plain text only") {
		t.Fatalf("expected plain-text downgrade warning on stderr, got:\n%s", stderr.String())
	}
}

func TestGmailDraftsUpdateCmd_NoWarnWhenHTMLBodyProvided(t *testing.T) {
	srv := newRichDraftUpdateServer(t)
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var stderr bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, &stderr), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Hello",
		"--body-html", "<p>Hello</p>",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(stderr.String(), "plain text only") {
		t.Fatalf("unexpected downgrade warning with --body-html, got:\n%s", stderr.String())
	}
}

// The fetch of the existing draft is skipped when --to, --reply-to-message-id
// and --attach are all supplied. That path still replaces the body, so the
// downgrade warning must still reach it.
func TestGmailDraftsUpdateCmd_WarnsWhenAllFieldsUpdateSkipsFetchGuard(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "m1",
					"threadId": "t1",
					"payload": map[string]any{
						"mimeType": "multipart/alternative",
						"parts": []map[string]any{
							{"mimeType": "text/plain", "body": map[string]any{"size": 10}},
							{"mimeType": "text/html", "body": map[string]any{"size": 20}},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m9") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m9",
				"threadId": "t1",
				"payload": map[string]any{
					"headers": []map[string]any{
						{"name": "Message-ID", "value": "<m9@example.com>"},
						{"name": "From", "value": "orig@example.com"},
						{"name": "Subject", "value": "Original"},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	attachment := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(attachment, []byte("hi"), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var stderr bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, &stderr), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", "someone@example.com",
		"--reply-to-message-id", "m9",
		"--attach", attachment,
		"--subject", "Updated",
		"--body", "Hello",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(stderr.String(), "replaces it with plain text only") {
		t.Fatalf("expected downgrade warning on the all-fields update path, got:\n%s", stderr.String())
	}
}

// When --to, --reply-to-message-id and --attach are all supplied the existing
// draft is read only to decide whether to warn. That read is advisory, so a
// failure must not abort the update the caller asked for.
func TestGmailDraftsUpdateCmd_AdvisoryFetchFailureStillUpdates(t *testing.T) {
	var draftGets, draftPuts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			draftGets++
			http.Error(w, "transient draft read failure", http.StatusServiceUnavailable)
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m9") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m9",
				"threadId": "t1",
				"payload": map[string]any{
					"headers": []map[string]any{
						{"name": "Message-ID", "value": "<m9@example.com>"},
						{"name": "From", "value": "orig@example.com"},
						{"name": "Subject", "value": "Original"},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			draftPuts++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	attachment := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(attachment, []byte("hi"), 0o600); err != nil {
		t.Fatalf("write attachment: %v", err)
	}

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var stderr bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, &stderr), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", "someone@example.com",
		"--cc", "",
		"--bcc", "",
		"--reply-to-message-id", "m9",
		"--attach", attachment,
		"--subject", "Updated",
		"--body", "Hello",
	}, ctx, flags); err != nil {
		t.Fatalf("advisory draft read failure must not abort the update: %v", err)
	}
	if draftGets == 0 {
		t.Fatalf("expected the advisory draft read to be attempted")
	}
	if draftPuts != 1 {
		t.Fatalf("expected the draft update to still be sent, got %d PUTs", draftPuts)
	}
	if strings.Contains(stderr.String(), "plain text only") {
		t.Fatalf("no downgrade warning is possible when the inspection read failed, got:\n%s", stderr.String())
	}
}

// A read the rebuilt message actually depends on stays fatal: without --to the
// update needs the stored recipients, so a failed read must not silently drop
// them.
func TestGmailDraftsUpdateCmd_RequiredFetchFailureAborts(t *testing.T) {
	var draftPuts int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			http.Error(w, "transient draft read failure", http.StatusServiceUnavailable)
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			draftPuts++
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	var stderr bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, &stderr), svc)
	err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Hello",
	}, ctx, flags)
	if err == nil {
		t.Fatalf("expected the required draft read failure to abort the update")
	}
	if draftPuts != 0 {
		t.Fatalf("expected no draft update after a required read failure, got %d PUTs", draftPuts)
	}
}

func TestGmailDraftsUpdateCmd_WithQuoteFromExistingThread(t *testing.T) {
	t.Setenv("GOG_TIMEZONE", "UTC")
	originalPlain := "Original thread message"
	originalHTML := "<div>Original <i>thread</i> HTML</div>"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "m-draft",
					"threadId": "t1",
					"payload": map[string]any{
						"headers": []map[string]any{
							{"name": "To", "value": "keep@example.com"},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id":           "m1",
						"threadId":     "t1",
						"internalDate": "1000",
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m1@example.com>"},
								{"name": "From", "value": "Bob <bob@example.com>"},
							},
						},
					},
					{
						"id":           "m-self",
						"threadId":     "t1",
						"internalDate": "3000",
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m-self@example.com>"},
								{"name": "From", "value": "a@b.com"},
							},
						},
					},
					{
						"id":           "m-draft",
						"threadId":     "t1",
						"internalDate": "4000",
						"labelIds":     []string{"DRAFT"},
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m-draft@example.com>"},
								{"name": "From", "value": "a@b.com"},
							},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m1") && r.Method == http.MethodGet:
			if got := r.URL.Query().Get("format"); got != gmailFormatFull {
				t.Fatalf("expected format=%s, got %q", gmailFormatFull, got)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m1",
				"threadId": "t1",
				"payload": map[string]any{
					"mimeType": "multipart/alternative",
					"headers": []map[string]any{
						{"name": "Message-ID", "value": "<m1@example.com>"},
						{"name": "References", "value": "<ref@example.com>"},
						{"name": "From", "value": "Bob <bob@example.com>"},
						{"name": "Date", "value": "Tue, 2 Jan 2024 03:04:05 +0000"},
					},
					"parts": []map[string]any{
						{
							"mimeType": "text/plain",
							"body": map[string]any{
								"data": base64.RawURLEncoding.EncodeToString([]byte(originalPlain)),
							},
						},
						{
							"mimeType": "text/html",
							"body": map[string]any{
								"data": base64.RawURLEncoding.EncodeToString([]byte(originalHTML)),
							},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/") && r.Method == http.MethodGet:
			t.Fatalf("unexpected message fetch path: %s", r.URL.Path)
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatalf("ReadAll: %v", err)
			}
			var draft gmail.Draft
			if unmarshalErr := json.Unmarshal(body, &draft); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v body=%q", unmarshalErr, string(body))
			}
			if draft.Message == nil {
				t.Fatalf("expected message in update")
			}
			if draft.Message.ThreadId != "t1" {
				t.Fatalf("expected threadId t1, got %q", draft.Message.ThreadId)
			}
			raw, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			s := string(raw)
			if !strings.Contains(s, "To: keep@example.com\r\n") {
				t.Fatalf("missing preserved To in raw:\n%s", s)
			}
			if !strings.Contains(s, "Updated body") {
				t.Fatalf("missing body in raw:\n%s", s)
			}
			if plain := rawTextPart(t, s, "text/plain"); !strings.Contains(plain, "On Tue, Jan 2, 2024 at 3:04\u202fAM Bob <bob@example.com> wrote:") {
				t.Fatalf("missing quoted attribution in text/plain part:\n%s", plain)
			}
			if !strings.Contains(s, "> Original thread message") {
				t.Fatalf("missing quoted plain body in raw:\n%s", s)
			}
			if htmlPart := rawTextPart(t, s, "text/html"); !strings.Contains(htmlPart, gmailQuoteOpen) {
				t.Fatalf("missing quoted html block in text/html part:\n%s", htmlPart)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m2", "threadId": "t1"},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Updated body",
		"--quote",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func TestGmailDraftsUpdateCmd_QuoteRequiresNonDraftNonSelfThreadMessage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "m-draft",
					"threadId": "t1",
					"payload": map[string]any{
						"headers": []map[string]any{
							{"name": "To", "value": "keep@example.com"},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id":           "m-self",
						"threadId":     "t1",
						"internalDate": "3000",
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m-self@example.com>"},
								{"name": "From", "value": "a@b.com"},
							},
						},
					},
					{
						"id":           "m-draft",
						"threadId":     "t1",
						"internalDate": "4000",
						"labelIds":     []string{"DRAFT"},
						"payload": map[string]any{
							"headers": []map[string]any{
								{"name": "Message-ID", "value": "<m-draft@example.com>"},
								{"name": "From", "value": "a@b.com"},
							},
						},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/") && r.Method == http.MethodGet:
			t.Fatalf("unexpected message fetch path: %s", r.URL.Path)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Updated body",
		"--quote",
	}, ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "--quote requires --reply-to-message-id or existing draft thread with a non-draft, non-self message") {
		t.Fatalf("expected quote target validation error, got %v", err)
	}
}

func TestGmailDraftsUpdateCmd_WithQuoteAndReplyToMessageID(t *testing.T) {
	t.Setenv("GOG_TIMEZONE", "UTC")
	originalPlain := "Quoted from explicit message id"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m1") && r.Method == http.MethodGet:
			if got := r.URL.Query().Get("format"); got != gmailFormatFull {
				t.Fatalf("expected format=%s, got %q", gmailFormatFull, got)
			}
			writeGmailQuoteSource(w, gmailQuoteSource{
				MessageID: "m1", ThreadID: "t1", References: "<ref@example.com>",
				From: "Carol <carol@example.com>", Date: "Wed, 3 Jan 2024 06:07:08 +0000",
				Plain: originalPlain,
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			// Update now reads the existing draft to preserve attachments; this
			// draft has none, so preservation is a no-op.
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "dm1", "threadId": "t1"},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			s := readGmailDraftRaw(t, r, "t1")
			if !strings.Contains(s, "To: keep@example.com\r\n") {
				t.Fatalf("missing To in raw:\n%s", s)
			}
			if !strings.Contains(s, "Updated body") {
				t.Fatalf("missing body in raw:\n%s", s)
			}
			if plain := rawTextPart(t, s, "text/plain"); !strings.Contains(plain, "On Wed, Jan 3, 2024 at 6:07\u202fAM Carol <carol@example.com> wrote:") {
				t.Fatalf("missing quoted attribution in text/plain part:\n%s", plain)
			}
			if !strings.Contains(s, "> Quoted from explicit message id") {
				t.Fatalf("missing quoted plain body in raw:\n%s", s)
			}
			if htmlPart := rawTextPart(t, s, "text/html"); !strings.Contains(htmlPart, gmailQuoteOpen) {
				t.Fatalf("missing quoted html block in text/html part:\n%s", htmlPart)
			}
			writeGmailDraftResponse(w)
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}

	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", "keep@example.com",
		"--subject", "Updated",
		"--body", "Updated body",
		"--reply-to-message-id", "m1",
		"--quote",
	}, ctx, flags); err != nil {
		t.Fatalf("execute: %v", err)
	}
}

func TestGmailDraftsUpdateCmd_QuoteRequiresReplyContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id": "m-draft",
					"payload": map[string]any{
						"headers": []map[string]any{
							{"name": "To", "value": "keep@example.com"},
						},
					},
				},
			})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--subject", "Updated",
		"--body", "Updated body",
		"--quote",
	}, ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "--quote requires --reply-to-message-id or existing draft thread") {
		t.Fatalf("expected quote/reply context validation error, got %v", err)
	}
}

// --thread-id on drafts create anchors In-Reply-To/References to the thread's
// latest message and stamps the draft's threadId (parity with `gmail send`).
func TestGmailDraftsCreateCmd_WithThreadID(t *testing.T) {
	var posted gmail.Draft
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id": "old", "threadId": "t1", "internalDate": "1000",
						"payload": map[string]any{"headers": []map[string]any{
							{"name": "Message-ID", "value": "<old@id>"},
						}},
					},
					{
						"id": "latest", "threadId": "t1", "internalDate": "2000",
						"payload": map[string]any{"headers": []map[string]any{
							{"name": "Message-ID", "value": "<latest@id>"},
							{"name": "References", "value": "<r1@id>"},
						}},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			if unmarshalErr := json.Unmarshal(body, &posted); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v", unmarshalErr)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"}})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if runErr := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--to", "a@example.com", "--subject", "Re: hi", "--body", "Hello", "--thread-id", "t1",
	}, ctx, flags); runErr != nil {
		t.Fatalf("execute: %v", runErr)
	}

	if posted.Message == nil {
		t.Fatal("no draft posted")
	}
	if posted.Message.ThreadId != "t1" {
		t.Fatalf("expected draft threadId t1, got %q", posted.Message.ThreadId)
	}
	raw, decErr := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if decErr != nil {
		t.Fatalf("decode raw: %v", decErr)
	}
	s := string(raw)
	if !strings.Contains(s, "In-Reply-To: <latest@id>") {
		t.Fatalf("In-Reply-To not anchored to latest thread message:\n%s", s)
	}
	if !strings.Contains(s, "References:") || !strings.Contains(s, "<latest@id>") {
		t.Fatalf("References not built from latest thread message:\n%s", s)
	}
}

// --thread-id and --reply-to-message-id are mutually exclusive on drafts create.
func TestGmailDraftsCreateCmd_ThreadIDAndMessageIDMutuallyExclusive(t *testing.T) {
	flags := &RootFlags{Account: "a@b.com"}
	ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
	err := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--subject", "S", "--body", "B", "--reply-to-message-id", "m1", "--thread-id", "t1",
	}, ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "use only one of --reply-to-message-id or --thread-id") {
		t.Fatalf("expected mutual-exclusion error, got %v", err)
	}
}

// A caller-provided --thread-id on drafts update overrides the draft's own
// existing thread when anchoring reply headers.
func TestGmailDraftsUpdateCmd_WithThreadIDOverridesExisting(t *testing.T) {
	var posted gmail.Draft
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":      "d1",
				"message": map[string]any{"id": "m1", "threadId": "te"},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id": "latest", "threadId": "t1", "internalDate": "2000",
						"payload": map[string]any{"headers": []map[string]any{
							{"name": "Message-ID", "value": "<latest@id>"},
							{"name": "Subject", "value": "Original"},
						}},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if unmarshalErr := json.Unmarshal(body, &posted); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v", unmarshalErr)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"}})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if runErr := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1", "--to", "a@example.com", "--body", "Hello", "--thread-id", "t1",
	}, ctx, flags); runErr != nil {
		t.Fatalf("execute: %v", runErr)
	}

	if posted.Message == nil {
		t.Fatal("no draft posted")
	}
	if posted.Message.ThreadId != "t1" {
		t.Fatalf("expected caller thread t1 to override existing te, got %q", posted.Message.ThreadId)
	}
	raw, decErr := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if decErr != nil {
		t.Fatalf("decode raw: %v", decErr)
	}
	if !strings.Contains(string(raw), "In-Reply-To: <latest@id>") {
		t.Fatalf("In-Reply-To not anchored to caller thread's latest message:\n%s", string(raw))
	}
	if !strings.Contains(string(raw), "Subject: Re: Original") {
		t.Fatalf("subject not auto-filled from caller thread:\n%s", string(raw))
	}
}

func TestGmailDraftsCreateCmd_ReplyAllWithReplyToMessageID(t *testing.T) {
	var posted gmail.Draft
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gmail/v1/users/me/settings/sendAs" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sendAs": []map[string]any{
					{"sendAsEmail": "me@example.com", "displayName": "Me Person", "isPrimary": true, "verificationStatus": "accepted"},
					{"sendAsEmail": "alias@example.com", "displayName": "Alias", "verificationStatus": "accepted"},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m1",
				"threadId": "t1",
				"payload": map[string]any{"headers": []map[string]any{
					{"name": "Message-ID", "value": "<m1@example.com>"},
					{"name": "From", "value": `"Alice Sender" <alice@example.com>`},
					{"name": "To", "value": `"Me Person" <me@example.com>, "Other Person" <other@example.com>`},
					{"name": "Cc", "value": `"Intro Person" <intro@example.com>, Alias <alias@example.com>`},
					{"name": "Subject", "value": "Project update"},
				}},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			if unmarshalErr := json.Unmarshal(body, &posted); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v", unmarshalErr)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"}})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "me@example.com"}
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if runErr := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--reply-to-message-id", "m1",
		"--reply-all",
		"--body", "Thanks",
	}, ctx, flags); runErr != nil {
		t.Fatalf("execute: %v", runErr)
	}

	raw, decErr := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if decErr != nil {
		t.Fatalf("decode raw: %v", decErr)
	}
	s := string(raw)
	for _, want := range []string{
		`Alice Sender`,
		`alice@example.com`,
		`Other Person`,
		`other@example.com`,
		`Intro Person`,
		`intro@example.com`,
		`Subject: Re: Project update`,
		`In-Reply-To: <m1@example.com>`,
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("reply-all draft missing %q:\n%s", want, s)
		}
	}
	for _, excluded := range []string{"alias@example.com"} {
		if strings.Contains(s, excluded) {
			t.Fatalf("reply-all draft included self address %q:\n%s", excluded, s)
		}
	}
}

func TestBuildDraftMessageAutoSelectsFromAddressedAliasOnlyWhenRequested(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/gmail/v1/users/me/settings/sendAs" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sendAs": []map[string]any{
					{"sendAsEmail": "me@example.com", "displayName": "Me Person", "isPrimary": true, "verificationStatus": "accepted"},
					{"sendAsEmail": "alias@example.com", "displayName": "Alias", "verificationStatus": "accepted"},
				},
			})
		case r.URL.Path == "/gmail/v1/users/me/messages/m1" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "m1", "threadId": "t1",
				"payload": map[string]any{"headers": []map[string]any{
					{"name": "Message-ID", "value": "<m1@example.com>"},
					{"name": "From", "value": "sender@example.com"},
					{"name": "To", "value": "alias@example.com"},
					{"name": "Subject", "value": "Original"},
				}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	for _, tc := range []struct {
		name       string
		autoSelect bool
		wantFrom   string
	}{
		{name: "default", wantFrom: "me@example.com"},
		{name: "opt in", autoSelect: true, wantFrom: "alias@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, _, _, _, err := buildDraftMessage(context.Background(), svc, "me@example.com", draftComposeInput{
				Body:                   "Thanks",
				ReplyToMessageID:       "m1",
				AutoFromAddressedAlias: tc.autoSelect,
			})
			if err != nil {
				t.Fatalf("buildDraftMessage: %v", err)
			}
			raw, err := base64.RawURLEncoding.DecodeString(msg.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			if !strings.Contains(string(raw), tc.wantFrom) {
				t.Fatalf("message missing From %q:\n%s", tc.wantFrom, raw)
			}
		})
	}
}

func TestGmailDraftsCreateCmd_ReplyAllRequiresReplyTarget(t *testing.T) {
	flags := &RootFlags{Account: "me@example.com"}
	ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
	err := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--subject", "S", "--body", "B", "--reply-all",
	}, ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "--reply-all requires --reply-to-message-id or --thread-id") {
		t.Fatalf("expected reply-all target validation error, got %v", err)
	}
}

func TestGmailDraftsCreateCmd_ReplyAllExplicitRecipientsReplaceInferred(t *testing.T) {
	var posted gmail.Draft
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gmail/v1/users/me/settings/sendAs" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sendAs": []map[string]any{
					{"sendAsEmail": "me@example.com", "displayName": "Me Person", "isPrimary": true, "verificationStatus": "accepted"},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/m1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id":       "m1",
				"threadId": "t1",
				"payload": map[string]any{"headers": []map[string]any{
					{"name": "Message-ID", "value": "<m1@example.com>"},
					{"name": "From", "value": `"Alice Sender" <alice@example.com>`},
					{"name": "To", "value": `"Me Person" <me@example.com>, "Other Person" <other@example.com>`},
					{"name": "Cc", "value": `"Intro Person" <intro@example.com>`},
					{"name": "Subject", "value": "Project update"},
				}},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost:
			body, _ := io.ReadAll(r.Body)
			if unmarshalErr := json.Unmarshal(body, &posted); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v", unmarshalErr)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"}})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "me@example.com"}
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if runErr := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--reply-to-message-id", "m1",
		"--reply-all",
		"--to", "override@example.com",
		"--cc", "copy@example.com",
		"--bcc", "hidden@example.com",
		"--body", "Thanks",
	}, ctx, flags); runErr != nil {
		t.Fatalf("execute: %v", runErr)
	}

	raw, decErr := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if decErr != nil {
		t.Fatalf("decode raw: %v", decErr)
	}
	s := string(raw)
	for _, want := range []string{
		"To: override@example.com",
		"Cc: copy@example.com",
		"Bcc: hidden@example.com",
		"Subject: Re: Project update",
		"In-Reply-To: <m1@example.com>",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("reply-all draft missing explicit replacement %q:\n%s", want, s)
		}
	}
	for _, excluded := range []string{
		"alice@example.com",
		"other@example.com",
		"intro@example.com",
	} {
		if strings.Contains(s, excluded) {
			t.Fatalf("reply-all draft kept inferred recipient %q after explicit replacement:\n%s", excluded, s)
		}
	}
}

func TestGmailDraftsUpdateCmd_ReplyAllWithThreadIDDoesNotKeepExistingTo(t *testing.T) {
	var posted gmail.Draft
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/gmail/v1/users/me/settings/sendAs" && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sendAs": []map[string]any{
					{"sendAsEmail": "me@example.com", "displayName": "Me Person", "isPrimary": true, "verificationStatus": "accepted"},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id":       "dm1",
					"threadId": "old-thread",
					"payload": map[string]any{"headers": []map[string]any{
						{"name": "To", "value": "stale@example.com"},
					}},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/threads/t1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "t1",
				"messages": []map[string]any{
					{
						"id": "latest", "threadId": "t1", "internalDate": "2000",
						"payload": map[string]any{"headers": []map[string]any{
							{"name": "Message-ID", "value": "<latest@example.com>"},
							{"name": "From", "value": `"Sender" <sender@example.com>`},
							{"name": "To", "value": `"Me Person" <me@example.com>`},
							{"name": "Subject", "value": "Original"},
						}},
					},
				},
			})
			return
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if unmarshalErr := json.Unmarshal(body, &posted); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v", unmarshalErr)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"}})
			return
		default:
			http.NotFound(w, r)
			return
		}
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "me@example.com"}
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard), svc)
	if runErr := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1", "--body", "Thanks", "--thread-id", "t1", "--reply-all",
	}, ctx, flags); runErr != nil {
		t.Fatalf("execute: %v", runErr)
	}

	raw, decErr := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if decErr != nil {
		t.Fatalf("decode raw: %v", decErr)
	}
	s := string(raw)
	if !strings.Contains(s, `To: "Sender" <sender@example.com>`) {
		t.Fatalf("reply-all update did not infer sender recipient:\n%s", s)
	}
	if strings.Contains(s, "stale@example.com") {
		t.Fatalf("reply-all update preserved stale draft To:\n%s", s)
	}
	if !strings.Contains(s, "Subject: Re: Original") {
		t.Fatalf("reply-all update did not inherit subject:\n%s", s)
	}
}

// draftUpdateAttachmentServer stubs a draft (with one attachment) get, the
// attachment bytes endpoint, and the update PUT (capturing the posted draft).
func draftUpdateAttachmentServer(t *testing.T, posted *gmail.Draft, attBytesHit *bool) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"id": "d1",
				"message": map[string]any{
					"id": "dm1",
					"payload": map[string]any{
						"mimeType": "multipart/mixed",
						"headers":  []map[string]any{{"name": "To", "value": "keep@example.com"}},
						"parts": []map[string]any{
							{"mimeType": "text/plain", "body": map[string]any{"data": base64.RawURLEncoding.EncodeToString([]byte("old body"))}},
							{"filename": "report.pdf", "mimeType": "application/pdf", "body": map[string]any{"attachmentId": "att1", "size": 5}},
							{"filename": "empty.bin", "mimeType": "application/octet-stream", "body": map[string]any{"attachmentId": "att-empty", "size": 0}},
							{"filename": "inline.txt", "mimeType": "text/plain", "body": map[string]any{"data": base64.RawURLEncoding.EncodeToString([]byte("INLINE")), "size": 6}},
							{"filename": "zero.txt", "mimeType": "text/plain", "body": map[string]any{"data": "", "size": 0}},
						},
					},
				},
			})
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/dm1/attachments/att1") && r.Method == http.MethodGet:
			*attBytesHit = true
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": base64.RawURLEncoding.EncodeToString([]byte("HELLO")), "size": 5})
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/messages/dm1/attachments/att-empty") && r.Method == http.MethodGet:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": "", "size": 0})
		case strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts/d1") && r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if unmarshalErr := json.Unmarshal(body, posted); unmarshalErr != nil {
				t.Fatalf("unmarshal: %v", unmarshalErr)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m2", "threadId": "t1"}})
		default:
			http.NotFound(w, r)
		}
	}))
}

func runDraftUpdate(t *testing.T, srv *httptest.Server, args []string) string {
	t.Helper()
	svc := newGmailServiceFromServer(t, srv)
	flags := &RootFlags{Account: "a@b.com"}
	var out bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc)
	if runErr := runKong(t, &GmailDraftsUpdateCmd{}, args, ctx, flags); runErr != nil {
		t.Fatalf("execute: %v", runErr)
	}
	return out.String()
}

// Omitting --attach on update preserves the draft's existing attachments.
func TestGmailDraftsUpdateCmd_PreservesAttachmentsWhenOmitted(t *testing.T) {
	checkDraftPreservesAttachments(t)
}

func TestGmailDraftsUpdateCmd_PreservesAttachmentsWhenEmpty(t *testing.T) {
	checkDraftPreservesAttachments(t, "--attach=", "--attach", "")
}

func checkDraftPreservesAttachments(t *testing.T, extra ...string) {
	t.Helper()
	var posted gmail.Draft
	attBytesHit := false
	srv := draftUpdateAttachmentServer(t, &posted, &attBytesHit)
	defer srv.Close()

	args := []string{"d1", "--to", "keep@example.com", "--subject", "S", "--body", "new body"}
	jsonOut := runDraftUpdate(t, srv, slices.Concat(args, extra))

	if !attBytesHit {
		t.Fatal("expected attachment bytes to be fetched for preservation")
	}
	raw, err := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	s := string(raw)
	if !strings.Contains(s, `filename="report.pdf"`) {
		t.Fatalf("preserved attachment filename missing from rebuilt draft:\n%s", s)
	}
	if !strings.Contains(s, base64.StdEncoding.EncodeToString([]byte("HELLO"))) {
		t.Fatalf("preserved attachment bytes missing from rebuilt draft:\n%s", s)
	}
	if !strings.Contains(s, `filename="empty.bin"`) {
		t.Fatalf("zero-byte fetched attachment filename missing from rebuilt draft:\n%s", s)
	}
	if !strings.Contains(s, `filename="inline.txt"`) {
		t.Fatalf("inline attachment filename missing from rebuilt draft:\n%s", s)
	}
	if !strings.Contains(s, base64.StdEncoding.EncodeToString([]byte("INLINE"))) {
		t.Fatalf("inline attachment bytes missing from rebuilt draft:\n%s", s)
	}
	if !strings.Contains(s, `filename="zero.txt"`) {
		t.Fatalf("zero-byte inline attachment filename missing from rebuilt draft:\n%s", s)
	}
	var parsed struct {
		Attachments []mailmime.AttachmentMetadata `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	want := []mailmime.AttachmentMetadata{
		{Filename: "report.pdf", Size: 5},
		{Filename: "empty.bin", Size: 0},
		{Filename: "inline.txt", Size: 6},
		{Filename: "zero.txt", Size: 0},
	}
	if len(parsed.Attachments) != len(want) {
		t.Fatalf("unexpected attachment metadata: %#v", parsed.Attachments)
	}
	for i := range want {
		if parsed.Attachments[i] != want[i] {
			t.Fatalf("attachments[%d] = %#v, want %#v", i, parsed.Attachments[i], want[i])
		}
	}
}

// --clear-attachments drops the draft's existing attachments and skips the byte fetch.
func TestGmailDraftsUpdateCmd_ClearAttachmentsRemovesThem(t *testing.T) {
	checkDraftClearsAttachments(t)
}

func TestGmailDraftsUpdateCmd_ClearAttachmentsWithEmptyPath(t *testing.T) {
	checkDraftClearsAttachments(t, "--attach=")
}

func checkDraftClearsAttachments(t *testing.T, extra ...string) {
	t.Helper()
	var posted gmail.Draft
	attBytesHit := false
	srv := draftUpdateAttachmentServer(t, &posted, &attBytesHit)
	defer srv.Close()

	args := []string{"d1", "--to", "keep@example.com", "--subject", "S", "--body", "new body", "--clear-attachments"}
	jsonOut := runDraftUpdate(t, srv, slices.Concat(args, extra))

	if attBytesHit {
		t.Fatal("did not expect attachment bytes to be fetched when clearing")
	}
	raw, err := base64.RawURLEncoding.DecodeString(posted.Message.Raw)
	if err != nil {
		t.Fatalf("decode raw: %v", err)
	}
	if strings.Contains(string(raw), "report.pdf") {
		t.Fatalf("attachment should have been cleared:\n%s", string(raw))
	}
	var parsed map[string]json.RawMessage
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if _, ok := parsed["attachments"]; ok {
		t.Fatalf("attachments should be omitted after clear: %s", jsonOut)
	}
}

// --attach and --clear-attachments are mutually exclusive.
func TestGmailDraftsUpdateCmd_AttachAndClearMutuallyExclusive(t *testing.T) {
	attachPath := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(attachPath, []byte("x"), 0o600); err != nil {
		t.Fatalf("write attach: %v", err)
	}
	ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
	flags := &RootFlags{Account: "a@b.com"}
	err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1", "--subject", "S", "--body", "B", "--attach", attachPath, "--clear-attachments",
	}, ctx, flags)
	if err == nil || !strings.Contains(err.Error(), "use only one of --attach or --clear-attachments") {
		t.Fatalf("expected mutual-exclusion error, got %v", err)
	}
}

// captureDraftCreateRaw runs gmail drafts create against a mock server and
// returns the raw RFC822 of the created draft message.
func captureDraftCreateRaw(t *testing.T, args []string) string {
	t.Helper()
	var raw string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/gmail/v1/users/me/drafts") && r.Method == http.MethodPost {
			var draft gmail.Draft
			if err := json.NewDecoder(r.Body).Decode(&draft); err != nil {
				t.Fatalf("decode draft: %v", err)
			}
			if draft.Message == nil {
				t.Fatalf("expected message in create")
			}
			decoded, err := base64.RawURLEncoding.DecodeString(draft.Message.Raw)
			if err != nil {
				t.Fatalf("decode raw: %v", err)
			}
			raw = string(decoded)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "d1", "message": map[string]any{"id": "m1"}})
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsCreateCmd{}, args, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatalf("execute(%v): %v", args, err)
	}
	return raw
}

// TestGmailDraftsCreateCmd_CommaInDisplayName proves a recipient whose display
// name contains a comma ("Doe, Jane" <jane@example.com>) stays a single
// recipient instead of being naively split on the comma — across --to, --cc,
// and --bcc.
func TestGmailDraftsCreateCmd_CommaInDisplayName(t *testing.T) {
	raw := captureDraftCreateRaw(t, []string{
		"--to", `"Doe, Jane" <jane@example.com>, x@y.com`,
		"--cc", `"Roe, Jane" <jane2@example.com>, z@y.com`,
		"--bcc", `"Loe, Jane" <jane3@example.com>, w@y.com`,
		"--subject", "Hi",
		"--body", "Hello",
	})

	assertHeaderRecipients(t, raw, "To", []wantAddr{
		{name: "Doe, Jane", address: "jane@example.com"},
		{address: "x@y.com"},
	})
	assertHeaderRecipients(t, raw, "Cc", []wantAddr{
		{name: "Roe, Jane", address: "jane2@example.com"},
		{address: "z@y.com"},
	})
	assertHeaderRecipients(t, raw, "Bcc", []wantAddr{
		{name: "Loe, Jane", address: "jane3@example.com"},
		{address: "w@y.com"},
	})
}

// TestGmailDraftsCreateCmd_OrdinaryMultiRecipient guards the regression case for
// a plain comma-separated recipient list.
func TestGmailDraftsCreateCmd_OrdinaryMultiRecipient(t *testing.T) {
	raw := captureDraftCreateRaw(t, []string{
		"--to", "a@x.com, b@y.com",
		"--subject", "Hi",
		"--body", "Hello",
	})
	assertHeaderRecipients(t, raw, "To", []wantAddr{{address: "a@x.com"}, {address: "b@y.com"}})
}

// TestGmailDraftsCreateCmd_MalformedRecipientNoAPICall proves a malformed
// recipient on any of --to/--cc/--bcc surfaces a clear, flag-named error and
// makes no Gmail API request.
func TestGmailDraftsCreateCmd_MalformedRecipientNoAPICall(t *testing.T) {
	for _, flag := range []string{"--to", "--cc", "--bcc"} {
		t.Run(flag, func(t *testing.T) {
			requests := 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests++
				http.NotFound(w, r)
			}))
			defer srv.Close()

			svc := newGmailServiceFromServer(t, srv)
			ctx := withGmailTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
			// A valid --to keeps the failure attributable to the flag under test.
			err := runKong(t, &GmailDraftsCreateCmd{}, []string{
				"--to", "recipient@example.com", flag, "not an address <<>",
				"--subject", "Hi",
				"--body", "Hello",
			}, ctx, &RootFlags{Account: "a@b.com"})
			if err == nil {
				t.Fatalf("expected error for malformed %s", flag)
			}
			if !strings.Contains(err.Error(), flag) {
				t.Fatalf("expected %s validation error, got: %v", flag, err)
			}
			if requests != 0 {
				t.Fatalf("expected no Gmail API requests, got %d", requests)
			}
		})
	}
}

// TestGmailDraftsUpdateCmd_CommaInDisplayName proves the update path (which
// shares parseComposeRecipients) parses an explicit --to with a comma in the
// display name address-aware: the PUT body's To header holds exactly two
// recipients with the "Doe, Jane" display name intact.
func TestGmailDraftsUpdateCmd_CommaInDisplayName(t *testing.T) {
	srv, rawUpdatedPtr := newDraftUpdateCaptureServer(t, "")
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", `"Doe, Jane" <jane@example.com>, x@y.com`,
		"--subject", "Updated",
		"--body", "Hello",
	}, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatalf("execute: %v", err)
	}

	assertHeaderRecipients(t, *rawUpdatedPtr, "To", []wantAddr{
		{name: "Doe, Jane", address: "jane@example.com"},
		{address: "x@y.com"},
	})
}

// TestGmailDraftsUpdateCmd_KeepsLegacyMalformedTo proves a body-only update of
// a draft whose existing To header predates strict parsing (e.g. "alice@",
// creatable by older gogcli) succeeds and preserves the header verbatim,
// instead of failing with a --to validation error for a flag the user never
// passed.
func TestGmailDraftsUpdateCmd_KeepsLegacyMalformedTo(t *testing.T) {
	srv, rawUpdatedPtr := newDraftUpdateCaptureServer(t, "alice@")
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	ctx := withGmailTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
	if err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1", "--subject", "S", "--body", "B",
	}, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatalf("body-only update with legacy To: %v", err)
	}
	if !strings.Contains(*rawUpdatedPtr, "To: alice@\r\n") {
		t.Fatalf("expected legacy To header preserved verbatim, got:\n%s", *rawUpdatedPtr)
	}
}

// TestGmailDraftsCreateCmd_DryRunReportsParsedRecipients proves the create
// dry-run dict reports --to parsed address-aware (no third element from the
// display-name comma) and makes no API call.
func TestGmailDraftsCreateCmd_DryRunReportsParsedRecipients(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	var stdout bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &stdout, io.Discard), svc)
	err := runKong(t, &GmailDraftsCreateCmd{}, []string{
		"--to", `"Smith, John" <john@example.com>, other@example.com`,
		"--subject", "Hi",
		"--body", "Hello",
	}, ctx, &RootFlags{Account: "a@b.com", DryRun: true})
	if code := ExitCode(err); code != 0 {
		t.Fatalf("expected clean dry-run exit (code 0), got code %d: %v", code, err)
	}
	assertDryRunRequestList(t, stdout.String(), "to", []string{
		`"Smith, John" <john@example.com>`,
		"other@example.com",
	})
	if requests != 0 {
		t.Fatalf("expected no Gmail API requests, got %d", requests)
	}
}

// TestGmailDraftsUpdateCmd_DryRunReportsParsedRecipients proves the update
// dry-run dict reports an explicit --to parsed address-aware and makes no API
// call.
func TestGmailDraftsUpdateCmd_DryRunReportsParsedRecipients(t *testing.T) {
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.NotFound(w, r)
	}))
	defer srv.Close()

	svc := newGmailServiceFromServer(t, srv)
	var stdout bytes.Buffer
	ctx := withGmailTestService(newCmdRuntimeJSONOutputContext(t, &stdout, io.Discard), svc)
	err := runKong(t, &GmailDraftsUpdateCmd{}, []string{
		"d1",
		"--to", `"Smith, John" <john@example.com>, other@example.com`,
		"--subject", "Hi",
		"--body", "Hello",
	}, ctx, &RootFlags{Account: "a@b.com", DryRun: true})
	if code := ExitCode(err); code != 0 {
		t.Fatalf("expected clean dry-run exit (code 0), got code %d: %v", code, err)
	}
	assertDryRunRequestList(t, stdout.String(), "to", []string{
		`"Smith, John" <john@example.com>`,
		"other@example.com",
	})
	if requests != 0 {
		t.Fatalf("expected no Gmail API requests, got %d", requests)
	}
}
