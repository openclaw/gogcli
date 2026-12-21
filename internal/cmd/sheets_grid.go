package cmd

import (
	"iter"

	"google.golang.org/api/sheets/v4"
)

type sheetCellPosition struct {
	title    string
	row, col int
}

// Grid offsets are zero-based. A missing row or cell still occupies its
// position when converting the remaining entries to one-based coordinates.
func sheetCells(tabs []*sheets.Sheet) iter.Seq2[sheetCellPosition, *sheets.CellData] {
	return func(yield func(sheetCellPosition, *sheets.CellData) bool) {
		for _, sheet := range tabs {
			if sheet == nil {
				continue
			}
			title := ""
			if sheet.Properties != nil {
				title = sheet.Properties.Title
			}
			for _, data := range sheet.Data {
				if data == nil {
					continue
				}
				for ri, row := range data.RowData {
					if row == nil {
						continue
					}
					for ci, cell := range row.Values {
						if cell == nil {
							continue
						}
						pos := sheetCellPosition{title: title, row: int(data.StartRow) + ri + 1, col: int(data.StartColumn) + ci + 1}
						if !yield(pos, cell) {
							return
						}
					}
				}
			}
		}
	}
}
