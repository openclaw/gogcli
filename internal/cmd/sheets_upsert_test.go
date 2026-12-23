package cmd

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/sheetsa1"
)

func TestSheetsUpsertReorderedRowsPreservesHumanColumns(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!B3:D9")
	current := [][]any{{"id", "note", "status"}, {"002", "human note", "old"}, {"001", "another note", "keep"}}
	rows := []sheetsUpsertRow{{"id": "001", "status": "new"}, {"id": "003", "status": "added"}}
	plan, err := planSheetsUpsert(r, upsertGrid(r, current), rows, "id", []string{"status"})
	if err != nil {
		t.Fatal(err)
	}
	if plan.Matched != 1 || plan.Inserted != 1 || len(plan.Updates) != 3 {
		t.Fatalf("%+v", plan)
	}
	for i, want := range []string{"Data!D5", "Data!B6", "Data!D6"} {
		if plan.Updates[i].Range != want {
			t.Fatalf("update %d: %s want %s", i, plan.Updates[i].Range, want)
		}
	}
	for _, change := range plan.Updates {
		if strings.Contains(change.Range, "!C") {
			t.Fatal("human column overwritten")
		}
	}
}

func TestSheetsUpsertRejectsAmbiguousKeysAndColumns(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:C2")
	for _, test := range []struct {
		current [][]any
		rows    []sheetsUpsertRow
		columns []string
	}{
		{[][]any{{"id", "value"}, {"x", "1"}, {"x", "2"}}, []sheetsUpsertRow{{"id": "x"}}, []string{"value"}},
		{[][]any{{"id", "value"}, {"x", "1"}}, []sheetsUpsertRow{{"id": "x"}, {"id": "x"}}, []string{"value"}},
		{[][]any{{"id", "value"}, {"x", "1"}}, []sheetsUpsertRow{{"id": "y"}}, []string{"value"}},
		{[][]any{{"id", "value"}}, []sheetsUpsertRow{{"id": "x", "note": "oops"}}, []string{"value"}},
		{[][]any{{"id", "value"}, {float64(1), "v"}}, []sheetsUpsertRow{{"id": "1"}}, []string{"value"}},
	} {
		if _, err := planSheetsUpsert(r, upsertGrid(r, test.current), test.rows, "id", test.columns); err == nil {
			t.Fatalf("accepted %+v", test)
		}
	}
}

func TestSheetsUpsertDryRunAndDrift(t *testing.T) {
	for _, mode := range []string{"apply", "dry-run", "drift", "pivot", "connected", "merged", "capacity"} {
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
					response := upsertResponse("value", value)
					if mode == "pivot" {
						response.Sheets[0].Data[0].RowData[1].Values[2] = &sheets.CellData{PivotTable: &sheets.PivotTable{}}
					}
					if mode == "connected" {
						response.Sheets[0].Data[0].RowData[1].Values[2] = &sheets.CellData{DataSourceTable: &sheets.DataSourceTable{}}
					}
					if mode == "merged" {
						response.Sheets[0].Merges = []*sheets.GridRange{{StartRowIndex: 1, EndRowIndex: 2, StartColumnIndex: 1, EndColumnIndex: 3}}
					}
					if mode == "capacity" {
						response.Sheets[0].Properties.GridProperties.RowCount = 2
					}
					_ = json.NewEncoder(w).Encode(response)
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
				if update.Start.RowIndex != 1 || update.Start.ColumnIndex != 2 || update.Fields != "userEnteredValue" || *update.Rows[0].Values[0].UserEnteredValue.StringValue != "new" {
					t.Errorf("bad request: %+v", req)
				}
				_, _ = io.WriteString(w, `{}`)
			}))
			defer srv.Close()
			var out bytes.Buffer
			ctx := withSheetsTestService(newCmdRuntimeJSONOutputContext(t, &out, io.Discard), newSheetsServiceFromServer(t, srv))
			err := runKong(t, &SheetsUpsertCmd{}, []string{"test-sheet", "Data!A1:C10", "--apply", "--key", "id", "--columns", "value", "--rows-json", `[{"id":"001","value":"new"}]`}, ctx, &RootFlags{Account: "test@example.com", DryRun: mode == "dry-run"})
			if mode == "pivot" || mode == "connected" || mode == "merged" || mode == "drift" || mode == "capacity" {
				if err == nil {
					t.Fatal("expected drift failure")
				}
			} else if err != nil {
				t.Fatal(err)
			}
			if (writes == 1) != (mode == "apply") {
				t.Fatalf("writes=%d", writes)
			}
		})
	}
}

