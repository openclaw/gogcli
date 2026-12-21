package googleauth

import (
	"encoding/json"
	"fmt"
)

// ServiceAccountGmailScopes returns an explicitly registered Gmail preset, if any.
// Older keys without a preset retain their existing service scopes.
func ServiceAccountGmailScopes(data []byte) (GmailScopeMode, []string, error) {
	var metadata struct {
		Mode GmailScopeMode `json:"gog_gmail_scope"`
	}
	if err := json.Unmarshal(data, &metadata); err != nil {
		return "", nil, fmt.Errorf("parse service account scope preset: %w", err)
	}

	if metadata.Mode == "" {
		return "", nil, nil
	}

	switch metadata.Mode {
	case GmailScopeFull, GmailScopeReadonly, GmailScopeSend, GmailScopeReadSend, GmailScopeModify:
		scopes, err := gmailScopesWithOptions(ScopeOptions{GmailScope: metadata.Mode})
		return metadata.Mode, scopes, err
	default:
		return "", nil, fmt.Errorf("%w: service account preset %q", errInvalidGmailScope, metadata.Mode)
	}
}

// WithServiceAccountGmailScope keeps the preset with the key in either storage backend.
func WithServiceAccountGmailScope(data []byte, mode GmailScopeMode) ([]byte, error) {
	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		return nil, fmt.Errorf("encode service account scope preset: %w", err)
	}

	value, err := json.Marshal(mode)
	if err != nil {
		return nil, fmt.Errorf("encode service account scope preset: %w", err)
	}
	object["gog_gmail_scope"] = value

	result, err := json.Marshal(object)
	if err != nil {
		return nil, fmt.Errorf("encode service account scope preset: %w", err)
	}

	if _, _, err = ServiceAccountGmailScopes(result); err != nil {
		return nil, err
	}

	return result, nil
}
