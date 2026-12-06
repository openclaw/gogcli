package cmd

import (
	"io"
	"strings"
	"testing"

	"google.golang.org/api/docs/v1"
)

func TestDocsMarkdownReplacementResetsTerminalList(t *testing.T) {
	doc := tabsDocWithEndIndex()
	var batches [][]*docs.Request
	svc := newDocsBatchUpdateRecordingTestService(t, doc, &batches, nil, nil)
	ctx := withDocsTestService(newDocsJSONContextWithoutDrive(t, "tab replacement must use Docs"), svc)
	if err := runKong(t, &DocsWriteCmd{}, []string{
		"doc1", "--tab", "Second", "--replace", "--markdown", "--text", "# Heading\n\nNormal\n\n- Item\n",
	}, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
		t.Fatal(err)
	}
	if len(batches) < 2 {
		t.Fatalf("expected reset and insertion batches, got %d", len(batches))
	}
	reset := batches[0]
	if len(reset) != 3 || reset[0].DeleteParagraphBullets == nil || reset[1].UpdateParagraphStyle == nil || reset[2].DeleteContentRange == nil {
		t.Fatalf("must clear list membership and indentation before deleting content: %+v", reset)
	}
	for _, r := range []*docs.Range{reset[0].DeleteParagraphBullets.Range, reset[1].UpdateParagraphStyle.Range} {
		if r.StartIndex != 1 || r.EndIndex != 20 || r.TabId != "t.second" {
			t.Fatalf("reset must include terminal paragraph: %+v", r)
		}
	}
	if !strings.Contains(reset[1].UpdateParagraphStyle.Fields, "indentStart") || reset[2].DeleteContentRange.Range.EndIndex != 19 {
		t.Fatal("reset must clear indentation while retaining the required terminal newline")
	}
}

func TestDocsFormatNoBulletsIncludesTerminalParagraph(t *testing.T) {
	for _, end := range []int64{2, 20} {
		var batches [][]*docs.Request
		svc := newDocsBatchUpdateRecordingTestService(t, docsBodyWithEndIndex(end), &batches, nil, nil)
		ctx := withDocsTestService(newCmdRuntimeOutputContext(t, io.Discard, io.Discard), svc)
		if err := runKong(t, &DocsFormatCmd{}, []string{"doc1", "--no-bullets"}, ctx, &RootFlags{Account: "a@b.com"}); err != nil {
			t.Fatal(err)
		}
		if len(batches) != 1 || len(batches[0]) != 1 || batches[0][0].DeleteParagraphBullets == nil {
			t.Fatalf("end %d: missing bullet removal: %+v", end, batches)
		}
		if got := batches[0][0].DeleteParagraphBullets.Range; got.StartIndex != 1 || got.EndIndex != end {
			t.Fatalf("end %d: got range %+v", end, got)
		}
	}
}
