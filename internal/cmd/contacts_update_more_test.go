package cmd

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/api/people/v1"
)

type contactWrite struct {
	readMask, updateMask string
	person               *people.Person
}

func contactWriteContext(t *testing.T, current, stdin string) (context.Context, *contactWrite) {
	t.Helper()
	got := &contactWrite{}
	svc, closeServer := newPeopleService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/people/c1") && current != "":
			got.readMask = r.URL.Query().Get("personFields")
			_, _ = io.WriteString(w, current)
			return
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, ":createContact") && current == "":
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/people/c1:updateContact") && current != "":
			got.updateMask = r.URL.Query().Get("updatePersonFields")
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got.person); err != nil {
			t.Errorf("decode contact: %v", err)
			http.Error(w, "invalid contact", http.StatusBadRequest)
			return
		}
		_, _ = io.WriteString(w, `{"resourceName":"people/c1"}`)
	})
	t.Cleanup(closeServer)
	ctx := newCmdRuntimeIOContext(t, strings.NewReader(stdin), io.Discard, io.Discard)
	return withPeopleContactsTestService(ctx, svc), got
}

func TestContactsWriteFields(t *testing.T) {
	for _, tc := range []struct {
		field string
		args  []string
		check func(*testing.T, *people.Person)
	}{
		{"relations", []string{"--relation", "spouse=Jane", "--relation", "friend=Bob"}, func(t *testing.T, p *people.Person) {
			t.Helper()
			require.Len(t, p.Relations, 2)
			require.Equal(t, "spouse", p.Relations[0].Type)
			require.Equal(t, "Jane", p.Relations[0].Person)
			require.Equal(t, "friend", p.Relations[1].Type)
			require.Equal(t, "Bob", p.Relations[1].Person)
		}},
		{"addresses", []string{"--address", "123 Main St", "--address", "456 Side St"}, func(t *testing.T, p *people.Person) {
			t.Helper()
			require.Len(t, p.Addresses, 2)
			require.Equal(t, "123 Main St", p.Addresses[0].StreetAddress)
			require.Equal(t, "456 Side St", p.Addresses[1].StreetAddress)
		}},
		{"genders", []string{"--gender", "male"}, func(t *testing.T, p *people.Person) {
			t.Helper()
			require.Len(t, p.Genders, 1)
			require.Equal(t, "male", p.Genders[0].Value)
		}},
	} {
		t.Run(tc.field, func(t *testing.T) {
			flags := &RootFlags{Account: "a@b.com"}
			ctx, created := contactWriteContext(t, "", "")
			require.NoError(t, runKong(t, &ContactsCreateCmd{}, append([]string{"--given", "Ada"}, tc.args...), ctx, flags))
			require.NotNil(t, created.person)
			tc.check(t, created.person)

			ctx, updated := contactWriteContext(t, `{"resourceName":"people/c1","names":[{"givenName":"Ada","familyName":"Lovelace"}],"genders":[{"value":"female"}]}`, "")
			require.NoError(t, runKong(t, &ContactsUpdateCmd{}, append([]string{"people/c1"}, tc.args...), ctx, flags))
			require.Contains(t, strings.Split(updated.readMask, ","), tc.field)
			require.Equal(t, tc.field, updated.updateMask)
			require.NotNil(t, updated.person)
			tc.check(t, updated.person)
		})
	}
}

func TestContactsUpdateClears(t *testing.T) {
	const current = `{"resourceName":"people/c1","birthdays":[{"date":{"year":2026,"month":2,"day":13}}],
        "biographies":[{"value":"existing"}],"relations":[{"type":"spouse","person":"Jane"}],
        "addresses":[{"streetAddress":"123 Main St"}],"genders":[{"value":"female"}]}`
	for _, tc := range []struct {
		mask string
		args []string
	}{
		{"birthdays,biographies", []string{"--birthday", "", "--notes", ""}},
		{"relations", []string{"--relation", ""}},
		{"addresses", []string{"--address", ""}},
		{"genders", []string{"--gender", ""}},
	} {
		t.Run(tc.mask, func(t *testing.T) {
			ctx, got := contactWriteContext(t, current, "")
			args := append([]string{"people/c1"}, tc.args...)
			require.NoError(t, runKong(t, &ContactsUpdateCmd{}, args, ctx, &RootFlags{Account: "a@b.com"}))
			require.Equal(t, tc.mask, got.updateMask)
			require.NotNil(t, got.person)
			switch tc.mask {
			case "birthdays,biographies":
				require.Equal(t, []*people.Birthday{}, got.person.Birthdays)
				require.Equal(t, []*people.Biography{}, got.person.Biographies)
			case "relations":
				require.Equal(t, []*people.Relation{}, got.person.Relations)
			case "addresses":
				require.Equal(t, []*people.Address{}, got.person.Addresses)
			case "genders":
				require.Equal(t, []*people.Gender{}, got.person.Genders)
			}
		})
	}
}

func TestContactsUpdate_BirthdayAndNotes_Set(t *testing.T) {
	ctx, got := contactWriteContext(t, `{"resourceName":"people/c1","names":[{"givenName":"Ada","familyName":"Lovelace"}]}`, "")
	args := []string{"people/c1", "--birthday", "2026-02-13", "--notes", "note text"}
	require.NoError(t, runKong(t, &ContactsUpdateCmd{}, args, ctx, &RootFlags{Account: "a@b.com"}))
	require.Contains(t, strings.Split(got.readMask, ","), "birthdays")
	require.Contains(t, strings.Split(got.readMask, ","), "biographies")
	require.Equal(t, "birthdays,biographies", got.updateMask)
	require.Len(t, got.person.Birthdays, 1)
	require.Equal(t, &people.Date{Year: 2026, Month: 2, Day: 13}, got.person.Birthdays[0].Date)
	require.Len(t, got.person.Biographies, 1)
	require.Equal(t, "note text", got.person.Biographies[0].Value)
}

func TestContactsUpdate_InvalidBirthday(t *testing.T) {
	ctx, got := contactWriteContext(t, `{"resourceName":"people/c1"}`, "")
	err := runKong(t, &ContactsUpdateCmd{}, []string{"people/c1", "--birthday", "2026/02/13"}, ctx, &RootFlags{Account: "a@b.com"})
	require.ErrorContains(t, err, "invalid --birthday")
	require.Nil(t, got.person)
}
