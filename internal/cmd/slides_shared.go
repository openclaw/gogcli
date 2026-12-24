package cmd

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/slides/v1"

	"github.com/openclaw/gogcli/internal/errfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

const (
	imageExtJPG   = ".jpg"
	imageExtJPEG  = ".jpeg"
	imageExtGIF   = ".gif"
	imageMimeJPEG = "image/jpeg"
	imageMimeGIF  = "image/gif"

	placeholderTypeBody = "BODY"
)

type slidesImageSource struct {
	localPath string
	mimeType  string
	imageURL  string
}

func resolveSlidesImageSource(localImage, imageURL string) (slidesImageSource, error) {
	imageURL = strings.TrimSpace(imageURL)
	if localImage == "" && imageURL == "" {
		return slidesImageSource{}, usage("required: image argument or --url")
	}
	if localImage != "" && imageURL != "" {
		return slidesImageSource{}, usage("image argument and --url are mutually exclusive")
	}
	if imageURL != "" {
		parsed, err := url.ParseRequestURI(imageURL)
		if err != nil || !strings.EqualFold(parsed.Scheme, "https") || parsed.Host == "" || parsed.User != nil {
			return slidesImageSource{}, usage("--url must be a public HTTPS image URL without embedded credentials")
		}
		return slidesImageSource{imageURL: parsed.String()}, nil
	}

	mimeType, err := slidesImageMIMEType(localImage)
	if err != nil {
		return slidesImageSource{}, err
	}
	return slidesImageSource{localPath: localImage, mimeType: mimeType}, nil
}

func slidesImageMIMEType(localImage string) (string, error) {
	ext := strings.ToLower(filepath.Ext(localImage))
	switch ext {
	case extPNG:
		return mimePNG, nil
	case imageExtJPG, imageExtJPEG:
		return imageMimeJPEG, nil
	case imageExtGIF:
		return imageMimeGIF, nil
	default:
		return "", usagef("unsupported image format %q (use PNG, JPG, or GIF)", ext)
	}
}

func prepareSlidesImageURL(ctx context.Context, account string, source slidesImageSource) (string, func(), error) {
	if source.imageURL != "" {
		return source.imageURL, func() {}, nil
	}

	driveSvc, err := driveService(ctx, account)
	if err != nil {
		return "", nil, err
	}
	imgFile, err := os.Open(source.localPath)
	if err != nil {
		return "", nil, fmt.Errorf("open image: %w", err)
	}
	defer imgFile.Close()

	driveFile, err := driveSvc.Files.Create(&drive.File{
		Name:     filepath.Base(source.localPath),
		MimeType: source.mimeType,
	}).Media(imgFile).Fields("id, webContentLink").Context(ctx).Do()
	if err != nil {
		return "", nil, fmt.Errorf("upload image to Drive: %w", err)
	}

	cleanup := func() {
		if err := driveSvc.Files.Delete(driveFile.Id).Context(context.WithoutCancel(ctx)).Do(); err != nil {
			ui.FromContext(ctx).Err().Linef("Warning: failed to delete temporary Drive image %s; it may remain publicly readable until removed: %v", driveFile.Id, errfmt.FormatDiagnostic(err))
		}
	}
	if _, err := driveSvc.Permissions.Create(driveFile.Id, &drive.Permission{
		Type: "anyone",
		Role: "reader",
	}).Context(ctx).Do(); err != nil {
		cleanup()
		return "", nil, fmt.Errorf("set image permissions: %w", err)
	}

	return driveImageDownloadURL(driveFile.Id), cleanup, nil
}

func resolveSlidesNotesInput(notes *string, notesFile string) (string, bool, error) {
	if notesFile != "" {
		data, err := os.ReadFile(notesFile) //nolint:gosec // Kong validates --notes-file as an existing file.
		if err != nil {
			return "", false, fmt.Errorf("read notes file: %w", err)
		}
		return string(data), true, nil
	}
	if notes != nil {
		return *notes, true, nil
	}
	return "", false, nil
}

func findSlidesPageByID(pres *slides.Presentation, slideID string) (*slides.Page, int) {
	if pres == nil {
		return nil, -1
	}
	for i, slide := range pres.Slides {
		if slide != nil && slide.ObjectId == slideID {
			return slide, i
		}
	}
	return nil, -1
}

