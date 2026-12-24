package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"google.golang.org/api/gmail/v1"
)

type gmailCompactSearchKey struct{}

func withGmailCompactSearch(ctx context.Context) context.Context {
	return context.WithValue(ctx, gmailCompactSearchKey{}, true)
}

func gmailCompactSearch(ctx context.Context) bool {
	enabled, _ := ctx.Value(gmailCompactSearchKey{}).(bool)
	return enabled
}

func compactGmailThreadItem(item threadItem) threadItem {
	for _, field := range []struct {
		name string
		dest *string
	}{{"from", &item.From}, {"subject", &item.Subject}, {"date", &item.Date}} {
		var cut bool
		*field.dest, cut = truncateMCPText(*field.dest, 256)
		if cut {
			item.TruncatedFields = append(item.TruncatedFields, field.name)
		}
	}
	if len(item.Labels) > 100 {
		item.Labels = item.Labels[:100]
		item.TruncatedFields = append(item.TruncatedFields, "labels")
	}
	for i, label := range item.Labels {
		var cut bool
		item.Labels[i], cut = truncateMCPText(label, 256)
		if cut {
			item.TruncatedFields = append(item.TruncatedFields, "labels")
		}
	}
	return item
}

func compactGmailThreadPage(ctx context.Context, account string, opts gmailSearchRequestOptions) ([]*gmail.Thread, string, error) {
	client, err := gmailHTTPClient(ctx, account)
	if err != nil {
		return nil, "", err
	}
	params := url.Values{"q": {opts.query}, "maxResults": {strconv.FormatInt(opts.maxResults, 10)}, "fields": {"threads(id),nextPageToken,resultSizeEstimate"}, "labelIds": opts.labelIDs}
	for _, term := range gmailPositiveQueryTerms(gmailQueryFields(opts.query)) {
		token := strings.Trim(term, "{}|")
		label := gmailQuerySystemLabelID(token)
		if token == "in:anywhere" || label == gmailSystemLabelSpam || label == gmailSystemLabelTrash {
			params.Set("includeSpamTrash", "true")
			break
		}
	}
	if opts.pageToken != "" {
		params.Set("pageToken", opts.pageToken)
	}
	fields, err := readRawObject(ctx, client, "https://gmail.googleapis.com/gmail/v1/users/me/threads", params, "Gmail thread page")
	if err != nil {
		return nil, "", err
	}
	var threads []*gmail.Thread
	var next string
	if raw, ok := fields["nextPageToken"]; ok && (json.Unmarshal(raw, &next) != nil || strings.TrimSpace(next) == "" || next != strings.TrimSpace(next) || strings.ContainsRune(next, 0) || len(next) > 4096 || next == opts.pageToken) {
		return nil, "", fmt.Errorf("invalid Gmail continuation")
	}
	if raw, ok := fields["threads"]; ok {
		if json.Unmarshal(raw, &threads) != nil || threads == nil || int64(len(threads)) > opts.maxResults {
			return nil, "", fmt.Errorf("invalid Gmail thread page")
		}
	} else if next != "" || string(fields["resultSizeEstimate"]) != "0" {
		return nil, "", fmt.Errorf("missing Gmail thread page")
	}
	return threads, next, nil
}
