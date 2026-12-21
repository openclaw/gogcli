package cmd

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBuildColumnsRequest(t *testing.T) {
	tests := []struct {
		name         string
		cols         int
		sectionStart int64
		sectionEnd   int64
		wantLen      int
	}{
		{"no columns", 0, 1, 100, 0},
		{"negative columns", -1, 1, 100, 0},
		{"one column", 1, 1, 100, 1},
		{"two columns", 2, 1, 100, 1},
		{"three columns", 3, 10, 200, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			be := &braceExpr{Cols: tt.cols, Indent: indentNotSet}
			reqs := buildColumnsRequest(be, tt.sectionStart, tt.sectionEnd)
			assert.Len(t, reqs, tt.wantLen)

			if tt.wantLen > 0 {
				req := reqs[0]
				require.NotNil(t, req.UpdateSectionStyle)
				assert.Equal(t, tt.sectionStart, req.UpdateSectionStyle.Range.StartIndex)
				assert.Equal(t, tt.sectionEnd, req.UpdateSectionStyle.Range.EndIndex)
				assert.Len(t, req.UpdateSectionStyle.SectionStyle.ColumnProperties, tt.cols)
			}
		})
	}
}

func TestBuildColumnsRequest_NilExpr(t *testing.T) {
	reqs := buildColumnsRequest(nil, 1, 100)
	assert.Nil(t, reqs)
}

func TestBuildCheckboxRequests(t *testing.T) {
	trueVal := true
	falseVal := false

	tests := []struct {
		name    string
		check   *bool
		start   int64
		end     int64
		wantLen int
	}{
		{"nil check", nil, 1, 10, 0},
		{"unchecked", &falseVal, 1, 10, 1},
		{"checked", &trueVal, 1, 10, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			be := &braceExpr{Check: tt.check, Indent: indentNotSet}
			reqs := buildCheckboxRequests(be, tt.start, tt.end)
			assert.Len(t, reqs, tt.wantLen)

			if tt.wantLen > 0 {
				req := reqs[0]
				require.NotNil(t, req.CreateParagraphBullets)
				assert.Equal(t, "BULLET_CHECKBOX", req.CreateParagraphBullets.BulletPreset)
				assert.Equal(t, tt.start, req.CreateParagraphBullets.Range.StartIndex)
				assert.Equal(t, tt.end+1, req.CreateParagraphBullets.Range.EndIndex)
			}
		})
	}
}

func TestBuildCheckboxRequests_NilExpr(t *testing.T) {
	reqs := buildCheckboxRequests(nil, 1, 10)
	assert.Nil(t, reqs)
}

func TestBuildTOCRequest_Limitation(t *testing.T) {
	// TOC is not supported via API — should return nil
	be := &braceExpr{HasTOC: true, TOC: 3, Indent: indentNotSet}
	assertNoStructuralRequests(t, be)
}

func TestBuildCommentRequest_Limitation(t *testing.T) {
	// Comments are not supported via batchUpdate — should return nil
	be := &braceExpr{Comment: "needs review", Indent: indentNotSet}
	assertNoStructuralRequests(t, be)
}

func TestBuildBookmarkRequest(t *testing.T) {
	tests := []struct {
		name     string
		bookmark string
		start    int64
		end      int64
		wantLen  int
	}{
		{"empty bookmark", "", 1, 10, 0},
		{"simple name", "intro", 1, 10, 1},
		{"hyphenated", "section-1", 50, 75, 1},
		{"with-underscore", "chapter_2", 100, 150, 1},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			be := &braceExpr{Bookmark: tt.bookmark, Indent: indentNotSet}
			reqs := buildBookmarkRequest(be, tt.start, tt.end)
			assert.Len(t, reqs, tt.wantLen)

			if tt.wantLen > 0 {
				req := reqs[0]
				require.NotNil(t, req.CreateNamedRange)
				assert.Equal(t, tt.bookmark, req.CreateNamedRange.Name)
				assert.Equal(t, tt.start, req.CreateNamedRange.Range.StartIndex)
				assert.Equal(t, tt.end, req.CreateNamedRange.Range.EndIndex)
			}
		})
	}
}

func TestBuildBookmarkRequest_NilExpr(t *testing.T) {
	reqs := buildBookmarkRequest(nil, 1, 10)
	assert.Nil(t, reqs)
}

