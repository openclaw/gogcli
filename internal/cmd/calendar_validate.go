package cmd

import (
	"strconv"
	"strings"
)

const (
	transparencyOpaque      = "opaque"
	transparencyTransparent = "transparent"
	visibilityPublic        = "public"
	sendUpdatesNone         = "none"
)

func validateColorId(s string) (string, error) {
	return validateColorRange(s, "color ID", 11)
}

func validateCalendarColorId(s string) (string, error) {
	return validateColorRange(s, "calendar color ID", 24)
}

func validateColorRange(s, label string, maxID int) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	id, err := strconv.Atoi(s)
	if err != nil {
		return "", usagef("invalid %s: %q (must be 1-%d)", label, s, maxID)
	}
	if id < 1 || id > maxID {
		return "", usagef("%s must be 1-%d (got %d)", label, maxID, id)
	}
	return s, nil
}

func validateVisibility(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return "", nil
	}
	valid := map[string]bool{
		"default":      true,
		"public":       true,
		"private":      true,
		"confidential": true,
	}
	if !valid[s] {
		return "", usagef("invalid visibility: %q (must be default, public, private, or confidential)", s)
	}
	return s, nil
}

func validateTransparency(s string) (string, error) {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return "", nil
	}
	switch s {
	case "busy":
		return transparencyOpaque, nil
	case "free":
		return transparencyTransparent, nil
	case transparencyOpaque, transparencyTransparent:
		return s, nil
	default:
		return "", usagef("invalid transparency: %q (must be opaque/busy or transparent/free)", s)
	}
}

func validateSendUpdates(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	switch strings.ToLower(s) {
	case scopeAll:
		return scopeAll, nil
	case "externalonly":
		return "externalOnly", nil
	case sendUpdatesNone:
		return sendUpdatesNone, nil
	default:
		return "", usagef("invalid send-updates value: %q (must be all, externalOnly, or none)", s)
	}
}
