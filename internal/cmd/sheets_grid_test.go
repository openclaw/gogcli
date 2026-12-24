package cmd

import (
	"slices"
	"testing"

	"google.golang.org/api/sheets/v4"
)

func TestSheetCellsSparseBlocks(t *testing.T) {
	first := &sheets.CellData{DataValidation: &sheets.DataValidationRule{}}
	second, third := &sheets.CellData{}, &sheets.CellData{}
	tabs := []*sheets.Sheet{
		nil,
		{Properties: &sheets.SheetProperties{Title: " Tab "}, Data: []*sheets.GridData{
			nil,
			{StartRow: 4, StartColumn: 2, RowData: []*sheets.RowData{nil, {Values: []*sheets.CellData{nil, first}}}},
			{StartRow: 1, RowData: []*sheets.RowData{{Values: []*sheets.CellData{second}}}},
		}},
		{Data: []*sheets.GridData{{RowData: []*sheets.RowData{{Values: []*sheets.CellData{third}}}}}},
	}
	var positions []sheetCellPosition
	var cells []*sheets.CellData
	for pos, cell := range sheetCells(tabs) {
		positions = append(positions, pos)
		cells = append(cells, cell)
	}
	want := []sheetCellPosition{{" Tab ", 6, 4}, {" Tab ", 2, 1}, {"", 1, 1}}
	if !slices.Equal(positions, want) || !slices.Equal(cells, []*sheets.CellData{first, second, third}) {
		t.Fatalf("positions %v, cells %v", positions, cells)
	}
	rules := collectCellValidations(&sheets.Spreadsheet{Sheets: tabs})
	if len(rules) != 1 || rules[0].Sheet != " Tab " || rules[0].Row != 6 || rules[0].Col != 4 {
		t.Fatalf("unexpected validation position: %+v", rules)
	}
	for _, cell := range sheetCells(tabs) {
		if cell != first {
			t.Fatal("expected the first populated cell")
		}
		break
	}
}