func TestBuildChipRequests(t *testing.T) {
	for _, uri := range []string{"chip://person/test@example.com", "chip://PeRsOn/test@example.com"} {
		reqs := buildChipRequests(&braceExpr{URL: uri}, 10)
		require.Len(t, reqs, 1)
		person := reqs[0].InsertPerson
		require.NotNil(t, person)
		assert.Equal(t, "test@example.com", person.PersonProperties.Email)
		assert.Equal(t, int64(10), person.Location.Index)
	}

	for _, uri := range []string{
		"", "https://example.com", "CHIP://person/test@example.com",
		"chip://", "chip://person", "chip://person/", "chip://unknown/value",
		"chip://date/2026-03-15", "chip://file/doc123", "chip://place/Orlando",
		"chip://dropdown/A|B|C", "chip://chart/sheet/0", "chip://bookmark/section1",
	} {
		assert.Nil(t, buildChipRequests(&braceExpr{URL: uri}, 10), uri)
	}
}

func TestHasBraceStructuralFeatures(t *testing.T) {
	trueVal := true

	tests := []struct {
		name string
		be   *braceExpr
		want bool
	}{
		{"nil", nil, false},
		{"empty", &braceExpr{Indent: indentNotSet}, false},
		{"cols", &braceExpr{Cols: 2, Indent: indentNotSet}, true},
		{"check", &braceExpr{Check: &trueVal, Indent: indentNotSet}, true},
		{"toc", &braceExpr{HasTOC: true, Indent: indentNotSet}, true},
		{"comment", &braceExpr{Comment: "test", Indent: indentNotSet}, true},
		{"bookmark", &braceExpr{Bookmark: "name", Indent: indentNotSet}, true},
		{"chip url", &braceExpr{URL: "chip://person/a@b.com", Indent: indentNotSet}, true},
		{"regular url", &braceExpr{URL: "https://example.com", Indent: indentNotSet}, false},
		{"bold only", &braceExpr{Bold: &trueVal, Indent: indentNotSet}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := hasBraceStructuralFeatures(tt.be)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestBuildStructuralRequests(t *testing.T) {
	trueVal := true

	t.Run("columns only", func(t *testing.T) {
		be := &braceExpr{Cols: 2, Indent: indentNotSet}
		colReqs, bulletReqs, anchorReqs, chipReqs := buildStructuralRequests(be, 10, 20, 1, 100)
		assert.Len(t, colReqs, 1)
		assert.Nil(t, bulletReqs)
		assert.Nil(t, anchorReqs)
		assert.Nil(t, chipReqs)
	})

	t.Run("checkbox only", func(t *testing.T) {
		be := &braceExpr{Check: &trueVal, Indent: indentNotSet}
		colReqs, bulletReqs, anchorReqs, chipReqs := buildStructuralRequests(be, 10, 20, 1, 100)
		assert.Nil(t, colReqs)
		assert.Len(t, bulletReqs, 1)
		assert.Nil(t, anchorReqs)
		assert.Nil(t, chipReqs)
	})

	t.Run("bookmark only", func(t *testing.T) {
		be := &braceExpr{Bookmark: "intro", Indent: indentNotSet}
		colReqs, bulletReqs, anchorReqs, chipReqs := buildStructuralRequests(be, 10, 20, 1, 100)
		assert.Nil(t, colReqs)
		assert.Nil(t, bulletReqs)
		assert.Len(t, anchorReqs, 1)
		assert.Nil(t, chipReqs)
	})

	t.Run("person chip only", func(t *testing.T) {
		be := &braceExpr{URL: "chip://person/a@b.com", Indent: indentNotSet}
		colReqs, bulletReqs, anchorReqs, chipReqs := buildStructuralRequests(be, 10, 20, 1, 100)
		assert.Nil(t, colReqs)
		assert.Nil(t, bulletReqs)
		assert.Nil(t, anchorReqs)
		assert.Len(t, chipReqs, 1)
	})

	t.Run("multiple features", func(t *testing.T) {
		be := &braceExpr{
			Cols:     2,
			Check:    &trueVal,
			Bookmark: "test",
			Indent:   -1,
		}
		colReqs, bulletReqs, anchorReqs, chipReqs := buildStructuralRequests(be, 10, 20, 1, 100)
		assert.Len(t, colReqs, 1)
		assert.Len(t, bulletReqs, 1)
		assert.Len(t, anchorReqs, 1)
		assert.Nil(t, chipReqs)
	})

	t.Run("nil expr", func(t *testing.T) {
		colReqs, bulletReqs, anchorReqs, chipReqs := buildStructuralRequests(nil, 10, 20, 1, 100)
		assert.Nil(t, colReqs)
		assert.Nil(t, bulletReqs)
		assert.Nil(t, anchorReqs)
		assert.Nil(t, chipReqs)
	})
}

func assertNoStructuralRequests(t *testing.T, be *braceExpr) {
	t.Helper()
	columns, bullets, anchors, chips := buildStructuralRequests(be, 1, 10, 1, 10)
	assert.Nil(t, columns)
	assert.Nil(t, bullets)
	assert.Nil(t, anchors)
	assert.Nil(t, chips)
}
