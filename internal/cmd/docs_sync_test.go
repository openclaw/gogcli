package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/api/docs/v1"
)

func syncTestTab(id, title, text string) *docs.Tab {
	return &docs.Tab{TabProperties: &docs.TabProperties{TabId: id, Title: title}, DocumentTab: &docs.DocumentTab{Body: &docs.Body{Content: []*docs.StructuralElement{{StartIndex: 1, EndIndex: int64(utf16Len(text) + 1), Paragraph: &docs.Paragraph{Elements: []*docs.ParagraphElement{{TextRun: &docs.TextRun{Content: text}}}}}}}}}
}

func TestDocsSyncPreservesUnmanagedTabsAndSkipsUnchanged(t *testing.T) {
	managed := syncTestTab("managed", "Managed", "rendered")
	doc := &docs.Document{Tabs: []*docs.Tab{syncTestTab("human", "Human", "notes"), managed}}
	state := docsSyncState{Entries: map[string]docsSyncEntry{"managed": {Selectors: []string{"managed"}, SourceHash: hashDocsSyncBytes([]byte("# source")), RemoteHash: hashDocsSyncTab(managed)}}}
	inputs := []docsSyncInput{{File: "source.md", Title: "Managed"}}
	actions, err := planDocsSync(doc, inputs, []string{"# source"}, state, false, false)
	if err != nil || len(actions) != 1 || actions[0].Action != "skip" || actions[0].TabID != "managed" {
		t.Fatalf("%+v %v", actions, err)
	}
	managed.DocumentTab.Body.Content[0].Paragraph.Elements[0].TextRun.Content = "human edit"
	if _, err := planDocsSync(doc, inputs, []string{"changed"}, state, false, false); err == nil {
		t.Fatal("remote edit should block")
	}
	if _, err := planDocsSync(doc, inputs, []string{"changed"}, state, false, true); err != nil {
		t.Fatal(err)
	}
	if doc.Tabs[0].DocumentTab.Body.Content[0].Paragraph.Elements[0].TextRun.Content != "notes" {
		t.Fatal("unmanaged tab mutated")
	}
}

func TestDocsSyncRejectsDuplicateTargetsAndAmbiguousTitles(t *testing.T) {
	doc := &docs.Document{Tabs: []*docs.Tab{syncTestTab("one", "Same", ""), syncTestTab("two", "Same", "")}}
	for _, inputs := range [][]docsSyncInput{{{Title: "Same"}}, {{Tab: "one"}, {Tab: "one"}}} {
		if _, err := planDocsSync(doc, inputs, []string{"a", "b"}, docsSyncState{}, false, false); err == nil {
			t.Fatal("ambiguous manifest accepted")
		}
	}
}

