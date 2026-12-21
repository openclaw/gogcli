package cmd

import (
	"context"
	"strings"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/sheetsa1"
	"github.com/openclaw/gogcli/internal/ui"
)

type SheetsNotesCmd struct {
	SpreadsheetID string `arg:"" name:"spreadsheetId" help:"Spreadsheet ID"`
	Range         string `arg:"" name:"range" help:"Range (A1 notation or named range name; e.g. Sheet1!A1:B10 or MyNamedRange)"`
}

func (c *SheetsNotesCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)

	spreadsheetID, rangeSpec, err := validateSheetsRangeTarget(c.SpreadsheetID, c.Range)
	if err != nil {
		return err
	}

	_, svc, err := requireSheetsService(ctx, flags)
	if err != nil {
		return err
	}

	resp, err := svc.Spreadsheets.Get(spreadsheetID).
		Ranges(rangeSpec).
		IncludeGridData(true).
		Fields("sheets(properties(title),data(startRow,startColumn,rowData(values(note,formattedValue))))").
		Do()
	if err != nil {
		return err
	}

	notes := []sheetsCellNote{}

	for pos, cell := range sheetCells(resp.Sheets) {
		if cell.Note == "" {
			continue
		}
		title := strings.TrimSpace(pos.title)
		notes = append(notes, sheetsCellNote{
			Sheet: title,
			A1:    sheetsa1.FormatCell(title, pos.row, pos.col),
			Row:   pos.row,
			Col:   pos.col,
			Value: cell.FormattedValue,
			Note:  cell.Note,
		})
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"spreadsheetId": spreadsheetID,
			"range":         rangeSpec,
			"notes":         notes,
		})
	}

	if len(notes) == 0 {
		u.Err().Println("No notes found")
		return nil
	}

	return outfmt.WriteTable(ctx, stdoutWriter(ctx), notes, sheetsNoteColumns())
}
