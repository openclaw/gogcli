package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"google.golang.org/api/people/v1"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

const (
	contactsJSONKeyContact  = "contact"
	contactsJSONKeyETag     = "etag"
	contactsJSONKeyMetadata = "metadata"
	contactsJSONKeyResource = "resourceName"
)

func contactsPersonFieldToGoField(personField string) string {
	personField = strings.TrimSpace(personField)
	if personField == "" {
		return ""
	}
	return strings.ToUpper(personField[:1]) + personField[1:]
}

// Each updatePersonFields key also needs a way to encode explicit clears.
// The People client otherwise omits empty slices from the request.
var contactsUpdateFields = map[string]func(*people.Person) bool{
	"addresses":      func(p *people.Person) bool { return emptyPersonList(&p.Addresses) },
	"biographies":    func(p *people.Person) bool { return emptyPersonList(&p.Biographies) },
	"birthdays":      func(p *people.Person) bool { return emptyPersonList(&p.Birthdays) },
	"calendarUrls":   func(p *people.Person) bool { return emptyPersonList(&p.CalendarUrls) },
	"clientData":     func(p *people.Person) bool { return emptyPersonList(&p.ClientData) },
	"emailAddresses": func(p *people.Person) bool { return emptyPersonList(&p.EmailAddresses) },
	"events":         func(p *people.Person) bool { return emptyPersonList(&p.Events) },
	"externalIds":    func(p *people.Person) bool { return emptyPersonList(&p.ExternalIds) },
	"genders":        func(p *people.Person) bool { return emptyPersonList(&p.Genders) },
	"imClients":      func(p *people.Person) bool { return emptyPersonList(&p.ImClients) },
	"interests":      func(p *people.Person) bool { return emptyPersonList(&p.Interests) },
	"locales":        func(p *people.Person) bool { return emptyPersonList(&p.Locales) },
	"locations":      func(p *people.Person) bool { return emptyPersonList(&p.Locations) },
	"memberships":    func(p *people.Person) bool { return emptyPersonList(&p.Memberships) },
	"miscKeywords":   func(p *people.Person) bool { return emptyPersonList(&p.MiscKeywords) },
	"names":          func(p *people.Person) bool { return emptyPersonList(&p.Names) },
	"nicknames":      func(p *people.Person) bool { return emptyPersonList(&p.Nicknames) },
	"occupations":    func(p *people.Person) bool { return emptyPersonList(&p.Occupations) },
	"organizations":  func(p *people.Person) bool { return emptyPersonList(&p.Organizations) },
	"phoneNumbers":   func(p *people.Person) bool { return emptyPersonList(&p.PhoneNumbers) },
	"relations":      func(p *people.Person) bool { return emptyPersonList(&p.Relations) },
	"sipAddresses":   func(p *people.Person) bool { return emptyPersonList(&p.SipAddresses) },
	"urls":           func(p *people.Person) bool { return emptyPersonList(&p.Urls) },
	"userDefined":    func(p *people.Person) bool { return emptyPersonList(&p.UserDefined) },
}

func emptyPersonList[T any](list *[]T) bool {
	if *list == nil {
		*list = []T{}
	}
	return len(*list) == 0
}

func forceSendEmptyPersonListFields(p *people.Person, personFields []string) {
	for _, field := range personFields {
		field = strings.TrimSpace(field)
		if empty := contactsUpdateFields[field]; empty == nil || !empty(p) {
			continue
		}
		p.ForceSendFields = appendForceSendField(p.ForceSendFields, contactsPersonFieldToGoField(field))
	}
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if trimmed := strings.TrimSpace(s); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func contactSourceETag(p *people.Person) string {
	if p == nil || p.Metadata == nil {
		return ""
	}
	var fallback string
	for _, source := range p.Metadata.Sources {
		if source == nil {
			continue
		}
		etag := strings.TrimSpace(source.Etag)
		if etag != "" && strings.EqualFold(source.Type, "CONTACT") {
			return etag
		}
		if fallback == "" {
			fallback = etag
		}
	}
	return fallback
}

func openFileOrStdin(ctx context.Context, path string) (io.Reader, func(), error) {
	if strings.TrimSpace(path) == "" {
		return nil, nil, usage("missing --from-file path")
	}
	if path == "-" {
		return stdinReader(ctx), nil, nil
	}
	// #nosec G304 -- user-controlled CLI input; reading arbitrary files is expected here.
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open %s: %w", path, err)
	}
	return f, func() { _ = f.Close() }, nil
}

