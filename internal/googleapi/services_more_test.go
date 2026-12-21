package googleapi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/oauth2"
	"google.golang.org/api/sheets/v4"

	"github.com/openclaw/gogcli/internal/authclient"
	"github.com/openclaw/gogcli/internal/googleauth"
)

func checkStoredTokenService[T any](t *testing.T, ctx context.Context, newService func(context.Context, string) (*T, error)) {
	t.Helper()

	svc, err := newService(ctx, "a@b.com")
	if err != nil {
		t.Fatal(err)
	}

	if svc == nil {
		t.Fatal("nil service")
	}
}

func TestNewServicesWithStoredToken(t *testing.T) {
	ctx := testClientResolverContext(t)

	checkStoredTokenService(t, ctx, NewGmail)
	checkStoredTokenService(t, ctx, NewGmailBatchDelete)
	checkStoredTokenService(t, ctx, NewDrive)
	checkStoredTokenService(t, ctx, NewDriveV2)
	checkStoredTokenService(t, ctx, NewDocs)
	checkStoredTokenService(t, ctx, NewCalendar)
	checkStoredTokenService(t, ctx, NewClassroom)
	checkStoredTokenService(t, ctx, NewChat)
	checkStoredTokenService(t, ctx, NewSheets)
	checkStoredTokenService(t, ctx, NewConnectedSheets)
	checkStoredTokenService(t, ctx, NewConnectedSheetsWriter)
	checkStoredTokenService(t, ctx, NewTasks)
	checkStoredTokenService(t, ctx, NewMeet)
	checkStoredTokenService(t, ctx, NewAnalyticsAdmin)
	checkStoredTokenService(t, ctx, NewAnalyticsData)
	checkStoredTokenService(t, ctx, NewSearchConsole)
	checkStoredTokenService(t, ctx, NewKeep)
	checkStoredTokenService(t, ctx, NewPeopleContacts)
	checkStoredTokenService(t, ctx, NewPeopleOtherContacts)
	checkStoredTokenService(t, ctx, NewPeopleDirectory)
}

func checkServiceOptionsError[T any](t *testing.T, label string, service googleauth.Service, newService func(context.Context, string) (*T, error)) {
	t.Helper()

	want, err := googleauth.Scopes(service)
	if err != nil {
		t.Fatal(err)
	}

	var requested []string
	ctx := WithAuthDependencies(t.Context(), AuthDependencies{
		Mode: AuthModeADC,
		ADCTokenSource: func(_ context.Context, scopes ...string) (oauth2.TokenSource, error) {
			requested = slices.Clone(scopes)
			return nil, errCapturedADC
		},
	})

	_, err = newService(ctx, "adc")
	if !errors.Is(err, errCapturedADC) || !strings.HasPrefix(err.Error(), label+" options: ") {
		t.Errorf("%s error = %v, want labeled options error", label, err)
	}

	if !slices.Equal(requested, want) {
		t.Errorf("%s scopes = %v, want %v", label, requested, want)
	}
}

func TestServiceOptionsErrors(t *testing.T) {
	checkServiceOptionsError(t, "analyticsadmin", googleauth.ServiceAnalytics, NewAnalyticsAdmin)
	checkServiceOptionsError(t, "analyticsdata", googleauth.ServiceAnalytics, NewAnalyticsData)
	checkServiceOptionsError(t, "meet", googleauth.ServiceMeet, NewMeet)
	checkServiceOptionsError(t, "searchconsole", googleauth.ServiceSearchConsole, NewSearchConsole)
}

func TestNewConnectedSheetsRequestsReadOnlySheetsAndBigQueryScopes(t *testing.T) {
	var gotScopes []string
	ctx := WithAuthDependencies(context.Background(), AuthDependencies{
		Mode: AuthModeADC,
		ADCTokenSource: func(_ context.Context, scopes ...string) (oauth2.TokenSource, error) {
			gotScopes = append([]string(nil), scopes...)
			return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "adc-token"}), nil
		},
	})

	if _, err := NewConnectedSheets(ctx, "adc"); err != nil {
		t.Fatalf("NewConnectedSheets: %v", err)
	}

	want := map[string]bool{
		scopeSpreadsheetsReadOnly: false,
		scopeBigQueryReadOnly:     false,
	}

	for _, scope := range gotScopes {
		if _, ok := want[scope]; ok {
			want[scope] = true
		}
	}

	for scope, found := range want {
		if !found {
			t.Fatalf("missing scope %q in %v", scope, gotScopes)
		}
	}

	if len(gotScopes) != len(want) {
		t.Fatalf("unexpected extra scopes: %v", gotScopes)
	}
}

func TestNewConnectedSheetsWriterRequestsWritableSheetsAndBigQueryScopes(t *testing.T) {
	var gotScopes []string

	ctx := WithAuthDependencies(context.Background(), AuthDependencies{
		Mode: AuthModeADC,
		ADCTokenSource: func(_ context.Context, scopes ...string) (oauth2.TokenSource, error) {
			gotScopes = append([]string(nil), scopes...)
			return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "adc-token"}), nil
		},
	})
	if _, err := NewConnectedSheetsWriter(ctx, "adc"); err != nil {
		t.Fatalf("NewConnectedSheetsWriter: %v", err)
	}

	if len(gotScopes) != 2 || gotScopes[0] != sheets.SpreadsheetsScope || gotScopes[1] != scopeBigQueryReadOnly {
		t.Fatalf("writer scopes = %v, want only writable Sheets and BigQuery readonly", gotScopes)
	}
}

