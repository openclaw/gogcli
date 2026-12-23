package cmd

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"google.golang.org/api/docs/v1"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleapi"
)

func TestDocsFetchIDsRejectPathsAndDeduplicate(t *testing.T) {
	ids, err := readDocsFetchIDs(strings.NewReader("test-doc\nhttps://docs.google.com/document/d/test-doc/edit\nother-doc\n"))
	if err != nil || len(ids) != 2 {
		t.Fatalf("%v %v", ids, err)
	}
	for _, input := range []string{"../escape", "", "a/b"} {
		if _, err := readDocsFetchIDs(strings.NewReader(input)); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestDocsFetchSnapshotAllTabsAndCacheIdentity(t *testing.T) {
	body := func(text string) *docs.DocumentTab {
		return &docs.DocumentTab{Body: &docs.Body{Content: []*docs.StructuralElement{{Paragraph: &docs.Paragraph{Elements: []*docs.ParagraphElement{{TextRun: &docs.TextRun{Content: text}}}}}}}}
	}
	doc := &docs.Document{Title: "test", RevisionId: "revision-test", Tabs: []*docs.Tab{{TabProperties: &docs.TabProperties{TabId: "parent", Title: "Parent"}, DocumentTab: body("one"), ChildTabs: []*docs.Tab{{TabProperties: &docs.TabProperties{TabId: "child", Title: "Child"}, DocumentTab: body("two")}}}}}
	snapshot := makeDocsFetchSnapshot(doc, "test-doc", "a@example.com", "default", true)
	if len(snapshot.Tabs) != 2 || snapshot.Tabs[1].Text != "two" {
		t.Fatalf("%+v", snapshot)
	}
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	if saveErr := saveDocsFetchSnapshot(root, "test-doc.json", snapshot, nil); saveErr != nil {
		t.Fatal(saveErr)
	}
	if !validDocsFetchCache(root, "test-doc.json", "test-doc", "a@example.com", "default") || validDocsFetchCache(root, "test-doc.json", "test-doc", "b@example.com", "default") {
		t.Fatal("cache identity mismatch")
	}
	info, err := root.Stat("test-doc.json")
	if err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("private snapshot: %v %v", info, err)
	}
}

func TestDocsFetchResumesSuccessAndRetriesFailure(t *testing.T) {
	fail := true
	requests := map[string]int{}
	svc := newDocsServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimPrefix(r.URL.Path, "/v1/documents/")
		if r.URL.Query().Get("suggestionsViewMode") != "PREVIEW_WITHOUT_SUGGESTIONS" {
			t.Error("expected committed text")
		}
		requests[id]++
		if id == "bad-doc" && fail {
			http.Error(w, "missing", http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("includeTabsContent") != "true" {
			t.Error("missing all-tabs")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"title":"test","body":{"content":[]}}`)
	}))
	dir := docsFetchTestDir(t)
	ids := filepath.Join(t.TempDir(), "ids.txt")
	if err := os.WriteFile(ids, []byte("good-doc\nbad-doc\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for n := 0; n < 2; n++ {
		var out bytes.Buffer
		ctx := withDocsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc)
		err := runKong(t, &DocsFetchCmd{}, []string{"--ids-file", ids, "--output-dir", dir}, ctx, &RootFlags{Account: "test@example.com", Client: "default"})
		if n == 0 && err == nil {
			t.Fatal("partial failure must fail")
		}
		if n == 1 && err != nil {
			t.Fatal(err)
		}
		fail = false
	}
	if requests["good-doc"] != 1 || requests["bad-doc"] != 2 {
		t.Fatalf("requests: %v", requests)
	}
}

func TestDocsFetchReportsPhysicalLine(t *testing.T) {
	_, err := readDocsFetchIDs(strings.NewReader(strings.Join([]string{"test-doc", "", "test-doc", "../escape"}, "\n")))
	if err == nil || !strings.Contains(err.Error(), "line 4") {
		t.Fatalf("%v", err)
	}
}

func TestDocsFetchPreservesUnownedDestination(t *testing.T) {
	for _, refresh := range []bool{false, true} {
		t.Run(fmt.Sprint(refresh), func(t *testing.T) {
			svc := newDocsServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				t.Error("conflict should not fetch")
				_, _ = io.WriteString(w, `{"title":"new"}`)
			}))
			dir := docsFetchTestDir(t)
			ids := filepath.Join(t.TempDir(), "ids.txt")
			if err := os.WriteFile(ids, []byte("test-doc\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "test-doc.json")
			original := []byte(`{"unrelated":"keep"}`)
			if err := os.WriteFile(path, original, 0o600); err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			ctx := withDocsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc)
			err := (&DocsFetchCmd{IDsFile: ids, OutputDir: dir, Refresh: refresh}).Run(ctx, &RootFlags{Account: "test@example.com", Client: "default"})
			got, readErr := os.ReadFile(path)
			if err == nil || readErr != nil || !bytes.Equal(got, original) {
				t.Fatalf("err=%v read=%v contents=%s", err, readErr, got)
			}
		})
	}
}

func TestDocsFetchUnresolvedIdentityDoesNotReuseOrReplace(t *testing.T) {
	for _, flags := range []*RootFlags{
		{Account: accessTokenPlaceholderAccount, Client: "default", AccessToken: "fake-test-token"},
		{Account: "label@example.com", Client: "default", AccessToken: "fake-test-token"},
		{Account: adcPlaceholderAccount, Client: "default", authMode: googleapi.AuthModeADC},
		{Account: "label@example.com", Client: "default", authMode: googleapi.AuthModeADC},
	} {
		flags.configStoreResolver = func() (*config.ConfigStore, error) { return defaultConfigStoreForTest(t), nil }
		count := 0
		svc := newDocsServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			count++
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"title":"test"}`)
		}))
		dir := docsFetchTestDir(t)
		ids := filepath.Join(t.TempDir(), "ids.txt")
		if err := os.WriteFile(ids, []byte("test-doc"), 0o600); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		ctx := withDocsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc)
		cmd := DocsFetchCmd{IDsFile: ids, OutputDir: dir}
		if err := runKong(t, &cmd, []string{"--ids-file", ids, "--output-dir", dir}, ctx, flags); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		if validDocsFetchCache(root, "test-doc.json", "test-doc", flags.Account, "default") {
			t.Fatal("stored OAuth trusted an unverified snapshot")
		}
		if err := root.Close(); err != nil {
			t.Fatal(err)
		}
		for _, refresh := range []bool{false, true} {
			args := []string{"--ids-file", ids, "--output-dir", dir}
			if refresh {
				args = append(args, "--refresh")
			}
			out.Reset()
			if err := runKong(t, &DocsFetchCmd{}, args, ctx, flags); err == nil || !strings.Contains(out.String(), "snapshot destination already exists") {
				t.Fatal("unverified identity reused destination")
			}
		}
		if count != 1 {
			t.Fatalf("requests=%d", count)
		}
	}
}

