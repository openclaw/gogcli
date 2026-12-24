package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/api/sheets/v4"
)

func TestSheetsImportLiteralTextAndHeaderMapping(t *testing.T) {
	var got sheets.BatchUpdateValuesRequest
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			if r.URL.Query().Get("valueRenderOption") != "FORMATTED_VALUE" || !strings.HasSuffix(r.URL.Path, "/values/Data!A1:C1") {
				t.Errorf("wrong header range: %s", r.URL.Path)
			}
			_, _ = io.WriteString(w, `{"values":[["id","human note","value"]]}`)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"totalUpdatedCells":2}`)
	}))
	defer srv.Close()
	f := filepath.Join(t.TempDir(), "input.csv")
	if err := os.WriteFile(f, []byte("value,id\n\"=SUM(A1:A2)\",001\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctx := withSheetsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), newSheetsServiceFromServer(t, srv))
	err := runKong(t, &SheetsImportCmd{}, []string{"sheet-test", `Data\!A1:C10`, "--file", f, "--match-headers"}, ctx, &RootFlags{Account: "test@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if got.ValueInputOption != "RAW" || len(got.Data) != 2 || got.Data[0].Range != "Data!C2:C2" || got.Data[1].Values[0][0] != "001" || got.Data[0].Values[0][0] != "=SUM(A1:A2)" {
		t.Fatalf("unexpected request: %#v", got)
	}
}

func TestSheetsImportDelimitedAndInvalidInput(t *testing.T) {
	rows, err := readSheetsDelimited(strings.NewReader("\ufeffid\ttext\r\n001\t\"line1\r\nline2\"\r\n"), "tsv", 10, 4)
	if err != nil || rows[1][0] != "001" || rows[1][1] != "line1\nline2" {
		t.Fatalf("%v %v", rows, err)
	}
	for _, input := range []string{"", "\xff", "abc\n\ndef", "abc\r\n\r\n", "a,b\n1\n", "\"unterminated"} {
		if _, err := readSheetsDelimited(strings.NewReader(input), "csv", 10, 4); err == nil {
			t.Fatalf("accepted %q", input)
		}
	}
}

func TestSheetsImportDryRunOffline(t *testing.T) {
	f := filepath.Join(t.TempDir(), "input.tsv")
	if err := os.WriteFile(f, []byte("001\t=1+2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctx := withSheetsTestServiceFactory(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), func(context.Context, string) (*sheets.Service, error) {
		t.Fatal("unexpected API call")
		return nil, errRuntimeServiceRequired
	})
	err := runKong(t, &SheetsImportCmd{}, []string{"test-sheet", "Data!B2:C2", "--file", f, "--format", "tsv"}, ctx, &RootFlags{DryRun: true})
	if ExitCode(err) != 0 || !strings.Contains(out.String(), "001") {
		t.Fatalf("%v %s", err, &out)
	}
}

func TestSheetsImportExplicitBlankAndMultiline(t *testing.T) {
	rows, err := readSheetsDelimited(strings.NewReader("abc\n\"\"\n\"hi\n\nbye\"\n"), "csv", 10, 4)
	if err != nil || len(rows) != 3 || rows[1][0] != "" || rows[2][0] != "hi\n\nbye" {
		t.Fatalf("rows=%v err=%v", rows, err)
	}
}

func TestSheetsImportStopsAtBounds(t *testing.T) {
	for _, input := range []string{"a\nb\n\"unterminated", "a,b\n\"unterminated"} {
		if _, err := readSheetsDelimited(strings.NewReader(input), "csv", 1, 1); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected a bounds error, got %v", err)
		}
	}
}
