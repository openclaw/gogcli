package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/docs/v1"

	"github.com/openclaw/gogcli/internal/ui"
)

func mustParseSedCommand(t *testing.T, input string) sedExpr {
	t.Helper()
	expr, err := parseFullExpr(input)
	if err != nil {
		t.Fatalf("parse %q: %v", input, err)
	}
	return expr
}

func newSedTestServer(t *testing.T, doc *docs.Document) (*docs.Service, func()) {
	t.Helper()
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method {
		case http.MethodGet:
			_ = json.NewEncoder(w).Encode(doc)
		case http.MethodPost:
			var req docs.BatchUpdateDocumentRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode batch update: %v", err)
				http.Error(w, "invalid batch", http.StatusBadRequest)
				return
			}
			resp := &docs.BatchUpdateDocumentResponse{DocumentId: doc.DocumentId}
			for _, op := range req.Requests {
				reply := &docs.Response{}
				if op.ReplaceAllText != nil {
					reply.ReplaceAllText = &docs.ReplaceAllTextResponse{OccurrencesChanged: 1}
				}
				resp.Replies = append(resp.Replies, reply)
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			http.NotFound(w, r)
		}
	})
	return newGoogleTestService(t, handler, docs.NewService)
}

func sedTestUI() *ui.UI {
	u, _ := ui.New(ui.Options{Stdout: io.Discard, Stderr: io.Discard, Color: "never"})
	return u
}

func mockDocsContext(t *testing.T, svc *docs.Service) context.Context {
	t.Helper()
	return withDocsTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
}

func TestRunDeleteCommand(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{SectionBreak: &docs.SectionBreak{}, StartIndex: 0, EndIndex: 1},
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "keep this\n"}},
				},
			}, StartIndex: 1, EndIndex: 11},
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "delete me\n"}},
				},
			}, StartIndex: 11, EndIndex: 22},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr, err := parseFullExpr("d/delete/")
	require.NoError(t, err)

	err = cmd.runDeleteCommand(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunDeleteCommand_NoMatch(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "some text\n"}},
				},
			}, StartIndex: 1, EndIndex: 11},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr := mustParseSedCommand(t, "d/nonexistent/")
	err := cmd.runDeleteCommand(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunInsertAroundMatch(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "target line\n"}},
				},
			}, StartIndex: 1, EndIndex: 13},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()

	expr := mustParseSedCommand(t, "a/target/new text/")
	err := cmd.runSingle(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)

	expr = mustParseSedCommand(t, "i/target/before text/")
	err = cmd.runSingle(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunInsertAroundMatch_NoMatch(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "text\n"}},
				},
			}, StartIndex: 1, EndIndex: 6},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr := mustParseSedCommand(t, "a/nope/text/")
	err := cmd.runSingle(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err) // no matches, but not an error
}

func TestRunTransliterate(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "hello\n"}},
				},
			}, StartIndex: 1, EndIndex: 7},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr := mustParseSedCommand(t, "y/helo/HELO/")
	err := cmd.runTransliterate(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunSingle_DeleteCommand(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "target\n"}},
				},
			}, StartIndex: 1, EndIndex: 8},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr := mustParseSedCommand(t, "d/target/")
	err := cmd.runSingle(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunSingle_NativeReplace(t *testing.T) {
	doc := &docs.Document{DocumentId: "test-doc"}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr := sedExpr{pattern: "foo", replacement: "bar", global: true}
	err := cmd.runSingle(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunSingle_Manual(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "hello world\n"}, StartIndex: 1, EndIndex: 13},
				},
			}, StartIndex: 1, EndIndex: 13},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()
	expr := sedExpr{pattern: "hello", replacement: "**goodbye**"}
	err := cmd.runSingle(ctx, u, "", "test-doc", expr)
	assert.NoError(t, err)
}

func TestRunBatch_Mixed(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "hello world\n"}, StartIndex: 1, EndIndex: 13},
				},
			}, StartIndex: 1, EndIndex: 13},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()

	exprs := []sedExpr{
		{pattern: "foo", replacement: "bar", global: true}, // native
		{pattern: "baz", replacement: "qux", global: true}, // native (batched)
	}
	err := cmd.runBatch(ctx, u, "", "test-doc", exprs)
	assert.NoError(t, err)
}

func TestRunBatch_WithDelete(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "target\n"}},
				},
			}, StartIndex: 1, EndIndex: 8},
		}},
	}
	svc, cleanup := newSedTestServer(t, doc)
	defer cleanup()
	ctx := mockDocsContext(t, svc)

	cmd := &DocsSedCmd{}
	u := sedTestUI()

	exprs := []sedExpr{
		{command: 'd', pattern: "target"},
		{pattern: "foo", replacement: "bar", global: true},
	}
	err := cmd.runBatch(ctx, u, "", "test-doc", exprs)
	assert.NoError(t, err)
}
