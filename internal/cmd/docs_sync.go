package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/api/docs/v1"

	"github.com/openclaw/gogcli/internal/docsmarkdown"
	"github.com/openclaw/gogcli/internal/filelock"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type DocsSyncCmd struct {
	DocID           string `arg:"" name:"docId" help:"Existing Google Doc ID or URL"`
	Manifest        string `name:"manifest" required:"" help:"JSON tabs with a relative file and either tab (ID) or title" type:"path"`
	State           string `name:"state" help:"Sync state path (default: manifest path plus .state.json)" type:"path"`
	Apply           bool   `name:"apply" help:"Recheck the manifest and write managed tabs; default only previews"`
	CreateTabs      bool   `name:"create-tabs" help:"Create missing tabs by title; never rename or delete tabs"`
	OverwriteRemote bool   `name:"overwrite-remote" help:"Explicitly replace managed tabs edited since the previous successful sync"`
}

type docsSyncInput struct {
	File  string `json:"file"`
	Tab   string `json:"tab"`
	Title string `json:"title"`
}
type docsSyncEntry struct {
	Selectors  []string `json:"selectors"`
	SourceHash string   `json:"sourceHash"`
	RemoteHash string   `json:"remoteHash"`
}
type docsSyncState struct {
	DocumentID string                   `json:"documentId"`
	Account    string                   `json:"account"`
	Client     string                   `json:"client"`
	Entries    map[string]docsSyncEntry `json:"entries"`
}
type docsSyncAction struct {
	File       string `json:"file"`
	Tab        string `json:"tab"`
	TabID      string `json:"tabId,omitempty"`
	Action     string `json:"action"`
	byTitle    bool
	docID      string
	content    string
	sourceHash string
	remoteHash string
}

func (c *DocsSyncCmd) Run(ctx context.Context, flags *RootFlags) error {
	id := normalizeGoogleID(strings.TrimSpace(c.DocID))
	if id == "" {
		return usage("empty docId")
	}
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	if hasDirectAccessToken(flags) || isADCAuthMode(flags) || account == accessTokenPlaceholderAccount || account == adcPlaceholderAccount {
		return usage("docs sync requires a stored account and client for the local baseline")
	}
	client, err := resolveClientForEmail(ctx, account, flags)
	if err != nil {
		return err
	}
	statePath := c.State
	if statePath == "" {
		statePath = c.Manifest + ".state.json"
	}
	apply := c.Apply && (flags == nil || !flags.DryRun)
	run := func() error {
		inputs, contents, err := readDocsSyncManifest(c.Manifest)
		if err != nil {
			return err
		}
		state, err := readDocsSyncState(statePath, id, account, client)
		if err != nil {
			return err
		}
		svc, err := requireDocsService(ctx, flags)
		if err != nil {
			return err
		}
		doc, err := svc.Documents.Get(id).IncludeTabsContent(true).SuggestionsViewMode("SUGGESTIONS_INLINE").Context(ctx).Do()
		if err != nil {
			return err
		}
		actions, err := planDocsSync(doc, inputs, contents, state, c.CreateTabs, c.OverwriteRemote)
		if err != nil {
			return err
		}
		if apply {
			if applyErr := applyDocsSync(ctx, flags, svc, id, statePath, state, doc, actions); applyErr != nil {
				return applyErr
			}
		}
		if outfmt.IsJSON(ctx) {
			return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"documentId": id, "applied": apply, "actions": actions, "state": statePath})
		}
		for _, action := range actions {
			ui.FromContext(ctx).Out().Linef("%s\t%s\t%s\t%s", action.Action, action.File, action.Tab, action.TabID)
		}
		return nil
	}
	if !apply {
		return run()
	}
	return filelock.Shared(statePath+".lock", 2*time.Second).WithExclusive(run)
}