func TestDocsSyncPreviewDoesNotWriteRemoteOrState(t *testing.T) {
	svc := newDocsServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatal("preview mutated document")
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&docs.Document{Tabs: []*docs.Tab{syncTestTab("target", "Target", "old")}})
	}))
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(filepath.Join(dir, "source.md"), []byte("# Hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"tabs":[{"file":"source.md","tab":"target"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctx := withDocsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc)
	if err := runKong(t, &DocsSyncCmd{}, []string{"test-doc", "--manifest", manifest, "--apply"}, ctx, &RootFlags{Account: "test@example.com", Client: "default", DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"applied": false`) {
		t.Fatal(out.String())
	}
	if _, err := os.Stat(manifest + ".state.json"); !os.IsNotExist(err) {
		t.Fatalf("preview wrote state: %v", err)
	}
}

func TestDocsSyncApplyThenRerunSkipsWrites(t *testing.T) {
	managed := syncTestTab("target", "Target", "old\n")
	human := syncTestTab("human", "Human", "human notes\n")
	posts := 0
	svc := newDocsServiceForTest(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(&docs.Document{DocumentId: "test-doc", RevisionId: "rev-test", Tabs: []*docs.Tab{human, managed}})
			return
		}
		posts++
		var req docs.BatchUpdateDocumentRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		for _, request := range req.Requests {
			if request.DeleteContentRange != nil && request.DeleteContentRange.Range.TabId != "target" {
				t.Error("deleted another tab")
			}
			if request.InsertText != nil {
				if request.InsertText.Location.TabId != "target" {
					t.Error("wrote another tab")
				}
				managed = syncTestTab("target", "Target", request.InsertText.Text+"\n")
			}
		}
		if req.WriteControl == nil || req.WriteControl.RequiredRevisionId != "rev-test" {
			t.Error("missing required revision")
		}
		_, _ = io.WriteString(w, `{"writeControl":{"requiredRevisionId":"rev-test"}}`)
	}))
	driveSvc, driveCleanup := newDriveTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !strings.Contains(r.URL.Path, "comments") {
			t.Errorf("unexpected Drive request: %s %s", r.Method, r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"comments":[]}`)
	}))
	defer driveCleanup()
	dir := t.TempDir()
	manifest := filepath.Join(dir, "manifest.json")
	if err := os.WriteFile(filepath.Join(dir, "source.md"), []byte("# Hello\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(`{"tabs":[{"file":"source.md","tab":"target"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	firstPosts := 0
	for n := 0; n < 2; n++ {
		var out bytes.Buffer
		ctx := withDriveTestService(withDocsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), svc), driveSvc)
		if err := runKong(t, &DocsSyncCmd{}, []string{"test-doc", "--manifest", manifest, "--apply"}, ctx, &RootFlags{Account: "test@example.com", Client: "default"}); err != nil {
			t.Fatal(err)
		}
		var result map[string]any
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("stdout must be one JSON object: %v %s", err, &out)
		}
		if n == 0 {
			if err := os.WriteFile(manifest, []byte(`{"tabs":[{"file":"source.md","title":"Target"}]}`), 0o600); err != nil {
				t.Fatal(err)
			}
			saved, readErr := os.ReadFile(manifest + ".state.json")
			if readErr != nil || !strings.Contains(string(saved), `"Target"`) {
				t.Fatal("initial ID write did not bind the title")
			}
			firstPosts = posts
			if firstPosts == 0 {
				t.Fatal("no content written")
			}
		} else if posts != firstPosts {
			t.Fatal("unchanged sync wrote content again")
		}
	}
	b, err := os.ReadFile(manifest + ".state.json")
	if err != nil || !strings.Contains(string(b), `"Target"`) {
		t.Fatalf("missing selector on skip: %v", err)
	}
	if human.DocumentTab.Body.Content[0].Paragraph.Elements[0].TextRun.Content != "human notes\n" {
		t.Fatal("human tab changed")
	}
}

func TestDocsSyncRejectsIncompleteState(t *testing.T) {
	for _, content := range []string{`{}`, `{"unrelated":true}`, `{"documentId":"doc","account":"a","client":"default"}`, `{"documentId":"doc","account":"a","client":"default","entries":{"tab":{}}}`} {
		path := filepath.Join(t.TempDir(), "state.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := readDocsSyncState(path, "doc", "a", "default"); err == nil {
			t.Fatalf("accepted %s", content)
		}
	}
}

