package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/api/drive/v3"

	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type DriveDownloadCmd struct {
	MaxBytes  int64          `name:"max-bytes" help:"Maximum download bytes (0 for unlimited); requires file output without --overwrite or --tab"`
	FileID    string         `arg:"" name:"fileId" help:"File ID"`
	Output    OutputPathFlag `embed:""`
	Format    string         `name:"format" help:"Export format for Google Docs files: pdf|csv|xlsx|pptx|txt|png|docx|md (default: inferred)"`
	Tab       string         `name:"tab" help:"(experimental) Export a specific tab by title or ID (Google Docs only; see 'gog docs list-tabs')"`
	Overwrite bool           `name:"overwrite" help:"Overwrite an existing output file"`
}

func (c *DriveDownloadCmd) Run(ctx context.Context, flags *RootFlags) error {
	if c.MaxBytes < 0 {
		return usage("--max-bytes must be nonnegative")
	}
	if c.MaxBytes > 0 && (c.Overwrite || c.Tab != "" || isStdoutPath(c.Output.Path)) {
		return usage("--max-bytes requires file output without --overwrite or --tab")
	}
	fileID := normalizeGoogleID(strings.TrimSpace(c.FileID))
	if fileID == "" {
		return usage("empty fileId")
	}

	if tab := strings.TrimSpace(c.Tab); tab != "" {
		if f := c.Format; f != "" && f != formatAuto {
			if _, fmtErr := tabExportFormatParam(f); fmtErr != nil {
				return usagef("--tab limits export formats (pdf|docx|txt|md|html); %q is not supported with --tab", f)
			}
		}
		return runDocsTabExport(ctx, flags, tabExportParams{
			DocID:     fileID,
			OutFlag:   c.Output.Path,
			Format:    c.Format,
			TabQuery:  tab,
			Overwrite: c.Overwrite,
		})
	}

	u := ui.FromContext(ctx)
	if formatErr := validateDriveDownloadFormatFlag(c.Format); formatErr != nil {
		return formatErr
	}

	rawOutPathFlag := strings.TrimSpace(c.Output.Path)
	outPathFlag := rawOutPathFlag
	if outPathFlag != "" {
		expanded, expandErr := config.ExpandPath(outPathFlag)
		if expandErr != nil {
			return expandErr
		}
		outPathFlag = expanded
	}
	if outfmt.IsJSON(ctx) && isStdoutPath(outPathFlag) {
		return usage("can't combine --json with --out -")
	}
	defaultDir := ""
	if outPathFlag == "" {
		layout, layoutErr := commandLayout(ctx, config.PathKindConfig)
		if layoutErr != nil {
			return layoutErr
		}
		defaultDir = layout.DriveDownloadsDir()
	}
	if dryRunErr := dryRunExit(ctx, flags, "drive.download", map[string]any{
		"file_id":               fileID,
		"out":                   outPathFlag,
		"default_downloads_dir": defaultDir,
		"format":                strings.ToLower(strings.TrimSpace(c.Format)),
		"overwrite":             c.Overwrite,
	}); dryRunErr != nil {
		return dryRunErr
	}

	account, err := requireAccount(flags)
	if err != nil {
		return err
	}

	svc, err := driveService(ctx, account)
	if err != nil {
		return err
	}

	meta, err := svc.Files.Get(fileID).
		SupportsAllDrives(true).
		Fields("id, name, mimeType, shortcutDetails(targetId)").
		Context(ctx).
		Do()
	if err != nil {
		return err
	}
	if meta.MimeType == driveMimeShortcut {
		meta, err = driveShortcutTarget(ctx, svc, meta)
		if err != nil {
			return err
		}
	}
	if meta.Name == "" {
		return errors.New("file has no name")
	}
	if fileFormatErr := validateDriveDownloadFormatForFile(meta, c.Format); fileFormatErr != nil {
		return fileFormatErr
	}

	destPath, err := resolveDriveDownloadDestPath(meta, rawOutPathFlag, defaultDir)
	if err != nil {
		return err
	}

	downloadedPath, size, err := downloadDriveFileBounded(ctx, svc, meta, destPath, c.Format, c.Overwrite, c.MaxBytes)
	if err != nil {
		return err
	}

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"path": downloadedPath,
			"size": size,
		})
	}
	if isStdoutPath(downloadedPath) {
		return nil
	}

	u.Out().Linef("path\t%s", downloadedPath)
	u.Out().Linef("size\t%s", formatDriveSize(size))
	return nil
}

