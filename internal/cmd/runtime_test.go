package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"

	"google.golang.org/api/drive/v3"
	"google.golang.org/api/gmail/v1"
	keepapi "google.golang.org/api/keep/v1"
	"google.golang.org/api/sheets/v4"
	youtubeapi "google.golang.org/api/youtube/v3"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/config"
	"github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/googleauth"
	"github.com/openclaw/gogcli/internal/secrets"
)

func TestDefaultRuntimeSnapshotsKeyringOptions(t *testing.T) {
	t.Setenv("GOG_KEYRING_BACKEND", "file")
	t.Setenv("GOG_KEYRING_PASSWORD", "")
	t.Setenv("GOG_KEYRING_SERVICE_NAME", "snapshot")
	t.Setenv("GOG_KEYRING_LOCK_TIMEOUT", "250ms")
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/snapshot")

	runtime := newDefaultRuntime()
	t.Setenv("GOG_KEYRING_BACKEND", "keychain")
	t.Setenv("GOG_KEYRING_SERVICE_NAME", "changed")

	options := runtime.KeyringOptions
	if options == nil {
		t.Fatal("expected keyring options")
	}
	if options.Backend != "file" || options.ServiceName != "snapshot" {
		t.Fatalf("options = %#v", options)
	}
	if options.Password != "" || !options.PasswordSet {
		t.Fatalf("empty password presence was not captured: %#v", options)
	}
	if options.GOOS != goruntime.GOOS || options.DBusAddress != "unix:path=/snapshot" {
		t.Fatalf("platform options = %#v", options)
	}
	if options.LockTimeout != 250*time.Millisecond {
		t.Fatalf("lock timeout = %v", options.LockTimeout)
	}
}

func TestNormalizedRuntimeRequiresKeyringOptions(t *testing.T) {
	t.Parallel()

	layout := config.Layout{ConfigDir: t.TempDir(), DataDir: t.TempDir()}
	runtime := normalizedRuntime(&app.Runtime{
		Layout: layout,
		Config: config.NewConfigStore(layout),
	})

	if _, err := runtime.Auth.OpenSecretsStore(); !errors.Is(err, errRuntimeKeyringRequired) {
		t.Fatalf("error = %v, want keyring options required", err)
	}
}

func TestNormalizedInjectedRuntimeDoesNotFillServices(t *testing.T) {
	t.Parallel()

	runtime := normalizedRuntime(&app.Runtime{})
	if runtime.Services.Drive != nil || runtime.Services.Gmail != nil || runtime.Services.Zoom != nil {
		t.Fatalf("injected runtime services were completed: %#v", runtime.Services)
	}
}

func TestComposeRuntimeGoogleServicesPreservesOverrides(t *testing.T) {
	t.Parallel()

	wantDrive := &drive.Service{}
	runtime := &app.Runtime{
		ServicesManaged: true,
		Services: app.Services{
			Drive: func(context.Context, string) (*drive.Service, error) {
				return wantDrive, nil
			},
		},
	}
	factory := googleapi.NewFactory(googleapi.AuthDependencies{}, googleapi.FactoryOptions{})

	composeRuntimeGoogleServices(runtime, factory)

	gotDrive, err := runtime.Services.Drive(context.Background(), "user@example.com")
	if err != nil || gotDrive != wantDrive {
		t.Fatalf("Drive override = (%p, %v), want %p", gotDrive, err, wantDrive)
	}
	if runtime.Services.Gmail == nil ||
		runtime.Services.Docs == nil ||
		runtime.Services.Calendar == nil ||
		runtime.Services.ChatSearch == nil ||
		runtime.Services.Photos == nil ||
		runtime.Services.AdSense == nil ||
		runtime.Services.YouTubeWrite == nil {
		t.Fatalf("representative factory services missing: %#v", runtime.Services)
	}
}

func TestComposeRuntimeGoogleServicesSkipsInjectedRuntime(t *testing.T) {
	t.Parallel()

	runtime := &app.Runtime{}
	composeRuntimeGoogleServices(runtime, googleapi.NewFactory(googleapi.AuthDependencies{}, googleapi.FactoryOptions{}))
	if runtime.Services.Drive != nil {
		t.Fatal("injected runtime received a production Drive service")
	}
}