func TestDocsSyncImageURLRotation(t *testing.T) {
	for _, positioned := range []bool{false, true} {
		tab := syncTestTab("managed", "Managed", "text")
		image := &docs.ImageProperties{ContentUri: "https://example.test/old", SourceUri: "https://example.test/source"}
		embedded := &docs.EmbeddedObject{ImageProperties: image}
		if positioned {
			tab.DocumentTab.PositionedObjects = map[string]docs.PositionedObject{"image": {PositionedObjectProperties: &docs.PositionedObjectProperties{EmbeddedObject: embedded}}}
		} else {
			tab.DocumentTab.InlineObjects = map[string]docs.InlineObject{"image": {InlineObjectProperties: &docs.InlineObjectProperties{EmbeddedObject: embedded}}}
		}
		hash := hashDocsSyncTab(tab)
		image.ContentUri = "https://example.test/rotated"
		if hashDocsSyncTab(tab) != hash {
			t.Fatal("temporary URL changes fingerprint")
		}
		if image.ContentUri != "https://example.test/rotated" {
			t.Fatal("hash mutated input")
		}
		image.SourceUri = "https://example.test/changed-source"
		if hashDocsSyncTab(tab) == hash {
			t.Fatal("source change ignored")
		}
	}
}

func TestDocsSyncCompleteExistingStateRetainsTextBaseline(t *testing.T) {
	tab := syncTestTab("managed", "Managed", "existing text")
	b, err := json.Marshal(tab.DocumentTab)
	if err != nil {
		t.Fatal(err)
	}
	previous := docsSyncState{DocumentID: "doc", Account: "a@example.com", Client: "default", Entries: map[string]docsSyncEntry{"managed": {Selectors: []string{"managed"}, SourceHash: hashDocsSyncBytes([]byte("# source")), RemoteHash: hashDocsSyncBytes(b)}}}
	path := filepath.Join(t.TempDir(), "state.json")
	if saveErr := saveDocsSyncState(path, previous); saveErr != nil {
		t.Fatal(saveErr)
	}
	state, err := readDocsSyncState(path, "doc", "a@example.com", "default")
	if err != nil {
		t.Fatal(err)
	}
	actions, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{tab}}, []docsSyncInput{{File: "source.md", Tab: "managed"}}, []string{"# source"}, state, false, false)
	if err != nil || len(actions) != 1 || actions[0].Action != "skip" {
		t.Fatalf("%v %v", actions, err)
	}
}

func TestDocsSyncRejectsReusedTitle(t *testing.T) {
	original := syncTestTab("one", "Moved", "initial")
	other := syncTestTab("two", "Managed", "preserve")
	state := docsSyncState{Entries: map[string]docsSyncEntry{"one": {Selectors: []string{"Managed", "one"}, SourceHash: "a", RemoteHash: hashDocsSyncTab(original)}}}
	for _, tabs := range [][]*docs.Tab{{original, other}, {other}, {original}} {
		_, err := planDocsSync(&docs.Document{Tabs: tabs}, []docsSyncInput{{File: "source.md", Title: "Managed"}}, []string{"changed"}, state, true, true)
		if err == nil || !strings.Contains(err.Error(), "bound tab ID") {
			t.Fatalf("retargeted tab: %v", err)
		}
	}
}

func TestDocsSyncStatePreflight(t *testing.T) {
	dir := t.TempDir()
	if err := checkDocsSyncStatePath(filepath.Join(dir, "missing", "state.json")); err == nil {
		t.Fatal("missing state parent accepted")
	}
	if err := checkDocsSyncStatePath(dir); err == nil {
		t.Fatal("directory accepted as state")
	}
}

func TestDocsSyncSingleBatch(t *testing.T) {
	for _, text := range []string{"![a](https://example.org/a.png)", "[title](#there)", "| a | b |\n| --- | --- |\n| x | y |"} {
		if _, err := docsSyncRequests(docsSyncAction{content: text}, 4); err == nil {
			t.Errorf("accepted %q", text)
		}
	}
}

func TestDocsSyncLayoutAndCode(t *testing.T) {
	if _, err := docsSyncRequests(docsSyncAction{content: "~~~markdown\n[example](#link)\n~~~"}, 0); err != nil {
		t.Fatal(err)
	}
	tab := syncTestTab("t", "Name", "text")
	tab.DocumentTab.Body.Content = append(tab.DocumentTab.Body.Content, &docs.StructuralElement{SectionBreak: &docs.SectionBreak{}})
	_, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{tab}}, []docsSyncInput{{Tab: "t"}}, []string{"new"}, docsSyncState{}, false, true)
	if err == nil {
		t.Fatal("discarded section break")
	}
}

