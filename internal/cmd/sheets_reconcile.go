package cmd

import (
	"context"
	"fmt"
	"maps"
	"math"
	"reflect"
	"strings"
	"unicode/utf8"

	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/sheetsa1"
	"github.com/openclaw/gogcli/internal/sheetsvalues"
	"github.com/openclaw/gogcli/internal/ui"
)

type SheetsReconcileCmd struct {
	SpreadsheetID string `arg:"" name:"spreadsheetId" help:"Spreadsheet ID or URL"`
	DataJSON      string `name:"data-json" required:"" help:"ValueRange array, @file, or @-; null skips a cell, empty string clears it"`
	Apply         bool   `name:"apply" help:"Apply differences after rereading the target; default only previews"`
}

type sheetsCellChange struct {
	Range   string `json:"range"`
	Before  any    `json:"before"`
	Formula string `json:"formula,omitempty"`
	After   any    `json:"after"`
}

func (c *SheetsReconcileCmd) Run(ctx context.Context, flags *RootFlags) error {
	id := normalizeGoogleID(strings.TrimSpace(c.SpreadsheetID))
	if id == "" {
		return usage("empty spreadsheetId")
	}
	data, err := parseSheetsValueRanges(c.DataJSON, stdinReader(ctx), sheetsvalues.DecodeRanges)
	if err != nil {
		return err
	}
	if validationErr := validateSheetsReconcileRanges(data); validationErr != nil {
		return usage(validationErr.Error())
	}
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	svc, err := sheetsService(ctx, account)
	if err != nil {
		return err
	}
	before, err := readSheetsReconcile(ctx, svc, id, data)
	if err != nil {
		return err
	}
	changes := diffSheetsReconcile(data, before.cells)
	for point, value := range before.cells {
		if value.opaque || value.chip || value.rich {
			return fmt.Errorf("cannot reconcile unsupported content, chips or rich text at %s; use null to skip it", point.address())
		}
		if value.generated() {
			return fmt.Errorf("cannot reconcile generated result at %s; use null to skip it", point.address())
		}
	}
	result := map[string]any{"spreadsheetId": id, "changes": changes, "applied": false, "verified": false}
	apply := c.Apply && (flags == nil || !flags.DryRun)
	if !apply {
		return writeSheetsReconcileResult(ctx, result, len(changes), false)
	}
	current, err := readSheetsReconcile(ctx, svc, id, data)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(before, current) {
		return fmt.Errorf("target changed during planning; no writes submitted, preview again")
	}
	if len(changes) > 0 {
		updates := make([]*sheets.ValueRange, 0, len(changes))
		for _, change := range changes {
			updates = append(updates, &sheets.ValueRange{Range: change.Range, Values: [][]any{{change.After}}})
		}
		err = before.submit(ctx, svc, id, updates)
		if err != nil {
			return fmt.Errorf("apply differences (completion may be unknown; preview before retrying): %w", err)
		}
	}
	after, err := readSheetsReconcile(ctx, svc, id, data)
	if err != nil {
		return fmt.Errorf("values submitted but readback failed: %w", err)
	}
	if !maps.Equal(before.ids, after.ids) {
		return fmt.Errorf("sheet identity changed after submission; inspect the affected cells")
	}
	mismatches := diffSheetsReconcile(data, after.cells)
	result["applied"] = true
	result["verified"] = len(mismatches) == 0
	result["mismatches"] = mismatches
	if err := writeSheetsReconcileResult(ctx, result, len(changes), true); err != nil {
		return err
	}
	if len(mismatches) > 0 {
		return fmt.Errorf("readback differs in %d cells; changes were already submitted; preview again before retrying", len(mismatches))
	}
	return nil
}

