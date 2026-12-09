package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"google.golang.org/api/gmail/v1"
)

const (
	newestCursorPrefix   = "gog-newest-v1:"
	newestMaxThreads     = 10000
	newestMaxCursorBytes = 512 * 1024
)

type newestSearchCursor struct {
	Query string   `json:"q"`
	Page  string   `json:"p"`
	Seen  []string `json:"s"`
}

// Consume whole message pages sized to remaining capacity so a continuation
// never drops the tail of a provider page. Seen thread IDs travel with the cursor.
func newestMatchingThreads(ctx context.Context, svc *gmail.Service, account, query, page string, limit int64) ([]*gmail.Thread, map[string]string, string, error) {
	fingerprint := sha256.Sum256([]byte(account + "\x00" + query))
	binding := hex.EncodeToString(fingerprint[:])
	cursor := newestSearchCursor{Query: binding}
	if page != "" {
		if !strings.HasPrefix(page, newestCursorPrefix) || len(page) > newestMaxCursorBytes {
			return nil, nil, "", usage("invalid --newest cursor; restart the search")
		}
		raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(page, newestCursorPrefix))
		if err != nil {
			return nil, nil, "", usage("invalid --newest cursor")
		}
		if err = json.Unmarshal(raw, &cursor); err != nil || cursor.Query != binding || cursor.Page == "" || len(cursor.Seen) > newestMaxThreads {
			return nil, nil, "", usage("--newest cursor does not match this account and query; restart the search")
		}
	}
	seen := make(map[string]bool, len(cursor.Seen))
	for _, id := range cursor.Seen {
		seen[id] = true
	}
	threads := make([]*gmail.Thread, 0)
	selected := make(map[string]string)
	for calls := 0; calls < 100; calls++ {
		remaining := min(limit-int64(len(threads)), int64(500))
		opts := newGmailSearchRequestOptions(query, remaining, cursor.Page)
		resp, err := applyGmailMessageListOptions(svc.Users.Messages.List("me"), opts).Fields("messages(id,threadId),nextPageToken").Context(ctx).Do()
		if err != nil {
			return nil, nil, "", err
		}
		for _, msg := range resp.Messages {
			if msg == nil || msg.Id == "" || msg.ThreadId == "" || seen[msg.ThreadId] {
				continue
			}
			if len(seen) >= newestMaxThreads {
				return nil, nil, "", usage("--newest supports up to 10000 distinct threads; narrow the query")
			}
			seen[msg.ThreadId] = true
			cursor.Seen = append(cursor.Seen, msg.ThreadId)
			threads = append(threads, &gmail.Thread{Id: msg.ThreadId})
			selected[msg.ThreadId] = msg.Id
		}
		if resp.NextPageToken == "" {
			return threads, selected, "", nil
		}
		if resp.NextPageToken == cursor.Page {
			return nil, nil, "", fmt.Errorf("gmail repeated a message page token")
		}
		cursor.Page = resp.NextPageToken
		if int64(len(threads)) >= limit {
			break
		}
	}
	raw, err := json.Marshal(cursor)
	if err != nil {
		return nil, nil, "", err
	}
	token := newestCursorPrefix + base64.RawURLEncoding.EncodeToString(raw)
	if len(token) > newestMaxCursorBytes {
		return nil, nil, "", usage("--newest cursor exceeds size limit; narrow the query")
	}
	return threads, selected, token, nil
}
