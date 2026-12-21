package cmd

import (
	"slices"
	"testing"
)

func TestCompactRows(t *testing.T) {
	t.Parallel()

	a, b := 1, 2
	rows := []*int{nil, &b, nil, &a, &b, nil}
	original := slices.Clone(rows)
	got := compactRows(rows)
	if !slices.Equal(got, []*int{&b, &a, &b}) {
		t.Fatalf("unexpected rows: %v", got)
	}
	got[0] = nil
	if !slices.Equal(rows, original) {
		t.Fatalf("compaction changed the input: %v", rows)
	}
	if empty := compactRows[int](nil); empty == nil || len(empty) != 0 {
		t.Fatalf("empty input should yield an empty slice, got %#v", empty)
	}
}

func TestAccountResourceID(t *testing.T) {
	t.Parallel()

	for input, want := range map[string]string{"  accounts/123 ": "123", "accounts/pub-1/sites/2": "2", "accounts/": "accounts/", "id": "id", " ": ""} {
		if got := accountResourceID(input); got != want {
			t.Errorf("accountResourceID(%q) = %q, want %q", input, got, want)
		}
	}
}
