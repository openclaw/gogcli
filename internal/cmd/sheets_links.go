package cmd

import (
	"context"
	"strings"

	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/sheetsa1"
	"github.com/openclaw/gogcli/internal/ui"
)

// SheetsLinksCmd groups the hyperlink read (get) and write (set) subcommands.
// get is the default so the historical `gog sheets links <id> <range>` form
// keeps working unchanged.
type SheetsLinksCmd struct {
	Get SheetsLinksGetCmd `cmd:"" default:"withargs" aliases:"list,show" help:"Get cell hyperlinks from a range"`
	Set SheetsLinksSetCmd `cmd:"" name:"set" aliases:"write" help:"Set cell hyperlinks (rich-text links)"`
}

type SheetsLinksGetCmd struct {
	SpreadsheetID string `arg:"" name:"spreadsheetId" help:"Spreadsheet ID"`
	Range         string `arg:"" name:"range" help:"Range (eg. Sheet1!A1:B10)"`
}

func (c *SheetsLinksGetCmd) Run(ctx context.Context, flags *RootFlags) error {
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
		Fields("sheets(properties(title),data(startRow,startColumn,rowData(values(hyperlink,formattedValue,userEnteredFormat(textFormat(link(uri))),textFormatRuns(format(link(uri)))))))").
		Do()
	if err != nil {
		return err
	}

	links := []sheetsCellLink{}

	for pos, cell := range sheetCells(resp.Sheets) {
		for _, link := range extractCellLinks(cell) {
			title := strings.TrimSpace(pos.title)
			links = append(links, sheetsCellLink{
				Sheet: title,
				A1:    sheetsa1.FormatCell(title, pos.row, pos.col),
				Row:   pos.row,
				Col:   pos.col,
				Value: cell.FormattedValue,
				Link:  link,
			})
		}
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"spreadsheetId": spreadsheetID,
			"range":         rangeSpec,
			"links":         links,
		})
	}

	if len(links) == 0 {
		u.Err().Println("No links found")
		return nil
	}

	return outfmt.WriteTable(ctx, stdoutWriter(ctx), links, sheetsLinkColumns())
}

func extractCellLinks(cell *sheets.CellData) []string {
	if cell == nil {
		return nil
	}

	seen := make(map[string]struct{})
	links := make([]string, 0, 1)
	add := func(link string) {
		trimmed := strings.TrimSpace(link)
		if trimmed == "" {
			return
		}
		if _, ok := seen[trimmed]; ok {
			return
		}
		seen[trimmed] = struct{}{}
		links = append(links, trimmed)
	}

	add(cell.Hyperlink)

	if cell.UserEnteredFormat != nil && cell.UserEnteredFormat.TextFormat != nil && cell.UserEnteredFormat.TextFormat.Link != nil {
		add(cell.UserEnteredFormat.TextFormat.Link.Uri)
	}

	for _, run := range cell.TextFormatRuns {
		if run == nil || run.Format == nil || run.Format.Link == nil {
			continue
		}
		add(run.Format.Link.Uri)
	}

	return links
}
