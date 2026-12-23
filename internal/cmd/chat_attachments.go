package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"google.golang.org/api/chat/v1"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type ChatAttachmentsCmd struct {
	Download ChatAttachmentsDownloadCmd `cmd:"" name:"download" help:"Download a message's attachments read-only (spaces.messages.get + media.download)"`
}

type chatAttachmentItem struct {
	Name              string                 `json:"name"`
	ContentName       string                 `json:"contentName,omitempty"`
	ContentType       string                 `json:"contentType,omitempty"`
	Source            string                 `json:"source,omitempty"`
	AttachmentDataRef *chatAttachmentDataRef `json:"attachmentDataRef,omitempty"`
	DriveDataRef      *chatDriveDataRef      `json:"driveDataRef,omitempty"`
}

type chatAttachmentDataRef struct {
	ResourceName string `json:"resourceName,omitempty"`
}

type chatDriveDataRef struct {
	DriveFileID string `json:"driveFileId,omitempty"`
}

const defaultChatAttachmentFilename = "attachment.bin"

func compactChatAttachments(attachments []*chat.Attachment) []*chatAttachmentItem {
	var items []*chatAttachmentItem
	for _, attachment := range attachments {
		if attachment == nil {
			continue
		}
		item := &chatAttachmentItem{
			Name:        attachment.Name,
			ContentName: attachment.ContentName,
			ContentType: attachment.ContentType,
			Source:      attachment.Source,
		}
		if ref := attachment.AttachmentDataRef; ref != nil && ref.ResourceName != "" {
			item.AttachmentDataRef = &chatAttachmentDataRef{ResourceName: ref.ResourceName}
		}
		if ref := attachment.DriveDataRef; ref != nil && ref.DriveFileId != "" {
			item.DriveDataRef = &chatDriveDataRef{DriveFileID: ref.DriveFileId}
		}
		items = append(items, item)
	}
	return items
}

type ChatAttachmentsDownloadCmd struct {
	Name      string `arg:"" name:"name" help:"Message (spaces/.../messages/...) or one attachment (spaces/.../messages/.../attachments/...)"`
	Out       string `name:"out" aliases:"output" help:"Output file (one attachment) or directory (default: the current directory)"`
	Overwrite bool   `name:"overwrite" help:"Overwrite an existing file"`
}

func splitChatAttachmentName(raw string) (string, string, error) {
	name := strings.TrimSpace(raw)
	parts := strings.Split(name, "/")
	valid := func(n int) bool {
		if len(parts) != n || parts[0] != "spaces" || parts[2] != "messages" {
			return false
		}
		if n == 6 && parts[4] != "attachments" {
			return false
		}
		for _, part := range parts {
			if part == "" || part == "." || part == ".." || strings.ContainsAny(part, "\\?#") {
				return false
			}
		}
		return true
	}
	switch {
	case valid(4):
		return name, "", nil
	case valid(6):
		return strings.Join(parts[:4], "/"), name, nil
	}
	return "", "", usagef("invalid name %q: expected spaces/<space>/messages/<message>[/attachments/<attachment>]", raw)
}

func chatAttachmentFilename(raw string) string {
	name := sanitizeAttachmentFilename(raw, defaultChatAttachmentFilename)
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || strings.ContainsRune(`/\:*?"<>|`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" || !filepath.IsLocal(name) || name != filepath.Base(name) {
		return defaultChatAttachmentFilename
	}
	if strings.ContainsAny(name[:1], ".-~") {
		name = "attachment-" + name
	}
	return name
}

func chatAttachmentPaths(items []*chatAttachmentItem, out string, directory, overwrite bool) ([]string, error) {
	paths := make([]string, len(items))
	seen := make(map[string]bool)
	for i, item := range items {
		if item.DriveDataRef != nil || item.AttachmentDataRef == nil {
			continue
		}
		dest := out
		if directory {
			dest = filepath.Join(out, chatAttachmentFilename(item.ContentName))
		}
		abs, err := filepath.Abs(dest)
		if err != nil {
			return nil, err
		}
		key := cases.Fold().String(norm.NFC.String(abs))
		if !directory && len(seen) > 0 {
			return nil, usage("multiple uploads need an output directory or an individual attachment name")
		}
		if seen[key] {
			return nil, usage("multiple attachments have the same destination; download them individually with explicit --out files")
		}
		seen[key] = true
		paths[i] = abs
	}
	if directory && overwrite {
		return nil, usage("--overwrite requires an explicit --out file; sender-selected filenames cannot overwrite files")
	}
	for _, dest := range paths {
		if dest == "" {
			continue
		}
		info, err := os.Lstat(dest)
		if err == nil && (!overwrite || !info.Mode().IsRegular()) {
			return nil, usage("attachment destination already exists; choose a new path or specify a regular file with --overwrite")
		}
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
	}
	return paths, nil
}

