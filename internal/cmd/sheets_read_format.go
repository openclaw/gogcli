package cmd

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/sheetsa1"
	"github.com/openclaw/gogcli/internal/ui"
)

type SheetsReadFormatCmd struct {
	SpreadsheetID string `arg:"" name:"spreadsheetId" help:"Spreadsheet ID"`
	Range         string `arg:"" name:"range" help:"Range (eg. Sheet1!A1:B10)"`
	Effective     bool   `name:"effective" help:"Read effective format instead of user-entered format"`
}

type sheetsCellFormat struct {
	Sheet  string             `json:"sheet"`
	A1     string             `json:"a1"`
	Row    int                `json:"row"`
	Col    int                `json:"col"`
	Value  string             `json:"value,omitempty"`
	Format *sheets.CellFormat `json:"format"`
}

func (c *SheetsReadFormatCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	spreadsheetID, rangeSpec, err := validateSheetsRangeTarget(c.SpreadsheetID, c.Range)
	if err != nil {
		return err
	}

	svc, err := sheetsService(ctx, account)
	if err != nil {
		return err
	}

	source := "userEnteredFormat"
	if c.Effective {
		source = "effectiveFormat"
	}

	resp, err := svc.Spreadsheets.Get(spreadsheetID).
		Ranges(rangeSpec).
		IncludeGridData(true).
		Fields(googleapi.Field(fmt.Sprintf("sheets(properties(title),data(startRow,startColumn,rowData(values(%s,formattedValue))))", source))).
		Do()
	if err != nil {
		return err
	}

	formats := make([]sheetsCellFormat, 0)
	for pos, cell := range sheetCells(resp.Sheets) {
		format := cell.UserEnteredFormat
		if c.Effective {
			format = cell.EffectiveFormat
		}
		if format == nil {
			continue
		}
		title := strings.TrimSpace(pos.title)
		formats = append(formats, sheetsCellFormat{
			Sheet:  title,
			A1:     sheetsa1.FormatCell(title, pos.row, pos.col),
			Row:    pos.row,
			Col:    pos.col,
			Value:  cell.FormattedValue,
			Format: format,
		})
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"spreadsheetId": spreadsheetID,
			"range":         rangeSpec,
			"source":        source,
			"formats":       formats,
		})
	}

	if len(formats) == 0 {
		u.Err().Linef("No %s found", source)
		return nil
	}

	return outfmt.WriteTable(ctx, stdoutWriter(ctx), formats, sheetsCellFormatColumns())
}
