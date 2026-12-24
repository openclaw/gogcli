package cmd

import (
	"context"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type pageFetchFunc[T any] func(pageToken string) ([]T, string, error)

func loadPagedItems[T any](page string, all bool, fetch pageFetchFunc[T]) ([]T, string, error) {
	if all {
		items, err := collectAllPages(page, fetch)
		if err != nil {
			return nil, "", err
		}
		return items, "", nil
	}
	return fetch(page)
}

// addPagedAggregates preserves command-specific metadata and counts result rows,
// excluding auxiliary arrays such as warnings and locations.
func addPagedAggregates(payload map[string]any, count int) {
	if _, exists := payload["count"]; !exists {
		payload["count"] = count
	}
	if _, exists := payload["has_more"]; !exists {
		tok, _ := payload["nextPageToken"].(string)
		payload["has_more"] = tok != ""
	}
}

func writePagedJSONResult(ctx context.Context, payload map[string]any, count int, failEmpty bool) error {
	addPagedAggregates(payload, count)
	return writeJSONListResult(ctx, payload, count, failEmpty)
}

// Preserve the two-key envelope for commands that never emitted aggregates.
func writeListPageJSON[T any](ctx context.Context, key string, items []T, nextPageToken string, failEmpty bool) error {
	return writeJSONListResult(ctx, map[string]any{
		key:             items,
		"nextPageToken": nextPageToken,
	}, len(items), failEmpty)
}

func writeJSONListResult(ctx context.Context, payload map[string]any, count int, failEmpty bool) error {
	if err := outfmt.WriteJSON(ctx, stdoutWriter(ctx), payload); err != nil {
		return err
	}
	if count == 0 {
		return failEmptyExit(failEmpty)
	}
	return nil
}

func writeListPageTable[T any](ctx context.Context, items []*T, columns []outfmt.Column[*T], nextPageToken, emptyMessage string, failEmpty bool) error {
	u := ui.FromContext(ctx)
	if len(items) == 0 {
		u.Err().Println(emptyMessage)
		return failEmptyExit(failEmpty)
	}
	if err := outfmt.WriteTable(ctx, stdoutWriter(ctx), compactRows(items), columns); err != nil {
		return err
	}
	printNextPageHintWithAll(u, nextPageToken, "--all/--all-pages")
	return nil
}