func applyDocsSync(ctx context.Context, flags *RootFlags, svc *docs.Service, id, statePath string, state docsSyncState, doc *docs.Document, actions []docsSyncAction) error {
	if doc.RevisionId == "" {
		return fmt.Errorf("missing document revision; cannot safely sync")
	}
	for _, action := range actions {
		if action.Action != "create" && action.byTitle {
			if !slices.Contains(state.Entries[action.TabID].Selectors, action.Tab) {
				return usagef("unbound title %q, use persistent ID %s in the manifest", action.Tab, action.TabID)
			}
		}
	}
	if err := checkDocsSyncStatePath(statePath); err != nil {
		return err
	}
	for i := range actions {
		action := &actions[i]
		if action.Action == "skip" {
			continue
		}
		createdRevision := ""
		if action.Action == "create" {
			resp, createErr := svc.Documents.BatchUpdate(id, &docs.BatchUpdateDocumentRequest{WriteControl: &docs.WriteControl{RequiredRevisionId: doc.RevisionId}, Requests: []*docs.Request{{AddDocumentTab: &docs.AddDocumentTabRequest{TabProperties: &docs.TabProperties{Title: action.Tab}}}}}).Context(ctx).Do()
			if createErr != nil {
				return fmt.Errorf("create tab %q (earlier actions may have completed): %w", action.Tab, createErr)
			}
			if len(resp.Replies) == 0 || resp.Replies[0].AddDocumentTab == nil || resp.Replies[0].AddDocumentTab.TabProperties == nil {
				return fmt.Errorf("tab creation response lacks ID; inspect the document before retrying")
			}
			createdRevision = docsBatchResponseRevisionID(resp)
			action.TabID = resp.Replies[0].AddDocumentTab.TabProperties.TabId
			if action.TabID == "" {
				return fmt.Errorf("created tab has no ID; inspect it before retrying")
			}
		}
		latest, readErr := svc.Documents.Get(id).IncludeTabsContent(true).SuggestionsViewMode("SUGGESTIONS_INLINE").Context(ctx).Do()
		if readErr != nil {
			return readErr
		}
		tab, tabErr := syncTabByID(latest, action.TabID)
		if tabErr != nil || latest.RevisionId == "" || (action.Action != "create" && (latest.RevisionId != doc.RevisionId || hashDocsSyncTab(tab) != action.remoteHash)) {
			return fmt.Errorf("managed tab %q changed during planning; stopped before replacing it", action.Tab)
		}
		if action.Action == "create" && (createdRevision != latest.RevisionId || tab.TabProperties.Title != action.Tab || strings.TrimSpace(docsPlainText(&docs.Document{Body: tab.DocumentTab.Body}, 0)) != "") {
			return fmt.Errorf("new tab %q changed before writing; inspect it before retrying", action.Tab)
		}
		entry, known := state.Entries[action.TabID]
		if !known {
			entry = docsSyncEntry{SourceHash: "pending", RemoteHash: hashDocsSyncTab(tab), Selectors: []string{action.TabID}}
			title := tab.TabProperties.Title
			if title != "" && title != action.TabID {
				entry.Selectors = append(entry.Selectors, title)
			}
			state.Entries[action.TabID] = entry
			if saveErr := saveDocsSyncState(statePath, state); saveErr != nil {
				return fmt.Errorf("record managed tab before writing: %w", saveErr)
			}
		}
		written, writeErr := writeDocsSyncTab(ctx, flags, svc, id, action, tab, latest.RevisionId)
		if writeErr != nil {
			return fmt.Errorf("sync tab %q (earlier writes may have completed): %w", action.Tab, writeErr)
		}
		updated, readErr := svc.Documents.Get(id).IncludeTabsContent(true).SuggestionsViewMode("SUGGESTIONS_INLINE").Context(ctx).Do()
		if readErr != nil {
			return fmt.Errorf("tab written but state readback failed: %w", readErr)
		}
		if written == "" || updated.RevisionId != written {
			return fmt.Errorf("tab %q written but document revision changed or missing on readback; inspect the tab before retrying", action.Tab)
		}
		doc = updated
		tab, tabErr = syncTabByID(updated, action.TabID)
		if tabErr != nil {
			return tabErr
		}
		state.Entries[action.TabID] = docsSyncEntry{Selectors: entry.Selectors, SourceHash: action.sourceHash, RemoteHash: hashDocsSyncTab(tab)}
		if err := saveDocsSyncState(statePath, state); err != nil {
			return fmt.Errorf("tab written but saving sync state failed: %w", err)
		}
	}
	return nil
}

