package cmd

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectExpressions_Positional(t *testing.T) {
	cmd := &DocsSedCmd{Expression: "s/foo/bar/"}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 1 || exprs[0] != "s/foo/bar/" {
		t.Errorf("got %v, want [s/foo/bar/]", exprs)
	}
}

func TestCollectExpressions_MultipleE(t *testing.T) {
	cmd := &DocsSedCmd{
		Expressions: []string{"s/foo/bar/", "s/baz/qux/g"},
	}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 2 {
		t.Fatalf("got %d exprs, want 2", len(exprs))
	}
	if exprs[0] != "s/foo/bar/" || exprs[1] != "s/baz/qux/g" {
		t.Errorf("got %v", exprs)
	}
}

func TestCollectExpressions_PositionalPlusE(t *testing.T) {
	cmd := &DocsSedCmd{
		Expression:  "s/first/one/",
		Expressions: []string{"s/second/two/"},
	}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 2 || exprs[0] != "s/first/one/" || exprs[1] != "s/second/two/" {
		t.Errorf("got %v", exprs)
	}
}

func TestCollectExpressions_File(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "edits.sed")
	content := "# Comment line\ns/foo/bar/\n\ns/baz/**qux**/g\n# Another comment\n"
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := &DocsSedCmd{File: path}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 2 {
		t.Fatalf("got %d exprs, want 2: %v", len(exprs), exprs)
	}
	if exprs[0] != "s/foo/bar/" || exprs[1] != "s/baz/**qux**/g" {
		t.Errorf("got %v", exprs)
	}
}

func TestCollectExpressions_FilePlusE(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "edits.sed")
	if err := os.WriteFile(path, []byte("s/from-file/yes/\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := &DocsSedCmd{
		Expressions: []string{"s/from-flag/yes/"},
		File:        path,
	}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 2 {
		t.Fatalf("got %d exprs, want 2", len(exprs))
	}
	if exprs[0] != "s/from-flag/yes/" || exprs[1] != "s/from-file/yes/" {
		t.Errorf("got %v", exprs)
	}
}

func TestCollectExpressions_Stdin(t *testing.T) {
	cmd := &DocsSedCmd{}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, "# comment\ns/from-stdin/yes/\ns/also-stdin/**bold**/g\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 2 {
		t.Fatalf("got %d exprs, want 2: %v", len(exprs), exprs)
	}
	if exprs[0] != "s/from-stdin/yes/" || exprs[1] != "s/also-stdin/**bold**/g" {
		t.Errorf("got %v", exprs)
	}
}

func TestCollectExpressions_StdinIgnoredWhenEProvided(t *testing.T) {
	cmd := &DocsSedCmd{Expressions: []string{"s/from-flag/yes/"}}
	exprs, err := cmd.collectExpressions(sedInputTestContext(t, "s/should-not-appear/nope/\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(exprs) != 1 || exprs[0] != "s/from-flag/yes/" {
		t.Errorf("got %v, want [s/from-flag/yes/]", exprs)
	}
}

func TestCollectExpressions_NoInput(t *testing.T) {
	cmd := &DocsSedCmd{}
	_, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err == nil {
		t.Error("expected error for no expressions")
	}
}

func TestCollectExpressions_FileMissing(t *testing.T) {
	cmd := &DocsSedCmd{File: "/nonexistent/file.sed"}
	_, err := cmd.collectExpressions(sedInputTestContext(t, ""))
	if err == nil {
		t.Error("expected error for missing file")
	}
}

func TestDocsSedDryRunImageSelectors(t *testing.T) {
	var out strings.Builder
	ctx := newCmdRuntimeOutputContext(t, &out, io.Discard)
	cmd := DocsSedCmd{DocID: "example", Expressions: []string{
		`s/!(*)/!(https:\/\/example.org\/replacement.png)/g`,
		"s/![](*)//g",
		"s/[unclosed/replacement/",
	}}
	if err := cmd.Run(ctx, &RootFlags{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1\timage\tok\t", "2\timage\tok\t", "3\tmanual\tERROR:"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
}

func TestDocsSedFixtureDryRuns(t *testing.T) {
	for _, file := range []string{"sed_legacy.sed", "v10_test.sed", "v10_table_ops.sed", "v11_test.sed", "v12_test.sed"} {
		t.Run(file, func(t *testing.T) {
			var out strings.Builder
			ctx := newCmdRuntimeOutputContext(t, &out, io.Discard)
			cmd := DocsSedCmd{DocID: "example", File: filepath.Join("..", "..", "testdata", file)}
			if err := cmd.Run(ctx, &RootFlags{DryRun: true}); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), " expressions parsed") || strings.Contains(out.String(), "dry-run: 0 expressions") {
				t.Fatalf("no expressions parsed for %s", file)
			}
			for _, line := range strings.Split(out.String(), "\n") {
				if strings.Contains(line, "\tERROR:") {
					t.Errorf("invalid pattern: %s", line)
				}
			}
		})
	}
}

func sedInputTestContext(t *testing.T, input string) context.Context {
	t.Helper()
	return newCmdRuntimeIOContext(t, strings.NewReader(input), io.Discard, io.Discard)
}
