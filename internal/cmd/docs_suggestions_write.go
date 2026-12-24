package cmd

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"google.golang.org/api/docs/v1"

	"github.com/openclaw/gogcli/internal/outfmt"
)

const docsSuggestionsInline = "SUGGESTIONS_INLINE"

func findDocsSuggestionTab(tabs []*docs.Tab, query string) (*docs.Tab, error) {
	query = strings.TrimSpace(query)
	selected, err := findTab(tabs, query)
	if err != nil {
		return nil, err
	}
	if selected.TabProperties == nil || selected.TabProperties.TabId == "" {
		return nil, usagef("tab has no ID: %q", query)
	}
	if selected.TabProperties.TabId != query {
		for _, tab := range tabs {
			if tab != selected && tab.TabProperties != nil && strings.EqualFold(tab.TabProperties.Title, query) {
				return nil, usagef("ambiguous tab title %q; use an exact tab ID", query)
			}
		}
	}
	return selected, nil
}

func runDocsSuggestions(ctx context.Context, flags *RootFlags, action, id, revision string, requests []*docs.Request) error {
	if id == "" {
		return usage("empty docId")
	}
	if strings.TrimSpace(revision) == "" {
		return usage("--revision must not be empty")
	}
	if err := dryRunExit(ctx, flags, action, map[string]any{
		"documentId": id,
		"body":       docsSuggestionRequest(revision, requests),
	}); err != nil {
		return err
	}
	return postDocsSuggestions(ctx, flags, id, len(requests), docsSuggestionRequest(revision, requests))
}

func docsSuggestionRequest(revision string, requests []*docs.Request) *docs.BatchUpdateDocumentRequest {
	return &docs.BatchUpdateDocumentRequest{
		WriteControl: &docs.WriteControl{WriteMode: "SUGGEST", RequiredRevisionId: revision},
		Requests:     requests,
	}
}

func postDocsSuggestions(ctx context.Context, flags *RootFlags, id string, count int, payload any) error {
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	client, err := docsHTTPClient(ctx, account)
	if err != nil {
		return err
	}
	var resp docs.BatchUpdateDocumentResponse
	err = postBatchUpdate(ctx, client, "Docs suggestion", "https://docs.googleapis.com/v1/documents/"+url.PathEscape(id)+":batchUpdate", payload, &resp)
	return writeDocsSuggestionResult(ctx, id, count, &resp, err)
}

func writeDocsSuggestionResult(ctx context.Context, id string, count int, resp *docs.BatchUpdateDocumentResponse, err error) error {
	if err != nil {
		if isDocsNotFound(err) {
			return docsNotFoundError(id, err)
		}
		return fmt.Errorf("suggestion request failed; inspect the document before retrying: %w", err)
	}
	ids := confirmedDocsSuggestionIDs(resp, id, count)
	if len(ids) == 0 {
		if resp != nil && resp.DocumentId == id && resp.CommentUpdateState != "" {
			var reported []string
			for _, row := range resp.SuggestionResponses {
				if row != nil {
					reported = append(reported, row.CreatedSuggestionIds...)
					reported = append(reported, row.UpdatedSummarySuggestionIds...)
				}
			}
			return fmt.Errorf("the response did not confirm creation or update of every suggestion (thread state %q; unconfirmed IDs %q); inspect the document before retrying", resp.CommentUpdateState, sortedUniqueStrings(reported))
		}
		return fmt.Errorf("the response did not confirm creation or update of every suggestion; inspect the document before retrying")
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"documentId": id, "suggestionIds": ids})
	}
	for _, suggestionID := range ids {
		if outfmt.IsPlain(ctx) {
			fmt.Fprintln(stdoutWriter(ctx), suggestionID)
		} else {
			fmt.Fprintf(stdoutWriter(ctx), "Pending suggestion: %s\n", suggestionID)
		}
	}
	return nil
}

func confirmedDocsSuggestionIDs(resp *docs.BatchUpdateDocumentResponse, id string, count int) []string {
	if resp == nil || resp.DocumentId != id || resp.CommentUpdateState != "ALL_SAVED" || len(resp.SuggestionResponses) != count {
		return nil
	}
	var ids []string
	for _, row := range resp.SuggestionResponses {
		if row == nil || len(row.AcceptedSuggestionIds)+len(row.RejectedSuggestionIds)+len(row.DeletedSuggestionIds) > 0 {
			return nil
		}
		confirmed := mergeDocsSuggestionIDs(row.CreatedSuggestionIds, row.UpdatedSummarySuggestionIds)
		if len(confirmed) == 0 {
			return nil
		}
		ids = append(ids, confirmed...)
	}
	return sortedUniqueStrings(ids)
}
