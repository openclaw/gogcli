package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"google.golang.org/api/gmail/v1"

	"github.com/openclaw/gogcli/internal/errfmt"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

const gmailBatchMaxIDs = 1000

func batchModifyInChunks(ctx context.Context, svc *gmail.Service, ids, addIDs, removeIDs []string) error {
	offset := 0
	for chunk := range slices.Chunk(ids, gmailBatchMaxIDs) {
		err := svc.Users.Messages.BatchModify("me", &gmail.BatchModifyMessagesRequest{
			Ids:            chunk,
			AddLabelIds:    addIDs,
			RemoveLabelIds: removeIDs,
		}).Context(ctx).Do()
		if err != nil {
			if offset == 0 {
				return err
			}
			return errfmt.NewUserFacingError(fmt.Sprintf("batch modify failed at offset %d: first %d IDs already applied; resolve the error and retry only the remaining IDs: %s", offset, offset, errfmt.Format(err)), err)
		}
		offset += len(chunk)
	}
	return nil
}

type GmailBatchCmd struct {
	Delete GmailBatchDeleteCmd `cmd:"" name:"delete" aliases:"rm,del,remove" help:"Permanently delete messages; requires https://mail.google.com/ OAuth scope (use 'gmail trash' with the default scope)"`
	Modify GmailBatchModifyCmd `cmd:"" name:"modify" aliases:"update,edit,set" help:"Modify labels on multiple messages"`
}

type GmailBatchDeleteCmd struct {
	MessageIDs []string `arg:"" name:"messageId" help:"Message IDs"`
}

func (c *GmailBatchDeleteCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	ids := make([]string, 0, len(c.MessageIDs))
	for _, id := range c.MessageIDs {
		id = normalizeGmailMessageID(id)
		if id == "" {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return usage("missing messageId")
	}

	if confirmErr := dryRunAndConfirmDestructive(ctx, flags, "gmail.batch.delete", map[string]any{
		"message_ids": ids,
		"count":       len(ids),
	}, "permanently delete gmail messages"); confirmErr != nil {
		return confirmErr
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	svc, err := gmailBatchDeleteService(ctx, account)
	if err != nil {
		return err
	}

	err = svc.Users.Messages.BatchDelete("me", &gmail.BatchDeleteMessagesRequest{
		Ids: ids,
	}).Do()
	if err != nil {
		return err
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"deleted": ids,
			"count":   len(ids),
		})
	}

	u.Out().Linef("Deleted %d messages", len(ids))
	return nil
}

type GmailBatchModifyCmd struct {
	MessageIDs   []string `arg:"" optional:"" name:"messageId" help:"Message IDs to modify directly instead of a query"`
	Query        *string  `name:"query" short:"q" help:"Preview matching message IDs (requires --max)"`
	Max          *int64   `name:"max" aliases:"limit" help:"Positive limit on messages matched by --query"`
	Apply        *string  `name:"apply" help:"Apply the matching query preview checksum"`
	Add          []string `name:"add" sep:"none" help:"Labels to add (comma-separated or repeated; name or ID)"`
	Remove       []string `name:"remove" sep:"none" help:"Labels to remove (comma-separated or repeated; name or ID)"`
	AddLabels    []string `name:"add-label" sep:"none" help:"Literal label name or ID to add (repeatable; commas and backslashes are preserved)"`
	RemoveLabels []string `name:"remove-label" sep:"none" help:"Literal label name or ID to remove (repeatable; commas and backslashes are preserved)"`
}

func (c *GmailBatchModifyCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	ids := make([]string, 0, len(c.MessageIDs))
	for _, id := range c.MessageIDs {
		id = normalizeGmailMessageID(id)
		if id == "" {
			continue
		}
		ids = append(ids, id)
	}
	query := ""
	switch {
	case c.Query != nil:
		query = strings.TrimSpace(*c.Query)
		if query == "" || len(c.MessageIDs) > 0 {
			return usage("provide a nonempty --query without message IDs")
		}
		if c.Max == nil || *c.Max <= 0 {
			return usage("--query requires an explicit positive --max message limit")
		}
	case c.Max != nil || c.Apply != nil:
		return usage("--max and --apply require --query")
	case len(ids) == 0:
		return usage("provide message IDs or --query with --max")
	}
	addLabels := append(splitCSVAllRaw(c.Add), trimmedStrings(c.AddLabels)...)
	removeLabels := append(splitCSVAllRaw(c.Remove), trimmedStrings(c.RemoveLabels)...)
	if len(addLabels) == 0 && len(removeLabels) == 0 {
		return usage("must specify --add and/or --remove (or literal --add-label/--remove-label)")
	}

	dry := map[string]any{
		"message_ids": ids,
		"add":         addLabels,
		"remove":      removeLabels,
	}
	if c.Query != nil {
		dry["query"] = query
		dry["max"] = *c.Max
	}
	if err := dryRunExit(ctx, flags, "gmail.batch.modify", dry); err != nil {
		return err
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	addIDs, removeIDs, err := resolveModifyLabelIDs(svc, addLabels, removeLabels)
	if err != nil {
		return err
	}

	if c.Query != nil {
		ids, err = searchMessageIDs(ctx, svc, query, *c.Max)
		if err != nil {
			return err
		}
		if int64(len(ids)) > *c.Max {
			return fmt.Errorf("query returned more messages than --max; no changes submitted")
		}
		seen := map[string]bool{}
		for _, id := range ids {
			if seen[id] {
				return fmt.Errorf("duplicate message while paging; preview again")
			}
			seen[id] = true
		}
		if ids == nil {
			ids = []string{}
		}
		encoded, encodeErr := json.Marshal([]any{account, query, *c.Max, ids, addIDs, removeIDs})
		if encodeErr != nil {
			return encodeErr
		}
		checksum := fmt.Sprintf("%x", sha256.Sum256(encoded))
		if c.Apply == nil {
			if outfmt.IsJSON(ctx) {
				return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"preview": true, "messageIds": ids, "count": len(ids), "max": *c.Max, "addedLabels": addIDs, "removedLabels": removeIDs, "checksum": checksum})
			}
			u.Out().Linef("preview\t%d\tmax\t%d", len(ids), *c.Max)
			for _, id := range ids {
				u.Out().Linef("message\t%s", tsvSafeValue(id))
			}
			u.Out().Linef("add\t%s\nremove\t%s\n--apply\t%s", tsvSafeValue(strings.Join(addIDs, ",")), tsvSafeValue(strings.Join(removeIDs, ",")), checksum)
			return nil
		}
		if *c.Apply != checksum {
			return usage("query preview does not match; no messages modified. Preview again without --apply")
		}
	}
	if err := batchModifyInChunks(ctx, svc, ids, addIDs, removeIDs); err != nil {
		return err
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"modified":      ids,
			"count":         len(ids),
			"addedLabels":   addIDs,
			"removedLabels": removeIDs,
		})
	}

	u.Out().Linef("Modified %d messages", len(ids))
	return nil
}
