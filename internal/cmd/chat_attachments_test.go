package cmd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func chatAttachmentFixtureMessage(name string, attachments ...map[string]any) map[string]any {
	return map[string]any{
		"name":       name,
		"text":       "See attached",
		"createTime": "2026-01-02T03:04:05Z",
		"sender":     map[string]any{"name": "users/1", "displayName": "Test User", "type": "HUMAN"},
		"thread":     map[string]any{"name": "spaces/aaa/threads/m1"},
		"attachment": attachments,
	}
}

func chatUploadedAttachmentFixture(messageName string) map[string]any {
	return map[string]any{
		"name":              messageName + "/attachments/att1",
		"contentName":       "Screenshot.png",
		"contentType":       "image/png",
		"source":            "UPLOADED_CONTENT",
		"attachmentDataRef": map[string]any{"resourceName": messageName + "/attachments/att1"},
		"thumbnailUri":      "https://chat.google.com/thumb",
		"downloadUri":       "https://chat.google.com/dl",
	}
}

func TestExecute_ChatMessagesList_JSON_CarriesAttachments(t *testing.T) {
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		if !(r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/spaces/aaa/messages")) {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"messages": []map[string]any{
				chatAttachmentFixtureMessage("spaces/aaa/messages/m1", chatUploadedAttachmentFixture("spaces/aaa/messages/m1")),
				{"name": "spaces/aaa/messages/m2", "text": "No attachment here", "createTime": "2026-01-02T03:04:00Z"},
			},
		})
	})

	result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "messages", "list", "spaces/aaa"}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	var out struct {
		Messages []struct {
			Resource    string                `json:"resource"`
			Attachments []*chatAttachmentItem `json:"attachments"`
		} `json:"messages"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &out); err != nil {
		t.Fatalf("parse stdout: %v\n%s", err, result.stdout)
	}
	if len(out.Messages) != 2 {
		t.Fatalf("messages = %d, want 2\n%s", len(out.Messages), result.stdout)
	}
	atts := out.Messages[0].Attachments
	if len(atts) != 1 {
		t.Fatalf("attachments = %d, want 1\n%s", len(atts), result.stdout)
	}
	a := atts[0]
	if a.Name != "spaces/aaa/messages/m1/attachments/att1" || a.ContentName != "Screenshot.png" || a.ContentType != "image/png" ||
		a.Source != "UPLOADED_CONTENT" || a.AttachmentDataRef == nil || a.AttachmentDataRef.ResourceName != "spaces/aaa/messages/m1/attachments/att1" ||
		a.DriveDataRef != nil {
		t.Fatalf("attachment = %+v (ref=%+v)", a, a.AttachmentDataRef)
	}
	if out.Messages[1].Attachments != nil {
		t.Fatalf("message without attachments must omit the field:\n%s", result.stdout)
	}
	for _, leaked := range []string{"thumbnailUri", "downloadUri"} {
		if strings.Contains(result.stdout, leaked) {
			t.Fatalf("%s must not be projected:\n%s", leaked, result.stdout)
		}
	}
}

func TestExecute_ChatAttachmentsDownload_JSON(t *testing.T) {
	payload := []byte("\x89PNG\r\n\x1a\nfake-bytes-for-the-test")
	mediaCalls := 0
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/spaces/aaa/messages/m1"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage("spaces/aaa/messages/m1", chatUploadedAttachmentFixture("spaces/aaa/messages/m1")))
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/media/spaces/aaa/messages/m1/attachments/att1") && r.URL.Query().Get("alt") == "media":
			mediaCalls++
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	})

	dir := t.TempDir()
	result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", "spaces/aaa/messages/m1", "--out", dir + "/"}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v (stderr=%q)", result.err, result.stderr)
	}
	var out struct {
		Message     string `json:"message"`
		Attachments []struct {
			Name        string `json:"name"`
			ContentName string `json:"contentName"`
			ContentType string `json:"contentType"`
			Source      string `json:"source"`
			Path        string `json:"path"`
			Bytes       int64  `json:"bytes"`
			Sha256      string `json:"sha256"`
		} `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &out); err != nil {
		t.Fatalf("parse stdout: %v\n%s", err, result.stdout)
	}
	if out.Message != "spaces/aaa/messages/m1" || len(out.Attachments) != 1 {
		t.Fatalf("unexpected output:\n%s", result.stdout)
	}
	got := out.Attachments[0]
	wantPath := filepath.Join(dir, "Screenshot.png")
	sum := sha256.Sum256(payload)
	if got.Path != wantPath || got.Bytes != int64(len(payload)) || got.Sha256 != hex.EncodeToString(sum[:]) ||
		got.ContentName != "Screenshot.png" || got.ContentType != "image/png" || got.Source != "UPLOADED_CONTENT" {
		t.Fatalf("attachment row = %+v, want path=%s bytes=%d sha256=%s", got, wantPath, len(payload), hex.EncodeToString(sum[:]))
	}
	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("read downloaded file: %v", err)
	}
	if string(data) != string(payload) {
		t.Fatalf("downloaded bytes differ")
	}
	if mediaCalls != 1 {
		t.Fatalf("media.download calls = %d, want 1", mediaCalls)
	}

	result = executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", "spaces/aaa/messages/m1", "--out", dir + "/"}, svc)
	if result.err == nil {
		t.Fatalf("expected an error on an existing file without --overwrite")
	}
	result = executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", "spaces/aaa/messages/m1", "--out", wantPath, "--overwrite"}, svc)
	if result.err != nil {
		t.Fatalf("Execute with --overwrite: %v", result.err)
	}
}

