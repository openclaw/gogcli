package cmd

import (
	"net/http"
	"slices"
	"strings"
	"testing"

	"google.golang.org/api/sheets/v4"
)

func linksHandler() http.Handler {
	return sheetsAnnotationsHandler([][]map[string]any{
		{{"formattedValue": "Google", "hyperlink": "https://google.com"}, {"formattedValue": "Age"}},
		{{"formattedValue": "GitHub", "hyperlink": "https://github.com"}, {"formattedValue": "30"}},
		{{"formattedValue": "Bob"}, {"formattedValue": "Docs", "hyperlink": "https://docs.google.com"}},
	})
}

func TestSheetsLinksCmd_JSON(t *testing.T) {
	got := readSheetAnnotations(t, &SheetsLinksCmd{}, linksHandler(), "links", "Sheet1!A1:B3")
	want := []sheetAnnotation{
		{Sheet: "Sheet1", A1: "Sheet1!A1", Row: 1, Col: 1, Value: "Google", Link: "https://google.com"},
		{Sheet: "Sheet1", A1: "Sheet1!A2", Row: 2, Col: 1, Value: "GitHub", Link: "https://github.com"},
		{Sheet: "Sheet1", A1: "Sheet1!B3", Row: 3, Col: 2, Value: "Docs", Link: "https://docs.google.com"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("links: got %#v, want %#v", got, want)
	}
}

func TestSheetsLinksCmd_Text(t *testing.T) {
	ctx, output, _ := newSheetsAnnotationsContext(t, linksHandler(), false)
	flags := &RootFlags{Account: "a@b.com"}
	if err := runKong(t, &SheetsLinksCmd{}, []string{"s1", "Sheet1!A1:B3"}, ctx, flags); err != nil {
		t.Fatalf("links: %v", err)
	}
	out := output.String()

	if !strings.Contains(out, "https://google.com") {
		t.Errorf("expected 'https://google.com' in output: %q", out)
	}
	if !strings.Contains(out, "https://docs.google.com") {
		t.Errorf("expected 'https://docs.google.com' in output: %q", out)
	}
	if !strings.Contains(out, "A1") {
		t.Errorf("expected table header in output: %q", out)
	}
}

func TestSheetsLinksCmd_OffsetRange_JSON(t *testing.T) {
	assertSheetsOffsetAnnotations(t, &SheetsLinksCmd{}, linksHandler(), "links")
}

func TestSheetsLinksCmd_NoLinks(t *testing.T) {
	assertSheetsNoAnnotations(t, &SheetsLinksCmd{}, []string{"s1", "Sheet1!A1"}, "No links found")
}

func TestSheetsLinksCmd_RichTextRunsAndCellLevelLinks(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"sheets":[{"properties":{"title":"Sheet1"},"data":[{
            "startRow":2,"startColumn":2,"rowData":[{"values":[{
                "formattedValue":"Rich links",
                "userEnteredFormat":{"textFormat":{"link":{"uri":"https://cell.example"}}},
                "textFormatRuns":[
                    {"startIndex":0,"format":{"link":{"uri":"https://cell.example"}}},
                    {"startIndex":4,"format":{"link":{"uri":"https://run1.example"}}},
                    {"startIndex":8,"format":{"link":{"uri":" https://run2.example "}}}
                ]
            }]}]
        }]}]}`))
	})
	links := readSheetAnnotations(t, &SheetsLinksCmd{}, handler, "links", "Sheet1!C3")
	got := make([]string, 0, len(links))
	for _, row := range links {
		if row.A1 != "Sheet1!C3" {
			t.Errorf("unexpected a1: %v", row.A1)
		}
		got = append(got, row.Link)
	}

	want := []string{"https://cell.example", "https://run1.example", "https://run2.example"}
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected links: got %v want %v", got, want)
	}
}

func TestExtractCellLinks(t *testing.T) {
	cell := &sheets.CellData{
		Hyperlink: " https://a.example ",
		UserEnteredFormat: &sheets.CellFormat{
			TextFormat: &sheets.TextFormat{
				Link: &sheets.Link{Uri: "https://a.example"},
			},
		},
		TextFormatRuns: []*sheets.TextFormatRun{
			{Format: &sheets.TextFormat{Link: &sheets.Link{Uri: "https://b.example"}}},
			{Format: &sheets.TextFormat{Link: &sheets.Link{Uri: "https://a.example"}}},
			nil,
			{Format: nil},
			{Format: &sheets.TextFormat{Link: &sheets.Link{Uri: "   "}}},
		},
	}

	got := extractCellLinks(cell)
	want := []string{"https://a.example", "https://b.example"}
	if !slices.Equal(got, want) {
		t.Fatalf("unexpected links: got %v want %v", got, want)
	}
}
