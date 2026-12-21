package cmd

import (
	"strings"

	"google.golang.org/api/docs/v1"
)

func buildColumnsRequest(be *braceExpr, sectionStart, sectionEnd int64) []*docs.Request {
	if be == nil || be.Cols <= 0 {
		return nil
	}

	// Docs distributes equal widths when only the half-inch gap is specified.
	var colProps []*docs.SectionColumnProperties
	for i := 0; i < be.Cols; i++ {
		colProps = append(colProps, &docs.SectionColumnProperties{
			PaddingEnd: &docs.Dimension{Magnitude: 36, Unit: "PT"},
		})
	}

	return []*docs.Request{
		{
			UpdateSectionStyle: &docs.UpdateSectionStyleRequest{
				Range: &docs.Range{
					StartIndex: sectionStart,
					EndIndex:   sectionEnd,
				},
				SectionStyle: &docs.SectionStyle{
					ColumnProperties:     colProps,
					ColumnSeparatorStyle: "NONE",
				},
				Fields: "columnProperties,columnSeparatorStyle",
			},
		},
	}
}

// The Docs API always creates unchecked boxes, even for {check=y}.
func buildCheckboxRequests(be *braceExpr, start, end int64) []*docs.Request {
	if be == nil || be.Check == nil {
		return nil
	}

	return []*docs.Request{
		{
			CreateParagraphBullets: &docs.CreateParagraphBulletsRequest{
				Range:        &docs.Range{StartIndex: start, EndIndex: end + 1},
				BulletPreset: "BULLET_CHECKBOX",
			},
		},
	}
}

func buildBookmarkRequest(be *braceExpr, start, end int64) []*docs.Request {
	if be == nil || be.Bookmark == "" {
		return nil
	}

	return []*docs.Request{
		{
			CreateNamedRange: &docs.CreateNamedRangeRequest{
				Name: be.Bookmark,
				Range: &docs.Range{
					StartIndex: start,
					EndIndex:   end,
				},
			},
		},
	}
}

// Only person chips produce an insertion. Other chip URIs still participate
// in structural matching, but add no batchUpdate requests.
func buildChipRequests(be *braceExpr, index int64) []*docs.Request {
	if be == nil {
		return nil
	}
	path, ok := strings.CutPrefix(be.URL, "chip://")
	if !ok {
		return nil
	}
	kind, email, ok := strings.Cut(path, "/")
	if !ok || strings.ToLower(kind) != "person" || email == "" {
		return nil
	}

	return []*docs.Request{
		{
			InsertPerson: &docs.InsertPersonRequest{
				Location: &docs.Location{Index: index},
				PersonProperties: &docs.PersonProperties{
					Email: email,
				},
			},
		},
	}
}

func hasBraceStructuralFeatures(be *braceExpr) bool {
	if be == nil {
		return false
	}
	return be.Cols > 0 ||
		be.Check != nil ||
		be.HasTOC ||
		be.Comment != "" ||
		be.Bookmark != "" ||
		strings.HasPrefix(be.URL, "chip://")
}

// Keep section updates separate from requests that use post-insertion text indices.
func buildStructuralRequests(
	be *braceExpr,
	textStart, textEnd int64,
	sectionStart, sectionEnd int64,
) (columnReqs, bulletReqs, anchorReqs, chipReqs []*docs.Request) {
	return buildColumnsRequest(be, sectionStart, sectionEnd),
		buildCheckboxRequests(be, textStart, textEnd),
		buildBookmarkRequest(be, textStart, textEnd),
		buildChipRequests(be, textStart)
}

// buildSectionRangeForMatch finds the section boundaries containing a match.
// In Google Docs, sections are delimited by SectionBreak elements.
// If the document has no section breaks, the entire body is one section.
func buildSectionRangeForMatch(doc *docs.Document, matchStart, matchEnd int64) (sectionStart, sectionEnd int64) {
	if doc == nil || doc.Body == nil {
		return 1, matchEnd + 1
	}

	sectionStart = 1
	sectionEnd = matchEnd + 1

	for _, elem := range doc.Body.Content {
		if elem.SectionBreak != nil {
			if elem.EndIndex <= matchStart {
				sectionStart = elem.EndIndex
			}

			if elem.StartIndex > matchEnd && sectionEnd == matchEnd+1 {
				sectionEnd = elem.StartIndex
				break
			}
		}

		if elem.EndIndex > sectionEnd {
			sectionEnd = elem.EndIndex
		}
	}

	if sectionEnd <= sectionStart {
		sectionEnd = sectionStart + 1
	}

	return sectionStart, sectionEnd
}
