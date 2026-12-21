package googleapi

import (
	"context"

	analyticsadmin "google.golang.org/api/analyticsadmin/v1beta"
	analyticsdata "google.golang.org/api/analyticsdata/v1beta"

	"github.com/openclaw/gogcli/internal/googleauth"
)

func NewAnalyticsAdmin(ctx context.Context, email string) (*analyticsadmin.Service, error) {
	return newGoogleServiceForAccount(ctx, email, googleauth.ServiceAnalytics, "analyticsadmin", analyticsadmin.NewService)
}

func NewAnalyticsData(ctx context.Context, email string) (*analyticsdata.Service, error) {
	return newGoogleServiceForAccount(ctx, email, googleauth.ServiceAnalytics, "analyticsdata", analyticsdata.NewService)
}
