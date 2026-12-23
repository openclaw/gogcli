package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"

	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/sheetsa1"
)

type sheetPoint struct {
	sheet    string
	row, col int
}

func (p sheetPoint) address() string { return sheetsa1.FormatCell(p.sheet, p.row, p.col) }

type sheetValue struct {
	entered, effective any
	opaque, rich, chip bool
	formula, note      string
}

func (v sheetValue) generated() bool { return v.entered == nil && v.effective != nil }

type sheetValueGrid map[sheetPoint]sheetValue

func sheetScalar(v *sheets.ExtendedValue) any {
	switch {
	case v == nil:
		return nil
	case v.StringValue != nil:
		return *v.StringValue
	case v.BoolValue != nil:
		return *v.BoolValue
	case v.NumberValue != nil:
		return *v.NumberValue
	case v.FormulaValue != nil:
		return *v.FormulaValue
	case v.ErrorValue != nil:
		return v.ErrorValue
	}
	return nil
}

func sheetsPreviewValue(value any) string {
	b, _ := json.Marshal(value)
	return string(b)
}

type sheetSnapshot struct {
	cells sheetValueGrid
	ids   map[string]int64
}

func readSheetValueGrid(ctx context.Context, svc *sheets.Service, id string, ranges []string) (*sheetSnapshot, error) {
	grid := &sheetSnapshot{cells: sheetValueGrid{}, ids: map[string]int64{}}
	for len(ranges) > 0 {
		needed := map[sheetPoint][]sheetsa1.Range{}
		size, n := 0, 0
		for _, a1 := range ranges {
			size += len(url.QueryEscape(a1)) + 8
			if size > 7000 && n > 0 {
				break
			}
			r, err := sheetsa1.Parse(a1)
			if err != nil {
				return nil, err
			}
			start := sheetPoint{r.SheetName, r.StartRow, r.StartCol}
			needed[start] = append(needed[start], r)
			n++
		}
		response, err := svc.Spreadsheets.Get(id).Ranges(ranges[:n]...).IncludeGridData(true).
			Fields("sheets(properties(sheetId,title,gridProperties(rowCount,columnCount)),merges,data(startRow,startColumn,rowData(values(pivotTable,dataSourceTable,dataSourceFormula,userEnteredValue,effectiveValue,note,textFormatRuns(startIndex),chipRuns(startIndex)))))").Context(ctx).Do()
		if err != nil {
			return nil, err
		}
		for _, sheet := range response.Sheets {
			if sheet == nil || sheet.Properties == nil {
				continue
			}
			if old, ok := grid.ids[sheet.Properties.Title]; ok && old != sheet.Properties.SheetId {
				return nil, fmt.Errorf("sheet changed during read")
			}
			grid.ids[sheet.Properties.Title] = sheet.Properties.SheetId
			for _, block := range sheet.Data {
				if block == nil {
					continue
				}
				start := sheetPoint{sheet.Properties.Title, int(block.StartRow) + 1, int(block.StartColumn) + 1}
				for _, r := range needed[start] {
					for _, merged := range sheet.Merges {
						if merged != nil && merged.StartRowIndex < int64(r.EndRow) && merged.EndRowIndex >= int64(r.StartRow) && merged.StartColumnIndex < int64(r.EndCol) && merged.EndColumnIndex >= int64(r.StartCol) {
							return nil, fmt.Errorf("range starting at %s intersects merged cells", start.address())
						}
					}
					bounds := sheet.Properties.GridProperties
					if bounds == nil || r.EndRow > int(bounds.RowCount) || r.EndCol > int(bounds.ColumnCount) {
						return nil, fmt.Errorf("range starting at %s exceeds sheet grid; resize the sheet or use a smaller range", start.address())
					}
				}
				delete(needed, start)
				for i, row := range block.RowData {
					if row == nil {
						continue
					}
					for j, cell := range row.Values {
						if cell == nil {
							continue
						}
						if cell.PivotTable != nil || cell.DataSourceTable != nil || cell.DataSourceFormula != nil {
							return nil, fmt.Errorf("range starting at %s contains a pivot or connected data source", start.address())
						}
						if cell.UserEnteredValue == nil && cell.EffectiveValue == nil && cell.Note == "" {
							continue
						}
						v := sheetValue{note: cell.Note, rich: len(cell.TextFormatRuns) > 0, chip: len(cell.ChipRuns) > 0, entered: sheetScalar(cell.UserEnteredValue), effective: sheetScalar(cell.EffectiveValue)}
						v.opaque = cell.UserEnteredValue != nil && v.entered == nil || cell.EffectiveValue != nil && v.effective == nil
						if cell.UserEnteredValue != nil && cell.UserEnteredValue.FormulaValue != nil {
							v.formula = *cell.UserEnteredValue.FormulaValue
						}
						grid.cells[sheetPoint{start.sheet, start.row + i, start.col + j}] = v
					}
				}
			}
		}
		for point := range needed {
			return nil, fmt.Errorf("missing sheet grid starting at %s; use the exact sheet title and capitalization", point.address())
		}
		ranges = ranges[n:]
	}
	return grid, nil
}

func (grid *sheetSnapshot) submit(ctx context.Context, svc *sheets.Service, id string, updates []*sheets.ValueRange) error {
	batch := &sheets.BatchUpdateSpreadsheetRequest{}
	for _, update := range updates {
		r, err := sheetsa1.Parse(update.Range)
		if err != nil {
			return err
		}
		sheetID, ok := grid.ids[r.SheetName]
		if !ok || len(update.Values) != 1 || len(update.Values[0]) != 1 || r.StartRow != r.EndRow || r.StartCol != r.EndCol {
			return fmt.Errorf("invalid cell update at %s", update.Range)
		}
		cell := &sheets.CellData{}
		switch value := update.Values[0][0].(type) {
		case string:
			if value != "" {
				cell.UserEnteredValue = &sheets.ExtendedValue{StringValue: &value}
			}
		case float64:
			cell.UserEnteredValue = &sheets.ExtendedValue{NumberValue: &value}
		case bool:
			cell.UserEnteredValue = &sheets.ExtendedValue{BoolValue: &value}
		default:
			return fmt.Errorf("invalid cell value at %s", update.Range)
		}
		batch.Requests = append(batch.Requests, &sheets.Request{UpdateCells: &sheets.UpdateCellsRequest{
			Start: &sheets.GridCoordinate{SheetId: sheetID, RowIndex: int64(r.StartRow - 1), ColumnIndex: int64(r.StartCol - 1), ForceSendFields: []string{"SheetId", "RowIndex", "ColumnIndex"}},
			Rows:  []*sheets.RowData{{Values: []*sheets.CellData{cell}}}, Fields: "userEnteredValue",
		}})
	}
	_, err := svc.Spreadsheets.BatchUpdate(id, batch).Context(ctx).Do()
	return err
}