func TestDocsSyncRefusesManagedTable(t *testing.T) {
	tab := syncTestTab("t", "Name", "text")
	tab.DocumentTab.Body.Content = append(tab.DocumentTab.Body.Content, &docs.StructuralElement{Table: &docs.Table{}})
	_, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{tab}}, []docsSyncInput{{Tab: "t"}}, []string{"new"}, docsSyncState{}, false, true)
	if err == nil {
		t.Fatal("discarded table")
	}
}

func TestDocsSyncRejectsNonText(t *testing.T) {
	for _, part := range []*docs.ParagraphElement{{FootnoteReference: &docs.FootnoteReference{}}, {PageBreak: &docs.PageBreak{}}} {
		tab := syncTestTab("t", "Name", "text")
		p := tab.DocumentTab.Body.Content[0].Paragraph
		p.Elements = append(p.Elements, part)
		_, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{tab}}, []docsSyncInput{{Tab: "t"}}, []string{"new"}, docsSyncState{}, false, true)
		if err == nil {
			t.Fatal("discarded non-text element")
		}
	}
}

func TestDocsSyncBoundIDCannotBecomeTitle(t *testing.T) {
	state := docsSyncState{Entries: map[string]docsSyncEntry{"t.saved": {Selectors: []string{"Design"}}}}
	for _, tabs := range [][]*docs.Tab{nil, {syncTestTab("other", "t.saved", "keep")}} {
		if _, err := planDocsSync(&docs.Document{Tabs: tabs}, []docsSyncInput{{Tab: "t.saved"}}, []string{"new"}, state, true, true); err == nil {
			t.Fatal("previously bound ID treated as title")
		}
	}
	tab := syncTestTab("one", "name", "notes")
	tab.DocumentTab.NamedRanges = map[string]docs.NamedRanges{"anchor": {}}
	if _, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{tab}}, []docsSyncInput{{Tab: "one"}}, []string{"new"}, state, true, true); err == nil {
		t.Fatal("discarded named range")
	}
}

func TestDocsSyncPendingEdit(t *testing.T) {
	tab := syncTestTab("one", "Design", "original")
	state := docsSyncState{Entries: map[string]docsSyncEntry{"one": {Selectors: []string{"Design"}, SourceHash: "pending", RemoteHash: hashDocsSyncTab(tab)}}}
	edited := syncTestTab("one", "Design", "changed after write")
	if _, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{edited}}, []docsSyncInput{{Title: "Design"}}, []string{"new"}, state, false, false); err == nil {
		t.Fatal("overwrote unknown changes after partial write")
	}
}

func TestDocsSyncIncomingLinkAndStrippedText(t *testing.T) {
	if _, err := docsSyncRequests(docsSyncAction{content: "a\ue0b0b"}, 0); err == nil {
		t.Fatal("accepted private use character")
	}
	source := syncTestTab("other", "other", "link")
	source.DocumentTab.Body.Content[0].Paragraph.Elements[0].TextRun.TextStyle = &docs.TextStyle{Link: &docs.Link{Heading: &docs.HeadingLink{TabId: "t", Id: "heading"}}}
	tab := syncTestTab("t", "name", "original")
	if _, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{source, tab}}, []docsSyncInput{{Tab: "t"}}, []string{"new"}, docsSyncState{}, false, true); err == nil {
		t.Fatal("discarded heading target")
	}
}

func TestDocsSyncRefusesPendingSuggestions(t *testing.T) {
	tab := syncTestTab("one", "Name", "text")
	tab.DocumentTab.Body.Content[0].Paragraph.Elements[0].TextRun.SuggestedInsertionIds = []string{"pending"}
	if err := validateDocsSyncTab(tab, "one"); err == nil {
		t.Fatal("removed pending suggestion")
	}
}

