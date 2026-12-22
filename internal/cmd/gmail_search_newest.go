package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/api/gmail/v1"

	"github.com/openclaw/gogcli/internal/ui"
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

func readNewestPageFile(path string) (string, error) {
	file, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", fmt.Errorf("read newest page file: %w", err)
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, newestMaxCursorBytes+1))
	if err != nil {
		return "", fmt.Errorf("read newest page file: %w", err)
	}
	if len(raw) > newestMaxCursorBytes {
		return "", usage("--page-file exceeds 512 KiB; narrow the query")
	}
	page := strings.TrimSpace(string(raw))
	if page == "" {
		return "", usage("--page-file is empty")
	}
	return page, nil
}

func printGmailSearchPageHint(u *ui.UI, token string, newest bool) {
	if newest && len(token) > 32*1024 {
		u.Err().Linef("# More results: save this cursor to a file and use --newest --page-file <path>, or use --all/--all-pages:\n%s", token)
		return
	}
	printNextPageHintWithAll(u, token, "--all/--all-pages")
}

// Consume whole message pages sized to remaining capacity so a continuation
// never drops the tail of a provider page. Seen thread IDs travel with the cursor.
func newestMatchingThreads(ctx context.Context, svc *gmail.Service, account, query, page string, limit int64) ([]*gmail.Thread, map[string]string, string, error) {
	fingerprint := sha256.Sum256([]byte(account + "\x00" + query))
	binding := hex.EncodeToString(fingerprint[:])
	var cursor newestSearchCursor
	if page == "" {
		cursor.Query = binding
	} else {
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
	seenPages := map[string]bool{cursor.Page: true}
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
		if seenPages[resp.NextPageToken] {
			return nil, nil, "", fmt.Errorf("gmail repeated a message page token")
		}
		seenPages[resp.NextPageToken] = true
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
