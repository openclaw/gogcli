package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/openclaw/gogcli/internal/outfmt"
)

func TestContactsMultiplePhoneAndEmail(t *testing.T) {
	for _, action := range []string{"create", "update", "clear"} {
		t.Run(action, func(t *testing.T) {
			var body map[string]json.RawMessage
			svc, cleanup := newPeopleService(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.Method == http.MethodGet {
					_, _ = w.Write([]byte(`{"resourceName":"people/c1","etag":"etag-1","phoneNumbers":[{"value":"old"}],"emailAddresses":[{"value":"old@example.com"}]}`))
					return
				}
				if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
					t.Error(err)
				}
				_, _ = w.Write([]byte(`{"resourceName":"people/c1"}`))
			}))
			t.Cleanup(cleanup)
			ctx := outfmt.WithMode(withStubPeopleServices(context.Background(), svc), outfmt.Mode{JSON: true})
			args := []string{"--phone", "+1 555 0100", "--phone", "+1 555 0101", "--email", "one@example.com", "--email", "two@example.com"}
			var err error
			_ = captureStdout(t, func() {
				if action == "create" {
					err = runKong(t, &ContactsCreateCmd{}, append([]string{"--given", "Ada"}, args...), ctx, &RootFlags{Account: "a@b.com"})
				} else {
					if action == "clear" {
						args = []string{"--phone", "", "--email", ""}
					}
					err = runKong(t, &ContactsUpdateCmd{}, append([]string{"people/c1"}, args...), ctx, &RootFlags{Account: "a@b.com"})
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			for field, want := range map[string][]string{
				"phoneNumbers":   {"+1 555 0100", "+1 555 0101"},
				"emailAddresses": {"one@example.com", "two@example.com"},
			} {
				var values []struct{ Value string }
				if err := json.Unmarshal(body[field], &values); err != nil {
					t.Fatal(err)
				}
				got := make([]string, 0, len(values))
				for _, v := range values {
					got = append(got, v.Value)
				}
				if action == "clear" {
					want = []string{}
				}
				if !reflect.DeepEqual(got, want) {
					t.Errorf("%s = %q, want %q", field, got, want)
				}
			}
		})
	}
}

func TestContactsMultipleValuesRejectInvalidEntry(t *testing.T) {
	for _, args := range [][]string{
		{"--email", "invalid", "--email", "valid@example.com"},
		{"--phone", "", "--phone", "+1 555 0100"},
	} {
		err := runKong(t, &ContactsUpdateCmd{}, append([]string{"people/c1"}, args...), context.Background(), &RootFlags{DryRun: true})
		if err == nil || !strings.Contains(err.Error(), args[0]) {
			t.Fatalf("args %q: expected input validation error, got %v", args, err)
		}
	}
}