func TestSheetsUpsertProtectsFormulaSource(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:B2")
	plan, err := planSheetsUpsert(r, upsertGrid(r, [][]any{{"id", "value"}, {"001", "=1+1"}}), []sheetsUpsertRow{{"id": "001", "value": "=1+1"}}, "id", []string{"value"})
	if err == nil || len(plan.Updates) != 0 {
		t.Fatalf("%+v %v", plan, err)
	}
}

func TestSheetsUpsertSpacedColumnAndEscapedRange(t *testing.T) {
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Error("dry run wrote")
			return
		}
		gets++
		if r.URL.Query().Get("ranges") != "Data!A1:C10" {
			t.Errorf("escaped range sent: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(upsertResponse("Order Status", "old"))
	}))
	defer srv.Close()
	var out bytes.Buffer
	ctx := withSheetsTestService(newCmdRuntimeOutputContext(t, &out, io.Discard), newSheetsServiceFromServer(t, srv))
	err := runKong(t, &SheetsUpsertCmd{}, []string{"test-sheet", `Data\!A1:C10`, "--key", "id", "--columns", "Order Status", "--rows-json", `[{"id":"001","Order Status":"new"}]`}, ctx, &RootFlags{Account: "test@example.com", DryRun: true})
	if ExitCode(err) != 0 || gets != 1 || !strings.Contains(out.String(), "Data!C2") || !strings.Contains(out.String(), "new") {
		t.Fatalf("%v %s gets=%d", err, &out, gets)
	}
}

func upsertGrid(r sheetsa1.Range, rows [][]any) sheetValueGrid {
	g := sheetValueGrid{}
	for i, row := range rows {
		for j, x := range row {
			v := sheetValue{entered: x, effective: x}
			if x == "=1+1" {
				v.formula = "=1+1"
				v.effective = float64(2)
			}
			g[sheetPoint{r.SheetName, r.StartRow + i, r.StartCol + j}] = v
		}
	}
	return g
}

func upsertResponse(header, value string) *sheets.Spreadsheet {
	block := &sheets.GridData{}
	for _, row := range [][]string{{"id", "note", header}, {"001", "human", value}} {
		data := &sheets.RowData{}
		for _, s := range row {
			v := &sheets.ExtendedValue{StringValue: &s}
			data.Values = append(data.Values, &sheets.CellData{UserEnteredValue: v, EffectiveValue: v})
		}
		block.RowData = append(block.RowData, data)
	}
	return &sheets.Spreadsheet{Sheets: []*sheets.Sheet{{Properties: &sheets.SheetProperties{Title: "Data", GridProperties: &sheets.GridProperties{RowCount: 20, ColumnCount: 5}}, Data: []*sheets.GridData{block}}}}
}

func TestSheetsUpsertProtectGenerated(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!B1:C5")
	data := upsertGrid(r, [][]any{{"id", "value"}, {"key", "old"}})
	row := []sheetsUpsertRow{{"id": "key", "value": "old"}}
	plan, err := planSheetsUpsert(r, data, row, "id", []string{"value"})
	if err != nil || len(plan.Updates) != 0 {
		t.Fatal("rewrites equal literal")
	}
	data[sheetPoint{"Data", 2, 3}] = sheetValue{opaque: true}
	if _, err = planSheetsUpsert(r, data, row, "id", []string{"value"}); err == nil {
		t.Fatal("overwriting image")
	}
	data[sheetPoint{"Data", 2, 3}] = sheetValue{entered: "hyperlink", effective: "hyperlink", rich: true}
	if _, err = planSheetsUpsert(r, data, row, "id", []string{"value"}); err == nil {
		t.Fatal("overwriting rich text")
	}
	data[sheetPoint{"Data", 2, 3}] = sheetValue{effective: float64(3)}
	if _, err = planSheetsUpsert(r, data, row, "id", []string{"value"}); err == nil {
		t.Fatal("overwriting spill")
	}
	data[sheetPoint{"Data", 3, 2}] = sheetValue{effective: ""}
	if _, err = planSheetsUpsert(r, data, []sheetsUpsertRow{{"id": "new"}}, "id", []string{"value"}); err == nil {
		t.Fatal("used generated key")
	}
	if err = json.Unmarshal([]byte(`[{"id":"x","id":"y"}]`), &row); err == nil {
		t.Fatal("duplicate input field")
	}
}

