package cmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/api/people/v1"
)

func TestContactsUpdateFromJSON(t *testing.T) {
	const current = `{"resourceName":"people/c1","metadata":{"sources":[
        {"type":"PROFILE","etag":"fallback"},{"type":"CONTACT","etag":"etag-cur"}]}}`
	for _, tc := range []struct {
		name, input, wantErr string
		ignoreETag           bool
	}{
		{"clear", `{"resourceName":"people/c1","etag":"etag-cur","urls":[],"biographies":null}`, "", false},
		{"unsupported", `{"resourceName":"people/c1","photos":[]}`, "photos", false},
		{"stale", `{"resourceName":"people/c1","etag":"etag-old","urls":[{"value":"https://example.com"}]}`, "etag mismatch", false},
		{"ignore stale", `{"contact":{"resourceName":"people/c1","etag":"etag-old","urls":[{"value":"https://example.com"}]}}`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, got := contactWriteContext(t, current, tc.input)
			args := []string{"people/c1", "--from-file", "-"}
			if tc.ignoreETag {
				args = append(args, "--ignore-etag")
			}
			err := runKong(t, &ContactsUpdateCmd{}, args, ctx, &RootFlags{Account: "a@b.com"})
			if tc.wantErr != "" {
				require.ErrorContains(t, err, tc.wantErr)
				require.Nil(t, got.person)
				if tc.name == "unsupported" {
					require.Empty(t, got.readMask)
				}
				return
			}
			require.NoError(t, err)
			require.Equal(t, "metadata", got.readMask)
			require.NotNil(t, got.person)
			require.Equal(t, "etag-cur", got.person.Etag)
			if tc.ignoreETag {
				require.Equal(t, "urls", got.updateMask)
				require.Len(t, got.person.Urls, 1)
				require.Equal(t, "https://example.com", got.person.Urls[0].Value)
				require.Nil(t, got.person.Biographies)
			} else {
				require.Equal(t, "biographies,urls", got.updateMask)
				require.Equal(t, []*people.Url{}, got.person.Urls)
				require.Equal(t, []*people.Biography{}, got.person.Biographies)
			}
		})
	}
}

func TestContactsUpdateClearableFields(t *testing.T) {
	fields := strings.Fields(`addresses biographies birthdays calendarUrls clientData emailAddresses
        events externalIds genders imClients interests locales locations memberships miscKeywords
        names nicknames occupations organizations phoneNumbers relations sipAddresses urls userDefined`)
	for _, key := range fields {
		t.Run(key, func(t *testing.T) {
			p, present, err := parseContactsUpdateJSON([]byte(`{"` + key + `":null}`))
			require.NoError(t, err)
			mask, err := contactsUpdateMaskFromKeys(present)
			require.NoError(t, err)
			require.Equal(t, []string{key}, mask)
			forceSendEmptyPersonListFields(p, mask)
			forceSendEmptyPersonListFields(p, mask)
			require.Len(t, p.ForceSendFields, 1)
			wire, err := json.Marshal(p)
			require.NoError(t, err)
			require.JSONEq(t, `{"`+key+`":[]}`, string(wire))
		})
	}
}

func TestContactsUpdate_FromFile_CantCombineWithFlags(t *testing.T) {
	for _, tc := range []struct{ flag, value string }{
		{"--email", "x@example.com"},
		{"--org", "Acme"},
		{"--title", "CEO"},
		{"--url", "https://example.com"},
		{"--note", "some note"},
		{"--address", "123 Main St"},
		{"--custom", "key=value"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			ctx, got := contactWriteContext(t, `{"resourceName":"people/c1"}`, `{"resourceName":"people/c1","urls":[]}`)
			args := []string{"people/c1", "--from-file", "-", tc.flag, tc.value}
			err := runKong(t, &ContactsUpdateCmd{}, args, ctx, &RootFlags{Account: "a@b.com"})
			require.ErrorContains(t, err, "can't combine --from-file")
			require.Empty(t, got.readMask)
			require.Nil(t, got.person)
		})
	}
}
