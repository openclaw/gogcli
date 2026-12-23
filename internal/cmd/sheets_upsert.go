package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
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

type SheetsUpsertCmd struct {
	SpreadsheetID string `arg:"" name:"spreadsheetId" help:"Spreadsheet ID or URL"`
	Range         string `arg:"" name:"range" help:"Bounded table range including its header row and sheet name"`
	Key           string `name:"key" required:"" help:"Unique string key column header"`
	Columns       string `name:"columns" required:"" help:"Comma-separated column headers to update (key is immutable on existing rows)"`
	Apply         bool   `name:"apply" help:"Apply the changes after rereading the table; default only previews"`
	RowsJSON      string `name:"rows-json" required:"" help:"Array of objects keyed by header names, inline or @file; null skips a field"`
}

type sheetsUpsertPlan struct {
	Updates  []*sheets.ValueRange `json:"updates"`
	Inserted int                  `json:"inserted"`
	Matched  int                  `json:"matched"`
}

func (c *SheetsUpsertCmd) Run(ctx context.Context, flags *RootFlags) error {
	id := normalizeGoogleID(strings.TrimSpace(c.SpreadsheetID))
	if id == "" {
		return usage("empty spreadsheetId")
	}
	tableRange := cleanRange(c.Range)
	r, err := sheetsa1.Parse(tableRange)
	if err != nil || r.SheetName == "" || r.StartRow < 1 || r.EndRow < 1 || r.StartCol < 1 || r.EndCol < 1 {
		return usage("range must be a bounded A1 rectangle including the header row and sheet name")
	}
	b, err := resolveInlineOrFileBytes(c.RowsJSON, stdinReader(ctx))
	if err != nil {
		return err
	}
	var rows []sheetsUpsertRow
	if decodeErr := json.Unmarshal(b, &rows); decodeErr != nil {
		return usagef("invalid rows JSON: %v", decodeErr)
	}
	if len(rows) == 0 {
		return usage("rows must not be empty")
	}
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	svc, err := sheetsService(ctx, account)
	if err != nil {
		return err
	}
	read := func() (*sheetSnapshot, error) { return readSheetValueGrid(ctx, svc, id, []string{tableRange}) }
	current, err := read()
	if err != nil {
		return err
	}
	plan, err := planSheetsUpsert(r, current.cells, rows, c.Key, strings.Split(c.Columns, ","))
	if err != nil {
		return usage(err.Error())
	}
	dryRun := !c.Apply || flags != nil && flags.DryRun
	if !dryRun && len(plan.Updates) > 0 {
		latest, readErr := read()
		if readErr != nil {
			return readErr
		}
		if !reflect.DeepEqual(current, latest) {
			return fmt.Errorf("table changed during planning; no updates submitted")
		}
		err = current.submit(ctx, svc, id, plan.Updates)
		if err != nil {
			return fmt.Errorf("submit upsert (completion may be unknown; read the table before retrying): %w", err)
		}
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"spreadsheetId": id, "applied": !dryRun, "plan": plan})
	}
	for _, change := range plan.Updates {
		ui.FromContext(ctx).Out().Linef("%s\t%s", tsvSafeValue(change.Range), sheetsPreviewValue(change.Values[0][0]))
	}
	ui.FromContext(ctx).Out().Linef("matched\t%d\ninserted\t%d\ncells\t%d\napplied\t%t", plan.Matched, plan.Inserted, len(plan.Updates), !dryRun)
	return nil
}

type sheetsUpsertRow map[string]any

func (row *sheetsUpsertRow) UnmarshalJSON(data []byte) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return fmt.Errorf("each row must be an object")
	}
	parsed := sheetsUpsertRow{}
	for d.More() {
		token, err := d.Token()
		if err != nil {
			return err
		}
		name, ok := token.(string)
		if !ok || strings.ContainsRune(name, utf8.RuneError) {
			return fmt.Errorf("invalid field name or Unicode replacement character")
		}
		if _, ok := parsed[name]; ok {
			return fmt.Errorf("duplicate input field %q", name)
		}
		var value any
		if err := d.Decode(&value); err != nil {
			return err
		}
		switch x := value.(type) {
		case string:
			if strings.ContainsRune(x, utf8.RuneError) {
				return fmt.Errorf("invalid Unicode or replacement character in field %q", name)
			}
		case json.Number:
			number, numberErr := sheetsvalues.CellNumber(x)
			if numberErr != nil {
				return numberErr
			}
			value = number
			if math.Abs(number) >= 1<<53 {
				return fmt.Errorf("number in %q exceeds safe precision; supply large identifiers as strings", name)
			}
		}
		parsed[name] = value
	}
	*row = parsed
	return nil
}

