package gmailwatch

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"strings"
)

type AuthConfig struct {
	VerifyOIDC   bool
	OIDCEmail    string
	OIDCAudience string
	SharedToken  string
}

type OIDCVerifier func(context.Context, string, string, string) (bool, error)

type Authorizer struct {
	Config AuthConfig
	Verify OIDCVerifier
	Warnf  func(string, ...any)
}

func (a *Authorizer) Authorize(request *http.Request) bool {
	if a.Config.VerifyOIDC {
		bearer := BearerToken(request)
		if bearer != "" && a.Verify != nil && ValidateOIDC(a.Config.OIDCEmail, a.Config.OIDCAudience) == nil {
			if ok, err := a.Verify(request.Context(), bearer, a.Config.OIDCAudience, a.Config.OIDCEmail); ok {
				return true
			} else if err != nil {
				a.warnf("watch: oidc verify failed: %v", err)
			}
		}

		if a.Config.SharedToken != "" {
			return SharedTokenMatches(request, a.Config.SharedToken)
		}

		return false
	}

	if a.Config.SharedToken == "" {
		return true
	}

	return SharedTokenMatches(request, a.Config.SharedToken)
}

var (
	errMissingEmail    = errors.New("--verify-oidc requires --oidc-email")
	errMissingAudience = errors.New("--verify-oidc requires --oidc-audience")
)

func ValidateOIDC(email, audience string) error {
	if strings.TrimSpace(email) == "" {
		return errMissingEmail
	}

	if strings.TrimSpace(audience) == "" {
		return errMissingAudience
	}

	return nil
}

func BearerToken(request *http.Request) string {
	authorization := request.Header.Get("Authorization")
	if authorization == "" {
		return ""
	}

	parts := strings.SplitN(authorization, " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "bearer") {
		return ""
	}

	return strings.TrimSpace(parts[1])
}

func SharedTokenMatches(request *http.Request, expected string) bool {
	if expected == "" {
		return false
	}

	token := request.Header.Get("x-gog-token")
	if token == "" {
		token = request.URL.Query().Get("token")
	}

	if token == "" {
		return false
	}

	return subtle.ConstantTimeCompare([]byte(token), []byte(expected)) == 1
}

func (a *Authorizer) warnf(format string, args ...any) {
	if a.Warnf != nil {
		a.Warnf(format, args...)
	}
}
