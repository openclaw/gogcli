package cmd

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	admin "google.golang.org/api/admin/directory/v1"
	adsenseapi "google.golang.org/api/adsense/v2"
	analyticsadmin "google.golang.org/api/analyticsadmin/v1beta"
	analyticsdata "google.golang.org/api/analyticsdata/v1beta"
	"google.golang.org/api/calendar/v3"
	"google.golang.org/api/chat/v1"
	"google.golang.org/api/classroom/v1"
	"google.golang.org/api/cloudidentity/v1"
	"google.golang.org/api/docs/v1"
	drivev2 "google.golang.org/api/drive/v2"
	"google.golang.org/api/drive/v3"
	driveactivityapi "google.golang.org/api/driveactivity/v2"
	drivelabelsapi "google.golang.org/api/drivelabels/v2"
	formsapi "google.golang.org/api/forms/v1"
	"google.golang.org/api/gmail/v1"
	keepapi "google.golang.org/api/keep/v1"
	meetapi "google.golang.org/api/meet/v2"
	"google.golang.org/api/people/v1"
	scriptapi "google.golang.org/api/script/v1"
	searchconsoleapi "google.golang.org/api/searchconsole/v1"
	"google.golang.org/api/sheets/v4"
	"google.golang.org/api/slides/v1"
	"google.golang.org/api/tasks/v1"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/googleapi"
)

var errRuntimeServiceRequired = errors.New("runtime service is required")

func composeRuntimeGoogleServices(runtime *app.Runtime, factory googleapi.Factory) {
	if runtime == nil || !runtime.ServicesManaged {
		return
	}

	services := &runtime.Services
	installService(&services.AdminDirectory, factory.AdminDirectory)
	installService(&services.AdminOrgUnit, factory.AdminOrgUnit)
	installService(&services.AdSense, factory.AdSense)
	installService(&services.AppScript, factory.AppScript)
	installService(&services.AnalyticsAdmin, factory.AnalyticsAdmin)
	installService(&services.AnalyticsData, factory.AnalyticsData)
	installService(&services.Calendar, factory.Calendar)
	installService(&services.CalendarHTTP, factory.CalendarHTTP)
	installService(&services.Chat, factory.Chat)
	installService(&services.ChatSearch, factory.ChatSearch)
	installService(&services.Classroom, factory.Classroom)
	installService(&services.CloudIdentity, factory.CloudIdentity)
	installService(&services.Docs, factory.Docs)
	installService(&services.DocsHTTP, factory.DocsHTTP)
	installService(&services.Drive, factory.Drive)
	installService(&services.DriveHTTP, factory.DriveHTTP)
	installService(&services.DriveV2, factory.DriveV2)
	installService(&services.DriveActivity, factory.DriveActivity)
	installService(&services.DriveLabels, factory.DriveLabels)
	installService(&services.Forms, factory.Forms)
	installService(&services.FormsHTTP, factory.FormsHTTP)
	installService(&services.Gmail, factory.Gmail)
	installService(&services.GmailHTTP, factory.GmailHTTP)
	installService(&services.GmailDelete, factory.GmailDelete)
	if services.Keep == nil {
		services.Keep = factory.Keep
	}
	installService(&services.Meet, factory.Meet)
	installService(&services.PeopleContacts, factory.PeopleContacts)
	installService(&services.PeopleContactsHTTP, factory.PeopleContactsHTTP)
	installService(&services.PeopleDirectory, factory.PeopleDirectory)
	installService(&services.PeopleOther, factory.PeopleOther)
	installService(&services.Photos, factory.Photos)
	installService(&services.PhotosPicker, factory.PhotosPicker)
	installService(&services.SearchConsole, factory.SearchConsole)
	installService(&services.Sheets, factory.Sheets)
	installService(&services.SheetsHTTP, factory.SheetsHTTP)
	installService(&services.ConnectedSheets, factory.ConnectedSheets)
	installService(&services.ConnectedSheetsWriter, factory.ConnectedSheetsWriter)
	installService(&services.SitesDrive, factory.SitesDrive)
	installService(&services.Slides, factory.Slides)
	installService(&services.SlidesHTTP, factory.SlidesHTTP)
	installService(&services.Tasks, factory.Tasks)
	installService(&services.TasksHTTP, factory.TasksHTTP)
	installService(&services.YouTubeAPIKey, factory.YouTubeAPIKey)
	installService(&services.YouTubeAccount, factory.YouTubeAccount)
	installService(&services.YouTubeComments, factory.YouTubeComments)
	installService(&services.YouTubeWrite, factory.YouTubeWrite)
}

func installService[T any, F ~func(context.Context, string) (T, error)](slot *F, factory F) {
	if *slot == nil {
		*slot = factory
	}
}