func TestSheetsUpsertLiteralKey(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:B2")
	values := upsertGrid(r, [][]any{{"id", "value"}, {"=sku", "old"}})
	plan, err := planSheetsUpsert(r, values, []sheetsUpsertRow{{"id": "=sku", "value": "=literal"}}, "id", []string{"value"})
	if err != nil || len(plan.Updates) != 1 || plan.Matched != 1 {
		t.Fatalf("literal key: %+v %v", plan, err)
	}
}

func TestSheetsUpsertRefusesChipKey(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:B2")
	values := upsertGrid(r, [][]any{{"id", "value"}, {"@", "old"}})
	values[sheetPoint{"Data", 2, 1}] = sheetValue{chip: true, entered: "@", effective: "@"}
	if _, err := planSheetsUpsert(r, values, []sheetsUpsertRow{{"id": "@", "value": "replace"}}, "id", []string{"value"}); err == nil {
		t.Fatal("matched chip")
	}
}

func TestSheetsUpsertRejectsLossyInput(t *testing.T) {
	for _, raw := range []string{`{"id":"a\uD800"}`, `{"\uDC00":"a"}`, `{"id":"x","value":9007199254740993}`, `{"id":"x","value":-9007199254740993}`} {
		var row sheetsUpsertRow
		if json.Unmarshal([]byte(raw), &row) == nil {
			t.Fatal("lossy JSON accepted")
		}
	}
}

func TestSheetsUpsertBlankSpillOutsideSelection(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:C5")
	grid := upsertGrid(r, [][]any{{"id", "state", "notes"}, {"a", "old"}})
	grid[sheetPoint{"Data", 3, 3}] = sheetValue{effective: ""}
	plan, err := planSheetsUpsert(r, grid, []sheetsUpsertRow{{"id": "a", "state": "new"}, {"id": "b", "state": "open"}}, "id", []string{"state"})
	if err != nil || len(plan.Updates) != 3 || plan.Updates[1].Range != "Data!A3" {
		t.Fatalf("unexpected plan: %+v %v", plan, err)
	}
}

func TestSheetsUpsertOmittedBlankSpill(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:B4")
	data := upsertGrid(r, [][]any{{"id", "state"}, {"001"}, {"002"}})
	data[sheetPoint{"Data", 2, 2}] = sheetValue{formula: `=ARRAYFORMULA(IF(A2:A3="001","derived",))`, effective: "derived"}
	if _, err := planSheetsUpsert(r, data, []sheetsUpsertRow{{"id": "002", "state": "new"}}, "id", []string{"state"}); err == nil {
		t.Fatal("overwriting provider-omitted blank array result")
	}
}

func TestSheetsUpsertLeavesAnnotatedRowsAlone(t *testing.T) {
	r, _ := sheetsa1.Parse("Data!A1:C9")
	grid := upsertGrid(r, [][]any{{"id", "state", "notes"}, {"a", "old"}})
	grid[sheetPoint{"Data", 3, 3}] = sheetValue{note: "review"}
	plan, err := planSheetsUpsert(r, grid, []sheetsUpsertRow{{"id": "b", "state": "open"}}, "id", []string{"state"})
	if err != nil || len(plan.Updates) != 2 || plan.Updates[0].Range != "Data!A4" {
		t.Fatalf("unexpected plan: %+v %v", plan, err)
	}
}
