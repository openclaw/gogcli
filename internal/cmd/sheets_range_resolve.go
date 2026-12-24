package cmd

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/api/googleapi"
	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/selectorutil"
	"github.com/openclaw/gogcli/internal/sheetsa1"
)

func validateSheetsRangeTarget(rawSpreadsheetID, rawRange string) (string, string, error) {
	spreadsheetID := normalizeGoogleID(strings.TrimSpace(rawSpreadsheetID))
	rangeSpec := cleanRange(rawRange)
	if spreadsheetID == "" {
		return "", "", usage("empty spreadsheetId")
	}
	if strings.TrimSpace(rangeSpec) == "" {
		return "", "", usage("empty range")
	}
	return spreadsheetID, rangeSpec, nil
}

type spreadsheetRangeCatalog struct {
	SheetIDsByTitle       map[string]int64
	SheetTitlesByID       map[int64]string
	BasicFiltersBySheetID map[int64]*sheets.BasicFilter
	NamedRanges           []*sheets.NamedRange
	Sheets                []*sheets.SheetProperties
}

func fetchSpreadsheetRangeCatalog(ctx context.Context, svc *sheets.Service, spreadsheetID string) (*spreadsheetRangeCatalog, error) {
	return fetchSpreadsheetRangeCatalogInternal(ctx, svc, spreadsheetID, false)
}

func fetchSpreadsheetRangeCatalogWithBasicFilters(ctx context.Context, svc *sheets.Service, spreadsheetID string) (*spreadsheetRangeCatalog, error) {
	return fetchSpreadsheetRangeCatalogInternal(ctx, svc, spreadsheetID, true)
}

func fetchSpreadsheetRangeCatalogInternal(ctx context.Context, svc *sheets.Service, spreadsheetID string, includeBasicFilters bool) (*spreadsheetRangeCatalog, error) {
	fields := googleapi.Field("sheets(properties(sheetId,title,index,gridProperties(rowCount,columnCount))),namedRanges(namedRangeId,name,range)")
	if includeBasicFilters {
		fields = googleapi.Field("sheets(properties(sheetId,title,index,gridProperties(rowCount,columnCount)),basicFilter(range)),namedRanges(namedRangeId,name,range)")
	}
	resp, err := fetchSheetsMutationMetadata(ctx, svc, spreadsheetID, fields)
	if err != nil {
		return nil, fmt.Errorf("get spreadsheet metadata: %w", err)
	}

	idsByTitle := make(map[string]int64, len(resp.Sheets))
	titlesByID := make(map[int64]string, len(resp.Sheets))
	basicFiltersBySheetID := make(map[int64]*sheets.BasicFilter)
	props := make([]*sheets.SheetProperties, 0, len(resp.Sheets))
	for _, sh := range resp.Sheets {
		if sh == nil || sh.Properties == nil {
			continue
		}
		props = append(props, sh.Properties)
		// Keep exact title bytes for map key parity with parsed quoted A1 names.
		title := sh.Properties.Title
		if title == "" {
			continue
		}
		idsByTitle[title] = sh.Properties.SheetId
		titlesByID[sh.Properties.SheetId] = title
		if sh.BasicFilter != nil {
			basicFiltersBySheetID[sh.Properties.SheetId] = sh.BasicFilter
		}
	}

	return &spreadsheetRangeCatalog{
		SheetIDsByTitle:       idsByTitle,
		SheetTitlesByID:       titlesByID,
		BasicFiltersBySheetID: basicFiltersBySheetID,
		NamedRanges:           resp.NamedRanges,
		Sheets:                props,
	}, nil
}

// resolveGridRangeWithCatalog accepts either:
// - A1 notation with sheet name (e.g. Sheet1!A1:B2), or
// - a named range name (e.g. MyNamedRange)
func resolveGridRangeWithCatalog(input string, catalog *spreadsheetRangeCatalog, label string) (*sheets.GridRange, error) {
	in := cleanRange(strings.TrimSpace(input))
	if in == "" {
		return nil, usagef("empty %s range", label)
	}
	if catalog == nil {
		return nil, fmt.Errorf("missing spreadsheet range catalog")
	}

	// If the user provided an A1 reference with a sheet name, keep existing
	// behavior (and error messages) for A1 parsing.
	if strings.Contains(in, "!") {
		r, err := parseSheetRange(in, label)
		if err != nil {
			return nil, err
		}
		grid, err := gridRangeFromMap(r, catalog.SheetIDsByTitle, label)
		if err != nil {
			return nil, err
		}
		return grid, nil
	}

	// Try resolving as a named range name (case-insensitive exact match).
	nr, found, err := resolveNamedRangeByNameOrID(in, catalog.NamedRanges)
	if err != nil {
		return nil, err
	}
	if found && nr != nil && nr.Range != nil {
		// Make sure sheetId is always sent even when it's 0.
		gr := *nr.Range
		needSheetID := true
		for _, f := range gr.ForceSendFields {
			if f == "SheetId" {
				needSheetID = false
				break
			}
		}
		if needSheetID {
			gr.ForceSendFields = append(slices.Clone(gr.ForceSendFields), "SheetId")
		}
		return &gr, nil
	}

	// If it looks like A1 but doesn't include a sheet name, preserve the prior
	// strict requirement for A1-with-sheet ranges for GridRange-based operations.
	if _, a1Err := sheetsa1.Parse(in); a1Err == nil {
		return nil, usagef("%s range must include a sheet name (e.g. Sheet1!A1:B2) or be a named range", label)
	}

	return nil, usagef("unknown named range %q", in)
}

// resolveNamedRangeByNameOrID finds a named range by:
// - exact ID match, or
// - case-insensitive exact name match (errors if ambiguous).
//
// It returns found=false when no matches exist.
func resolveNamedRangeByNameOrID(input string, namedRanges []*sheets.NamedRange) (*sheets.NamedRange, bool, error) {
	in := strings.TrimSpace(input)
	if in == "" {
		return nil, false, nil
	}

	options := make([]selectorutil.Match, 0, len(namedRanges))
	for _, nr := range namedRanges {
		if nr == nil {
			continue
		}
		options = append(options, selectorutil.Match{
			ID:   strings.TrimSpace(nr.NamedRangeId),
			Name: strings.TrimSpace(nr.Name),
		})
	}

	match, found, ambiguous := selectorutil.FindByIDOrCaseFoldName(in, options)
	if !found {
		if len(ambiguous) > 0 {
			parts := make([]string, 0, len(ambiguous))
			for _, match := range ambiguous {
				label := match.Name
				if label == "" {
					label = "(unnamed)"
				}
				parts = append(parts, fmt.Sprintf("%s (%s)", label, match.ID))
			}
			return nil, false, usagef("ambiguous named range %q; matches: %s", in, strings.Join(parts, ", "))
		}
		return nil, false, nil
	}
	for _, nr := range namedRanges {
		if nr != nil && strings.TrimSpace(nr.NamedRangeId) == match.ID {
			return nr, true, nil
		}
	}
	return nil, false, fmt.Errorf("named range match disappeared (id=%q)", match.ID)
}
