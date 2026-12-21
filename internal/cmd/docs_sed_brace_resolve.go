package cmd

import (
	"strings"
)

var headingMap = map[string]string{
	"t": "TITLE",
	"s": "SUBTITLE",
	"1": "HEADING_1",
	"2": "HEADING_2",
	"3": "HEADING_3",
	"4": "HEADING_4",
	"5": "HEADING_5",
	"6": "HEADING_6",
	"0": docsNamedStyleNormalText,
}

func resolveHeading(h string) string {
	if mapped, ok := headingMap[h]; ok {
		return mapped
	}
	return h
}

var alignMap = map[string]string{
	"left":    "START",
	"center":  "CENTER",
	"right":   "END",
	"justify": "JUSTIFIED",
}

func resolveAlign(a string) string {
	if mapped, ok := alignMap[strings.ToLower(a)]; ok {
		return mapped
	}
	return a
}