func readDocsSyncManifest(name string) ([]docsSyncInput, []string, error) {
	b, err := os.ReadFile(name) // #nosec G304 -- The manifest path is explicitly selected by the CLI caller.
	if err != nil {
		return nil, nil, err
	}
	var manifest struct {
		Tabs []docsSyncInput `json:"tabs"`
	}
	if err := json.Unmarshal(b, &manifest); err != nil {
		return nil, nil, usagef("invalid manifest: %v", err)
	}
	if len(manifest.Tabs) == 0 {
		return nil, nil, usage("manifest has no tabs")
	}
	root, openErr := os.OpenRoot(filepath.Dir(name))
	if openErr != nil {
		return nil, nil, openErr
	}
	defer root.Close()
	contents := make([]string, len(manifest.Tabs))
	for i, input := range manifest.Tabs {
		if strings.TrimSpace(input.File) == "" || (input.Tab == "") == (input.Title == "") || strings.TrimSpace(input.Tab+input.Title) == "" {
			return nil, nil, usage("each manifest tab requires file and exactly one of tab (ID) or title")
		}
		if !filepath.IsLocal(input.File) {
			return nil, nil, usage("use a relative source path inside the manifest directory")
		}
		info, statErr := root.Stat(input.File)
		if statErr != nil {
			return nil, nil, statErr
		}
		if !info.Mode().IsRegular() {
			return nil, nil, usage("source must be a regular Markdown file")
		}
		content, readErr := root.ReadFile(input.File)
		if readErr != nil {
			return nil, nil, readErr
		}
		if !utf8.Valid(content) {
			return nil, nil, usagef("invalid UTF-8 in %s", input.File)
		}
		if strings.TrimSpace(string(content)) == "" {
			return nil, nil, usagef("empty Markdown file %s", input.File)
		}
		contents[i] = string(content)
	}
	return manifest.Tabs, contents, nil
}

