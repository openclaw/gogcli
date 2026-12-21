package googleauth

import (
	"errors"
	"testing"
)

func TestParseService(t *testing.T) {
	tests := []struct {
		in   string
		want Service
	}{
		{"gmail", ServiceGmail},
		{"GMAIL", ServiceGmail},
		{"calendar", ServiceCalendar},
		{"chat", ServiceChat},
		{"classroom", ServiceClassroom},
		{"drive", ServiceDrive},
		{"driveactivity", ServiceDriveActivity},
		{"drivelabels", ServiceDriveLabels},
		{"docs", ServiceDocs},
		{"slides", ServiceSlides},
		{"contacts", ServiceContacts},
		{"tasks", ServiceTasks},
		{"people", ServicePeople},
		{"sheets", ServiceSheets},
		{"forms", ServiceForms},
		{"sites", ServiceSites},
		{"appscript", ServiceAppScript},
		{"analytics", ServiceAnalytics},
		{"searchconsole", ServiceSearchConsole},
		{"adsense", ServiceAdSense},
		{"ads", ServiceAds},
		{"groups", ServiceGroups},
		{"keep", ServiceKeep},
		{"youtube", ServiceYouTube},
		{"photos", ServicePhotos},
		{"photospicker", ServicePhotosPicker},
	}
	for _, tt := range tests {
		got, err := ParseService(tt.in)
		if err != nil {
			t.Fatalf("ParseService(%q) err: %v", tt.in, err)
		}

		if got != tt.want {
			t.Fatalf("ParseService(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseService_Invalid(t *testing.T) {
	if _, err := ParseService("nope"); err == nil {
		t.Fatalf("expected error")
	}
}

func TestParseRedirectURL(t *testing.T) {
	code, state, _, err := parseRedirectURL("http://127.0.0.1:55555/oauth2/callback?code=abc&state=xyz")
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if code != "abc" || state != "xyz" {
		t.Fatalf("unexpected: code=%q state=%q", code, state)
	}
}

func TestParseRedirectURL_Errors(t *testing.T) {
	if _, _, _, err := parseRedirectURL("not a url"); err == nil {
		t.Fatalf("expected error")
	}

	if _, _, _, err := parseRedirectURL("http://127.0.0.1:55555/oauth2/callback?state=xyz"); err == nil {
		t.Fatalf("expected error")
	}
}

func TestAllServices(t *testing.T) {
	svcs := AllServices()
	if len(svcs) != 27 {
		t.Fatalf("unexpected: %v", svcs)
	}
	seen := make(map[Service]bool)

	for _, s := range svcs {
		seen[s] = true
	}

	for _, want := range []Service{ServiceGmail, ServiceCalendar, ServiceChat, ServiceClassroom, ServiceDrive, ServiceDriveActivity, ServiceDriveLabels, ServiceDocs, ServiceSlides, ServiceContacts, ServiceTasks, ServicePeople, ServiceSheets, ServiceForms, ServiceSites, ServiceMeet, ServiceAppScript, ServiceAnalytics, ServiceSearchConsole, ServiceAdSense, ServiceAds, ServiceGroups, ServiceKeep, ServiceAdmin, ServiceYouTube, ServicePhotos, ServicePhotosPicker} {
		if !seen[want] {
			t.Fatalf("missing %q", want)
		}
	}
}

func TestUserServices(t *testing.T) {
	svcs := UserServices()
	if len(svcs) != 21 {
		t.Fatalf("unexpected: %v", svcs)
	}

	seenDocs := false
	seenSlides := false

	for _, s := range svcs {
		switch s {
		case ServiceDocs:
			seenDocs = true
		case ServiceSlides:
			seenSlides = true
		case ServiceDriveActivity, ServiceDriveLabels, ServiceForms, ServiceSites, ServiceMeet, ServiceAppScript, ServiceAnalytics, ServiceSearchConsole, ServiceYouTube, ServicePhotos:
			// expected user services
		case ServiceKeep:
			t.Fatalf("unexpected keep in user services")
		case ServiceAdSense:
			t.Fatal("AdSense must remain explicitly opted in")
		case ServiceAds:
			t.Fatal("Google Ads must remain explicitly opted in")
		}
	}

	if !seenDocs {
		t.Fatalf("missing docs in user services")
	}

	if !seenSlides {
		t.Fatalf("missing slides in user services")
	}
}

func TestUserServiceCSV(t *testing.T) {
	want := "gmail,calendar,chat,classroom,drive,driveactivity,drivelabels,docs,slides,contacts,tasks,sheets,people,forms,sites,meet,appscript,analytics,searchconsole,youtube,photos"
	if got := UserServiceCSV(); got != want {
		t.Fatalf("unexpected user services csv: %q", got)
	}
}

func TestServiceOrderCoverage(t *testing.T) {
	seen := make(map[Service]bool)
	for _, svc := range serviceOrder {
		seen[svc] = true

		if _, ok := serviceInfoByService[svc]; !ok {
			t.Fatalf("missing info for %q", svc)
		}
	}

	for svc := range serviceInfoByService {
		if !seen[svc] {
			t.Fatalf("service %q missing from order", svc)
		}
	}
}

func TestServicesInfo_Metadata(t *testing.T) {
	infos := ServicesInfo()
	if len(infos) != len(serviceOrder) {
		t.Fatalf("unexpected services info length: %d", len(infos))
	}

	docsInfo, foundDocs := findServiceInfo(infos, ServiceDocs)

	if !foundDocs {
		t.Fatalf("missing docs info")
	}

	if len(docsInfo.APIs) == 0 {
		t.Fatalf("docs APIs missing")
	}

	for _, want := range []string{
		"https://www.googleapis.com/auth/drive",
		"https://www.googleapis.com/auth/documents",
	} {
		if !containsScope(docsInfo.Scopes, want) {
			t.Fatalf("docs missing scope %q", want)
		}
	}

	if markdown := ServicesMarkdown(infos); markdown == "" {
		t.Fatalf("expected markdown output")
	}
}

func findServiceInfo(infos []ServiceInfo, svc Service) (ServiceInfo, bool) {
	for _, info := range infos {
		if info.Service == svc {
			return info, true
		}
	}

	return ServiceInfo{}, false
}

func containsScope(scopes []string, want string) bool {
	for _, scope := range scopes {
		if scope == want {
			return true
		}
	}

	return false
}

func TestScopesForServices_UnionSorted(t *testing.T) {
	scopes, err := ScopesForServices([]Service{ServiceContacts, ServiceGmail, ServiceTasks, ServicePeople, ServiceContacts})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if len(scopes) < 3 {
		t.Fatalf("unexpected scopes: %v", scopes)
	}
	// Ensure stable sorting.
	for i := 1; i < len(scopes); i++ {
		if scopes[i-1] > scopes[i] {
			t.Fatalf("not sorted: %v", scopes)
		}
	}
	// Ensure expected scopes are included.
	want := []string{
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.settings.basic",
		"https://www.googleapis.com/auth/gmail.settings.sharing",
		"https://www.googleapis.com/auth/contacts",
		"https://www.googleapis.com/auth/contacts.other.readonly",
		"https://www.googleapis.com/auth/directory.readonly",
		"https://www.googleapis.com/auth/tasks",
		"profile",
	}
	for _, w := range want {
		found := false

		for _, s := range scopes {
			if s == w {
				found = true
				break
			}
		}

		if !found {
			t.Fatalf("missing scope %q in %v", w, scopes)
		}
	}
}

func TestScopesForServiceWithOptions_YouTubeStaysReadonly(t *testing.T) {
	for _, readonly := range []bool{false, true} {
		scopes, err := scopesForServiceWithOptions(ServiceYouTube, ScopeOptions{Readonly: readonly})
		if err != nil {
			t.Fatalf("err: %v", err)
		}

		if !containsScope(scopes, "https://www.googleapis.com/auth/youtube.readonly") {
			t.Fatalf("youtube readonly scope missing: %v", scopes)
		}

		if containsScope(scopes, "https://www.googleapis.com/auth/youtube.force-ssl") {
			t.Fatalf("youtube force-ssl scope should not be requested for read-only commands: %v", scopes)
		}
	}
}

func TestScopesForManageWithOptions_Readonly(t *testing.T) {
	scopes, err := ScopesForManageWithOptions([]Service{ServiceGmail, ServiceDrive, ServiceCalendar, ServiceContacts, ServiceTasks, ServiceSheets, ServiceDocs, ServicePeople, ServiceForms, ServiceAppScript, ServiceAnalytics, ServiceSearchConsole}, ScopeOptions{
		Readonly:   true,
		DriveScope: DriveScopeFull,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	want := []string{
		scopeOpenID,
		scopeEmail,
		scopeUserinfoEmail,
		"https://www.googleapis.com/auth/gmail.readonly",
		"https://www.googleapis.com/auth/drive.readonly",
		"https://www.googleapis.com/auth/calendar.readonly",
		"https://www.googleapis.com/auth/contacts.readonly",
		"https://www.googleapis.com/auth/tasks.readonly",
		"https://www.googleapis.com/auth/spreadsheets.readonly",
		"https://www.googleapis.com/auth/documents.readonly",
		"https://www.googleapis.com/auth/forms.body.readonly",
		"https://www.googleapis.com/auth/forms.responses.readonly",
		"https://www.googleapis.com/auth/script.projects.readonly",
		"https://www.googleapis.com/auth/script.deployments.readonly",
		"https://www.googleapis.com/auth/analytics.readonly",
		"https://www.googleapis.com/auth/webmasters.readonly",
		"profile",
	}
	for _, w := range want {
		if !containsScope(scopes, w) {
			t.Fatalf("missing %q in %v", w, scopes)
		}
	}

	notWant := []string{
		"https://mail.google.com/",
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.settings.basic",
		"https://www.googleapis.com/auth/gmail.settings.sharing",
		"https://www.googleapis.com/auth/drive",
		"https://www.googleapis.com/auth/calendar",
		"https://www.googleapis.com/auth/contacts",
		"https://www.googleapis.com/auth/tasks",
		"https://www.googleapis.com/auth/spreadsheets",
		"https://www.googleapis.com/auth/documents",
		"https://www.googleapis.com/auth/webmasters",
	}
	for _, nw := range notWant {
		if containsScope(scopes, nw) {
			t.Fatalf("unexpected %q in %v", nw, scopes)
		}
	}
}

func TestScopesForManageWithOptions_GmailScopeReadonly(t *testing.T) {
	scopes, err := ScopesForManageWithOptions([]Service{ServiceGmail, ServiceDrive}, ScopeOptions{
		GmailScope: GmailScopeReadonly,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/gmail.readonly") {
		t.Fatalf("missing gmail.readonly in %v", scopes)
	}

	for _, nw := range []string{
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.settings.basic",
		"https://www.googleapis.com/auth/gmail.settings.sharing",
	} {
		if containsScope(scopes, nw) {
			t.Fatalf("unexpected %q in %v", nw, scopes)
		}
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/drive") {
		t.Fatalf("missing drive in %v", scopes)
	}
}

func TestScopesForManageWithOptions_GmailSendingScopes(t *testing.T) {
	for _, tc := range []struct {
		mode GmailScopeMode
		read bool
	}{
		{mode: GmailScopeSend},
		{mode: GmailScopeReadSend, read: true},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			scopes, err := ScopesForManageWithOptions([]Service{ServiceGmail}, ScopeOptions{GmailScope: tc.mode})
			if err != nil {
				t.Fatalf("scopes: %v", err)
			}

			want := []string{
				"https://www.googleapis.com/auth/gmail.send",
				"openid",
				"email",
				"https://www.googleapis.com/auth/userinfo.email",
			}
			if tc.read {
				want = append(want, "https://www.googleapis.com/auth/gmail.readonly")
			}

			if len(scopes) != len(want) {
				t.Fatalf("scopes = %v, want exactly %v", scopes, want)
			}

			for _, scope := range want {
				if !containsScope(scopes, scope) {
					t.Fatalf("missing %q in %v", scope, scopes)
				}
			}
		})
	}
}

func TestScopesForManageWithOptions_ReadonlyRejectsGmailWriteScopes(t *testing.T) {
	for _, mode := range []GmailScopeMode{"modify", GmailScopeSend, GmailScopeReadSend} {
		t.Run(string(mode), func(t *testing.T) {
			_, err := ScopesForManageWithOptions([]Service{ServiceGmail}, ScopeOptions{
				Readonly:   true,
				GmailScope: mode,
			})
			if !errors.Is(err, errInvalidGmailScope) {
				t.Fatalf("error = %v, want invalid Gmail scope", err)
			}
		})
	}
}

func TestScopes_ServiceKeep_DefaultIsReadonly(t *testing.T) {
	scopes, err := Scopes(ServiceKeep)
	if err != nil {
		t.Fatalf("Scopes: %v", err)
	}

	if len(scopes) != 1 || scopes[0] != "https://www.googleapis.com/auth/keep" {
		t.Fatalf("unexpected keep scopes: %#v", scopes)
	}
}

func TestScopesForServiceWithOptions_ServiceKeep_Readonly(t *testing.T) {
	scopes, err := scopesForServiceWithOptions(ServiceKeep, ScopeOptions{Readonly: true})
	if err != nil {
		t.Fatalf("scopesForServiceWithOptions: %v", err)
	}

	if len(scopes) != 1 || scopes[0] != "https://www.googleapis.com/auth/keep" {
		t.Fatalf("unexpected keep readonly scopes: %#v", scopes)
	}
}

func TestScopesForManageWithOptions_DriveScopeFile(t *testing.T) {
	scopes, err := ScopesForManageWithOptions([]Service{ServiceDrive, ServiceDocs}, ScopeOptions{
		DriveScope: DriveScopeFile,
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/drive.file") {
		t.Fatalf("missing drive.file in %v", scopes)
	}

	if containsScope(scopes, "https://www.googleapis.com/auth/drive") {
		t.Fatalf("unexpected drive in %v", scopes)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/documents") {
		t.Fatalf("missing documents scope in %v", scopes)
	}
}

func TestScopesForManageWithOptions_InvalidDriveScope(t *testing.T) {
	if _, err := ScopesForManageWithOptions([]Service{ServiceDrive}, ScopeOptions{DriveScope: DriveScopeMode("nope")}); err == nil {
		t.Fatalf("expected error")
	}
}

func TestScopesForManageWithOptions_SheetsReadonlyIncludesDriveReadonly(t *testing.T) {
	scopes, err := ScopesForManageWithOptions([]Service{ServiceSheets}, ScopeOptions{Readonly: true})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/spreadsheets.readonly") {
		t.Fatalf("missing spreadsheets.readonly in %v", scopes)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/drive.readonly") {
		t.Fatalf("missing drive.readonly in %v", scopes)
	}
}

func TestScopesForManageWithOptions_SheetsHonorsDriveScopeMode(t *testing.T) {
	tests := []struct {
		name      string
		opts      ScopeOptions
		wantDrive string
		wantSheet string
	}{
		{
			name:      "default",
			opts:      ScopeOptions{},
			wantDrive: "https://www.googleapis.com/auth/drive",
			wantSheet: "https://www.googleapis.com/auth/spreadsheets",
		},
		{
			name:      "drive_readonly",
			opts:      ScopeOptions{DriveScope: DriveScopeReadonly},
			wantDrive: "https://www.googleapis.com/auth/drive.readonly",
			wantSheet: "https://www.googleapis.com/auth/spreadsheets",
		},
		{
			name:      "drive_file",
			opts:      ScopeOptions{DriveScope: DriveScopeFile},
			wantDrive: "https://www.googleapis.com/auth/drive.file",
			wantSheet: "https://www.googleapis.com/auth/spreadsheets",
		},
		{
			name:      "readonly",
			opts:      ScopeOptions{Readonly: true, DriveScope: DriveScopeFull},
			wantDrive: "https://www.googleapis.com/auth/drive.readonly",
			wantSheet: "https://www.googleapis.com/auth/spreadsheets.readonly",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scopes, err := ScopesForManageWithOptions([]Service{ServiceSheets}, tc.opts)
			if err != nil {
				t.Fatalf("err: %v", err)
			}

			if !containsScope(scopes, tc.wantDrive) {
				t.Fatalf("missing %q in %v", tc.wantDrive, scopes)
			}

			if !containsScope(scopes, tc.wantSheet) {
				t.Fatalf("missing %q in %v", tc.wantSheet, scopes)
			}
		})
	}
}

func TestScopes_DocsIncludesDriveAndDocsScopes(t *testing.T) {
	scopes, err := Scopes(ServiceDocs)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	for _, want := range []string{
		"https://www.googleapis.com/auth/drive",
		"https://www.googleapis.com/auth/documents",
	} {
		found := false

		for _, scope := range scopes {
			if scope == want {
				found = true
				break
			}
		}

		if !found {
			t.Fatalf("missing %q in %v", want, scopes)
		}
	}
}

func TestScopes_GmailIncludesSettingsSharing(t *testing.T) {
	scopes, err := Scopes(ServiceGmail)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	for _, want := range []string{
		"https://www.googleapis.com/auth/gmail.modify",
		"https://www.googleapis.com/auth/gmail.settings.basic",
		"https://www.googleapis.com/auth/gmail.settings.sharing",
	} {
		if !containsScope(scopes, want) {
			t.Fatalf("missing %q in %v", want, scopes)
		}
	}
}

func TestScopes_FormsIncludesBodyAndResponses(t *testing.T) {
	scopes, err := Scopes(ServiceForms)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/forms.body") {
		t.Fatalf("missing forms.body in %v", scopes)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/forms.responses.readonly") {
		t.Fatalf("missing forms.responses.readonly in %v", scopes)
	}
}

func TestScopes_SitesUsesDriveScope(t *testing.T) {
	scopes, err := Scopes(ServiceSites)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if len(scopes) != 1 || scopes[0] != "https://www.googleapis.com/auth/drive" {
		t.Fatalf("unexpected sites scopes: %#v", scopes)
	}

	readonly, err := scopesForServiceWithOptions(ServiceSites, ScopeOptions{Readonly: true})
	if err != nil {
		t.Fatalf("readonly scopes: %v", err)
	}

	if len(readonly) != 1 || readonly[0] != "https://www.googleapis.com/auth/drive.readonly" {
		t.Fatalf("unexpected readonly sites scopes: %#v", readonly)
	}
}

func TestScopesForServiceWithOptions_AppScriptReadonly(t *testing.T) {
	scopes, err := scopesForServiceWithOptions(ServiceAppScript, ScopeOptions{Readonly: true})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/script.projects.readonly") {
		t.Fatalf("missing script.projects.readonly in %v", scopes)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/script.deployments.readonly") {
		t.Fatalf("missing script.deployments.readonly in %v", scopes)
	}

	if containsScope(scopes, "https://www.googleapis.com/auth/script.projects") {
		t.Fatalf("unexpected script.projects in %v", scopes)
	}
}

func TestScopes_ServiceSearchConsole_DefaultIsWritable(t *testing.T) {
	scopes, err := Scopes(ServiceSearchConsole)
	if err != nil {
		t.Fatalf("Scopes: %v", err)
	}

	if len(scopes) != 1 || scopes[0] != "https://www.googleapis.com/auth/webmasters" {
		t.Fatalf("unexpected searchconsole scopes: %#v", scopes)
	}
}

func TestScopesForServiceWithOptions_SearchConsole_Readonly(t *testing.T) {
	scopes, err := scopesForServiceWithOptions(ServiceSearchConsole, ScopeOptions{Readonly: true})
	if err != nil {
		t.Fatalf("scopesForServiceWithOptions: %v", err)
	}

	if len(scopes) != 1 || scopes[0] != "https://www.googleapis.com/auth/webmasters.readonly" {
		t.Fatalf("unexpected searchconsole readonly scopes: %#v", scopes)
	}
}

func TestScopesForManageWithOptions_ExtraScopes(t *testing.T) {
	scopes, err := ScopesForManageWithOptions([]Service{ServiceGmail}, ScopeOptions{
		GmailScope: GmailScopeReadonly,
		ExtraScopes: []string{
			"https://www.googleapis.com/auth/gmail.labels",
			"https://www.googleapis.com/auth/gmail.readonly", // duplicate
		},
	})
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/gmail.labels") {
		t.Fatalf("missing gmail.labels in %v", scopes)
	}

	if !containsScope(scopes, "https://www.googleapis.com/auth/gmail.readonly") {
		t.Fatalf("missing gmail.readonly in %v", scopes)
	}

	// De-duplication: gmail.readonly should appear exactly once
	count := 0

	for _, s := range scopes {
		if s == "https://www.googleapis.com/auth/gmail.readonly" {
			count++
		}
	}

	if count != 1 {
		t.Fatalf("expected gmail.readonly exactly once, got %d in %v", count, scopes)
	}
}