func TestExecute_ChatAttachmentsDownload_DriveFileIsNotFetched(t *testing.T) {
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/spaces/aaa/messages/m1"):
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage("spaces/aaa/messages/m1",
				chatUploadedAttachmentFixture("spaces/aaa/messages/m1"),
				map[string]any{
					"name":         "spaces/aaa/messages/m1/attachments/d1",
					"contentName":  "Shared sheet",
					"contentType":  "application/vnd.google-apps.spreadsheet",
					"source":       "DRIVE_FILE",
					"driveDataRef": map[string]any{"driveFileId": "1AbCdEf"},
				}))
		case strings.Contains(r.URL.Path, "/media/"):
			t.Errorf("media.download must not be called for a Drive attachment: %s", r.URL.Path)
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	})

	dir := t.TempDir()
	result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", "spaces/aaa/messages/m1/attachments/d1", "--out", dir + "/"}, svc)
	if result.err != nil {
		t.Fatalf("Execute: %v", result.err)
	}
	var out struct {
		Attachments []map[string]any `json:"attachments"`
	}
	if err := json.Unmarshal([]byte(result.stdout), &out); err != nil {
		t.Fatalf("parse stdout: %v\n%s", err, result.stdout)
	}
	if len(out.Attachments) != 1 || out.Attachments[0]["driveFileId"] != "1AbCdEf" || out.Attachments[0]["path"] != nil ||
		!strings.Contains(out.Attachments[0]["skipped"].(string), "gog drive download 1AbCdEf") {
		t.Fatalf("unexpected output:\n%s", result.stdout)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Fatalf("nothing may be written for a Drive attachment, got %d file(s)", len(entries))
	}
}

func TestSplitChatAttachmentName(t *testing.T) {
	msg, att, err := splitChatAttachmentName("spaces/aaa/messages/m1.m1")
	if err != nil || msg != "spaces/aaa/messages/m1.m1" || att != "" {
		t.Fatalf("message name: %q %q %v", msg, att, err)
	}
	msg, att, err = splitChatAttachmentName(" spaces/aaa/messages/m1/attachments/x ")
	if err != nil || msg != "spaces/aaa/messages/m1" || att != "spaces/aaa/messages/m1/attachments/x" {
		t.Fatalf("attachment name: %q %q %v", msg, att, err)
	}
	for _, bad := range []string{"", "spaces/aaa", "spaces/aaa/threads/t1", "spaces/aaa/messages/m1/reactions/r1", "spaces//messages/m1", "m1"} {
		if _, _, err := splitChatAttachmentName(bad); err == nil {
			t.Fatalf("%q must be rejected", bad)
		}
	}
}