func TestDocsSyncAnchorLinks(t *testing.T) {
	const url = "https://docs.google.com/document/d/test-doc/edit?tab=t.one#heading=h.target"
	if !syncInternalAnchor(url, "test-doc") || syncInternalAnchor(url, "different") {
		t.Fatal("wrong internal link scope")
	}
	source := syncTestTab("other", "other", "link")
	source.DocumentTab.Body.Content[0].Paragraph.Elements[0].TextRun.TextStyle = &docs.TextStyle{Link: &docs.Link{Bookmark: &docs.BookmarkLink{TabId: "t", Id: "bookmark"}}}
	tab := syncTestTab("t", "name", "original")
	if _, err := planDocsSync(&docs.Document{Tabs: []*docs.Tab{source, tab}}, []docsSyncInput{{Tab: "t"}}, []string{"new"}, docsSyncState{}, false, true); err == nil {
		t.Fatal("discarded bookmark target")
	}
}

func TestDocsSyncRefusesPendingListChanges(t *testing.T) {
	tab := syncTestTab("one", "Name", "suggested changes")
	tab.DocumentTab.Body.Content[0].Paragraph.Bullet = &docs.Bullet{ListId: "list"}
	tab.DocumentTab.Lists = map[string]docs.List{"list": {SuggestedListPropertiesChanges: map[string]docs.SuggestedListProperties{"pending": {}}}}
	if err := validateDocsSyncTab(tab, "one"); err == nil {
		t.Fatal("discarded list suggestions")
	}
}

func TestDocsSyncNeverCreatesFromMissingID(t *testing.T) {
	doc := &docs.Document{Tabs: []*docs.Tab{syncTestTab("other", "t.missing", "original")}}
	for _, d := range []*docs.Document{doc, {}} {
		if _, err := planDocsSync(d, []docsSyncInput{{Tab: "t.missing"}}, []string{"new"}, docsSyncState{}, true, true); err == nil {
			t.Fatal("missing ID treated as title")
		}
	}
	actions, err := planDocsSync(doc, []docsSyncInput{{Title: "Release notes"}}, []string{"notes"}, docsSyncState{}, true, false)
	if err != nil || actions[0].Action != "create" {
		t.Fatal("explicit title did not create")
	}
}

func TestDocsSyncResetsFormattingBeforeRender(t *testing.T) {
	requests, err := docsSyncRequests(docsSyncAction{TabID: "t", content: "# Heading\n\nBody"}, 30)
	if err != nil {
		t.Fatal(err)
	}
	for i, r := range requests {
		if r.InsertText == nil {
			continue
		}
		p := requests[i-1].UpdateParagraphStyle
		text := requests[i+1].UpdateTextStyle
		if p == nil || p.Range.TabId != "t" || !strings.Contains(p.Fields, "alignment,direction") || p.ParagraphStyle.NamedStyleType != docsNamedStyleNormalText || text == nil || text.Range.TabId != "t" || text.Range.EndIndex != 1+utf16Len(r.InsertText.Text) {
			t.Fatal("missing formatting reset")
		}
		return
	}
	t.Fatal("no Markdown insertion")
}

func TestDocsSyncRequiresLocalFile(t *testing.T) {
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "outside.md")
	if err := os.WriteFile(outside, []byte("synthetic"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(dir, "manifest.json")
	names := []string{outside, "../outside.md", "."}
	if os.Symlink(outside, filepath.Join(dir, "link.md")) == nil {
		names = append(names, "link.md")
	}
	for _, file := range names {
		data, err := json.Marshal(map[string]any{"tabs": []docsSyncInput{{File: file, Tab: "id"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(manifest, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err = readDocsSyncManifest(manifest); err == nil {
			t.Fatal("accepted external or non-regular source")
		}
	}
}