func TestScopes_UnknownService(t *testing.T) {
	if _, err := Scopes(Service("nope")); err == nil {
		t.Fatalf("expected error")
	}
}

func TestScopesForPhotosAppendIsOptIn(t *testing.T) {
	const ro = "https://www.googleapis.com/auth/photoslibrary.readonly.appcreateddata"
	const ap = "https://www.googleapis.com/auth/photoslibrary.appendonly"

	def, err := scopesForServiceWithOptions(ServicePhotos, ScopeOptions{})
	if err != nil {
		t.Fatal(err)
	}

	if len(def) != 1 || def[0] != ro {
		t.Fatalf("default photos scopes = %v, want read-only only", def)
	}

	app, err := scopesForServiceWithOptions(ServicePhotos, ScopeOptions{PhotosScope: PhotosScopeAppend})
	if err != nil {
		t.Fatal(err)
	}

	if !containsScope(app, ro) || !containsScope(app, ap) || len(app) != 2 {
		t.Fatalf("append photos scopes = %v", app)
	}

	if _, err := scopesForServiceWithOptions(ServicePhotos, ScopeOptions{Readonly: true, PhotosScope: PhotosScopeAppend}); err == nil {
		t.Fatal("expected error combining --readonly with --photos-scope=append")
	}

	if _, err := scopesForServiceWithOptions(ServicePhotos, ScopeOptions{PhotosScope: "write"}); err == nil {
		t.Fatal("expected error for unknown photos scope")
	}
}

func TestHasLimitedPhotosGrant(t *testing.T) {
	cases := []struct {
		name   string
		scopes []string
		want   bool
	}{
		{"readonly only", []string{photosScopeReadonlyAppCreated}, true},
		{"readonly plus append", []string{photosScopeReadonlyAppCreated, photosScopeAppendOnly}, false},
		{"append only", []string{photosScopeAppendOnly}, false},
		{"no photos", []string{"https://www.googleapis.com/auth/calendar"}, false},
	}

	for _, tc := range cases {
		if got := hasLimitedPhotosGrant(tc.scopes); got != tc.want {
			t.Errorf("%s: hasLimitedPhotosGrant = %v, want %v", tc.name, got, tc.want)
		}
	}
}