// driveShortcutTarget returns the metadata of the file a shortcut points to.
// A shortcut has no content of its own, and Drive exports only Docs Editors
// files, so downloading the shortcut itself cannot succeed.
func driveShortcutTarget(ctx context.Context, svc *drive.Service, shortcut *drive.File) (*drive.File, error) {
	if shortcut.ShortcutDetails == nil || strings.TrimSpace(shortcut.ShortcutDetails.TargetId) == "" {
		return nil, fmt.Errorf("shortcut %s has no target", shortcut.Id)
	}
	targetID := strings.TrimSpace(shortcut.ShortcutDetails.TargetId)
	target, err := svc.Files.Get(targetID).
		SupportsAllDrives(true).
		Fields("id, name, mimeType").
		Context(ctx).
		Do()
	if err != nil {
		return nil, fmt.Errorf("shortcut %s points to %s, which could not be read: %w", shortcut.Id, targetID, err)
	}
	return target, nil
}

func downloadDriveFile(ctx context.Context, svc *drive.Service, meta *drive.File, destPath string, format string, overwrite bool) (string, int64, error) {
	return downloadDriveFileBounded(ctx, svc, meta, destPath, format, overwrite, 0)
}

func downloadDriveFileBounded(ctx context.Context, svc *drive.Service, meta *drive.File, destPath, format string, overwrite bool, maxBytes int64) (string, int64, error) {
	if maxBytes < 0 || (maxBytes > 0 && (overwrite || isStdoutPath(destPath))) {
		return "", 0, usage("bounded downloads require new file output")
	}
	isGoogleDoc := strings.HasPrefix(meta.MimeType, "application/vnd.google-apps.")
	normalizedFormat := strings.ToLower(strings.TrimSpace(format))
	if normalizedFormat == formatAuto {
		normalizedFormat = ""
	}

	if !isGoogleDoc && normalizedFormat != "" {
		return "", 0, fmt.Errorf("--format %q not supported for non-Google Workspace files (mimeType=%q); file can only be downloaded as-is", format, meta.MimeType)
	}
	if fileFormatErr := validateDriveDownloadFormatForFile(meta, format); fileFormatErr != nil {
		return "", 0, fileFormatErr
	}

	var (
		resp    *http.Response
		outPath string
		err     error
	)

	if isGoogleDoc {
		var exportMimeType string
		if normalizedFormat == "" {
			exportMimeType = driveExportMimeType(meta.MimeType)
		} else {
			var mimeErr error
			exportMimeType, mimeErr = driveExportMimeTypeForFormat(meta.MimeType, normalizedFormat)
			if mimeErr != nil {
				return "", 0, mimeErr
			}
		}
		if isStdoutPath(destPath) {
			outPath = stdoutPath
		} else {
			outPath = replaceExt(destPath, driveExportExtension(exportMimeType))
		}
		resp, err = driveExportRequest(ctx, svc, meta.Id, exportMimeType)
	} else {
		outPath = destPath
		resp, err = driveDownloadRequest(ctx, svc, meta.Id)
	}
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errorBody io.Reader = resp.Body
		if maxBytes > 0 {
			errorBody = io.LimitReader(resp.Body, 8192)
		}
		body, _ := io.ReadAll(errorBody)
		return "", 0, fmt.Errorf("download failed: %s: %s", resp.Status, strings.TrimSpace(string(body)))
	}

	if isStdoutPath(outPath) {
		n, copyErr := io.Copy(stdoutWriter(ctx), resp.Body)
		return stdoutPath, n, copyErr
	}

	if maxBytes > 0 && resp.ContentLength > maxBytes {
		return "", 0, fmt.Errorf("download exceeds --max-bytes %d", maxBytes)
	}
	f, outPath, err := openUserOutputFile(outPath, outputFileOptions{
		Overwrite: overwrite,
		FileMode:  0o600,
		DirMode:   0o700,
	})
	if err != nil {
		return "", 0, err
	}
	defer f.Close()

	if maxBytes > 0 {
		n, copyErr := io.Copy(f, io.LimitReader(resp.Body, maxBytes))
		if copyErr == nil {
			var probe [1]byte
			extra, readErr := io.ReadFull(resp.Body, probe[:])
			if extra > 0 {
				copyErr = fmt.Errorf("download exceeds --max-bytes %d", maxBytes)
			} else if readErr != io.EOF {
				copyErr = readErr
			}
		}
		if closeErr := f.Close(); copyErr == nil {
			copyErr = closeErr
		}
		if copyErr != nil {
			_ = os.Remove(outPath)
			return "", 0, copyErr
		}
		return outPath, n, nil
	}
	n, err := io.Copy(f, resp.Body)
	if err != nil {
		return "", 0, err
	}
	return outPath, n, nil
}

