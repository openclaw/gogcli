package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"testing"

	"google.golang.org/api/docs/v1"

	"github.com/openclaw/gogcli/internal/docssed"
)

func TestParseSedExpr_Basic(t *testing.T) {
	tests := []struct {
		name        string
		expr        string
		wantPattern string
		wantReplace string
		wantGlobal  bool
		wantErr     bool
	}{
		{
			name:        "simple replacement",
			expr:        "s/foo/bar/",
			wantPattern: "foo",
			wantReplace: "bar",
			wantGlobal:  false,
		},
		{
			name:        "global flag",
			expr:        "s/foo/bar/g",
			wantPattern: "foo",
			wantReplace: "bar",
			wantGlobal:  true,
		},
		{
			name:        "empty replacement",
			expr:        "s/foo//",
			wantPattern: "foo",
			wantReplace: "",
			wantGlobal:  false,
		},
		{
			name:        "regex pattern",
			expr:        `s/\d+/NUM/g`,
			wantPattern: `\d+`,
			wantReplace: "NUM",
			wantGlobal:  true,
		},
		{
			name:        "backreference conversion",
			expr:        `s/(foo)/\1bar/`,
			wantPattern: "(foo)",
			wantReplace: "${1}bar",
			wantGlobal:  false,
		},
		{
			name:        "alternate delimiter",
			expr:        "s#foo#bar#g",
			wantPattern: "foo",
			wantReplace: "bar",
			wantGlobal:  true,
		},
		{
			name:        "pipe delimiter",
			expr:        "s|path/to/file|new/path|",
			wantPattern: "path/to/file",
			wantReplace: "new/path",
			wantGlobal:  false,
		},
		{
			name:    "invalid - not starting with s",
			expr:    "x/foo/bar/",
			wantErr: true,
		},
		{
			name:    "invalid - too short",
			expr:    "s/",
			wantErr: true,
		},
		{
			name:    "invalid - missing replacement",
			expr:    "s/foo",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, err := docssed.ParseSubstitution(tt.expr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parse %q: %v, want error %t", tt.expr, err, tt.wantErr)
			}
			if err == nil && (expr.Pattern != tt.wantPattern || expr.Replacement != tt.wantReplace || expr.Global != tt.wantGlobal) {
				t.Errorf("parsed %q as %q -> %q (global %t), want %q -> %q (global %t)", tt.expr, expr.Pattern, expr.Replacement, expr.Global, tt.wantPattern, tt.wantReplace, tt.wantGlobal)
			}
		})
	}
}

func TestParseMarkdownReplacement(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantText    string
		wantFormats []string
	}{
		{
			name:        "plain text",
			input:       "hello world",
			wantText:    "hello world",
			wantFormats: nil,
		},
		{
			name:        "bold",
			input:       "**bold text**",
			wantText:    "bold text",
			wantFormats: []string{"bold"},
		},
		{
			name:        "italic",
			input:       "*italic text*",
			wantText:    "italic text",
			wantFormats: []string{"italic"},
		},
		{
			name:        "bold italic",
			input:       "***bold italic***",
			wantText:    "bold italic",
			wantFormats: []string{"bold", "italic"},
		},
		{
			name:        "strikethrough",
			input:       "~~crossed out~~",
			wantText:    "crossed out",
			wantFormats: []string{"strikethrough"},
		},
		{
			name:        "code",
			input:       "`inline code`",
			wantText:    "inline code",
			wantFormats: []string{"code"},
		},
		{
			name:        "heading 1",
			input:       "# Title",
			wantText:    "Title",
			wantFormats: []string{"heading1"},
		},
		{
			name:        "heading 2",
			input:       "## Subtitle",
			wantText:    "Subtitle",
			wantFormats: []string{"heading2"},
		},
		{
			name:        "heading 3",
			input:       "### Section",
			wantText:    "Section",
			wantFormats: []string{"heading3"},
		},
		{
			name:        "heading 6",
			input:       "###### Deep",
			wantText:    "Deep",
			wantFormats: []string{"heading6"},
		},
		{
			name:        "heading no space",
			input:       "##NoSpace",
			wantText:    "NoSpace",
			wantFormats: []string{"heading2"},
		},
		{
			name:        "bullet list dash",
			input:       "- list item",
			wantText:    "list item",
			wantFormats: []string{"bullet"},
		},
		{
			name:        "bullet list asterisk",
			input:       "* list item",
			wantText:    "list item",
			wantFormats: []string{"bullet"},
		},
		{
			name:        "numbered list",
			input:       "1. first item",
			wantText:    "first item",
			wantFormats: []string{"numbered"},
		},
		{
			name:        "newline escape",
			input:       "line1\\nline2",
			wantText:    "line1\nline2",
			wantFormats: nil,
		},
		{
			name:        "bullet with bold",
			input:       "- **bold item**",
			wantText:    "bold item",
			wantFormats: []string{"bullet", "bold"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			text, formats := parseMarkdownReplacement(tt.input)
			if text != tt.wantText {
				t.Errorf("text = %q, want %q", text, tt.wantText)
			}
			if !slices.Equal(formats, tt.wantFormats) {
				t.Errorf("formats = %v, want %v", formats, tt.wantFormats)
			}
		})
	}
}

func TestDocsEditCmd(t *testing.T) {
	for _, tc := range []struct {
		name                  string
		matchCase, jsonOutput bool
	}{
		{"case insensitive text", false, false},
		{"case sensitive JSON", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var batch docs.BatchUpdateDocumentRequest
			svc := newDocsServiceForTest(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/documents/test-doc:batchUpdate" {
					http.NotFound(w, r)
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
					t.Errorf("decode batch: %v", err)
					http.Error(w, "bad batch", http.StatusBadRequest)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = io.WriteString(w, `{"documentId":"test-doc","replies":[{"replaceAllText":{"occurrencesChanged":5}}]}`)
			})
			var out bytes.Buffer
			ctx := newCmdRuntimeOutputContext(t, &out, io.Discard)
			if tc.jsonOutput {
				ctx = newCmdRuntimeJSONOutputContext(t, &out, io.Discard)
			}
			args := []string{"test-doc", "hello", "hi"}
			if tc.matchCase {
				args = append(args, "--match-case")
			}
			if err := runKong(t, &DocsEditCmd{}, args, withDocsTestService(ctx, svc), &RootFlags{Account: "user@example.com"}); err != nil {
				t.Fatal(err)
			}
			if len(batch.Requests) != 1 || batch.Requests[0].ReplaceAllText == nil {
				t.Fatalf("unexpected edit requests: %+v", batch.Requests)
			}
			req := batch.Requests[0].ReplaceAllText
			if req.ContainsText == nil || req.ContainsText.Text != "hello" || req.ContainsText.MatchCase != tc.matchCase || req.ReplaceText != "hi" {
				t.Fatalf("unexpected replacement: %+v", req)
			}
			if tc.jsonOutput {
				var got struct {
					DocumentID, Find, Replace string
					Replacements              int
				}
				if err := json.Unmarshal(out.Bytes(), &got); err != nil {
					t.Fatal(err)
				}
				if got.DocumentID != "test-doc" || got.Find != "hello" || got.Replace != "hi" || got.Replacements != 5 {
					t.Fatalf("unexpected JSON: %s", &out)
				}
			} else if got := out.String(); got != "documentId\ttest-doc\nfind\thello\nreplace\thi\nreplacements\t5\n" {
				t.Fatalf("unexpected text output: %q", got)
			}
		})
	}
}