func TestCommandDependenciesMissingRuntimeFailClosed(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	tests := []struct {
		name string
		run  func() error
	}{
		{
			name: "layout",
			run: func() error {
				_, err := commandLayout(ctx, config.PathKindConfig)
				return err
			},
		},
		{
			name: "config",
			run: func() error {
				_, err := commandConfigStore(ctx)
				return err
			},
		},
		{
			name: "service accounts",
			run: func() error {
				_, err := commandServiceAccountStore(ctx)
				return err
			},
		},
		{
			name: "secrets",
			run: func() error {
				_, err := openAuthSecretsStore(ctx)
				return err
			},
		},
		{
			name: "authorize",
			run: func() error {
				_, err := authorizeGoogleAccount(ctx, googleauth.AuthorizeOptions{})
				return err
			},
		},
		{
			name: "identity",
			run: func() error {
				_, err := fetchAuthIdentity(ctx, "", "", nil, time.Second)
				return err
			},
		},
		{name: "keychain", run: func() error { return ensureKeychainAccessIfNeeded(ctx) }},
		{
			name: "refresh check",
			run: func() error {
				return checkAuthRefreshToken(ctx, "", "", nil, time.Second)
			},
		},
		{
			name: "manual URL",
			run: func() error {
				_, err := buildManualAuthURL(ctx, googleauth.AuthorizeOptions{})
				return err
			},
		},
		{
			name: "zoom",
			run: func() error {
				_, err := commandZoomStore(ctx)
				return err
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			err := test.run()
			if !errors.Is(err, errRuntimeRequired) && !errors.Is(err, errRuntimeServiceRequired) {
				t.Fatalf("error = %v, want runtime dependency error", err)
			}
		})
	}
}

func TestResolveKeyringBackendInfoUsesRuntimeOptions(t *testing.T) {
	t.Setenv("GOG_KEYRING_BACKEND", "keychain")

	layout := config.Layout{ConfigDir: t.TempDir()}
	store := config.NewConfigStore(layout)
	if err := store.Write(config.File{KeyringBackend: "auto"}); err != nil {
		t.Fatalf("write config: %v", err)
	}
	options := secrets.OpenOptions{Backend: "file", GOOS: goruntime.GOOS}
	ctx := app.WithRuntime(context.Background(), &app.Runtime{
		Layout:         layout,
		Config:         store,
		KeyringOptions: &options,
	})

	info, err := resolveKeyringBackendInfo(ctx)
	if err != nil {
		t.Fatalf("resolveKeyringBackendInfo: %v", err)
	}
	if info.Value != "file" || info.Source != "env" {
		t.Fatalf("backend info = %#v", info)
	}
}

func TestConfigureRuntimeConfigUsesInjectedLayout(t *testing.T) {
	t.Parallel()

	layout := config.Layout{ConfigDir: t.TempDir()}
	runtime := &app.Runtime{Layout: layout}
	if err := configureRuntimeConfig(runtime); err != nil {
		t.Fatalf("configureRuntimeConfig: %v", err)
	}
	if runtime.Config == nil {
		t.Fatal("expected config store")
	}
	if runtime.Config.Path() != layout.ConfigPath() {
		t.Fatalf("config path = %q, want %q", runtime.Config.Path(), layout.ConfigPath())
	}
}

func TestConfigureRuntimeConfigPreservesInjectedStore(t *testing.T) {
	t.Parallel()

	store := config.NewConfigStore(config.Layout{ConfigDir: t.TempDir()})
	runtime := &app.Runtime{Config: store}
	if err := configureRuntimeConfig(runtime); err != nil {
		t.Fatalf("configureRuntimeConfig: %v", err)
	}
	if runtime.Config != store {
		t.Fatal("injected config store was replaced")
	}
	if runtime.Layout.ConfigDir != store.Layout().ConfigDir {
		t.Fatalf("runtime config dir = %q, want %q", runtime.Layout.ConfigDir, store.Layout().ConfigDir)
	}
}

