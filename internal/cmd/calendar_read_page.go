package cmd

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

type calendarReadPage struct {
	From, To, Token, Request string
	ProviderMax              int64
	Offset                   int64
	Order                    string
}

func parseCalendarPage(token, key string, maximum int64) (calendarReadPage, error) {
	var page calendarReadPage
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || json.Unmarshal(raw, &page) != nil || page.Token == "" || page.Request != key || page.ProviderMax < 1 || page.ProviderMax > maximum || page.Offset < 0 || page.Offset >= page.ProviderMax {
		return page, usage("invalid calendar cursor or changed parameters")
	}
	return page, nil
}

func takeCalendarPage[T any](page calendarReadPage, rows []*T, next string, limit int64, id func(*T) string) ([]*T, string, error) {
	if next != "" && (next == page.Token || strings.TrimSpace(next) == "") {
		return nil, "", fmt.Errorf("calendar page token did not advance")
	}
	total := int64(len(rows))
	if total > page.ProviderMax || page.Offset > total {
		return nil, "", fmt.Errorf("calendar page changed")
	}
	ids := make([]string, len(rows))
	seen := map[string]bool{}
	for i, event := range rows {
		if event == nil || id(event) == "" || seen[id(event)] {
			return nil, "", fmt.Errorf("missing calendar item identity")
		}
		ids[i] = id(event)
		seen[ids[i]] = true
	}
	order := fmt.Sprintf("%x", sha256.Sum256([]byte(strings.Join(ids, "\x00"))))
	if page.Offset > 0 && page.Order != order {
		return nil, "", fmt.Errorf("calendar page changed")
	}
	end := min(total, page.Offset+limit)
	items := rows[page.Offset:end]
	if end < total {
		page.Offset, page.Order = end, order
	} else {
		if next == "" {
			return items, "", nil
		}
		page.Offset, page.Order, page.Token = 0, "", next
	}
	raw, err := json.Marshal(page)
	if err != nil {
		return nil, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(raw)
	if len(token) > 4096 {
		return nil, "", fmt.Errorf("calendar cursor exceeds byte limit")
	}
	return items, token, nil
}