func readDocsSyncState(path, id, account, client string) (docsSyncState, error) {
	var state docsSyncState
	b, err := os.ReadFile(path) // #nosec G304 -- The state path is an explicitly selected local file.
	if errors.Is(err, os.ErrNotExist) {
		return docsSyncState{DocumentID: id, Account: account, Client: client, Entries: map[string]docsSyncEntry{}}, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal(b, &state); err != nil {
		return state, fmt.Errorf("invalid sync state: %w", err)
	}
	if state.DocumentID != id || state.Account != account || state.Client != client || state.Entries == nil {
		return state, fmt.Errorf("sync state belongs to a different document, account, or client")
	}
	for tab, entry := range state.Entries {
		if tab == "" || len(entry.Selectors) == 0 || entry.SourceHash == "" || entry.RemoteHash == "" {
			return state, fmt.Errorf("invalid sync state: incomplete baseline for tab %q", tab)
		}
	}
	return state, nil
}

func syncTabByID(doc *docs.Document, id string) (*docs.Tab, error) {
	for _, tab := range flattenTabs(doc.Tabs) {
		if id != "" && tab.TabProperties != nil && tab.TabProperties.TabId == id && tab.DocumentTab != nil {
			return tab, nil
		}
	}
	return nil, fmt.Errorf("managed tab ID %q is missing", id)
}

func planDocsSync(doc *docs.Document, inputs []docsSyncInput, contents []string, state docsSyncState, create, overwrite bool) ([]docsSyncAction, error) {
	actions := make([]docsSyncAction, 0, len(inputs))
	seen := map[string]bool{}
	tabs := flattenTabs(doc.Tabs)
	referenced := map[string]bool{}
	for _, tab := range tabs {
		if tab.TabProperties == nil || tab.DocumentTab == nil {
			continue
		}
		for _, paragraph := range enumerateDocsParagraphs(&docs.Document{Body: tab.DocumentTab.Body}) {
			for _, run := range paragraph.Runs {
				if link := run.Link; link != nil && (link.HeadingID != "" || link.BookmarkID != "") && link.TabID != "" && link.TabID != tab.TabProperties.TabId {
					referenced[link.TabID] = true
				}
			}
		}
	}
	for i, input := range inputs {
		byTitle := input.Title != ""
		if byTitle {
			input.Tab = input.Title
		}
		action := docsSyncAction{byTitle: byTitle, docID: doc.DocumentId, File: input.File, Tab: input.Tab, Action: "create", content: contents[i], sourceHash: hashDocsSyncBytes([]byte(contents[i]))}
		var matches []*docs.Tab
		for _, tab := range tabs {
			props := tab.TabProperties
			if props != nil && (byTitle && props.Title == input.Tab || !byTitle && props.TabId == input.Tab) {
				matches = append(matches, tab)
			}
		}
		if len(matches) > 1 {
			return nil, fmt.Errorf("ambiguous tab title %q; use its ID", input.Tab)
		}
		for tabID, entry := range state.Entries {
			if (input.Tab == tabID || slices.Contains(entry.Selectors, input.Tab)) && (len(matches) != 1 || matches[0].TabProperties.TabId != tabID) {
				return nil, fmt.Errorf("managed selector %q no longer resolves to its bound tab ID %s; inspect the document and use the original ID in the manifest", input.Tab, tabID)
			}
		}
		identity := "title:" + input.Tab
		switch {
		case len(matches) == 1:
			tab := matches[0]
			action.TabID = tab.TabProperties.TabId
			if action.TabID == "" || tab.DocumentTab == nil {
				return nil, fmt.Errorf("missing managed tab ID or content")
			}
			action.remoteHash = hashDocsSyncTab(tab)
			action.Action = "update"
			identity = "id:" + action.TabID
			if previous, ok := state.Entries[action.TabID]; ok {
				if previous.RemoteHash != action.remoteHash && !overwrite {
					return nil, fmt.Errorf("tab %q was edited remotely; review it or explicitly use --overwrite-remote", input.Tab)
				}
				if previous.RemoteHash == action.remoteHash && previous.SourceHash == action.sourceHash {
					action.Action = "skip"
				}
			}
		case !byTitle:
			return nil, fmt.Errorf("missing tab ID %q; only title selectors support creation", input.Tab)
		case !create:
			return nil, fmt.Errorf("tab %q not found; add it first or use --create-tabs", input.Tab)
		}
		if action.Action == "update" && referenced[action.TabID] {
			return nil, usagef("tab %q has incoming heading or bookmark links from other tabs", action.Tab)
		}
		if seen[identity] {
			return nil, fmt.Errorf("multiple files target the same tab %q", input.Tab)
		}
		end := int64(2)
		if len(matches) == 1 {
			tab := matches[0]
			if err := validateDocsSyncTab(tab, action.Tab); err != nil {
				return nil, err
			}
			end = docsTabEndIndex(tab)
		}
		if _, err := docsSyncRequests(action, end); err != nil {
			return nil, err
		}
		seen[identity] = true
		actions = append(actions, action)
	}
	return actions, nil
}

func hashDocsSyncTab(tab *docs.Tab) string {
	if tab == nil {
		return ""
	}
	b, _ := json.Marshal(tab.DocumentTab)
	var content any
	_ = json.Unmarshal(b, &content)
	normalizeDocsSyncImages(content)
	b, _ = json.Marshal(content)
	if tab.DocumentTab != nil {
		var normalized docs.DocumentTab
		_ = json.Unmarshal(b, &normalized)
		b, _ = json.Marshal(&normalized)
	}
	return hashDocsSyncBytes(b)
}

func hashDocsSyncBytes(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

func checkDocsSyncStatePath(path string) error {
	info, statErr := os.Lstat(path)
	if statErr == nil && !info.Mode().IsRegular() {
		return fmt.Errorf("sync state must be a regular file")
	}
	if statErr != nil && !errors.Is(statErr, os.ErrNotExist) {
		return statErr
	}
	probe, err := os.CreateTemp(filepath.Dir(path), ".gog-sync-probe-*")
	if err != nil {
		return fmt.Errorf("cannot save sync state: %w", err)
	}
	return errors.Join(probe.Close(), os.Remove(probe.Name()))
}

func saveDocsSyncState(path string, state docsSyncState) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".gog-docs-sync-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	encodeErr := json.NewEncoder(f).Encode(state)
	if encodeErr == nil {
		encodeErr = f.Sync()
	}
	closeErr := f.Close()
	if encodeErr != nil {
		return encodeErr
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

func normalizeDocsSyncImages(value any) {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if key == "imageProperties" {
				if image, ok := child.(map[string]any); ok {
					delete(image, "contentUri")
				}
			}
			normalizeDocsSyncImages(child)
		}
	case []any:
		for _, child := range v {
			normalizeDocsSyncImages(child)
		}
	}
}

func docsSyncRequests(action docsSyncAction, end int64) ([]*docs.Request, error) {
	md := prepareMarkdown(action.content)
	elements := docsmarkdown.ParseMarkdown(md.cleaned)
	docsmarkdown.StripElementHeadingAnchors(elements)
	formatting, text, tables := docsmarkdown.MarkdownToDocsRequests(elements, 1, action.TabID)
	if strings.IndexFunc(text, func(r rune) bool { return r < 0x20 && r != '\n' && r != '\t' || r >= 0xe000 && r <= 0xf8ff }) >= 0 {
		return nil, usagef("cannot sync %s: text contains characters stripped by Google Docs", action.File)
	}
	for _, req := range formatting {
		if update := req.UpdateTextStyle; update != nil && update.TextStyle != nil && update.TextStyle.Link != nil && syncInternalAnchor(update.TextStyle.Link.Url, action.docID) {
			return nil, usagef("cannot sync internal heading or bookmark links in %s", action.File)
		}
	}
	if len(tables) > 0 || len(md.images) > 0 || strings.TrimSpace(text) == "" {
		return nil, usagef("cannot sync %s: expected nonempty Markdown without tables, images or internal heading links", action.File)
	}
	applyTabIDToFormattingRequests(formatting, action.TabID)
	requests := docsMarkdownClearRequests(end, action.TabID)
	requests = append(requests, &docs.Request{UpdateParagraphStyle: &docs.UpdateParagraphStyleRequest{
		Range:          &docs.Range{TabId: action.TabID, StartIndex: 1, EndIndex: 2},
		ParagraphStyle: &docs.ParagraphStyle{NamedStyleType: docsNamedStyleNormalText},
		Fields:         "namedStyleType,alignment,direction,lineSpacing,spacingMode,spaceAbove,spaceBelow,keepWithNext,keepLinesTogether,pageBreakBefore,borderTop,borderBottom,borderLeft,borderRight,borderBetween",
	}})
	reset := &docs.Request{UpdateTextStyle: &docs.UpdateTextStyleRequest{
		Range:     &docs.Range{TabId: action.TabID, StartIndex: 1, EndIndex: 1 + utf16Len(text)},
		TextStyle: &docs.TextStyle{},
		Fields:    "bold,italic,underline,strikethrough,baselineOffset,smallCaps,foregroundColor,backgroundColor,fontSize,weightedFontFamily,link",
	}}
	formatting = append([]*docs.Request{reset}, formatting...)
	requests = append(requests, docsMarkdownTextRequests(1, action.TabID, text, formatting)...)
	if len(requests) > docsBatchUpdateRequestCap {
		return nil, usagef("cannot sync %s in a single Docs batch", action.File)
	}
	return requests, nil
}

func writeDocsSyncTab(ctx context.Context, flags *RootFlags, svc *docs.Service, id string, action *docsSyncAction, tab *docs.Tab, revision string) (string, error) {
	requests, err := docsSyncRequests(*action, docsTabEndIndex(tab))
	if err != nil {
		return "", err
	}
	_, driveSvc, err := requireDriveService(ctx, flags)
	if err != nil {
		return "", err
	}
	orphans, resolved, err := findDocsWriteMarkdownOrphans(ctx, driveSvc, svc, id, prepareMarkdown(action.content), action.TabID, false)
	if err != nil {
		return "", err
	}
	if resolved != action.TabID {
		return "", fmt.Errorf("managed tab identity changed")
	}
	if err = writeDocsWriteOrphanResult(ctx, id, resolved, orphans); err != nil {
		return "", err
	}
	_, written, err := submitBatchedDocsRequestsWithRevision(ctx, svc, id, requests, &docs.WriteControl{RequiredRevisionId: revision})
	return written, err
}

func validateDocsSyncTab(tab *docs.Tab, name string) error {
	data, err := json.Marshal(tab.DocumentTab)
	if err != nil {
		return err
	}
	var content any
	if err = json.Unmarshal(data, &content); err != nil {
		return err
	}
	if docsSyncHasSuggestions(content) {
		return usagef("resolve pending suggestions in tab %q before syncing", name)
	}
	if len(tab.DocumentTab.NamedRanges) > 0 {
		return usagef("tab %q contains named ranges; choose a text tab", name)
	}
	if len(tab.DocumentTab.InlineObjects) > 0 || len(tab.DocumentTab.PositionedObjects) > 0 {
		return usagef("tab %q contains embedded objects; choose a text tab", name)
	}
	if tab.DocumentTab.Body == nil {
		return fmt.Errorf("missing managed tab body")
	}
	for i, element := range tab.DocumentTab.Body.Content {
		if element != nil && element.Paragraph != nil {
			for _, part := range element.Paragraph.Elements {
				if part != nil && part.TextRun == nil {
					return usagef("tab %q contains non-text content; choose a text tab", name)
				}
			}
		}
		if element != nil && (element.Table != nil || element.TableOfContents != nil) {
			return usagef("tab %q contains a table; choose a text tab", name)
		}
		if i > 0 && element != nil && element.SectionBreak != nil {
			return usagef("tab %q has section breaks; cannot preserve section layout", name)
		}
	}
	return nil
}

func syncInternalAnchor(raw, id string) bool {
	if strings.HasPrefix(raw, "#") {
		return true
	}
	u := parseMaybeURL(raw)
	return id != "" && u != nil && normalizeGoogleID(raw) == id && (strings.Contains(u.Fragment, "heading=") || strings.Contains(u.Fragment, "bookmark="))
}

func docsSyncHasSuggestions(value any) bool {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if strings.HasPrefix(key, "suggested") || docsSyncHasSuggestions(child) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if docsSyncHasSuggestions(child) {
				return true
			}
		}
	}
	return false
}
