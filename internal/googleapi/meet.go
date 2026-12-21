package googleapi

import (
	"context"

	"google.golang.org/api/meet/v2"

	"github.com/openclaw/gogcli/internal/googleauth"
)

func NewMeet(ctx context.Context, email string) (*meet.Service, error) {
	return newGoogleServiceForAccount(ctx, email, googleauth.ServiceMeet, "meet", meet.NewService)
}
