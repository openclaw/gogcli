package cmd

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/api/docs/v1"
)

func TestBraceTableToSedExpr_Defaults(t *testing.T) {
	ref := &braceTableRef{
		TableIndex: 1,
		Row:        1,
		Col:        1,
	}
	expr := &sedExpr{replacement: "test"}
	braceTableToSedExpr(ref, expr)
	assert.NotNil(t, expr.cellRef)
	assert.Equal(t, 1, expr.cellRef.row)
}

func TestBraceTableToSedExpr_Nil(t *testing.T) {
	expr := &sedExpr{}
	braceTableToSedExpr(nil, expr)
	assert.Nil(t, expr.cellRef)
}

func TestBraceTableToSedExpr_BareTableRef(t *testing.T) {
	ref := &braceTableRef{TableIndex: 2}
	expr := &sedExpr{}
	braceTableToSedExpr(ref, expr)
	assert.Equal(t, 2, expr.tableRef)
}

func TestBraceTableToSedExpr_AllTables(t *testing.T) {
	ref := &braceTableRef{TableIndex: 0}
	expr := &sedExpr{}
	braceTableToSedExpr(ref, expr)
	assert.Equal(t, math.MinInt32, expr.tableRef)
}

func TestBraceTableToSedExpr_RowOp(t *testing.T) {
	ref := &braceTableRef{TableIndex: 1, RowOp: "+2"}
	expr := &sedExpr{}
	braceTableToSedExpr(ref, expr)
	assert.NotNil(t, expr.cellRef)
}

func TestBraceTableToSedExpr_ColOp(t *testing.T) {
	ref := &braceTableRef{TableIndex: 1, ColOp: "-1"}
	expr := &sedExpr{}
	braceTableToSedExpr(ref, expr)
	assert.NotNil(t, expr.cellRef)
}

func TestBraceTableToSedExpr_Create(t *testing.T) {
	ref := &braceTableRef{TableIndex: 1, IsCreate: true}
	expr := &sedExpr{}
	braceTableToSedExpr(ref, expr)
	assert.Nil(t, expr.cellRef)
	assert.Zero(t, expr.tableRef)
}

func TestParseBraceExprRejectsInvalidShorthand(t *testing.T) {
	for _, input := range []string{"h1", "checkbox", "comment=review this"} {
		_, err := parseBraceExpr(input)
		assert.Error(t, err, input)
	}
}

func TestParseSedExpr_IFlag(t *testing.T) {
	expr, err := parseFullExpr("s/Hello/world/i")
	require.NoError(t, err)
	// i flag is applied to the pattern via (?i) prefix
	assert.Contains(t, expr.pattern, "(?i)")
}

func TestParseSedExpr_GIFlags(t *testing.T) {
	expr, err := parseFullExpr("s/Hello/world/gi")
	require.NoError(t, err)
	assert.True(t, expr.global)
	assert.Contains(t, expr.pattern, "(?i)")
}

func TestParseSedExpr_EscapedNewline(t *testing.T) {
	expr, err := parseFullExpr(`s/foo/bar\nbaz/`)
	require.NoError(t, err)
	assert.Contains(t, expr.replacement, `\n`)
}

func TestParseSedExpr_HashDelimiter(t *testing.T) {
	expr, err := parseFullExpr("s#/path#/newpath#g")
	require.NoError(t, err)
	assert.Equal(t, "/path", expr.pattern)
	assert.Equal(t, "/newpath", expr.replacement)
}

func TestSedIntegration_DryRun(t *testing.T) {
	doc := buildDoc(para(plain("hello world")))

	srv := mockDocsServerAdvanced(t, doc, nil)
	defer srv.Close()

	cmd := &DocsSedCmd{
		DocID:      "test-doc-id",
		Expression: "s/hello/world/",
	}
	flags := &RootFlags{Account: "test@example.com", DryRun: true}
	err := cmd.Run(newSedIntegrationContext(t, srv), flags)
	assert.NoError(t, err)
}

func TestRunManualInner_Footnote(t *testing.T) {
	doc := &docs.Document{
		DocumentId: "test-doc",
		Body: &docs.Body{Content: []*docs.StructuralElement{
			{Paragraph: &docs.Paragraph{
				Elements: []*docs.ParagraphElement{
					{TextRun: &docs.TextRun{Content: "text with note\n"}, StartIndex: 1, EndIndex: 16},
				},
			}, StartIndex: 1, EndIndex: 16},
		}},
	}

	svc, cleanup := newGoogleTestService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			_ = json.NewEncoder(w).Encode(doc)
			return
		}
		if r.Method == http.MethodPost {
			var req docs.BatchUpdateDocumentRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode batchUpdate: %v", err)
				http.Error(w, "invalid JSON", http.StatusBadRequest)
				return
			}
			resp := &docs.BatchUpdateDocumentResponse{DocumentId: doc.DocumentId}
			for _, rr := range req.Requests {
				reply := &docs.Response{}
				if rr.CreateFootnote != nil {
					reply.CreateFootnote = &docs.CreateFootnoteResponse{FootnoteId: "fn1"}
				}
				resp.Replies = append(resp.Replies, reply)
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.NotFound(w, r)
	}), docs.NewService)
	defer cleanup()

	cmd := &DocsSedCmd{}
	expr := sedExpr{pattern: "note", replacement: "[^footnote text]"}
	count, _, err := cmd.runManualInner(context.Background(), svc, "test-doc", expr)
	assert.NoError(t, err)
	assert.Equal(t, 1, count)
}

func TestRunManualInnerFormatting(t *testing.T) {
	for _, tt := range []struct {
		name, text, pattern, replacement, brace string
	}{
		{"horizontal rule", "DIVIDER", "DIVIDER", "---", ""},
		{"bold", "hello world", "hello", "hello", "b"},
		{"heading", "Title", "Title", "Title", "h=1"},
		{"columns", "item", "item", "item", "cols=2"},
		{"page break", "content", "content", "content", "+=p"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			doc := buildDoc(para(plain(tt.text)))
			svc, cleanup := newSedTestServer(t, doc)
			defer cleanup()

			expr := sedExpr{pattern: tt.pattern, replacement: tt.replacement}
			if tt.brace != "" {
				brace, err := parseBraceExpr(tt.brace)
				require.NoError(t, err)
				expr.brace = brace
			}
			cmd := &DocsSedCmd{}
			count, _, err := cmd.runManualInner(t.Context(), svc, doc.DocumentId, expr)
			require.NoError(t, err)
			assert.Equal(t, 1, count)
		})
	}
}