func TestChatAttachmentCollisions(t *testing.T) {
	const msg = "spaces/aaa/messages/m1"
	for _, names := range [][2]string{{"a/x.png", `..\X.png`}, {"x?.png", "x*.png"}, {"é.txt", "e\u0301.txt"}} {
		a, b := chatUploadedAttachmentFixture(msg), chatUploadedAttachmentFixture(msg)
		a["contentName"], b["contentName"] = names[0], names[1]
		b["name"] = msg + "/attachments/att2"
		svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasSuffix(r.URL.Path, "/"+msg) {
				t.Error("unexpected media request")
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage(msg, a, b))
		})
		dir := t.TempDir()
		result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", msg, "--out", dir, "--overwrite"}, svc)
		if result.err == nil || !strings.Contains(result.err.Error(), "same destination") {
			t.Fatalf("collision missed: %v", result.err)
		}
		entries, err := os.ReadDir(dir)
		if err != nil || len(entries) != 0 {
			t.Fatal("wrote before preflight")
		}
	}
}

func TestChatAttachmentUntrusted(t *testing.T) {
	const msg = "spaces/aaa/messages/m1"
	a := chatUploadedAttachmentFixture(msg)
	a["contentName"] = "../.unsafe\nfile"
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case strings.Contains(r.URL.Path, "/media/"):
			_, _ = w.Write([]byte("bytes"))
		case strings.HasSuffix(r.URL.Path, "/messages"):
			_ = json.NewEncoder(w).Encode(map[string]any{"messages": []any{chatAttachmentFixtureMessage(msg, a)}})
		default:
			_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage(msg, a))
		}
	})
	dir := t.TempDir()
	for _, args := range [][]string{{"messages", "list", "spaces/aaa"}, {"attachments", "download", msg, "--out", dir}} {
		result := executeWithChatTestService(t, append([]string{"--account", "a@b.com", "--readonly", "--json", "--wrap-untrusted", "chat"}, args...), svc)
		if result.err != nil || !strings.Contains(result.stdout, "EXTERNAL_UNTRUSTED_CONTENT") {
			t.Fatalf("expected markers: %v %s", result.err, result.stdout)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "attachment-.unsafe_file")); err != nil {
		t.Fatal(err)
	}
}

func TestChatAttachmentPartialDownload(t *testing.T) {
	const msg = "spaces/aaa/messages/m2"
	a, b := chatUploadedAttachmentFixture(msg), chatUploadedAttachmentFixture(msg)
	b["contentName"] = "second.txt"
	b["name"] = msg + "/attachments/att2"
	b["attachmentDataRef"] = map[string]any{"resourceName": b["name"]}
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/att1"):
			_, _ = w.Write([]byte("first"))
		case strings.HasSuffix(r.URL.Path, "/att2"):
			http.Error(w, "not found", http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage(msg, a, b))
		}
	})
	dir := t.TempDir()
	result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", msg, "--out", dir}, svc)
	if result.err == nil || !strings.Contains(result.stdout, "Screenshot.png") || !strings.Contains(result.err.Error(), "att2") {
		t.Fatalf("missing partial results: %v %s", result.err, result.stdout)
	}
	if _, err := os.Stat(filepath.Join(dir, "second.txt")); !os.IsNotExist(err) {
		t.Error("failed attachment published")
	}
}

