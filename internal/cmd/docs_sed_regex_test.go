package cmd

import (
	"context"
	"io"
	"slices"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/openclaw/gogcli/internal/docssed"
)

func TestDocsSedCmd_RegexMatching(t *testing.T) {
	tests := []struct {
		name  string
		expr  string
		input string
		want  string
		wantN int
	}{
		{
			name:  "UTF-16 offsets",
			expr:  "s/a/long/g",
			input: "🌍a🌍a",
			want:  "🌍long🌍long",
			wantN: 2,
		},
		{
			name:  "simple global replace",
			expr:  "s/foo/bar/g",
			input: "foo foo foo", //nolint:dupword
			want:  "bar bar bar", //nolint:dupword
			wantN: 3,
		},
		{
			name:  "first match only",
			expr:  "s/foo/bar/",
			input: "foo foo foo", //nolint:dupword
			want:  "bar foo foo", //nolint:dupword
			wantN: 1,
		},
		{
			name:  "digit replacement",
			expr:  `s/\d+/NUM/g`,
			input: "item1 item2 item3",
			want:  "itemNUM itemNUM itemNUM", //nolint:dupword
			wantN: 3,
		},
		{
			name:  "capture group",
			expr:  `s/(\w+)@(\w+)/\2:\1/g`,
			input: "user@host",
			want:  "host:user",
			wantN: 1,
		},
		{
			name:  "word boundary",
			expr:  `s/\bcat\b/dog/g`,
			input: "cat catalog bobcat cat",
			want:  "dog catalog bobcat dog",
			wantN: 2,
		},
		{
			name:  "whole match backreference ampersand",
			expr:  `s/foo/&/`,
			input: "foo",
			want:  "foo",
			wantN: 1,
		},
		{
			name:  "email obfuscation",
			expr:  `s/(\w+)@(\w+)\.(\w+)/\1[at]\2[dot]\3/g`,
			input: "Contact: john@example.com or jane@test.org",
			want:  "Contact: john[at]example[dot]com or jane[at]test[dot]org",
			wantN: 2,
		},
		{
			name:  "date format conversion",
			expr:  `s#(\d{4})-(\d{2})-(\d{2})#\2/\3/\1#g`,
			input: "Date: 2026-02-07",
			want:  "Date: 02/07/2026",
			wantN: 1,
		},
		{
			name:  "remove html tags",
			expr:  `s/<[^>]+>//g`,
			input: "<p>Hello <b>world</b></p>",
			want:  "Hello world",
			wantN: 4,
		},
		{
			name:  "camelCase to snake_case",
			expr:  `s/([a-z])([A-Z])/\1_\2/g`,
			input: "getUserName",
			want:  "get_User_Name",
			wantN: 2,
		},
		{
			name:  "trim whitespace",
			expr:  `s/^\s+|\s+$//g`,
			input: "  hello world  ",
			want:  "hello world",
			wantN: 2,
		},
		{
			name:  "collapse whitespace",
			expr:  `s/\s+/ /g`,
			input: "hello    world\t\tfoo",
			want:  "hello world foo",
			wantN: 2,
		},
		{
			name:  "quote words",
			expr:  `s/\b(\w+)\b/"\1"/g`,
			input: "hello world",
			want:  `"hello" "world"`,
			wantN: 2,
		},
		{
			name:  "version bump",
			expr:  `s/v(\d+)\.(\d+)\.(\d+)/v\1.\2.999/`,
			input: "Current: v1.2.3",
			want:  "Current: v1.2.999",
			wantN: 1,
		},
		{
			name:  "no match",
			expr:  `s/xyz/abc/g`,
			input: "hello world",
			want:  "hello world",
			wantN: 0,
		},
		{
			name:  "overlapping matches",
			expr:  `s/aa/a/g`,
			input: "aaaa",
			want:  "aa",
			wantN: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, err := docssed.ParseSubstitution(tt.expr)
			if err != nil {
				t.Fatal(err)
			}
			segment := docssed.DocumentSegment{TextRuns: []docssed.DocumentTextRun{{Text: tt.input}}}
			matches, err := docssed.PlanMatches(segment, expr)
			if err != nil {
				t.Fatal(err)
			}
			if len(matches) != tt.wantN {
				t.Fatalf("got %d matches, want %d", len(matches), tt.wantN)
			}
			// Docs offsets are in UTF-16 units. Apply from right to left so earlier offsets stay valid.
			result := utf16.Encode([]rune(tt.input))
			for _, match := range slices.Backward(matches) {
				replacement := utf16.Encode([]rune(match.Replacement.ExpandedText))
				result = slices.Replace(result, int(match.StartIndex), int(match.EndIndex), replacement...)
			}
			if got := string(utf16.Decode(result)); got != tt.want {
				t.Errorf("result = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestParseFullExpr_BackrefsSkipBraceFormatting(t *testing.T) {
	testCases := []struct {
		name string
		expr string
		want string
	}{
		{name: "whole match ampersand", expr: `s/foo/&/`, want: "${0}"},
		{name: "capture backref", expr: `s/(foo)/\1/`, want: "${1}"},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			expr, err := parseFullExpr(tc.expr)
			if err != nil {
				t.Fatalf("parseFullExpr: %v", err)
			}
			if expr.replacement != tc.want {
				t.Fatalf("replacement = %q, want %q", expr.replacement, tc.want)
			}
			if expr.brace != nil || len(expr.braceSpans) != 0 {
				t.Fatalf("backreference parsed as brace formatting: %#v %#v", expr.brace, expr.braceSpans)
			}
			if canUseNativeReplace(expr.replacement) {
				t.Fatalf("backreference replacement should use manual path")
			}
		})
	}
}

func TestDocsEditValidation(t *testing.T) {
	for _, tc := range []struct {
		name string
		run  func(context.Context, *RootFlags) error
	}{
		{"empty edit document", (&DocsEditCmd{DocID: "   ", Find: "foo", ReplaceStr: "bar"}).Run},
		{"empty find", (&DocsEditCmd{DocID: "doc123", ReplaceStr: "bar"}).Run},
		{"empty sed document", (&DocsSedCmd{DocID: "   ", Expression: "s/foo/bar/"}).Run},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := newCmdRuntimeOutputContext(t, io.Discard, io.Discard)
			err := tc.run(ctx, &RootFlags{Account: "test@example.com"})
			if ExitCode(err) != 2 || !strings.Contains(err.Error(), "empty") {
				t.Fatalf("expected empty field usage error, got %v", err)
			}
		})
	}
}

