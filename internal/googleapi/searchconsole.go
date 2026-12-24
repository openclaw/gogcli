package googleapi

import (
	"context"

	searchconsoleapi "google.golang.org/api/searchconsole/v1"

	"github.com/openclaw/gogcli/internal/googleauth"
)

func NewSearchConsole(ctx context.Context, email string) (*searchconsoleapi.Service, error) {
	return newGoogleServiceForAccount(ctx, email, googleauth.ServiceSearchConsole, "searchconsole", searchconsoleapi.NewService)
}