func chatOutputPath(raw string) (string, error) {
	if raw == "" {
		return "", nil
	}
	var err error
	if strings.HasPrefix(raw, "~/") || filepath.Separator == '\\' && strings.HasPrefix(raw, `~\`) {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			return "", homeErr
		}
		raw = home + string(filepath.Separator) + raw[2:]
	} else if raw == "~" {
		return os.UserHomeDir()
	}
	if filepath.Separator == '\\' {
		return filepath.Abs(raw)
	}
	if !filepath.IsAbs(raw) {
		wd, wdErr := os.Getwd()
		if wdErr != nil {
			return "", wdErr
		}
		wd, err = filepath.EvalSymlinks(wd)
		if err != nil {
			return "", err
		}
		raw = wd + string(filepath.Separator) + raw
	}
	parts := strings.Split(filepath.ToSlash(raw), "/")
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] == ".." {
			base, resolveErr := filepath.EvalSymlinks(filepath.FromSlash(strings.Join(parts[:i+1], "/")))
			if resolveErr != nil {
				return "", resolveErr
			}
			return filepath.Join(base, filepath.FromSlash(strings.Join(parts[i+1:], "/"))), nil
		}
	}
	return raw, nil
}

func (c *ChatAttachmentsDownloadCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)
	messageName, attachmentName, err := splitChatAttachmentName(c.Name)
	if err != nil {
		return err
	}
	outFlag := c.Out
	outPath, err := chatOutputPath(outFlag)
	if err != nil {
		return err
	}
	if dryRunErr := dryRunExit(ctx, flags, "chat.attachments.download", map[string]any{
		"message":    messageName,
		"attachment": attachmentName,
		"out":        outPath,
		"overwrite":  c.Overwrite,
	}); dryRunErr != nil {
		return dryRunErr
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	if err = requireWorkspaceAccount(account); err != nil {
		return err
	}
	svc, err := chatService(ctx, account)
	if err != nil {
		return err
	}

	msg, err := svc.Spaces.Messages.Get(messageName).Context(ctx).Do()
	if err != nil {
		return err
	}
	attachments := compactChatAttachments(msg.Attachment)
	if attachmentName != "" {
		if msg.Name != "" {
			attachmentName = msg.Name + strings.TrimPrefix(attachmentName, messageName)
		}
		var picked []*chatAttachmentItem
		for _, item := range attachments {
			if item.Name == attachmentName {
				picked = append(picked, item)
			}
		}
		if len(picked) == 0 {
			return usagef("attachment %q not found on %s (%d attachment(s))", attachmentName, messageName, len(attachments))
		}
		attachments = picked
	}
	base := filepath.Base(outFlag)
	toDir := outFlag == "" || base == "." || base == ".." || isDirIntent(outFlag, outPath)
	paths, err := chatAttachmentPaths(attachments, outPath, toDir, c.Overwrite)
	if err != nil {
		return err
	}
	results := make([]map[string]any, 0, len(attachments))
	for i, item := range attachments {
		row := map[string]any{
			"name":        item.Name,
			"contentName": item.ContentName,
			"contentType": item.ContentType,
			"source":      item.Source,
		}
		switch {
		case item.DriveDataRef != nil:
			row["driveFileId"] = item.DriveDataRef.DriveFileID
			row["skipped"] = "DRIVE_FILE: read it with gog drive download " + item.DriveDataRef.DriveFileID
		case item.AttachmentDataRef == nil:
			row["skipped"] = "no attachmentDataRef to download"
		default:
			path, size, sum, dlErr := downloadChatAttachment(ctx, svc, item.AttachmentDataRef.ResourceName, paths[i], c.Overwrite)
			if dlErr != nil {
				if len(results) > 0 {
					if emitErr := writeChatDownloads(ctx, u, messageName, results); emitErr != nil {
						return fmt.Errorf("download %s: %w (also failed to report prior results: %w)", item.Name, dlErr, emitErr)
					}
				}
				return fmt.Errorf("download %s failed after %d completed or skipped attachments; retry this attachment by name: %w", item.Name, len(results), dlErr)
			}
			row["path"] = path
			row["bytes"] = size
			row["sha256"] = sum
		}
		results = append(results, row)
	}

	return writeChatDownloads(ctx, u, messageName, results)
}

func writeChatDownloads(ctx context.Context, u *ui.UI, messageName string, results []map[string]any) error {
	if outfmt.IsJSON(ctx) {
		ctx = outfmt.WithUntrustedContentKeys(ctx, "contentName", "contentType", "path")
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"message":     messageName,
			"attachments": results,
		})
	}
	if len(results) == 0 {
		u.Err().Println("No attachments")
		return nil
	}
	for _, row := range results {
		u.Out().Linef("name\t%s", tsvSafeValue(row["name"]))
		for _, key := range []string{"contentName", "contentType", "source", "path", "bytes", "sha256", "driveFileId", "skipped"} {
			if v, ok := row[key]; ok && fmt.Sprint(v) != "" {
				u.Out().Linef("%s\t%s", key, tsvSafeValue(v))
			}
		}
	}
	return nil
}

func downloadChatAttachment(ctx context.Context, svc *chat.Service, resourceName, dest string, overwrite bool) (string, int64, string, error) {
	resp, err := svc.Media.Download(resourceName).Context(ctx).Download()
	if err != nil {
		return "", 0, "", err
	}
	defer resp.Body.Close()
	dir := filepath.Dir(dest)
	if mkdirErr := os.MkdirAll(dir, 0o700); mkdirErr != nil {
		return "", 0, "", mkdirErr
	}
	f, err := os.CreateTemp(dir, ".gog-chat-*")
	if err != nil {
		return "", 0, "", err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	hash := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, hash), resp.Body)
	closeErr := f.Close()
	if copyErr != nil {
		return "", 0, "", copyErr
	}
	if closeErr != nil {
		return "", 0, "", closeErr
	}
	if overwrite {
		err = os.Rename(f.Name(), dest)
	} else {
		err = os.Link(f.Name(), dest)
	}
	if err != nil {
		return "", 0, "", err
	}
	return dest, n, hex.EncodeToString(hash.Sum(nil)), nil
}
