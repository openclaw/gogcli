package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/sheetsvalues"
)

func TestSheetsReconcileApplyAndVerify(t *testing.T) {
	for _, mode := range []string{"preview", "apply", "drift", "formula drift", "clear formula", "opaque", "rich", "spill", "mismatch", "dry-run"} {
		t.Run(mode, func(t *testing.T) {
			reads, writes := 0, 0
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					reads++
					value := "old"
					if mode == "drift" && reads == 2 {
						value = "human edit"
					}
					if writes > 0 && mode != "mismatch" {
						value = ""
					}
					entered := map[string]string{"stringValue": value}
					if value == "" {
						entered = nil
					}
					if mode == "formula drift" && reads == 2 {
						entered = map[string]string{"formulaValue": "=A7"}
					}
					if mode == "clear formula" && writes == 0 {
						entered = map[string]string{"formulaValue": "=A8"}
						value = ""
					}
					if mode == "spill" {
						entered = nil
					}
					cell := map[string]any{}
					if mode == "opaque" {
						entered = map[string]string{}
					}
					if mode == "rich" {
						cell["textFormatRuns"] = []any{map[string]any{"startIndex": 1}}
					}
					if entered != nil {
						cell["userEnteredValue"] = entered
					}
					if entered != nil || mode == "spill" {
						cell["effectiveValue"] = map[string]string{"stringValue": value}
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"sheets": []any{map[string]any{"properties": reconcileTestProperties(), "data": []any{map[string]any{"rowData": []any{map[string]any{"values": []any{cell}}}}}}}})

					return
				}
				writes++
				var req sheets.BatchUpdateSpreadsheetRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				if len(req.Requests) != 1 || req.Requests[0].UpdateCells == nil {
					t.Error("missing update")
					return
				}
				update := req.Requests[0].UpdateCells
				if update.Start.RowIndex != 0 || update.Start.ColumnIndex != 0 || update.Fields != "userEnteredValue" || update.Rows[0].Values[0].UserEnteredValue != nil {
					t.Errorf("unexpected update: %#v", req)
				}
				_, _ = io.WriteString(w, `{}`)
			}))
			defer srv.Close()
			var out bytes.Buffer
			ctx := withSheetsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), newSheetsServiceFromServer(t, srv))
			args := []string{"test-sheet", "--data-json", `[{"range":"Data!A1:B1","values":[["",null]]}]`}
			if mode != "preview" {
				args = append(args, "--apply")
			}
			err := runKong(t, &SheetsReconcileCmd{}, args, ctx, &RootFlags{Account: "test@example.com", DryRun: mode == "dry-run"})
			if mode == "opaque" || mode == "rich" || mode == "formula drift" || mode == "spill" || mode == "drift" || mode == "mismatch" {
				if err == nil {
					t.Fatal("expected failure")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			wantWrites := 0
			if mode == "clear formula" || mode == "apply" || mode == "mismatch" {
				wantWrites = 1
			}
			if writes != wantWrites {
				t.Fatalf("writes=%d want %d", writes, wantWrites)
			}
			if mode == "apply" && !strings.Contains(out.String(), `"verified": true`) {
				t.Fatal(out.String())
			}
		})
	}
}

func TestSheetsReconcileRejectsOverlappingOrUnboundedInput(t *testing.T) {
	for _, input := range []string{
		`[{"range":"Import\uD800!A1","values":[[1]]}]`,
		`[{"range":"Data!A1","values":[[10000000000000001]]}]`,
		`[{"range":"Data!A1","values":[[1e-324]]}]`,
		`[{"range":"Data!A1","values":[["\uD800"]]}]`,
		`[{"range":"Data!A1:A","values":[[1]]}]`,
		`[{"range":"Data!A1","values":[[1,2]]}]`,
		`[{"range":"Data!A1","values":[[1]]},{"range":"Data!A1","values":[[2]]}]`,
		`[{"range":"Data!A1","values":[[null]]}]`,
		`[{"range":"Data!A1","values":[[1]]},{"range":"data!A1","values":[[2]]}]`,
	} {
		data, err := parseSheetsValueRanges(input, strings.NewReader(""), sheetsvalues.DecodeRanges)
		if err == nil {
			err = validateSheetsReconcileRanges(data)
		}
		if err == nil {
			t.Fatalf("accepted %s", input)
		}
	}
}