func TestConfigureRuntimeLayoutPreservesInjectedExplicitKinds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	dataDir := filepath.Join(root, "injected-data")
	runtime := &app.Runtime{Layout: config.Layout{
		DataDir:      dataDir,
		ExplicitData: true,
	}}
	runtime.LayoutResolver = config.NewSystemResolver(filepath.Join(root, "home"))

	if err := configureRuntimeLayout(runtime, config.PathKindConfig); err != nil {
		t.Fatalf("configureRuntimeLayout: %v", err)
	}
	if runtime.Layout.DataDir != dataDir {
		t.Fatalf("data dir = %q, want %q", runtime.Layout.DataDir, dataDir)
	}
	if !runtime.Layout.ExplicitData {
		t.Fatal("injected ExplicitData flag was cleared")
	}
}

func TestConfigureRuntimeLayoutRejectsAmbientFallbackForInjectedConfig(t *testing.T) {
	t.Parallel()

	store := config.NewConfigStore(config.Layout{ConfigDir: t.TempDir()})
	runtime := &app.Runtime{Config: store}

	err := configureRuntimeLayout(runtime, config.PathKindConfig, config.PathKindData)
	if !errors.Is(err, errIncompleteRuntimeLayout) {
		t.Fatalf("configureRuntimeLayout() error = %v, want incomplete runtime layout", err)
	}
}

func TestManagedRuntimeConfigCanResolveAdditionalKinds(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	runtime := &app.Runtime{LayoutResolver: config.NewSystemResolver(root)}
	if err := configureRuntimeConfig(runtime); err != nil {
		t.Fatalf("configureRuntimeConfig: %v", err)
	}
	if !runtime.ConfigManaged {
		t.Fatal("runtime-created config store was not marked managed")
	}

	if err := configureRuntimeLayout(runtime, config.PathKindData); err != nil {
		t.Fatalf("configureRuntimeLayout: %v", err)
	}
	if runtime.Layout.DataDir != filepath.Join(root, "data") {
		t.Fatalf("data dir = %q, want %q", runtime.Layout.DataDir, filepath.Join(root, "data"))
	}
}

func TestResolveRuntimeClientUsesInjectedCredentialStore(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	layout := config.Layout{
		ConfigDir:      filepath.Join(root, "config"),
		DataDir:        filepath.Join(root, "data"),
		ExplicitConfig: true,
		ExplicitData:   true,
	}
	files := config.NewClientCredentialsStore(layout)
	if err := files.WriteMetadata("example.com", config.ClientCredentials{ClientID: "id"}); err != nil {
		t.Fatalf("write credentials: %v", err)
	}

	runtime := &app.Runtime{Config: config.NewConfigStore(layout)}
	client, err := resolveRuntimeClient(runtime, "user@example.com", "")
	if err != nil {
		t.Fatalf("resolveRuntimeClient: %v", err)
	}
	if client != "example.com" {
		t.Fatalf("client = %q, want example.com", client)
	}
}

func TestNormalizedRuntimeOpensSecretsWithInjectedConfig(t *testing.T) {
	t.Setenv("GOG_KEYRING_BACKEND", "")

	root := t.TempDir()
	layout := config.Layout{
		ConfigDir: filepath.Join(root, "config"),
		DataDir:   filepath.Join(root, "data"),
	}
	store := config.NewConfigStore(layout)
	if err := store.Write(config.File{KeyringBackend: "invalid"}); err != nil {
		t.Fatalf("write config: %v", err)
	}

	options := testKeyringOptions()
	options.Backend = ""
	runtime := normalizedRuntime(&app.Runtime{
		Layout:         layout,
		Config:         store,
		KeyringOptions: options,
	})
	_, err := runtime.Auth.OpenSecretsStore()
	if err == nil || !strings.Contains(err.Error(), "invalid keyring backend") {
		t.Fatalf("OpenSecretsStore() error = %v, want injected backend validation", err)
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenSecretsStore() read ambient config instead of injected store: %v", err)
	}

	_, err = runtime.Auth.OpenSecretStore()
	if err == nil || !strings.Contains(err.Error(), "invalid keyring backend") {
		t.Fatalf("OpenSecretStore() error = %v, want injected backend validation", err)
	}
	if errors.Is(err, os.ErrNotExist) {
		t.Fatalf("OpenSecretStore() read ambient config instead of injected store: %v", err)
	}
}

