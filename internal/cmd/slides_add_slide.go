package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/slides/v1"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type SlidesAddSlideCmd struct {
	PresentationID string `arg:"" name:"presentationId" help:"Presentation ID"`
	Image          string `arg:"" name:"image" help:"Local image file (PNG/JPG)" type:"existingfile"`
	Notes          string `name:"notes" help:"Speaker notes text"`
	NotesFile      string `name:"notes-file" help:"Path to file containing speaker notes" type:"existingfile"`
	Before         string `name:"before" help:"Insert before this slide ID (appends to end if omitted)" optional:""`
}

func (c *SlidesAddSlideCmd) Run(ctx context.Context, flags *RootFlags) error {
	u := ui.FromContext(ctx)

	presentationID := strings.TrimSpace(c.PresentationID)
	if presentationID == "" {
		return usage("empty presentationId")
	}

	notes, _, err := resolveSlidesNotesInput(&c.Notes, c.NotesFile)
	if err != nil {
		return err
	}
	mimeType, err := slidesImageMIMEType(c.Image)
	if err != nil {
		return err
	}

	if err = dryRunExit(ctx, flags, "slides.add-slide", map[string]any{
		"presentation_id": presentationID,
		"image":           c.Image,
		"mime_type":       mimeType,
		"notes":           notes != "",
		"before":          strings.TrimSpace(c.Before),
	}); err != nil {
		return err
	}

	account, slidesSvc, err := requireGoogleService(ctx, flags, slidesService)
	if err != nil {
		return err
	}
	driveSvc, err := driveService(ctx, account)
	if err != nil {
		return err
	}

	imgFile, err := os.Open(c.Image)
	if err != nil {
		return fmt.Errorf("open image: %w", err)
	}
	defer imgFile.Close()

	driveFile, err := driveSvc.Files.Create(&drive.File{
		Name:     filepath.Base(c.Image),
		MimeType: mimeType,
	}).Media(imgFile).Fields("id, webContentLink").Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("upload image to Drive: %w", err)
	}

	defer func() {
		_ = driveSvc.Files.Delete(driveFile.Id).Context(ctx).Do()
	}()

	// Make publicly readable so the Slides API can fetch it
	_, err = driveSvc.Permissions.Create(driveFile.Id, &drive.Permission{
		Type: "anyone",
		Role: "reader",
	}).Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("set image permissions: %w", err)
	}

	imageURL := driveImageDownloadURL(driveFile.Id)

	pres, err := slidesSvc.Presentations.Get(presentationID).Context(ctx).Do()
	if err != nil {
		return fmt.Errorf("get presentation: %w", err)
	}

	pageWidth := pres.PageSize.Width
	pageHeight := pres.PageSize.Height
	insertionIndex := len(pres.Slides)
	if c.Before != "" {
		_, insertionIndex = findSlidesPageByID(pres, c.Before)
		if insertionIndex < 0 {
			return fmt.Errorf("slide %q not found in presentation", c.Before)
		}
	}

	slideID := fmt.Sprintf("s_%d", time.Now().UnixNano())

	createSlideReq := &slides.CreateSlideRequest{
		ObjectId: slideID,
		SlideLayoutReference: &slides.LayoutReference{
			PredefinedLayout: "BLANK",
		},
	}
	if c.Before != "" {
		createSlideReq.InsertionIndex = int64(insertionIndex)
		createSlideReq.ForceSendFields = []string{"InsertionIndex"}
	}

	// Create the slide with a full-bleed image in one batch
	err = batchUpdateSlidesImageRequests(ctx, slidesSvc, presentationID, &slides.BatchUpdatePresentationRequest{
		Requests: []*slides.Request{
			{
				CreateSlide: createSlideReq,
			},
			{
				CreateImage: &slides.CreateImageRequest{
					Url: imageURL,
					ElementProperties: &slides.PageElementProperties{
						PageObjectId: slideID,
						Size: &slides.Size{
							Width:  pageWidth,
							Height: pageHeight,
						},
						Transform: &slides.AffineTransform{
							ScaleX: 1,
							ScaleY: 1,
							Unit:   "EMU",
						},
					},
				},
			},
		},
	})
	if err != nil {
		return fmt.Errorf("create slide: %w", err)
	}

	if notes != "" {
		// Re-fetch the presentation to get the notes page details
		pres, err = slidesSvc.Presentations.Get(presentationID).Context(ctx).Do()
		if err != nil {
			return fmt.Errorf("read back presentation: %w", err)
		}

		slide, _ := findSlidesPageByID(pres, slideID)
		notesObjectID := findSpeakerNotesObjectID(slide)
		if notesObjectID == "" {
			return fmt.Errorf("could not find speaker notes placeholder on new slide")
		}

		_, err = slidesSvc.Presentations.BatchUpdate(presentationID, &slides.BatchUpdatePresentationRequest{
			Requests: []*slides.Request{
				{
					InsertText: &slides.InsertTextRequest{
						ObjectId: notesObjectID,
						Text:     notes,
					},
				},
			},
		}).Context(ctx).Do()
		if err != nil {
			return fmt.Errorf("insert speaker notes: %w", err)
		}
	}

	slideNum := insertionIndex + 1
	link := fmt.Sprintf("https://docs.google.com/presentation/d/%s/edit", presentationID)

	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{
			"slideNumber":    slideNum,
			"slideObjectId":  slideID,
			"presentationId": presentationID,
			"link":           link,
		})
	}

	u.Out().Linef("slide\t%d", slideNum)
	u.Out().Linef("link\t%s", link)
	return nil
}
