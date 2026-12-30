package cmd

import (
	"bytes"
	"io"
	"testing"

	"github.com/openclaw/gogcli/internal/outfmt"
)

func TestBestEffortWebURLExplicitTypeRejectsUnsupportedURLs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		kind string
		in   string
		want string
	}{
		{
			name: "non-google docs url",
			kind: "docs",
			in:   "https://example.com/not-a-google-id",
			want: "",
		},
		{
			name: "non-google gmail thread url",
			kind: "gmail-thread",
			in:   "https://example.com/not-gmail/18c0abc123def456",
			want: "",
		},
		{
			name: "raw docs id",
			kind: "docs",
			in:   "DOCID",
			want: "https://docs.google.com/document/d/DOCID/edit",
		},
		{
			name: "google docs url",
			kind: "docs",
			in:   "https://docs.google.com/document/d/DOCID/edit",
			want: "https://docs.google.com/document/d/DOCID/edit",
		},
		{
			name: "gmail thread id",
			kind: "gmail-thread",
			in:   "18c0abc123def456",
			want: "https://mail.google.com/mail/u/0/#all/18c0abc123def456",
		},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := bestEffortWebURL(tt.kind, tt.in); got != tt.want {
				t.Fatalf("bestEffortWebURL(%q, %q) = %q, want %q", tt.kind, tt.in, got, tt.want)
			}
		})
	}
}

func TestBestEffortWebURLGoogleForms(t *testing.T) {
	t.Parallel()

	const (
		editURL      = "https://docs.google.com/forms/d/FORMID/edit"
		publishedURL = "https://docs.google.com/forms/d/e/1FAIpQLSd_example/viewform"
	)

	tests := []struct {
		name string
		kind string
		in   string
		want string
	}{
		{name: "auto edit url", kind: "auto", in: editURL, want: editURL},
		{name: "auto edit url with fragment", kind: "auto", in: editURL + "#responses", want: editURL},
		{name: "auto account edit url", kind: "auto", in: "https://docs.google.com/forms/u/1/d/FORMID/edit", want: editURL},
		{name: "auto published url", kind: "auto", in: publishedURL, want: publishedURL},
		{name: "auto published url with prefill", kind: "auto", in: publishedURL + "?entry.1=a", want: publishedURL + "?entry.1=a"},
		{name: "drive published url", kind: "drive", in: publishedURL, want: publishedURL},
		{name: "forms raw id", kind: "forms", in: "FORMID", want: editURL},
		{name: "forms edit url", kind: "forms", in: editURL, want: editURL},
		{name: "forms published url", kind: "forms", in: publishedURL, want: ""},
		{name: "forms non-google url", kind: "forms", in: "https://example.com/not-a-google-id", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := bestEffortWebURL(tt.kind, tt.in); got != tt.want {
				t.Fatalf("bestEffortWebURL(%q, %q) = %q, want %q", tt.kind, tt.in, got, tt.want)
			}
		})
	}
}

func TestExecuteOpenGoogleForms(t *testing.T) {
	const publishedURL = "https://docs.google.com/forms/d/e/1FAIpQLSd_example/viewform"

	tests := []struct {
		name string
		args []string
		want string
	}{
		{name: "published url", args: []string{"--plain", "open", publishedURL}, want: "type\tauto\nurl\t" + publishedURL + "\n"},
		{name: "published url with type", args: []string{"--plain", "open", publishedURL, "--type", "forms"}, want: "type\tforms\nurl\t" + publishedURL + "\n"},
		{name: "raw id with type", args: []string{"--plain", "open", "FORMID", "--type", "forms"}, want: "type\tforms\nurl\thttps://docs.google.com/forms/d/FORMID/edit\n"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := executeWithTestRuntime(t, tt.args, nil)
			if result.err != nil {
				t.Fatalf("Execute: %v", result.err)
			}
			if result.stdout != tt.want {
				t.Fatalf("stdout = %q, want %q", result.stdout, tt.want)
			}
		})
	}
}

func TestOpenCmdUsesRuntimeOutput(t *testing.T) {
	var output bytes.Buffer
	ctx := outfmt.WithMode(newCmdRuntimeOutputContext(t, &output, io.Discard), outfmt.Mode{Plain: true})

	if err := (&OpenCmd{Target: "doc-id", Type: "docs"}).Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := output.String(); got != "type\tdocs\nurl\thttps://docs.google.com/document/d/doc-id/edit\n" {
		t.Fatalf("output = %q", got)
	}
}