func planSheetsUpsert(r sheetsa1.Range, current sheetValueGrid, rows []sheetsUpsertRow, key string, columns []string) (sheetsUpsertPlan, error) {
	plan := sheetsUpsertPlan{Updates: []*sheets.ValueRange{}}
	table, err := indexSheetsUpsert(r, current, key, columns)
	if err != nil {
		return plan, err
	}
	next := table.next
	possibleSpill := func(point sheetPoint) bool {
		for col, row := range table.formulaRows {
			if col <= point.col && row <= point.row {
				return true
			}
		}
		return false
	}
	seen := map[string]bool{}
	add := func(point sheetPoint, value any) {
		plan.Updates = append(plan.Updates, &sheets.ValueRange{Range: point.address(), Values: [][]any{{value}}})
	}
	for _, record := range rows {
		value, ok := record[key].(string)
		if !ok || value == "" || seen[value] {
			return plan, fmt.Errorf("missing, non-string, or duplicate input key %q", value)
		}
		seen[value] = true
		for name, v := range record {
			if name != key && !table.selected[name] {
				return plan, fmt.Errorf("input field %q is not selected", name)
			}
			switch v.(type) {
			case nil, string, float64, bool:
			default:
				return plan, fmt.Errorf("field %q must be a scalar or null", name)
			}
		}
		index, found := table.keys[value]
		if !found {
			index = next
			next++
			if index > r.EndRow {
				return plan, fmt.Errorf("new rows exceed destination range; enlarge its row bound")
			}
			keyPoint := sheetPoint{r.SheetName, index, table.keyCol}
			if _, occupied := current[keyPoint]; occupied || possibleSpill(keyPoint) {
				return plan, fmt.Errorf("cannot insert key over existing array results at %s", keyPoint.address())
			}
			add(keyPoint, value)
			plan.Inserted++
		} else {
			plan.Matched++
		}
		for _, name := range columns {
			v, present := record[name]
			if !present || v == nil {
				continue
			}
			point := sheetPoint{r.SheetName, index, table.headers[name]}
			currentCell := current[point]
			if currentCell.opaque || currentCell.generated() || currentCell.formula != "" {
				return plan, fmt.Errorf("cannot update formula or generated result or unsupported cell content at %s", point.address())
			}
			if currentCell.entered == v && v != "" || currentCell.entered == nil && v == "" {
				continue
			}
			if currentCell.entered == nil && possibleSpill(point) {
				return plan, fmt.Errorf("cannot distinguish blank cell %s from array results; exclude spill columns", point.address())
			}
			if currentCell.rich || currentCell.chip {
				return plan, fmt.Errorf("cannot replace rich text or chips at %s", point.address())
			}
			add(point, v)
		}
	}
	return plan, nil
}

type sheetsUpsertIndex struct {
	headers, keys map[string]int
	selected      map[string]bool
	keyCol, next  int
	formulaRows   map[int]int
}

func indexSheetsUpsert(r sheetsa1.Range, current sheetValueGrid, key string, columns []string) (*sheetsUpsertIndex, error) {
	if len(current) == 0 {
		return nil, fmt.Errorf("destination header row is empty")
	}
	headers := map[string]int{}
	populated := map[int]bool{}
	formulaRows := map[int]int{}
	next := r.StartRow + 1
	for point, cell := range current {
		if cell.formula != "" && (formulaRows[point.col] == 0 || point.row < formulaRows[point.col]) {
			formulaRows[point.col] = point.row
		}
		if point.row != r.StartRow {
			if cell.note != "" {
				next = max(next, point.row+1)
				if cell.entered == nil && cell.effective == nil && !cell.opaque {
					continue
				}
			}
			if cell.generated() && cell.effective == "" && !cell.opaque && !cell.chip && !cell.rich {
				continue
			}
			populated[point.row] = true
			next = max(next, point.row+1)
			continue
		}
		name, ok := cell.entered.(string)
		if cell.formula != "" || cell.chip || cell.generated() {
			return nil, fmt.Errorf("header at %s must be literal", point.address())
		}
		if !ok || name == "" {
			continue
		}
		if _, exists := headers[name]; exists {
			return nil, fmt.Errorf("duplicate header %q", name)
		}
		headers[name] = point.col
	}
	keyCol, exists := headers[key]
	if !exists {
		return nil, fmt.Errorf("key header %q not found", key)
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("--columns must not be empty")
	}
	selected := map[string]bool{}
	for _, name := range columns {
		if _, exists := headers[name]; !exists || name == key || selected[name] {
			return nil, fmt.Errorf("unknown, duplicate, or key column %q", name)
		}
		selected[name] = true
	}
	keys := map[string]int{}
	for index := range populated {
		cell := current[sheetPoint{r.SheetName, index, keyCol}]
		value, ok := cell.entered.(string)
		if !ok || value == "" || cell.chip || cell.formula != "" {
			return nil, fmt.Errorf("row %d must have a literal string key; check for array results", index)
		}
		if _, exists := keys[value]; exists {
			return nil, fmt.Errorf("duplicate destination key %q", value)
		}
		keys[value] = index
	}
	return &sheetsUpsertIndex{headers: headers, keys: keys, selected: selected, keyCol: keyCol, next: next, formulaRows: formulaRows}, nil
}