func TestExecuteRuntimeRoutesMigratedCommandOutput(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runtime := &app.Runtime{IO: app.IO{
		In:  strings.NewReader(""),
		Out: &stdout,
		Err: &stderr,
	}}

	if err := executeWithRuntime([]string{"--json", "version"}, runtime); err != nil {
		t.Fatalf("executeWithRuntime() error = %v, stderr = %q", err, stderr.String())
	}

	var got map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &got); err != nil {
		t.Fatalf("stdout is not JSON: %v\nstdout=%q", err, stdout.String())
	}
	if got["version"] == "" {
		t.Fatalf("stdout = %#v, want version", got)
	}
	if stderr.Len() != 0 {
		t.Fatalf("stderr = %q, want empty", stderr.String())
	}
}

func TestExecuteRuntimeCapturesADCModeForAccountSelection(t *testing.T) {
	t.Setenv("GOG_AUTH_MODE", "adc")
	t.Setenv("GOG_ACCOUNT", "")

	wantErr := errors.New("stop after account selection")
	var gotAccount string
	runtime := &app.Runtime{
		IO: app.IO{
			In:  strings.NewReader(""),
			Out: io.Discard,
			Err: io.Discard,
		},
		Services: app.Services{
			Drive: func(_ context.Context, account string) (*drive.Service, error) {
				gotAccount = account
				return nil, wantErr
			},
		},
		Auth: app.AuthOperations{
			OpenSecretsStore: func() (secrets.Store, error) {
				return &fakeSecretsStore{}, nil
			},
		},
	}

	err := executeWithRuntime([]string{"drive", "ls"}, runtime)
	if !errors.Is(err, wantErr) {
		t.Fatalf("executeWithRuntime() error = %v, want %v", err, wantErr)
	}
	if gotAccount != adcPlaceholderAccount {
		t.Fatalf("factory account = %q, want %q", gotAccount, adcPlaceholderAccount)
	}
}

func TestExecuteRuntimeRoutesEarlyErrors(t *testing.T) {
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	runtime := &app.Runtime{IO: app.IO{
		In:  strings.NewReader(""),
		Out: &stdout,
		Err: &stderr,
	}}

	err := executeWithRuntime([]string{"--json", "--plain", "version"}, runtime)
	if err == nil || ExitCode(err) != 2 {
		t.Fatalf("executeWithRuntime() error = %v, want exit code 2", err)
	}
	if !strings.Contains(stderr.String(), "cannot combine --json and --plain") {
		t.Fatalf("stderr = %q, want output mode error", stderr.String())
	}
	if !json.Valid(stdout.Bytes()) {
		t.Fatalf("stdout = %q, want JSON error", stdout.String())
	}
}