func TestSheetsReconcileFormulaErrorIsNotLiteral(t *testing.T) {
	writes := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			writes++
			_, _ = io.WriteString(w, `{}`)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/values:batchGet") {
			_, _ = io.WriteString(w, `{"valueRanges":[{"values":[["#DIV/0!"]]}]}`)
			return
		}
		entered := map[string]string{"formulaValue": "=1/0"}
		value := map[string]any{"errorValue": map[string]string{"type": "DIVIDE_BY_ZERO", "message": "division by zero"}}
		if writes > 0 {
			value = map[string]any{"stringValue": "#DIV/0!"}
			entered = map[string]string{"stringValue": "#DIV/0!"}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"sheets": []any{map[string]any{"properties": reconcileTestProperties(), "data": []any{map[string]any{"rowData": []any{map[string]any{"values": []any{map[string]any{"effectiveValue": value, "userEnteredValue": entered}}}}}}}}})
	}))
	defer srv.Close()
	var out bytes.Buffer
	ctx := withSheetsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), newSheetsServiceFromServer(t, srv))
	err := runKong(t, &SheetsReconcileCmd{}, []string{"test-sheet", "--data-json", `[{"range":"Data!A1","values":[["#DIV/0!"]]}]`, "--apply"}, ctx, &RootFlags{Account: "test@example.com"})
	if err != nil || writes != 1 || !strings.Contains(out.String(), `"verified": true`) {
		t.Fatalf("err=%v writes=%d %s", err, writes, &out)
	}
}

func TestSheetsReconcileTextIncludesReadbackMismatches(t *testing.T) {
	for _, plain := range []bool{false, true} {
		var out bytes.Buffer
		ctx := newCmdRuntimeOutputContext(t, &out, io.Discard)
		if plain {
			ctx = outfmt.WithMode(ctx, outfmt.Mode{Plain: true})
		}
		result := map[string]any{"changes": []sheetsCellChange{{Range: "Data!A1", Before: "old", After: "new"}}, "mismatches": []sheetsCellChange{{Range: "Data!B1", Before: "human edit", After: "expected"}}, "verified": false}
		if err := writeSheetsReconcileResult(ctx, result, 1, true); err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{"Data!B1", "human edit", "expected", "preview"} {
			if !strings.Contains(out.String(), want) {
				t.Errorf("missing %q: %s", want, &out)
			}
		}
	}
}