func validateDriveDownloadFormatFlag(format string) error {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" {
		return nil
	}
	switch format {
	case "pdf", "csv", "xlsx", "pptx", "txt", "png", "docx", "md", "html":
		return nil
	default:
		return usagef("invalid --format %q (use pdf|csv|xlsx|pptx|txt|png|docx|md|html)", format)
	}
}

func validateDriveDownloadFormatForFile(meta *drive.File, format string) error {
	if meta == nil {
		return errors.New("missing file metadata")
	}
	isGoogleDoc := strings.HasPrefix(meta.MimeType, "application/vnd.google-apps.")
	if isGoogleDoc {
		return nil
	}
	if strings.TrimSpace(format) == "" {
		return nil
	}
	return usagef("--format %q not supported for non-Google Workspace files (mimeType=%q); file can only be downloaded as-is", format, meta.MimeType)
}

func driveDownload(ctx context.Context, svc *drive.Service, fileID string) (*http.Response, error) {
	return svc.Files.Get(fileID).SupportsAllDrives(true).Context(ctx).Download()
}

func driveExportDownload(ctx context.Context, svc *drive.Service, fileID string, mimeType string) (*http.Response, error) {
	return svc.Files.Export(fileID, mimeType).Context(ctx).Download()
}

func replaceExt(path string, ext string) string {
	base := strings.TrimSuffix(path, filepath.Ext(path))
	return base + ext
}

func driveExportMimeType(googleMimeType string) string {
	switch googleMimeType {
	case driveMimeGoogleDoc:
		return mimePDF
	case driveMimeGoogleSheet:
		return mimeCSV
	case driveMimeGoogleSlides:
		return mimePDF
	case driveMimeGoogleDrawing:
		return mimePNG
	case driveMimeGoogleSite:
		return mimeHTML
	default:
		return mimePDF
	}
}

func driveExportMimeTypeForFormat(googleMimeType string, format string) (string, error) {
	format = strings.ToLower(strings.TrimSpace(format))
	if format == "" || format == formatAuto {
		return driveExportMimeType(googleMimeType), nil
	}

	switch googleMimeType {
	case driveMimeGoogleDoc:
		switch format {
		case defaultExportFormat:
			return mimePDF, nil
		case "docx":
			return mimeDocx, nil
		case "txt":
			return mimeTextPlain, nil
		case "md":
			return mimeTextMarkdown, nil
		case "html":
			return mimeHTML, nil
		default:
			return "", fmt.Errorf("invalid --format %q for Google Doc (use pdf|docx|txt|md|html)", format)
		}
	case driveMimeGoogleSheet:
		switch format {
		case defaultExportFormat:
			return mimePDF, nil
		case "csv":
			return mimeCSV, nil
		case "xlsx":
			return mimeXlsx, nil
		default:
			return "", fmt.Errorf("invalid --format %q for Google Sheet (use pdf|csv|xlsx)", format)
		}
	case driveMimeGoogleSlides:
		switch format {
		case defaultExportFormat:
			return mimePDF, nil
		case "pptx":
			return mimePptx, nil
		default:
			return "", fmt.Errorf("invalid --format %q for Google Slides (use pdf|pptx)", format)
		}
	case driveMimeGoogleDrawing:
		switch format {
		case "png":
			return mimePNG, nil
		case defaultExportFormat:
			return mimePDF, nil
		default:
			return "", fmt.Errorf("invalid --format %q for Google Drawing (use png|pdf)", format)
		}
	case driveMimeGoogleSite:
		return "", errors.New("google sites cannot be exported through Drive; use 'gog sites url <siteId>' to open the site")
	default:
		if format == defaultExportFormat {
			return mimePDF, nil
		}
		return "", fmt.Errorf("invalid --format %q for file type %q (use pdf)", format, googleMimeType)
	}
}

func driveExportExtension(mimeType string) string {
	switch mimeType {
	case mimePDF:
		return extPDF
	case mimeCSV:
		return extCSV
	case mimeXlsx:
		return extXlsx
	case mimeDocx:
		return extDocx
	case mimePptx:
		return extPptx
	case mimePNG:
		return extPNG
	case mimeTextPlain:
		return extTXT
	case mimeTextMarkdown:
		return extMD
	case mimeHTML:
		return extHTML
	default:
		return extPDF
	}
}