func findSpeakerNotesObjectID(slide *slides.Page) string {
	if slide == nil || slide.SlideProperties == nil || slide.SlideProperties.NotesPage == nil {
		return ""
	}

	notesPage := slide.SlideProperties.NotesPage
	if notesPage.NotesProperties != nil && notesPage.NotesProperties.SpeakerNotesObjectId != "" {
		return notesPage.NotesProperties.SpeakerNotesObjectId
	}

	for _, el := range notesPage.PageElements {
		if el != nil && el.Shape != nil && el.Shape.Placeholder != nil &&
			el.Shape.Placeholder.Type == placeholderTypeBody {
			return el.ObjectId
		}
	}
	return ""
}

func slidesPageElementHasText(page *slides.Page, objectID string) bool {
	if page == nil || objectID == "" {
		return false
	}
	for _, el := range page.PageElements {
		if el == nil || el.ObjectId != objectID || el.Shape == nil || el.Shape.Text == nil {
			continue
		}
		for _, textElement := range el.Shape.Text.TextElements {
			if textElement != nil && textElement.TextRun != nil && textElement.TextRun.Content != "" {
				return true
			}
		}
	}
	return false
}

func slidesTableCellTextState(pres *slides.Presentation, objectID string, rowIndex, columnIndex int64) (bool, bool) {
	for _, slide := range pres.Slides {
		if slide == nil {
			continue
		}
		if found, hasText := slidesTableCellStateInElements(slide.PageElements, objectID, rowIndex, columnIndex); found {
			return true, hasText
		}
	}
	return false, false
}

func slidesTableCellStateInElements(elements []*slides.PageElement, objectID string, rowIndex, columnIndex int64) (bool, bool) {
	for _, el := range elements {
		if el == nil {
			continue
		}
		if el.ObjectId == objectID && el.Table != nil {
			return slidesTableCellContentState(el.Table, rowIndex, columnIndex)
		}
		if el.ElementGroup != nil {
			if found, hasText := slidesTableCellStateInElements(el.ElementGroup.Children, objectID, rowIndex, columnIndex); found {
				return true, hasText
			}
		}
	}
	return false, false
}

func slidesTableCellContentState(table *slides.Table, rowIndex, columnIndex int64) (bool, bool) {
	if table == nil {
		return false, false
	}
	for rowPos, row := range table.TableRows {
		if row == nil {
			continue
		}
		for colPos, cell := range row.TableCells {
			if cell == nil {
				continue
			}
			cellRow := int64(rowPos)
			cellColumn := int64(colPos)
			if cell.Location != nil {
				cellRow = cell.Location.RowIndex
				cellColumn = cell.Location.ColumnIndex
			}
			if cellRow == rowIndex && cellColumn == columnIndex {
				return true, slidesTextContentHasDeletableText(cell.Text)
			}
		}
	}
	return false, false
}

func slidesTextContentHasDeletableText(content *slides.TextContent) bool {
	if content == nil {
		return false
	}
	var text strings.Builder
	for _, textElement := range content.TextElements {
		if textElement == nil {
			continue
		}
		if textElement.TextRun != nil {
			text.WriteString(textElement.TextRun.Content)
		}
		if textElement.AutoText != nil {
			text.WriteString(textElement.AutoText.Content)
		}
	}
	return strings.TrimSuffix(strings.TrimSuffix(text.String(), "\n"), "\r") != ""
}

func buildSlidesReplaceTextRequests(objectID string, text string, hasExistingText bool) []*slides.Request {
	return buildSlidesReplaceTextRequestsAt(objectID, text, hasExistingText, nil)
}

func buildSlidesReplaceTextRequestsAt(objectID string, text string, hasExistingText bool, cell *slides.TableCellLocation) []*slides.Request {
	requests := []*slides.Request{}
	if hasExistingText {
		requests = append(requests, &slides.Request{
			DeleteText: &slides.DeleteTextRequest{
				CellLocation: cell,
				ObjectId:     objectID,
				TextRange: &slides.Range{
					Type: "ALL",
				},
			},
		})
	}
	if text != "" {
		requests = append(requests, &slides.Request{
			InsertText: &slides.InsertTextRequest{
				CellLocation: cell,
				ObjectId:     objectID,
				Text:         text,
			},
		})
	}
	return requests
}

func slidesTableCellLocation(row, col int64) *slides.TableCellLocation {
	return &slides.TableCellLocation{
		RowIndex:        row,
		ColumnIndex:     col,
		ForceSendFields: []string{"RowIndex", "ColumnIndex"},
	}
}

func batchUpdateSlidesImageRequests(ctx context.Context, svc *slides.Service, presentationID string, req *slides.BatchUpdatePresentationRequest) error {
	return retryImageInsert(ctx, func() error {
		_, err := svc.Presentations.BatchUpdate(presentationID, req).Context(ctx).Do()
		return err
	})
}