func TestAccountServiceFactories(t *testing.T) {
	t.Parallel()

	runtime := &app.Runtime{}
	services := &runtime.Services

	checkServiceFactory(t, runtime, "calendar HTTP", &services.CalendarHTTP, calendarHTTPClient)
	checkServiceFactory(t, runtime, "drive HTTP", &services.DriveHTTP, driveHTTPClient)
	checkServiceFactory(t, runtime, "forms HTTP", &services.FormsHTTP, formsHTTPClient)
	checkServiceFactory(t, runtime, "gmail HTTP", &services.GmailHTTP, gmailHTTPClient)
	checkServiceFactory(t, runtime, "contacts HTTP", &services.PeopleContactsHTTP, peopleContactsHTTPClient)
	checkServiceFactory(t, runtime, "slides HTTP", &services.SlidesHTTP, slidesHTTPClient)
	checkServiceFactory(t, runtime, "tasks HTTP", &services.TasksHTTP, tasksHTTPClient)
	checkServiceFactory(t, runtime, "admin directory", &services.AdminDirectory, adminDirectoryService)
	checkServiceFactory(t, runtime, "admin org unit", &services.AdminOrgUnit, adminOrgUnitDirectoryService)
	checkServiceFactory(t, runtime, "adsense", &services.AdSense, adSenseService)
	checkServiceFactory(t, runtime, "app script", &services.AppScript, appScriptService)
	checkServiceFactory(t, runtime, "analytics admin", &services.AnalyticsAdmin, analyticsAdminService)
	checkServiceFactory(t, runtime, "analytics data", &services.AnalyticsData, analyticsDataService)
	checkServiceFactory(t, runtime, "calendar", &services.Calendar, calendarService)
	checkServiceFactory(t, runtime, "chat", &services.Chat, chatService)
	checkServiceFactory(t, runtime, "chat search", &services.ChatSearch, chatSearchService)
	checkServiceFactory(t, runtime, "classroom", &services.Classroom, classroomService)
	checkServiceFactory(t, runtime, "cloud identity", &services.CloudIdentity, cloudIdentityService)
	checkServiceFactory(t, runtime, "meet", &services.Meet, meetService)
	checkServiceFactory(t, runtime, "photos", &services.Photos, photosService)
	checkServiceFactory(t, runtime, "photos picker", &services.PhotosPicker, photosPickerService)
	checkServiceFactory(t, runtime, "drive", &services.Drive, driveService)
	checkServiceFactory(t, runtime, "drive v2", &services.DriveV2, driveV2Service)
	checkServiceFactory(t, runtime, "drive activity", &services.DriveActivity, driveActivityService)
	checkServiceFactory(t, runtime, "drive labels", &services.DriveLabels, driveLabelsService)
	checkServiceFactory(t, runtime, "docs", &services.Docs, docsService)
	checkServiceFactory(t, runtime, "docs HTTP", &services.DocsHTTP, docsHTTPClient)
	checkServiceFactory(t, runtime, "forms", &services.Forms, formsService)
	checkServiceFactory(t, runtime, "search console", &services.SearchConsole, searchConsoleService)
	checkServiceFactory(t, runtime, "gmail", &services.Gmail, gmailService)
	checkServiceFactory(t, runtime, "gmail batch delete", &services.GmailDelete, gmailBatchDeleteService)
	checkServiceFactory(t, runtime, "people contacts", &services.PeopleContacts, peopleContactsService)
	checkServiceFactory(t, runtime, "people directory", &services.PeopleDirectory, peopleDirectoryService)
	checkServiceFactory(t, runtime, "people other contacts", &services.PeopleOther, peopleOtherContactsService)
	checkServiceFactory(t, runtime, "sheets", &services.Sheets, sheetsService)
	checkServiceFactory(t, runtime, "sheets HTTP", &services.SheetsHTTP, sheetsHTTPClient)
	checkServiceFactory(t, runtime, "Connected Sheets", &services.ConnectedSheets, connectedSheetsService)
	checkServiceFactory(t, runtime, "Connected Sheets writer", &services.ConnectedSheetsWriter, connectedSheetsWriterService)
	checkServiceFactory(t, runtime, "sites drive", &services.SitesDrive, sitesDriveService)
	checkServiceFactory(t, runtime, "tasks", &services.Tasks, tasksService)
	checkServiceFactory(t, runtime, "slides", &services.Slides, slidesService)
	checkServiceFactory(t, runtime, "youtube account", &services.YouTubeAccount, getYouTubeServiceForAccount)
	checkServiceFactory(t, runtime, "youtube comments", &services.YouTubeComments, getYouTubeCommentsServiceForAccount)
	checkServiceFactory(t, runtime, "youtube write", &services.YouTubeWrite, getYouTubeWriteServiceForAccount)
}

func checkServiceFactory[T any, F ~func(context.Context, string) (*T, error)](
	t *testing.T, runtime *app.Runtime, name string, slot *F, service func(context.Context, string) (*T, error),
) {
	t.Helper()

	t.Run(name, func(t *testing.T) {
		const account = "test@example.com"
		ctx := app.WithRuntime(t.Context(), runtime)
		for _, missing := range []context.Context{t.Context(), ctx} {
			got, err := service(missing, account)
			if got != nil || !errors.Is(err, errRuntimeServiceRequired) || err.Error() != "runtime service is required: "+name {
				t.Fatalf("missing factory = (%p, %v)", got, err)
			}
		}

		want := new(T)
		*slot = func(gotCtx context.Context, gotAccount string) (*T, error) {
			if gotCtx != ctx || gotAccount != account {
				t.Fatalf("factory context preserved = %t, account = %q", gotCtx == ctx, gotAccount)
			}
			return want, nil
		}
		defer func() { *slot = nil }()

		if got, err := service(ctx, account); err != nil || got != want {
			t.Fatalf("service = (%p, %v), want (%p, nil)", got, err, want)
		}
	})
}

