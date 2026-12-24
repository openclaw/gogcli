package cmd

import (
	"slices"
	"testing"

	"github.com/openclaw/gogcli/internal/docssed"
)

func TestDocsSedCmd_FlagsVariations(t *testing.T) {
	tests := []struct {
		name       string
		expr       string
		wantGlobal bool
	}{
		{"no flags", "s/a/b/", false},
		{"g flag", "s/a/b/g", true},
		{"gi flags", "s/a/b/gi", true},
		{"ig flags", "s/a/b/ig", true},
		{"empty flags", "s/a/b//", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			expr, err := docssed.ParseSubstitution(tt.expr)
			if err != nil {
				t.Fatal(err)
			}
			if expr.Global != tt.wantGlobal {
				t.Errorf("global = %v, want %v", expr.Global, tt.wantGlobal)
			}
		})
	}
}

func TestParseMarkdownReplacement_Escapes(t *testing.T) {
	tests := []struct {
		name        string
		input       string
		wantText    string
		wantFormats []string
	}{
		{
			name:        "escaped asterisks - literal bold syntax",
			input:       `\*\*this\*\*`,
			wantText:    "**this**",
			wantFormats: nil,
		},
		{
			name:        "escaped single asterisks - literal italic syntax",
			input:       `\*italic\*`,
			wantText:    "*italic*",
			wantFormats: nil,
		},
		{
			name:        "escaped hash - literal heading syntax",
			input:       `\# Not a heading`,
			wantText:    "# Not a heading",
			wantFormats: nil,
		},
		{
			name:        "escaped multiple hashes",
			input:       `\#\#\# literal hashes`,
			wantText:    "### literal hashes",
			wantFormats: nil,
		},
		{
			name:        "escaped tildes - literal strikethrough syntax",
			input:       `\~\~not struck\~\~`,
			wantText:    "~~not struck~~",
			wantFormats: nil,
		},
		{
			name:        "escaped backticks - literal code syntax",
			input:       "\\`not code\\`",
			wantText:    "`not code`",
			wantFormats: nil,
		},
		{
			name:        "escaped dash - literal bullet syntax",
			input:       `\- not a bullet`,
			wantText:    "- not a bullet",
			wantFormats: nil,
		},
		{
			name:        "escaped plus - literal checkbox syntax",
			input:       `\+ not a checkbox`,
			wantText:    "+ not a checkbox",
			wantFormats: nil,
		},
		{
			name:        "escaped backslash",
			input:       `path\\to\\file`,
			wantText:    `path\to\file`,
			wantFormats: nil,
		},
		{
			name:        "escaped backslash before asterisk",
			input:       `\\*still italic*`,
			wantText:    `\*still italic*`,
			wantFormats: nil,
		},
		{
			name:        "escaped backslash then asterisks",
			input:       `\\*italic*`,
			wantText:    `\*italic*`,
			wantFormats: nil,
		},
		{
			name:        "mixed escaped and real formatting",
			input:       `\*\*literal\*\* and **bold**`,
			wantText:    "**literal** and **bold**",
			wantFormats: nil,
		},
		{
			name:        "real bold with escaped content inside",
			input:       `**has \* inside**`,
			wantText:    "has * inside",
			wantFormats: []string{"bold"},
		},
		{
			name:        "escape at end",
			input:       `text\*`,
			wantText:    "text*",
			wantFormats: nil,
		},
		{
			name:        "multiple escapes",
			input:       `\*\*\*triple\*\*\*`,
			wantText:    "***triple***",
			wantFormats: nil,
		},
		{
			name:        "escaped newline still works",
			input:       `line1\nline2`,
			wantText:    "line1\nline2",
			wantFormats: nil,
		},
		{
			name:        "escaped chars with real formatting",
			input:       `**bold with \* asterisk**`,
			wantText:    "bold with * asterisk",
			wantFormats: []string{"bold"},
		},
		{
			name:        "heading with escaped hash inside",
			input:       `# Title with \# hash`,
			wantText:    "Title with # hash",
			wantFormats: []string{"heading1"},
		},
		{
			name:        "bullet with escaped dash",
			input:       `- item with \- dash`,
			wantText:    "item with - dash",
			wantFormats: []string{"bullet"},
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
