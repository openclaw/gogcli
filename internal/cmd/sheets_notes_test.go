package cmd

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func notesHandler() http.Handler {
	return sheetsAnnotationsHandler([][]map[string]any{
		{{"formattedValue": "Name", "note": "Header note"}, {"formattedValue": "Age"}},
		{{"formattedValue": "Alice", "note": "First entry"}, {"formattedValue": "30"}},
		{{"formattedValue": "Bob"}, {"formattedValue": "25", "note": "Estimated"}},
	})
}

func TestSheetsNotesCmd_JSON(t *testing.T) {
	got := readSheetAnnotations(t, &SheetsNotesCmd{}, notesHandler(), "notes", "Sheet1!A1:B3")
	want := []sheetAnnotation{
		{Sheet: "Sheet1", A1: "Sheet1!A1", Row: 1, Col: 1, Value: "Name", Note: "Header note"},
		{Sheet: "Sheet1", A1: "Sheet1!A2", Row: 2, Col: 1, Value: "Alice", Note: "First entry"},
		{Sheet: "Sheet1", A1: "Sheet1!B3", Row: 3, Col: 2, Value: "25", Note: "Estimated"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("notes: got %#v, want %#v", got, want)
	}
}

func TestSheetsNotesCmd_Text(t *testing.T) {
	ctx, output, _ := newSheetsAnnotationsContext(t, notesHandler(), false)
	flags := &RootFlags{Account: "a@b.com"}
	if err := runKong(t, &SheetsNotesCmd{}, []string{"s1", "Sheet1!A1:B3"}, ctx, flags); err != nil {
		t.Fatalf("notes: %v", err)
	}
	out := output.String()

	if !strings.Contains(out, "Header note") {
		t.Errorf("expected 'Header note' in output: %q", out)
	}
	if !strings.Contains(out, "Estimated") {
		t.Errorf("expected 'Estimated' in output: %q", out)
	}
	if !strings.Contains(out, "A1") {
		t.Errorf("expected table header in output: %q", out)
	}
}

func TestSheetsNotesCmd_OffsetRange_JSON(t *testing.T) {
	assertSheetsOffsetAnnotations(t, &SheetsNotesCmd{}, notesHandler(), "notes")
}

func TestSheetsNotesCmd_NoNotes(t *testing.T) {
	assertSheetsNoAnnotations(t, &SheetsNotesCmd{}, []string{"s1", "Sheet1!A1"}, "No notes found")
}