func TestSheetsReconcileTypedGridOffsetsAndMultipleRanges(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Join(r.URL.Query()["ranges"], ",") != "Data!B3:D3,Data!D6" {
			t.Error("expected both ranges")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"sheets":[{"properties":{"title":"Data","gridProperties":{"rowCount":20,"columnCount":10}},"data":[{"startRow":2,"startColumn":1,"rowData":[{"values":[{"effectiveValue":{"numberValue":0}},{"effectiveValue":{"boolValue":false}},{}]}]},{"startRow":5,"startColumn":3,"rowData":[{"values":[{"effectiveValue":{"numberValue":4}}]}]}]}]}`)
	}))
	defer srv.Close()
	data, err := parseSheetsValueRanges(`[{"range":"Data!B3:Z100000","values":[[0,false,"",null]]},{"range":"Data!C6:F9","values":[[null,4]]}]`, strings.NewReader(""), sheetsvalues.DecodeRanges)
	if err != nil {
		t.Fatal(err)
	}
	values, err := readSheetsReconcile(context.Background(), newSheetsServiceFromServer(t, srv), "test-sheet", data)
	if err != nil || len(diffSheetsReconcile(data, values.cells)) != 0 {
		t.Fatalf("values=%v err=%v", values, err)
	}
}

func TestSheetsReconcilePreservesEqualResultExceptClear(t *testing.T) {
	data, err := parseSheetsValueRanges(`[{"range":"Data!A1:C1","values":[[2,null,""]]}]`, strings.NewReader(""), sheetsvalues.DecodeRanges)
	if err != nil {
		t.Fatal(err)
	}
	grid := sheetValueGrid{{"Data", 1, 1}: {formula: "=1+1", effective: float64(2)}, {"Data", 1, 3}: {formula: "=A7", effective: ""}}
	changes := diffSheetsReconcile(data, grid)
	if len(changes) != 1 || changes[0].Range != "Data!C1" || changes[0].Formula != "=A7" {
		t.Fatalf("incorrect clear: %+v", changes)
	}
}

func reconcileTestProperties() *sheets.SheetProperties {
	return &sheets.SheetProperties{Title: "Data", GridProperties: &sheets.GridProperties{RowCount: 20, ColumnCount: 10}}
}

func TestSheetsReconcileCoalescesAdjacentRows(t *testing.T) {
	rows := make([][]any, 6000)
	for i := range rows {
		rows[i] = []any{"x", 1, nil, 3}
	}
	got := reconcileReadRanges([]*sheets.ValueRange{{Range: "Data!A1:Z100000", Values: rows}})
	if strings.Join(got, ",") != "Data!A1:D6000" {
		t.Fatalf("got %d ranges", len(got))
	}
}

func TestSheetsReconcileStoredEmptyText(t *testing.T) {
	data := []*sheets.ValueRange{{Range: "Data!A1", Values: [][]any{{""}}}}
	for _, v := range []sheetValue{{entered: "", effective: ""}, {opaque: true}} {
		if len(diffSheetsReconcile(data, sheetValueGrid{{"Data", 1, 1}: v})) != 1 {
			t.Fatal("verified a nonblank cell")
		}
	}
}

func TestSheetsReconcileMergedSharedStart(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&sheets.Spreadsheet{Sheets: []*sheets.Sheet{{Properties: reconcileTestProperties(), Merges: []*sheets.GridRange{{StartColumnIndex: 1, EndColumnIndex: 3, EndRowIndex: 1}}, Data: []*sheets.GridData{{}, {}}}}})
	}))
	defer srv.Close()
	data := []*sheets.ValueRange{{Range: "Data!A1:B2", Values: [][]any{{nil, 1}, {2}}}, {Range: "Data!A1", Values: [][]any{{3}}}}
	_, err := readSheetsReconcile(context.Background(), newSheetsServiceFromServer(t, srv), "test-sheet", data)
	if err == nil || !strings.Contains(err.Error(), "merged") {
		t.Fatalf("merged cell missed: %v", err)
	}
}

func TestSheetsReconcileSplitsLongReads(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if len(r.URL.RequestURI()) > 8192 {
			t.Error("oversized URL")
		}
		tab := &sheets.Sheet{Properties: reconcileTestProperties()}
		tab.Properties.GridProperties.RowCount = 1000
		for _, a1 := range r.URL.Query()["ranges"] {
			var row int64
			if _, err := fmt.Sscanf(a1, "Data!A%d", &row); err != nil {
				t.Error(err)
			}
			tab.Data = append(tab.Data, &sheets.GridData{StartRow: row - 1})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(&sheets.Spreadsheet{Sheets: []*sheets.Sheet{tab}})
	}))
	defer srv.Close()
	var data []*sheets.ValueRange
	for i := 1; i <= 1000; i++ {
		data = append(data, &sheets.ValueRange{Range: fmt.Sprintf("Data!A%d", i), Values: [][]any{{"test"}}})
	}
	snapshot, err := readSheetsReconcile(context.Background(), newSheetsServiceFromServer(t, srv), "test", data)
	if err != nil || calls < 2 || len(snapshot.cells) != 1000 {
		t.Fatalf("reads=%d err=%v", calls, err)
	}
}