func TestChatAttachmentNativeParent(t *testing.T) {
	root := t.TempDir()
	physical, logical := filepath.Join(root, "physical", "run"), filepath.Join(root, "logical")
	for _, dir := range []string{physical, logical} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(logical, "current")
	if err := os.Symlink(physical, link); err != nil {
		t.Skipf("cannot create symlink: %v", err)
	}
	for _, dir := range []string{filepath.Dir(physical), logical} {
		if err := os.WriteFile(filepath.Join(dir, "report"), []byte("original"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(link)
	t.Setenv("PWD", link)
	dest, err := chatOutputPath("../report")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.Stat("../report")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.Stat(dest)
	if err != nil || !os.SameFile(got, want) {
		t.Fatalf("resolved %s to a different file than ../report: %v", dest, err)
	}
}

func TestChatAttachmentDriveRoot(t *testing.T) {
	if filepath.Separator != '\\' {
		t.Skip("Windows path")
	}
	t.Chdir(t.TempDir())
	const path = `\Downloads\report.pdf`
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	dest, err := chatOutputPath(path)
	if err != nil || dest != filepath.VolumeName(cwd)+path {
		t.Fatalf("wrong output path %q: %v", dest, err)
	}
}

func TestChatAttachmentDirectorySuffix(t *testing.T) {
	const msg = "spaces/aaa/messages/m1"
	dir := t.TempDir()
	dest := filepath.Join(dir, "report")
	if err := os.WriteFile(dest, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/media/") {
			t.Error("unexpected download")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage(msg, chatUploadedAttachmentFixture(msg)))
	})
	result := executeWithChatTestService(t, []string{"--account", "a@b.com", "chat", "attachments", "download", msg, "--out", dir + "/../" + filepath.Base(dir) + "/report/.", "--overwrite"}, svc)
	got, err := os.ReadFile(dest)
	if result.err == nil || err != nil || string(got) != "original" {
		t.Fatal("overwrote file with directory-only path")
	}
}

func TestChatAttachmentLiteralBackslash(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("Unix filename")
	}
	path, err := chatOutputPath(`~\name.txt`)
	if err != nil || filepath.Base(path) != `~\name.txt` {
		t.Fatalf("expanded literal path: %s %v", path, err)
	}
}

func TestChatAttachmentClientIDAndMixedFile(t *testing.T) {
	const msg = "spaces/aaa/messages/m1"
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/media/") {
			if !strings.HasSuffix(r.URL.Path, msg+"/attachments/att1") {
				t.Error("wrong media")
			}
			_, _ = w.Write([]byte("bytes"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage(msg, chatUploadedAttachmentFixture(msg), map[string]any{"name": msg + "/attachments/d1", "source": "DRIVE_FILE", "driveDataRef": map[string]string{"driveFileId": "file"}}))
	})
	for _, suffix := range []string{"", "/attachments/att1"} {
		file := filepath.Join(t.TempDir(), "upload.png")
		result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", "spaces/aaa/messages/client-report" + suffix, "--out", file}, svc)
		body, err := os.ReadFile(file)
		if result.err != nil || err != nil || string(body) != "bytes" || strings.Contains(result.stdout, "driveFileId") != (suffix == "") {
			t.Fatalf("unexpected result: %v %v %s", result.err, err, result.stdout)
		}
	}
}

func TestChatAttachmentInterruptedStream(t *testing.T) {
	const msg = "spaces/aaa/messages/m1"
	svc := useFakeChatService(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/media/") {
			w.Header().Set("Content-Length", "200")
			_, _ = w.Write([]byte("partial"))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(chatAttachmentFixtureMessage(msg, chatUploadedAttachmentFixture(msg)))
	})
	dir := t.TempDir()
	file := filepath.Join(dir, "report")
	if err := os.WriteFile(file, []byte("original"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := executeWithChatTestService(t, []string{"--account", "a@b.com", "--json", "chat", "attachments", "download", msg, "--out", file, "--overwrite"}, svc)
	data, readErr := os.ReadFile(file)
	entries, dirErr := os.ReadDir(dir)
	if result.err == nil || readErr != nil || dirErr != nil || len(entries) != 1 || string(data) != "original" {
		t.Fatal("partial download changed the destination or left temporary data")
	}
}