func TestConnectedSheetsFallsBackOnlyForReads(t *testing.T) {
	t.Parallel()

	regular, connected := &sheets.Service{}, &sheets.Service{}
	runtime := &app.Runtime{Services: app.Services{Sheets: fixedGoogleTestService(regular)}}
	ctx := app.WithRuntime(t.Context(), runtime)
	if got, err := connectedSheetsService(ctx, "test@example.com"); err != nil || got != regular {
		t.Fatalf("fallback reader = (%p, %v), want %p", got, err, regular)
	}
	runtime.Services.ConnectedSheets = fixedGoogleTestService(connected)
	if got, err := connectedSheetsService(ctx, "test@example.com"); err != nil || got != connected {
		t.Fatalf("dedicated reader = (%p, %v), want %p", got, err, connected)
	}
	if _, err := connectedSheetsWriterService(ctx, "test@example.com"); !errors.Is(err, errRuntimeServiceRequired) {
		t.Fatalf("writer without a factory = %v", err)
	}
}

func TestKeepServiceUsesRuntimeFactory(t *testing.T) {
	t.Parallel()

	want := &keepapi.Service{}
	var gotPath string
	var gotImpersonate string
	runtime := &app.Runtime{Services: app.Services{
		Keep: func(_ context.Context, path, impersonate string) (*keepapi.Service, error) {
			gotPath = path
			gotImpersonate = impersonate
			return want, nil
		},
	}}
	ctx := app.WithRuntime(context.Background(), runtime)

	got, err := keepServiceWithServiceAccount(ctx, "/tmp/service-account.json", "test@example.com")
	if err != nil {
		t.Fatalf("keepServiceWithServiceAccount() error = %v", err)
	}
	if got != want {
		t.Fatalf("keepServiceWithServiceAccount() = %p, want %p", got, want)
	}
	if gotPath != "/tmp/service-account.json" || gotImpersonate != "test@example.com" {
		t.Fatalf("factory args = (%q, %q)", gotPath, gotImpersonate)
	}
}

func TestOpenURLUsesRuntimeOperation(t *testing.T) {
	t.Parallel()

	var gotURI string
	runtime := &app.Runtime{Services: app.Services{
		OpenURL: func(_ context.Context, uri string) error {
			gotURI = uri
			return nil
		},
	}}
	ctx := app.WithRuntime(context.Background(), runtime)

	if err := openURL(ctx, "https://example.com/picker"); err != nil {
		t.Fatalf("openURL() error = %v", err)
	}
	if gotURI != "https://example.com/picker" {
		t.Fatalf("URI = %q, want picker URI", gotURI)
	}
}

func TestRequireGmailServiceUsesRuntimeFactory(t *testing.T) {
	t.Parallel()

	want := &gmail.Service{}
	var factoryAccount string
	runtime := &app.Runtime{Services: app.Services{
		Gmail: func(_ context.Context, account string) (*gmail.Service, error) {
			factoryAccount = account
			return want, nil
		},
	}}
	ctx := app.WithRuntime(context.Background(), runtime)

	gotAccount, got, err := requireGmailService(ctx, &RootFlags{Account: "test@example.com"})
	if err != nil {
		t.Fatalf("requireGmailService() error = %v", err)
	}
	if got != want {
		t.Fatalf("requireGmailService() = %p, want %p", got, want)
	}
	if gotAccount != "test@example.com" {
		t.Fatalf("required account = %q, want test@example.com", gotAccount)
	}
	if factoryAccount != "test@example.com" {
		t.Fatalf("factory account = %q, want test@example.com", factoryAccount)
	}
}

