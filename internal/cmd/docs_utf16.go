package cmd

import "unicode/utf16"

func utf16Len(s string) int64 {
	var units int64
	for _, r := range s {
		units += int64(utf16.RuneLen(r))
	}
	return units
}