func TestDocsFetchSnapshotNoClobberAndExplicitRefresh(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	snapshot := docsFetchedSnapshot{Reusable: true, DocumentID: "doc", Account: "a", Client: "default", FetchedAt: "then", Tabs: []docsFetchedTab{{Text: "old"}}}
	if saveErr := saveDocsFetchSnapshot(root, "doc.json", snapshot, nil); saveErr != nil {
		t.Fatal(saveErr)
	}
	snapshot.Tabs[0].Text = "new"
	if saveErr := saveDocsFetchSnapshot(root, "doc.json", snapshot, nil); saveErr == nil {
		t.Fatal("overwrote existing snapshot")
	}
	previous, err := root.Lstat("doc.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := saveDocsFetchSnapshot(root, "doc.json", snapshot, previous); err != nil {
		t.Fatal(err)
	}
	if err := saveDocsFetchSnapshot(root, "doc.json", snapshot, previous); err == nil {
		t.Fatal("refresh replaced a concurrently changed snapshot")
	}
	if !validDocsFetchCache(root, "doc.json", "doc", "a", "default") {
		t.Fatal("refresh unreadable")
	}
}

func TestDocsFetchCacheRequiresTextField(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	for _, tab := range []string{`null`, `{}`, `{"text":null}`, `{"text":""}`} {
		data := fmt.Sprintf(`{"documentId":"d","account":"a","client":"c","reusable":true,"fetchedAt":"then","tabs":[%s]}`, tab)
		if err := os.WriteFile(filepath.Join(dir, "d.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if validDocsFetchCache(root, "d.json", "d", "a", "c") != (tab == `{"text":""}`) {
			t.Fatalf("wrong cache decision for %s", tab)
		}
	}
}

func TestDocsFetchRejectsSharedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("access is controlled through inherited ACLs")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ids := filepath.Join(t.TempDir(), "ids.txt")
	if err := os.WriteFile(ids, []byte("test-doc"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx := newCmdRuntimeJSONOutputContext(t, io.Discard, io.Discard)
	err := runKong(t, &DocsFetchCmd{}, []string{"--ids-file", ids, "--output-dir", dir}, ctx, &RootFlags{Account: "test@example.com", Client: "default"})
	if err == nil || !strings.Contains(err.Error(), "private snapshot directory") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func docsFetchTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}