func TestYouTubeServiceFactoriesUseRuntime(t *testing.T) {
	t.Setenv("GOG_YOUTUBE_API_KEY", "runtime-key")

	apiKeyService := &youtubeapi.Service{}
	accountService := &youtubeapi.Service{}
	commentsService := &youtubeapi.Service{}
	var gotAPIKey string
	var gotAccount string
	var gotCommentsAccount string
	runtime := &app.Runtime{Services: app.Services{
		YouTubeAPIKey: func(_ context.Context, key string) (*youtubeapi.Service, error) {
			gotAPIKey = key
			return apiKeyService, nil
		},
		YouTubeAccount: func(_ context.Context, account string) (*youtubeapi.Service, error) {
			gotAccount = account
			return accountService, nil
		},
		YouTubeComments: func(_ context.Context, account string) (*youtubeapi.Service, error) {
			gotCommentsAccount = account
			return commentsService, nil
		},
	}}
	ctx := app.WithRuntime(context.Background(), runtime)

	gotAPIKeyService, err := getYouTubeServiceWithAPIKey(ctx)
	if err != nil || gotAPIKeyService != apiKeyService || gotAPIKey != "runtime-key" {
		t.Fatalf("API key service = (%p, %v, %q)", gotAPIKeyService, err, gotAPIKey)
	}
	gotAccountService, err := getYouTubeServiceForAccount(ctx, "account@example.com")
	if err != nil || gotAccountService != accountService || gotAccount != "account@example.com" {
		t.Fatalf("account service = (%p, %v, %q)", gotAccountService, err, gotAccount)
	}
	gotCommentsService, err := getYouTubeCommentsServiceForAccount(ctx, "comments@example.com")
	if err != nil || gotCommentsService != commentsService || gotCommentsAccount != "comments@example.com" {
		t.Fatalf("comments service = (%p, %v, %q)", gotCommentsService, err, gotCommentsAccount)
	}
}

func TestDriveDownloadOperationsUseRuntimeServices(t *testing.T) {
	t.Parallel()

	svc := &drive.Service{}
	downloadResponse := &http.Response{Body: io.NopCloser(strings.NewReader(""))}
	exportResponse := &http.Response{Body: io.NopCloser(strings.NewReader(""))}
	var gotDownloadID string
	var gotExportID string
	var gotExportMIME string
	ctx := app.WithRuntime(context.Background(), &app.Runtime{Services: app.Services{
		DriveDownload: func(_ context.Context, gotSvc *drive.Service, fileID string) (*http.Response, error) {
			if gotSvc != svc {
				t.Fatalf("download service = %p, want %p", gotSvc, svc)
			}
			gotDownloadID = fileID
			return downloadResponse, nil
		},
		DriveExport: func(_ context.Context, gotSvc *drive.Service, fileID, mimeType string) (*http.Response, error) {
			if gotSvc != svc {
				t.Fatalf("export service = %p, want %p", gotSvc, svc)
			}
			gotExportID = fileID
			gotExportMIME = mimeType
			return exportResponse, nil
		},
	}})

	gotDownload, err := driveDownloadRequest(ctx, svc, "download-id")
	t.Cleanup(func() { _ = gotDownload.Body.Close() })
	if err != nil || gotDownload != downloadResponse || gotDownloadID != "download-id" {
		t.Fatalf("driveDownloadRequest() = (%p, %v, %q)", gotDownload, err, gotDownloadID)
	}
	gotExport, err := driveExportRequest(ctx, svc, "export-id", "application/pdf")
	t.Cleanup(func() { _ = gotExport.Body.Close() })
	if err != nil || gotExport != exportResponse || gotExportID != "export-id" || gotExportMIME != "application/pdf" {
		t.Fatalf("driveExportRequest() = (%p, %v, %q, %q)", gotExport, err, gotExportID, gotExportMIME)
	}
}

func TestCommandIOMergesPartialRuntime(t *testing.T) {
	t.Parallel()

	var stdout bytes.Buffer
	ctx := app.WithRuntime(context.Background(), &app.Runtime{
		IO: app.IO{Out: &stdout},
	})

	got := commandIO(ctx)
	if got.Out != &stdout {
		t.Fatalf("stdout = %T, want injected buffer", got.Out)
	}
	if got.In == nil || got.Err == nil {
		t.Fatalf("commandIO() = %#v, want default input and stderr", got)
	}
}
