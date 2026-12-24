package cmd

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	api "github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/outfmt"
)

const (
	gmailExportMaxBytes      int64 = 50 << 20
	gmailExportResponseBytes int64 = 72 << 20
)

type GmailExportCmd struct {
	Raw        GmailExportRawCmd        `cmd:"" help:"Export exact raw message bytes to a file"`
	Attachment GmailExportAttachmentCmd `cmd:"" help:"Export exact attachment bytes to a file"`
}

type GmailExportRawCmd struct {
	MessageID string `arg:"" name:"messageId" help:"Message ID"`
	Out       string `name:"out" required:"" help:"Destination file (written atomically)"`
	MaxBytes  int64  `name:"max-bytes" default:"52428800" help:"Decoded byte limit (1..52428800)"`
}

type GmailExportAttachmentCmd struct {
	MessageID    string `arg:"" name:"messageId" help:"Message ID"`
	AttachmentID string `arg:"" name:"attachmentId" help:"Attachment ID"`
	Out          string `name:"out" required:"" help:"Destination file (written atomically)"`
	MaxBytes     int64  `name:"max-bytes" default:"52428800" help:"Decoded byte limit (1..52428800)"`
}

type gmailExportKey struct {
	Kind         string
	MessageID    string
	AttachmentID string
}

type gmailExportMetadata struct {
	MessageID    string `json:"message_id"`
	AttachmentID string `json:"attachment_id,omitempty"`
	ThreadID     string `json:"thread_id,omitempty"`
	Size         int64  `json:"size"`
}

func (c *GmailExportRawCmd) Run(ctx context.Context, flags *RootFlags) error {
	return runGmailExport(ctx, flags, gmailExportKey{Kind: "raw", MessageID: c.MessageID}, c.Out, c.MaxBytes)
}

func (c *GmailExportAttachmentCmd) Run(ctx context.Context, flags *RootFlags) error {
	return runGmailExport(ctx, flags, gmailExportKey{Kind: "attachment", MessageID: c.MessageID, AttachmentID: c.AttachmentID}, c.Out, c.MaxBytes)
}

func runGmailExport(ctx context.Context, flags *RootFlags, key gmailExportKey, dest string, maxBytes int64) error {
	if err := validateGmailExport(key, maxBytes); err != nil {
		return err
	}
	if strings.TrimSpace(dest) == "" || dest == "-" {
		return usage("--out must name a destination file")
	}
	if err := dryRunExit(ctx, flags, "gmail.export."+key.Kind, map[string]any{
		"message_id": key.MessageID, "attachment_id": key.AttachmentID, "out": dest, "max_bytes": maxBytes,
	}); err != nil {
		return err
	}
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	ctx = api.WithResponseByteLimit(ctx, gmailExportResponseBytes)
	svc, err := gmailHTTPClient(ctx, account)
	if err != nil {
		return err
	}
	data, info, err := fetchGmailExport(ctx, svc, key, maxBytes)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := writePrivateExport(ctx, dest, data); err != nil {
		return fmt.Errorf("write export: %w", err)
	}
	return outfmt.WriteJSON(ctx, stdoutWriter(ctx), info)
}

func validateGmailExport(key gmailExportKey, maxBytes int64) error {
	if maxBytes <= 0 || maxBytes > gmailExportMaxBytes {
		return usage("--max-bytes must be between 1 and 52428800")
	}
	if !gmailExportIDValid(key.MessageID) || (key.Kind == "attachment" && !gmailExportIDValid(key.AttachmentID)) {
		return usage("export IDs must be 1..4096 URL-safe token characters")
	}
	if key.Kind != "raw" && key.Kind != "attachment" {
		return usage("unknown export kind")
	}
	return nil
}

func gmailExportIDValid(value string) bool {
	if len(value) == 0 || len(value) > 4096 {
		return false
	}
	for _, ch := range []byte(value) {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-') {
			return false
		}
	}
	return true
}

func fetchGmailExport(ctx context.Context, svc *http.Client, key gmailExportKey, maxBytes int64) ([]byte, gmailExportMetadata, error) {
	info := gmailExportMetadata{MessageID: key.MessageID, AttachmentID: key.AttachmentID}
	if err := validateGmailExport(key, maxBytes); err != nil {
		return nil, info, err
	}
	endpoint := "https://gmail.googleapis.com/gmail/v1/users/me/messages/" + key.MessageID
	opts := url.Values{"format": {"raw"}, "fields": {"id,threadId,raw"}}
	field := "raw"
	if key.Kind == "attachment" {
		endpoint += "/attachments/" + key.AttachmentID
		opts = url.Values{"fields": {"data,size"}}
		field = "data"
	}
	fields, err := readRawObject(ctx, svc, endpoint, opts, "Gmail export")
	if err != nil {
		return nil, info, err
	}
	var encoded *string
	if json.Unmarshal(fields[field], &encoded) != nil || encoded == nil {
		return nil, info, fmt.Errorf("provider omitted export data")
	}
	var size *int64
	if key.Kind == "raw" {
		var id string
		if json.Unmarshal(fields["id"], &id) != nil || id != key.MessageID || *encoded == "" {
			return nil, info, fmt.Errorf("invalid raw message or missing identity")
		}
		if raw, ok := fields["threadId"]; ok && (json.Unmarshal(raw, &info.ThreadID) != nil || !gmailExportIDValid(info.ThreadID)) {
			return nil, info, fmt.Errorf("invalid thread identity")
		}
	} else if json.Unmarshal(fields["size"], &size) != nil || size == nil || *size < 0 {
		return nil, info, fmt.Errorf("invalid attachment size")
	}
	data, err := decodeGmailExport(*encoded, maxBytes)
	if err != nil {
		return nil, info, err
	}
	if size != nil && *size != int64(len(data)) {
		return nil, info, fmt.Errorf("provider attachment size mismatch")
	}
	info.Size = int64(len(data))
	return data, info, nil
}

func decodeGmailExport(encoded string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 || maxBytes > gmailExportMaxBytes {
		return nil, usage("invalid export byte limit")
	}
	unpadded := strings.TrimRight(encoded, "=")
	padding := len(encoded) - len(unpadded)
	if padding > 2 || (padding > 0 && len(encoded)%4 != 0) {
		return nil, fmt.Errorf("invalid provider base64url encoding")
	}
	for _, ch := range []byte(unpadded) {
		if !((ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '-') {
			return nil, fmt.Errorf("invalid provider base64url encoding")
		}
	}
	if int64(base64.RawURLEncoding.DecodedLen(len(unpadded))) > maxBytes {
		return nil, fmt.Errorf("decoded export exceeds byte limit")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(unpadded)
	if err != nil {
		return nil, fmt.Errorf("invalid provider base64url encoding: %w", err)
	}
	return data, nil
}