func runtimeServices(ctx context.Context) *app.Services {
	if runtime, ok := app.FromContext(ctx); ok {
		return &runtime.Services
	}
	return &app.Services{}
}

func missingService(name string) error {
	return fmt.Errorf("%w: %s", errRuntimeServiceRequired, name)
}

func callService[T any](ctx context.Context, arg, name string, factory func(context.Context, string) (T, error)) (T, error) {
	if factory == nil {
		var zero T
		return zero, missingService(name)
	}
	return factory(ctx, arg)
}

func calendarHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "calendar HTTP", runtimeServices(ctx).CalendarHTTP)
}

func driveHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "drive HTTP", runtimeServices(ctx).DriveHTTP)
}

func formsHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "forms HTTP", runtimeServices(ctx).FormsHTTP)
}

func gmailHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "gmail HTTP", runtimeServices(ctx).GmailHTTP)
}

func peopleContactsHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "contacts HTTP", runtimeServices(ctx).PeopleContactsHTTP)
}

func slidesHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "slides HTTP", runtimeServices(ctx).SlidesHTTP)
}

func tasksHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "tasks HTTP", runtimeServices(ctx).TasksHTTP)
}

func adminDirectoryService(ctx context.Context, account string) (*admin.Service, error) {
	return callService(ctx, account, "admin directory", runtimeServices(ctx).AdminDirectory)
}

func adminOrgUnitDirectoryService(ctx context.Context, account string) (*admin.Service, error) {
	return callService(ctx, account, "admin org unit", runtimeServices(ctx).AdminOrgUnit)
}

func adSenseService(ctx context.Context, account string) (*adsenseapi.Service, error) {
	return callService(ctx, account, "adsense", runtimeServices(ctx).AdSense)
}

func appScriptService(ctx context.Context, account string) (*scriptapi.Service, error) {
	return callService(ctx, account, "app script", runtimeServices(ctx).AppScript)
}

func analyticsAdminService(ctx context.Context, account string) (*analyticsadmin.Service, error) {
	return callService(ctx, account, "analytics admin", runtimeServices(ctx).AnalyticsAdmin)
}

func analyticsDataService(ctx context.Context, account string) (*analyticsdata.Service, error) {
	return callService(ctx, account, "analytics data", runtimeServices(ctx).AnalyticsData)
}

func calendarService(ctx context.Context, account string) (*calendar.Service, error) {
	return callService(ctx, account, "calendar", runtimeServices(ctx).Calendar)
}

func chatService(ctx context.Context, account string) (*chat.Service, error) {
	return callService(ctx, account, "chat", runtimeServices(ctx).Chat)
}

func chatSearchService(ctx context.Context, account string) (*googleapi.ChatSearchClient, error) {
	return callService(ctx, account, "chat search", runtimeServices(ctx).ChatSearch)
}

func classroomService(ctx context.Context, account string) (*classroom.Service, error) {
	return callService(ctx, account, "classroom", runtimeServices(ctx).Classroom)
}

func cloudIdentityService(ctx context.Context, account string) (*cloudidentity.Service, error) {
	return callService(ctx, account, "cloud identity", runtimeServices(ctx).CloudIdentity)
}

func keepServiceWithServiceAccount(ctx context.Context, path, impersonate string) (*keepapi.Service, error) {
	factory := runtimeServices(ctx).Keep
	if factory == nil {
		return nil, missingService("keep")
	}
	return factory(ctx, path, impersonate)
}

func meetService(ctx context.Context, account string) (*meetapi.Service, error) {
	return callService(ctx, account, "meet", runtimeServices(ctx).Meet)
}

func photosService(ctx context.Context, account string) (*googleapi.PhotosClient, error) {
	return callService(ctx, account, "photos", runtimeServices(ctx).Photos)
}

func photosPickerService(ctx context.Context, account string) (*googleapi.PhotosPickerClient, error) {
	return callService(ctx, account, "photos picker", runtimeServices(ctx).PhotosPicker)
}

func openURL(ctx context.Context, uri string) error {
	open := runtimeServices(ctx).OpenURL
	if open == nil {
		return missingService("open URL")
	}
	return open(ctx, uri)
}

func driveService(ctx context.Context, account string) (*drive.Service, error) {
	return callService(ctx, account, "drive", runtimeServices(ctx).Drive)
}

func driveV2Service(ctx context.Context, account string) (*drivev2.Service, error) {
	return callService(ctx, account, "drive v2", runtimeServices(ctx).DriveV2)
}

func driveActivityService(ctx context.Context, account string) (*driveactivityapi.Service, error) {
	return callService(ctx, account, "drive activity", runtimeServices(ctx).DriveActivity)
}