func parseContactsUpdateJSON(data []byte) (*people.Person, map[string]json.RawMessage, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return nil, nil, usage("empty JSON input")
	}

	// Support wrapped format from `gog contacts get --json`: {"contact": {...}}.
	var present map[string]json.RawMessage
	if err := json.Unmarshal(data, &present); err != nil {
		return nil, nil, fmt.Errorf("parse JSON: %w", err)
	}
	if raw := present[contactsJSONKeyContact]; len(raw) > 0 && raw[0] == '{' {
		data = raw
		present = nil
		if err := json.Unmarshal(data, &present); err != nil {
			return nil, nil, fmt.Errorf("parse JSON object: %w", err)
		}
	}

	var p people.Person
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, nil, fmt.Errorf("parse contact JSON: %w", err)
	}
	return &p, present, nil
}

func contactsUpdateMaskFromKeys(keys map[string]json.RawMessage) ([]string, error) {
	update := make([]string, 0, len(keys))
	unsupported := make([]string, 0)
	for k := range keys {
		if _, ok := contactsUpdateFields[k]; ok {
			update = append(update, k)
			continue
		}
		switch k {
		case contactsJSONKeyResource, contactsJSONKeyETag, contactsJSONKeyMetadata:
			// Allowed (but not part of updatePersonFields).
			continue
		default:
			unsupported = append(unsupported, k)
		}
	}
	if len(unsupported) > 0 {
		sort.Strings(unsupported)
		return nil, usage("JSON contains unsupported keys for contacts update: " + strings.Join(unsupported, ", ") + ". Include only fields you want to change (for example: urls, biographies, addresses, organizations, ...). Tip: start from `gog contacts get ... --json` and delete keys you don't want to update.")
	}
	sort.Strings(update)
	return update, nil
}

func (c *ContactsUpdateCmd) readUpdateJSONInput(ctx context.Context, resourceName string) (*people.Person, []string, error) {
	reader, closeFn, err := openFileOrStdin(ctx, strings.TrimSpace(c.FromFile))
	if err != nil {
		return nil, nil, err
	}
	if closeFn != nil {
		defer closeFn()
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, nil, fmt.Errorf("read JSON: %w", err)
	}

	inputPerson, presentKeys, err := parseContactsUpdateJSON(data)
	if err != nil {
		return nil, nil, err
	}

	updateFields, err := contactsUpdateMaskFromKeys(presentKeys)
	if err != nil {
		return nil, nil, err
	}
	if len(updateFields) == 0 {
		return nil, nil, usage("no updatable fields found in JSON (needs one of updatePersonFields fields like urls, biographies, ...)")
	}

	if name := strings.TrimSpace(inputPerson.ResourceName); name != "" && name != resourceName {
		return nil, nil, usage("resourceName in JSON does not match CLI argument")
	}

	return inputPerson, updateFields, nil
}

func (c *ContactsUpdateCmd) updateFromJSON(ctx context.Context, svc *people.Service, resourceName string, u *ui.UI) error {
	inputPerson, updateFields, err := c.readUpdateJSONInput(ctx, resourceName)
	if err != nil {
		return err
	}

	// Fetch current metadata/etag (required by updateContact).
	cur, err := svc.People.Get(resourceName).PersonFields("metadata").Do()
	if err != nil {
		return err
	}
	curETag := firstNonEmpty(contactSourceETag(cur), cur.Etag)
	inputETag := firstNonEmpty(contactSourceETag(inputPerson), inputPerson.Etag)
	if inputETag == "" {
		u.Err().Println("warning: JSON input is missing an etag; consider starting from `gog contacts get ... --json`")
	} else if !c.IgnoreETag && curETag != "" && inputETag != curETag {
		return usage("etag mismatch (contact changed). Re-run `gog contacts get ... --json`, re-apply edits, retry (or pass --ignore-etag).")
	}

	// Enforce resourceName and required metadata.
	inputPerson.ResourceName = resourceName
	inputPerson.Metadata = cur.Metadata
	if curETag != "" {
		inputPerson.Etag = curETag
	}

	return updateContact(ctx, svc, resourceName, inputPerson, updateFields, u)
}

func updateContact(ctx context.Context, svc *people.Service, resourceName string, inputPerson *people.Person, updateFields []string, u *ui.UI) error {
	forceSendEmptyPersonListFields(inputPerson, updateFields)

	updated, err := svc.People.UpdateContact(resourceName, inputPerson).
		UpdatePersonFields(strings.Join(updateFields, ",")).
		Do()
	if err != nil {
		return err
	}
	if outfmt.IsJSON(ctx) {
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), map[string]any{"contact": updated})
	}
	u.Out().Linef("resource\t%s", updated.ResourceName)
	return nil
}
