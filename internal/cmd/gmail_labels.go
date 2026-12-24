package cmd

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/gmail/v1"

	"github.com/openclaw/gogcli/internal/errfmt"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type GmailLabelsCmd struct {
	List   GmailLabelsListCmd   `cmd:"" name:"list" aliases:"ls" help:"List labels"`
	Get    GmailLabelsGetCmd    `cmd:"" name:"get" aliases:"info,show" help:"Get label details (including counts)"`
	Create GmailLabelsCreateCmd `cmd:"" name:"create" aliases:"add,new" help:"Create a new label"`
	Rename GmailLabelsRenameCmd `cmd:"" name:"rename" aliases:"mv" help:"Rename a label"`
	Style  GmailLabelsStyleCmd  `cmd:"" name:"style" aliases:"color,colour" help:"Change a user label color or visibility"`
	Modify GmailLabelsModifyCmd `cmd:"" name:"modify" aliases:"update,edit,set" help:"Modify labels on threads"`
	Delete GmailLabelsDeleteCmd `cmd:"" name:"delete" aliases:"rm,del" help:"Delete a label"`
}

type GmailLabelsGetCmd struct {
	Label string `arg:"" name:"labelIdOrName" help:"Label ID or name"`
}

func (c *GmailLabelsGetCmd) Run(ctx context.Context, flags *RootFlags) error {
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	idMap, err := fetchLabelNameToID(svc)
	if err != nil {
		return err
	}
	raw := strings.TrimSpace(c.Label)
	if raw == "" {
		return usage("empty label")
	}
	id := raw
	if v, ok := idMap[raw]; ok {
		id = v
	} else if v, ok := idMap[strings.ToLower(raw)]; ok {
		id = v
	}

	l, err := svc.Users.Labels.Get("me", id).Context(ctx).Do()
	if err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"label": l})
	}
	u := ui.FromContext(ctx)
	u.Out().Linef("id\t%s", l.Id)
	u.Out().Linef("name\t%s", l.Name)
	u.Out().Linef("type\t%s", l.Type)
	u.Out().Linef("messages_total\t%d", l.MessagesTotal)
	u.Out().Linef("messages_unread\t%d", l.MessagesUnread)
	u.Out().Linef("threads_total\t%d", l.ThreadsTotal)
	u.Out().Linef("threads_unread\t%d", l.ThreadsUnread)
	return nil
}

type GmailLabelsCreateCmd struct {
	Name string `arg:"" help:"Label name"`
}

func (c *GmailLabelsCreateCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	name := strings.TrimSpace(c.Name)
	if name == "" {
		return usage("label name is required")
	}

	if err := dryRunExit(ctx, flags, "gmail.labels.create", map[string]any{
		"name": name,
	}); err != nil {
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

	err = ensureLabelNameAvailable(svc, name)
	if err != nil {
		return err
	}

	label, err := createLabel(ctx, svc, name)
	if err != nil {
		return mapLabelCreateError(err, name)
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"label": label})
	}
	u.Out().Linef("Created label: %s (id: %s)", label.Name, label.Id)
	return nil
}

func createLabel(ctx context.Context, svc *gmail.Service, name string) (*gmail.Label, error) {
	return svc.Users.Labels.Create("me", &gmail.Label{
		Name:                  name,
		LabelListVisibility:   "labelShow",
		MessageListVisibility: "show",
	}).Context(ctx).Do()
}

type GmailLabelsRenameCmd struct {
	Label   string `arg:"" name:"labelIdOrName" help:"Current label ID or name"`
	NewName string `arg:"" name:"newName" help:"New label name"`
}

func (c *GmailLabelsRenameCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	oldRaw := strings.TrimSpace(c.Label)
	if oldRaw == "" {
		return usage("label is required")
	}
	newName := strings.TrimSpace(c.NewName)
	if newName == "" {
		return usage("new name is required")
	}

	if exit := dryRunExit(ctx, flags, "gmail.labels.rename", map[string]string{
		"label":   oldRaw,
		"newName": newName,
	}); exit != nil {
		return exit
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	label, err := resolveMutableGmailLabel(ctx, svc, oldRaw)
	if err != nil {
		return err
	}

	if label.Type == "system" {
		return usagef("cannot rename system label %q", label.Name)
	}

	if validateErr := ensureLabelNameAvailable(svc, newName); validateErr != nil {
		return validateErr
	}

	updated, err := svc.Users.Labels.Patch("me", label.Id, &gmail.Label{
		Name: newName,
	}).Context(ctx).Do()
	if err != nil {
		return mapLabelCreateError(err, newName)
	}

	if mcpMutationFromContext(ctx) != nil {
		return recordMCPMutationID(ctx, updated.Id)
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"label": updated})
	}
	u.Out().Linef("Renamed label: %s → %s (id: %s)", label.Name, updated.Name, updated.Id)
	return nil
}