func TestDocsSedCmd_InvalidExpression(t *testing.T) {
	tests := []struct {
		name string
		expr string
	}{
		{"not starting with s", "x/foo/bar/"},
		{"too short", "s/"},
		{"missing replacement", "s/foo"},
		{"empty", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := docssed.ParseSubstitution(tt.expr)
			if err == nil {
				t.Errorf("expected error for expr %q", tt.expr)
			}
		})
	}
}

func TestDocsSedCmd_ParseErrorsAreUsage(t *testing.T) {
	tests := []struct {
		name string
		expr string
	}{
		{"not starting with command", "x/foo/bar/"},
		{"missing replacement", "s/foo"},
		{"address without command", "5"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := newDocsCmdContext(t)
			err := (&DocsSedCmd{DocID: "doc1", Expression: tt.expr}).Run(ctx, &RootFlags{DryRun: true})
			if err == nil {
				t.Fatalf("expected parse error")
			}
			if got := ExitCode(err); got != 2 {
				t.Fatalf("ExitCode = %d, want 2 (err=%v)", got, err)
			}
			if !strings.Contains(err.Error(), "expression 1") {
				t.Fatalf("error should identify expression index, got %v", err)
			}
		})
	}
}

func TestDocsSedCmd_InvalidRegex(t *testing.T) {
	expr := mustParseSedCommand(t, "s/[unclosed/replacement/")
	if _, err := expr.compilePattern(); err == nil {
		t.Error("expected regex compile error for unclosed bracket")
	}
}