func TestNewKeepWithServiceAccountErrors(t *testing.T) {
	_, err := NewKeepWithServiceAccount(context.Background(), filepath.Join(t.TempDir(), "missing.json"), "a@b.com")
	if err == nil {
		t.Fatalf("expected error")
	}

	if !strings.Contains(err.Error(), "read service account file") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestNewKeepWithServiceAccountUsesSharedTokenSource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "service-account.json")
	if err := os.WriteFile(path, []byte(`{"type":"service_account"}`), 0o600); err != nil {
		t.Fatalf("write service account: %v", err)
	}

	var (
		gotSubject string
		gotScopes  []string
	)
	tokenSourceFactory := func(_ context.Context, _ []byte, subject string, scopes []string) (oauth2.TokenSource, error) {
		gotSubject = subject

		gotScopes = append([]string(nil), scopes...)

		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "token"}), nil
	}

	if _, err := newKeepWithServiceAccount(context.Background(), path, "a@b.com", tokenSourceFactory); err != nil {
		t.Fatalf("newKeepWithServiceAccount: %v", err)
	}

	if gotSubject != "a@b.com" {
		t.Fatalf("subject = %q", gotSubject)
	}

	if len(gotScopes) == 0 {
		t.Fatal("expected Keep scopes")
	}
}

func TestNewCloudIdentityGroupsAuthErrorUsesGroupsLabel(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg-config"))

	_, err := NewCloudIdentityGroups(testClientResolverContext(t), "admin@example.com")
	if err == nil {
		t.Fatal("expected error")
	}

	var authErr *AuthRequiredError
	if !errors.As(err, &authErr) {
		t.Fatalf("expected AuthRequiredError, got %T: %v", err, err)
	}

	if authErr.Service != "groups" {
		t.Fatalf("service = %q, want groups", authErr.Service)
	}
}

func TestNewCloudIdentityGroupsUsesDirectToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "xdg-config"))

	ctx := authclient.WithAccessToken(testClientResolverContext(t), "direct-token")

	if _, err := NewCloudIdentityGroups(ctx, "admin@example.com"); err != nil {
		t.Fatalf("NewCloudIdentityGroups: %v", err)
	}
}

func TestNewCloudIdentityGroupsUsesADC(t *testing.T) {
	ctx := testClientResolverContext(t)
	dependencies, _ := authDependenciesFromContext(ctx)
	dependencies.Mode = AuthModeADC
	dependencies.ADCTokenSource = func(_ context.Context, scopes ...string) (oauth2.TokenSource, error) {
		if len(scopes) != 1 || scopes[0] != scopeCloudIdentityGroupsRO {
			t.Fatalf("scopes = %#v", scopes)
		}

		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "adc-token"}), nil
	}
	ctx = WithAuthDependencies(ctx, dependencies)

	if _, err := NewCloudIdentityGroups(ctx, "admin@example.com"); err != nil {
		t.Fatalf("NewCloudIdentityGroups: %v", err)
	}
}

func TestNewCloudIdentityGroupsADCPrecedesDirectToken(t *testing.T) {
	ctx := testClientResolverContext(t)
	dependencies, _ := authDependenciesFromContext(ctx)
	dependencies.Mode = AuthModeADC
	adcCalled := false
	dependencies.ADCTokenSource = func(_ context.Context, scopes ...string) (oauth2.TokenSource, error) {
		adcCalled = true

		if len(scopes) != 1 || scopes[0] != scopeCloudIdentityGroupsRO {
			t.Fatalf("scopes = %#v", scopes)
		}

		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "adc-token"}), nil
	}
	ctx = WithAuthDependencies(ctx, dependencies)

	ctx = authclient.WithAccessToken(ctx, "direct-token")
	if _, err := NewCloudIdentityGroups(ctx, "admin@example.com"); err != nil {
		t.Fatalf("NewCloudIdentityGroups: %v", err)
	}

	if !adcCalled {
		t.Fatal("expected ADC token source to take precedence")
	}
}

func TestNewCloudIdentityGroupsUsesRequiredServiceAccount(t *testing.T) {
	ctx, serviceAccounts := testClientResolverContextWithServiceAccounts(t)
	if _, err := serviceAccounts.Write("admin@example.com", []byte(`{"type":"service_account"}`)); err != nil {
		t.Fatalf("write service account: %v", err)
	}

	dependencies, _ := authDependenciesFromContext(ctx)
	dependencies.ServiceAccountTokenSource = func(_ context.Context, _ []byte, subject string, scopes []string) (oauth2.TokenSource, error) {
		if subject != "admin@example.com" {
			t.Fatalf("subject = %q", subject)
		}

		if len(scopes) != 1 || scopes[0] != scopeCloudIdentityGroupsRO {
			t.Fatalf("scopes = %#v", scopes)
		}

		return oauth2.StaticTokenSource(&oauth2.Token{AccessToken: "service-account-token"}), nil
	}
	ctx = WithAuthDependencies(ctx, dependencies)

	if _, err := NewCloudIdentityGroups(ctx, "admin@example.com"); err != nil {
		t.Fatalf("NewCloudIdentityGroups: %v", err)
	}
}

func TestNewChatScopesAreGrantedByChatAuth(t *testing.T) {
	granted, err := googleauth.Scopes(googleauth.ServiceChat)
	if err != nil {
		t.Fatalf("Scopes(ServiceChat): %v", err)
	}

	seen := make(map[string]struct{}, len(granted))
	for _, scope := range granted {
		seen[scope] = struct{}{}
	}

	requested := []string{
		scopeChatSpaces,
		scopeChatMessages,
		scopeChatMemberships,
		scopeChatReadStateRO,
		scopeChatReactionsCreate,
		scopeChatReactionsRO,
	}
	for _, scope := range requested {
		if _, ok := seen[scope]; !ok {
			t.Fatalf("NewChat requests scope not granted by chat auth: %s", scope)
		}
	}
}