type GmailLabelsStyleCmd struct {
	Label                 string `arg:"" name:"labelIdOrName" help:"User label ID or name"`
	TextColor             string `name:"text-color" help:"Text color from Gmail's label palette as #RRGGBB"`
	BackgroundColor       string `name:"background-color" help:"Background color from Gmail's label palette as #RRGGBB"`
	LabelListVisibility   string `name:"label-list-visibility" help:"Label-list visibility: labelShow|labelShowIfUnread|labelHide"`
	MessageListVisibility string `name:"message-list-visibility" help:"Message-list visibility: show|hide"`
}

func (c *GmailLabelsStyleCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	labelRaw := strings.TrimSpace(c.Label)
	if labelRaw == "" {
		return usage("label is required")
	}
	textColor, err := normalizeGmailLabelHexColor(c.TextColor, "--text-color")
	if err != nil {
		return err
	}
	backgroundColor, err := normalizeGmailLabelHexColor(c.BackgroundColor, "--background-color")
	if err != nil {
		return err
	}
	if textColor == "" && backgroundColor == "" && c.LabelListVisibility == "" && c.MessageListVisibility == "" {
		return usage("specify at least one style field")
	}
	if validateErr := validateGmailLabelVisibility(c.LabelListVisibility, "--label-list-visibility", "labelShow", "labelShowIfUnread", "labelHide"); validateErr != nil {
		return validateErr
	}
	if validateErr := validateGmailLabelVisibility(c.MessageListVisibility, "--message-list-visibility", "show", "hide"); validateErr != nil {
		return validateErr
	}

	if exit := dryRunExit(ctx, flags, "gmail.labels.style", map[string]any{
		"label":                 labelRaw,
		"textColor":             textColor,
		"backgroundColor":       backgroundColor,
		"labelListVisibility":   c.LabelListVisibility,
		"messageListVisibility": c.MessageListVisibility,
	}); exit != nil {
		return exit
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	label, err := resolveMutableGmailLabel(ctx, svc, c.Label)
	if err != nil {
		return err
	}
	if label.Type == "system" {
		return usagef("cannot style system label %q", label.Name)
	}

	patch := &gmail.Label{
		LabelListVisibility:   strings.TrimSpace(c.LabelListVisibility),
		MessageListVisibility: strings.TrimSpace(c.MessageListVisibility),
	}
	if textColor != "" || backgroundColor != "" {
		color := &gmail.LabelColor{}
		if label.Color != nil {
			color.TextColor = label.Color.TextColor
			color.BackgroundColor = label.Color.BackgroundColor
		}
		if textColor != "" {
			color.TextColor = textColor
		}
		if backgroundColor != "" {
			color.BackgroundColor = backgroundColor
		}
		patch.Color = color
	}

	updated, err := svc.Users.Labels.Patch("me", label.Id, patch).Context(ctx).Do()
	if err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"label": updated})
	}
	u.Out().Linef("Styled label: %s (id: %s)", updated.Name, updated.Id)
	return nil
}

func validateGmailLabelVisibility(value, field string, allowed ...string) error {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	for _, candidate := range allowed {
		if value == candidate {
			return nil
		}
	}
	return usagef("%s must be one of: %s", field, strings.Join(allowed, ", "))
}

type GmailLabelsListCmd struct{}

func (c *GmailLabelsListCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	resp, err := svc.Users.Labels.List("me").Context(ctx).Do()
	if err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"labels": resp.Labels})
	}
	if len(resp.Labels) == 0 {
		u.Err().Println("No labels")
		return nil
	}

	return outfmt.WriteTable(ctx, stdoutWriter(ctx), compactRows(resp.Labels), gmailLabelColumns())
}