func validateSheetsReconcileRanges(data []*sheets.ValueRange) error {
	if len(data) == 0 {
		return fmt.Errorf("empty data")
	}
	seen := map[string]bool{}
	for _, vr := range data {
		if strings.ContainsRune(vr.Range, utf8.RuneError) {
			return fmt.Errorf("invalid Unicode or replacement character in range")
		}
		r, err := sheetsa1.Parse(vr.Range)
		if err != nil || r.SheetName == "" || r.StartRow < 1 || r.StartCol < 1 || r.EndRow < 1 || r.EndCol < 1 {
			return fmt.Errorf("each range must be a bounded A1 rectangle including its sheet name")
		}
		if vr.MajorDimension != "" && vr.MajorDimension != "ROWS" {
			return fmt.Errorf("only ROWS major dimension is supported")
		}
		if len(vr.Values) > r.EndRow-r.StartRow+1 {
			return fmt.Errorf("values exceed range %s", vr.Range)
		}
		for i, row := range vr.Values {
			if len(row) > r.EndCol-r.StartCol+1 {
				return fmt.Errorf("values exceed range %s", vr.Range)
			}
			for j, value := range row {
				if value == nil {
					continue
				}
				switch x := value.(type) {
				case string:
					if strings.ContainsRune(x, utf8.RuneError) {
						return fmt.Errorf("invalid Unicode or replacement character in value")
					}
				case float64:
					if math.Abs(x) >= 1<<53 {
						return fmt.Errorf("number exceeds safe precision; supply large identifiers as strings")
					}
				case bool:
				default:
					return fmt.Errorf("values must be strings, numbers, booleans, or null")
				}
				cell := sheetsa1.FormatCell(r.SheetName, r.StartRow+i, r.StartCol+j)
				key := strings.ToLower(cell)
				if seen[key] {
					return fmt.Errorf("overlapping input cell %s", cell)
				}
				seen[key] = true
			}
		}
	}
	if len(seen) == 0 {
		return fmt.Errorf("no values to reconcile")
	}
	return nil
}

func reconcileReadRanges(data []*sheets.ValueRange) []string {
	ranges := make([]string, 0, len(data))
	for _, vr := range data {
		r, _ := sheetsa1.Parse(vr.Range)
		firstRow, firstCol, lastRow, lastCol := r.EndRow, r.EndCol, 0, 0
		for i, row := range vr.Values {
			for j, value := range row {
				if value == nil {
					continue
				}
				firstRow = min(firstRow, r.StartRow+i)
				lastRow = max(lastRow, r.StartRow+i)
				firstCol = min(firstCol, r.StartCol+j)
				lastCol = max(lastCol, r.StartCol+j)
			}
		}
		if lastRow == 0 {
			continue
		}
		a1 := sheetsa1.FormatCell(r.SheetName, firstRow, firstCol)
		if firstRow != lastRow || firstCol != lastCol {
			a1 += ":" + sheetsa1.FormatCell("", lastRow, lastCol)
		}
		ranges = append(ranges, a1)
	}
	return ranges
}

func readSheetsReconcile(ctx context.Context, svc *sheets.Service, id string, data []*sheets.ValueRange) (*sheetSnapshot, error) {
	ranges := reconcileReadRanges(data)
	grid, err := readSheetValueGrid(ctx, svc, id, ranges)
	if err != nil {
		return nil, err
	}
	requested := sheetValueGrid{}
	eachSheetsDesired(data, func(p sheetPoint, _ any) { requested[p] = grid.cells[p] })
	grid.cells = requested
	return grid, nil
}

func eachSheetsDesired(data []*sheets.ValueRange, visit func(sheetPoint, any)) {
	for _, vr := range data {
		r, _ := sheetsa1.Parse(vr.Range)
		for i, row := range vr.Values {
			for j, desired := range row {
				if desired != nil {
					visit(sheetPoint{r.SheetName, r.StartRow + i, r.StartCol + j}, desired)
				}
			}
		}
	}
}

func diffSheetsReconcile(data []*sheets.ValueRange, current sheetValueGrid) []sheetsCellChange {
	changes := []sheetsCellChange{}
	eachSheetsDesired(data, func(p sheetPoint, desired any) {
		v := current[p]
		before := v.effective
		if before == nil {
			before = ""
		}
		if !reflect.DeepEqual(before, desired) || desired == "" && (v.formula != "" || v.generated() || v.entered != nil || v.opaque) {
			changes = append(changes, sheetsCellChange{Range: p.address(), Before: before, After: desired, Formula: v.formula})
		}
	})
	return changes
}

func writeSheetsReconcileResult(ctx context.Context, result map[string]any, count int, applied bool) error {
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), result)
	}
	for _, change := range result["changes"].([]sheetsCellChange) {
		ui.FromContext(ctx).Out().Linef("%s\t%s\t%s\tformula=%s", tsvSafeValue(change.Range), sheetsPreviewValue(change.Before), sheetsPreviewValue(change.After), sheetsPreviewValue(change.Formula))
	}
	if mismatches, ok := result["mismatches"].([]sheetsCellChange); ok && len(mismatches) > 0 {
		for _, change := range mismatches {
			ui.FromContext(ctx).Out().Linef("mismatch\t%s\tactual=%v\tdesired=%v", tsvSafeValue(change.Range), sheetsPreviewValue(change.Before), sheetsPreviewValue(change.After))
		}
		ui.FromContext(ctx).Out().Linef("Changes were already submitted; preview again before retrying.")
	}
	ui.FromContext(ctx).Out().Linef("changes\t%d\napplied\t%t\nverified\t%v", count, applied, result["verified"])
	return nil
}