func driveLabelsService(ctx context.Context, account string) (*drivelabelsapi.Service, error) {
	return callService(ctx, account, "drive labels", runtimeServices(ctx).DriveLabels)
}

func docsService(ctx context.Context, account string) (*docs.Service, error) {
	return callService(ctx, account, "docs", runtimeServices(ctx).Docs)
}

func docsHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "docs HTTP", runtimeServices(ctx).DocsHTTP)
}

func formsService(ctx context.Context, account string) (*formsapi.Service, error) {
	return callService(ctx, account, "forms", runtimeServices(ctx).Forms)
}

func searchConsoleService(ctx context.Context, account string) (*searchconsoleapi.Service, error) {
	return callService(ctx, account, "search console", runtimeServices(ctx).SearchConsole)
}

func gmailService(ctx context.Context, account string) (*gmail.Service, error) {
	factory, err := gmailServiceFactory(ctx)
	if err != nil {
		return nil, err
	}
	return factory(ctx, account)
}

func gmailServiceFactory(ctx context.Context) (app.GmailServiceFactory, error) {
	factory := runtimeServices(ctx).Gmail
	if factory == nil {
		return nil, missingService("gmail")
	}
	return factory, nil
}

func gmailBatchDeleteService(ctx context.Context, account string) (*gmail.Service, error) {
	return callService(ctx, account, "gmail batch delete", runtimeServices(ctx).GmailDelete)
}

func peopleContactsService(ctx context.Context, account string) (*people.Service, error) {
	return callService(ctx, account, "people contacts", runtimeServices(ctx).PeopleContacts)
}

func peopleDirectoryService(ctx context.Context, account string) (*people.Service, error) {
	return callService(ctx, account, "people directory", runtimeServices(ctx).PeopleDirectory)
}

func peopleOtherContactsService(ctx context.Context, account string) (*people.Service, error) {
	return callService(ctx, account, "people other contacts", runtimeServices(ctx).PeopleOther)
}

func sheetsService(ctx context.Context, account string) (*sheets.Service, error) {
	return callService(ctx, account, "sheets", runtimeServices(ctx).Sheets)
}

func sheetsHTTPClient(ctx context.Context, account string) (*http.Client, error) {
	return callService(ctx, account, "sheets HTTP", runtimeServices(ctx).SheetsHTTP)
}

func connectedSheetsService(ctx context.Context, account string) (*sheets.Service, error) {
	services := runtimeServices(ctx)
	factory := services.ConnectedSheets
	if factory == nil {
		// Older embedders inject only the regular Sheets reader.
		factory = services.Sheets
	}
	return callService(ctx, account, "Connected Sheets", factory)
}

func connectedSheetsWriterService(ctx context.Context, account string) (*sheets.Service, error) {
	if googleapi.ReadOnly(ctx) {
		return nil, fmt.Errorf("%w: Connected Sheets mutations are disabled", googleapi.ErrReadOnly)
	}
	return callService(ctx, account, "Connected Sheets writer", runtimeServices(ctx).ConnectedSheetsWriter)
}

func sitesDriveService(ctx context.Context, account string) (*drive.Service, error) {
	return callService(ctx, account, "sites drive", runtimeServices(ctx).SitesDrive)
}

func tasksService(ctx context.Context, account string) (*tasks.Service, error) {
	return callService(ctx, account, "tasks", runtimeServices(ctx).Tasks)
}

func slidesService(ctx context.Context, account string) (*slides.Service, error) {
	return callService(ctx, account, "slides", runtimeServices(ctx).Slides)
}

func publicImageAspect(ctx context.Context, imageURL string) (float64, error) {
	return callService(ctx, imageURL, "public image metadata", runtimeServices(ctx).PublicImageAspect)
}

func zoomMeetingClient(ctx context.Context, alias string) (app.ZoomMeetingClient, error) {
	if googleapi.ReadOnly(ctx) {
		return nil, fmt.Errorf("%w: Zoom meeting mutations are disabled", googleapi.ErrReadOnly)
	}

	return callService(ctx, alias, "zoom", runtimeServices(ctx).Zoom)
}

func driveDownloadRequest(ctx context.Context, svc *drive.Service, fileID string) (*http.Response, error) {
	download := runtimeServices(ctx).DriveDownload
	if download == nil {
		return nil, missingService("drive download")
	}
	return download(ctx, svc, fileID)
}

func driveExportRequest(ctx context.Context, svc *drive.Service, fileID, mimeType string) (*http.Response, error) {
	export := runtimeServices(ctx).DriveExport
	if export == nil {
		return nil, missingService("drive export")
	}
	return export(ctx, svc, fileID, mimeType)
}