type GmailLabelsModifyCmd struct {
	ThreadIDs []string `arg:"" name:"threadId" help:"Thread IDs"`
	Add       []string `name:"add" sep:"none" help:"Labels to add (comma-separated or repeated; name or ID)"`
	Remove    []string `name:"remove" sep:"none" help:"Labels to remove (comma-separated or repeated; name or ID)"`
}

func (c *GmailLabelsModifyCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	threadIDs := c.ThreadIDs
	if len(threadIDs) == 0 {
		return usage("missing threadId")
	}
	addLabels := splitCSVAllRaw(c.Add)
	removeLabels := splitCSVAllRaw(c.Remove)
	if len(addLabels) == 0 && len(removeLabels) == 0 {
		return usage("must specify --add and/or --remove")
	}

	if err := dryRunExit(ctx, flags, "gmail.labels.modify", map[string]any{
		"thread_ids": threadIDs,
		"add":        addLabels,
		"remove":     removeLabels,
	}); err != nil {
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

	idMap, err := fetchLabelNameToID(svc)
	if err != nil {
		return err
	}

	addIDs := resolveLabelIDs(addLabels, idMap)
	removeIDs := resolveLabelIDs(removeLabels, idMap)

	type result struct {
		ThreadID string `json:"threadId"`
		Success  bool   `json:"success"`
		Error    string `json:"error,omitempty"`
	}
	results := make([]result, 0, len(threadIDs))

	for _, tid := range threadIDs {
		_, err := svc.Users.Threads.Modify("me", tid, &gmail.ModifyThreadRequest{
			AddLabelIds:    addIDs,
			RemoveLabelIds: removeIDs,
		}).Context(ctx).Do()
		if err != nil {
			results = append(results, result{ThreadID: tid, Success: false, Error: errfmt.FormatDiagnostic(err)})
			if !outfmt.IsJSON(ctx) {
				u.Err().Errorf("%s: %s", tid, errfmt.FormatDiagnostic(err))
			}
			continue
		}
		results = append(results, result{ThreadID: tid, Success: true})
		if !outfmt.IsJSON(ctx) {
			u.Out().Linef("%s\tok", tid)
		}
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"results": results})
	}
	return nil
}

func fetchLabelNameToID(svc *gmail.Service) (map[string]string, error) {
	resp, err := svc.Users.Labels.List("me").Do()
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(resp.Labels))
	for _, l := range resp.Labels {
		if l.Id == "" {
			continue
		}
		m[l.Id] = l.Id
		if l.Name != "" {
			m[strings.ToLower(l.Name)] = l.Id
		}
	}
	return m, nil
}

func fetchLabelNameOnlyToID(svc *gmail.Service) (map[string]string, error) {
	resp, err := svc.Users.Labels.List("me").Do()
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(resp.Labels))
	for _, l := range resp.Labels {
		if l.Id == "" || l.Name == "" {
			continue
		}
		m[strings.ToLower(l.Name)] = l.Id
	}
	return m, nil
}

type GmailLabelsDeleteCmd struct {
	Label string `arg:"" name:"labelIdOrName" help:"Label ID or name"`
}

func (c *GmailLabelsDeleteCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	raw := strings.TrimSpace(c.Label)
	if raw == "" {
		return usage("label is required")
	}
	if dryRunErr := dryRunExit(ctx, flags, "gmail.labels.delete", map[string]any{
		"label": raw,
	}); dryRunErr != nil {
		return dryRunErr
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	label, err := resolveMutableGmailLabel(ctx, svc, c.Label)
	if err != nil {
		return err
	}

	// System labels cannot be deleted
	if label.Type == "system" {
		return usagef("cannot delete system label %q", label.Name)
	}

	if confirmErr := confirmDestructive(ctx, flags, fmt.Sprintf("delete label %q", label.Name)); confirmErr != nil {
		return confirmErr
	}

	if err := svc.Users.Labels.Delete("me", label.Id).Context(ctx).Do(); err != nil {
		return err
	}

	return writeResult(ctx, u,
		kv("deleted", true),
		kv("id", label.Id),
		kv("name", label.Name),
	)
}

func fetchLabelIDToName(svc *gmail.Service) (map[string]string, error) {
	resp, err := svc.Users.Labels.List("me").Do()
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(resp.Labels))
	for _, l := range resp.Labels {
		if l.Id == "" {
			continue
		}
		if l.Name != "" {
			m[l.Id] = l.Name
		} else {
			m[l.Id] = l.Id
		}
	}
	return m, nil
}
