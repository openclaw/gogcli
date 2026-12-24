package googleauth

import (
	"reflect"
	"testing"
)

func TestServiceAccountGmailPresets(t *testing.T) {
	for _, tc := range []struct {
		mode GmailScopeMode
		want []string
	}{
		{GmailScopeReadonly, []string{"https://www.googleapis.com/auth/gmail.readonly"}},
		{"modify", []string{"https://www.googleapis.com/auth/gmail.modify"}},
		{GmailScopeSend, []string{"https://www.googleapis.com/auth/gmail.send"}},
		{GmailScopeReadSend, []string{"https://www.googleapis.com/auth/gmail.readonly", "https://www.googleapis.com/auth/gmail.send"}},
	} {
		t.Run(string(tc.mode), func(t *testing.T) {
			data, err := WithServiceAccountGmailScope([]byte(`{"type":"service_account","client_email":"fixture@example.com"}`), tc.mode)
			if err != nil {
				t.Fatal(err)
			}

			mode, scopes, err := ServiceAccountGmailScopes(data)
			if err != nil || mode != tc.mode || !reflect.DeepEqual(scopes, tc.want) {
				t.Fatalf("mode=%s scopes=%v err=%v", mode, scopes, err)
			}
		})
	}

	if _, _, err := ServiceAccountGmailScopes([]byte(`{"gog_gmail_scope":"bogus"}`)); err == nil {
		t.Fatal("invalid persisted mode accepted")
	}

	if _, scopes, err := ServiceAccountGmailScopes([]byte(`{}`)); err != nil || scopes != nil {
		t.Fatalf("legacy: %v %v", scopes, err)
	}
}
