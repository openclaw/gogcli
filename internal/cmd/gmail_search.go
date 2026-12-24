package cmd

import (
	"context"
	"fmt"
	"strings"

	"google.golang.org/api/gmail/v1"
	"google.golang.org/api/people/v1"

	api "github.com/openclaw/gogcli/internal/googleapi"
	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type GmailSearchCmd struct {
	Newest      bool     `name:"newest" help:"Order by newest matching messages, deduplicate threads across pages (max 10000 threads; opaque cursor)"`
	Compact     bool     `name:"compact" help:"Bound metadata and detail concurrency for one-page agent reads (no --all or --count)"`
	Query       []string `arg:"" name:"query" help:"Search query"`
	FromContact string   `name:"from-contact" help:"Resolve a Google Contact and add from:(email OR email) to the Gmail query"`
	Max         int64    `name:"max" aliases:"limit" help:"Max results" default:"10"`
	Page        string   `name:"page" aliases:"cursor" help:"Page token"`
	PageFile    string   `name:"page-file" help:"Read a --newest cursor from a file (max 512 KiB); exclusive with --page"`
	All         bool     `name:"all" aliases:"all-pages,allpages" help:"Fetch all pages"`
	FailEmpty   bool     `name:"fail-empty" aliases:"non-empty,require-results" help:"Exit with code 3 if no results"`
	Count       bool     `name:"count" help:"Report the whole-query count as totalMatches (exact) or totalMatchesAtLeast (lower bound); free with --all unless --page is set; unavailable with --results-only"`
	IDsOnly     bool     `name:"ids-only" help:"Return only thread IDs from the list call, skipping the label lookup and per-thread fetch (use --max 500 for the largest pages)"`
	Oldest      bool     `name:"oldest" help:"Show first message date instead of last"`
	Timezone    string   `name:"timezone" short:"z" help:"Output timezone (IANA name, e.g. America/New_York, UTC). Default: GOG_TIMEZONE, config, then local"`
	Local       bool     `name:"local" help:"Use local timezone (default behavior, useful to override --timezone)"`
}

func (c *GmailSearchCmd) Run(ctx context.Context, flags *RootFlags) error {
	if c.Compact {
		if c.Newest || c.All || c.Count || c.FromContact != "" || c.Max < 1 || c.Max > 100 {
			return usage("--compact requires a single page with --max 1..100 and no --newest/--count/--from-contact")
		}
		ctx = withGmailCompactSearch(ctx)
		ctx = api.WithResponseByteLimit(ctx, 12<<20)
	}
	u := ui.FromContext(ctx)
	if c.Newest && c.Oldest {
		return usage("--newest cannot be used with --oldest")
	}
	if c.IDsOnly && c.Oldest {
		return usage("--ids-only cannot be used with --oldest")
	}
	if err := validateGmailMaxResults(c.Max); err != nil {
		return err
	}
	page := c.Page
	if c.PageFile != "" {
		if !c.Newest || c.Page != "" {
			return usage("--page-file requires --newest and cannot be used with --page")
		}
		var pageErr error
		page, pageErr = readNewestPageFile(c.PageFile)
		if pageErr != nil {
			return pageErr
		}
	}
	account, err := requireAccount(flags)
	if err != nil {
		return err
	}
	query := strings.TrimSpace(strings.Join(c.Query, " "))
	if strings.TrimSpace(c.FromContact) != "" {
		expanded, expandErr := gmailFromContactQuery(ctx, account, c.FromContact)
		if expandErr != nil {
			return expandErr
		}
		query = strings.TrimSpace(strings.Join([]string{query, expanded}, " "))
	}
	if query == "" {
		return usage("missing query")
	}

	svc, err := gmailService(ctx, account)
	if err != nil {
		return err
	}

	selectedMessages := make(map[string]string)
	fetch := func(pageToken string) ([]*gmail.Thread, string, error) {
		if c.Newest {
			threads, selected, next, fetchErr := newestMatchingThreads(ctx, svc, account, query, pageToken, c.Max)
			for threadID, messageID := range selected {
				selectedMessages[threadID] = messageID
			}
			return threads, next, fetchErr
		}
		opts := newGmailSearchRequestOptions(query, c.Max, pageToken)
		if c.Compact {
			return compactGmailThreadPage(ctx, account, opts)
		}
		call := applyGmailThreadListOptions(svc.Users.Threads.List("me"), opts).Context(ctx)
		resp, callErr := call.Do()
		if callErr != nil {
			return nil, "", callErr
		}
		if resp == nil {
			return nil, "", fmt.Errorf("missing Gmail thread page")
		}
		return resp.Threads, resp.NextPageToken, nil
	}

	threads, nextPageToken, err := loadPagedItems(page, c.All, fetch)
	if err != nil {
		return err
	}

	var matchCount gmailMatchCount
	countReported := false
	if c.Count {
		matchCount, countReported, err = resolveGmailMatchCount(u, flags.ResultsOnly, c.All, page, len(threads), func() (gmailMatchCount, error) {
			return countGmailThreadMatches(ctx, svc, query)
		})
		if err != nil {
			return err
		}
	}

	if len(threads) == 0 {
		if outfmt.IsJSON(ctx) {
			payload := map[string]any{
				"threads":       []threadItem{},
				"nextPageToken": nextPageToken,
			}
			if countReported {
				matchCount.apply(payload)
			}
			return writePagedJSONResult(ctx, payload, 0, c.FailEmpty)
		}
		if countReported {
			printGmailMatchCount(u, 0, matchCount)
		} else {
			u.Err().Println("No results")
		}
		printGmailSearchPageHint(u, nextPageToken, c.Newest)
		return failEmptyExit(c.FailEmpty)
	}

	var items []threadItem
	if c.IDsOnly {
		items = threadIDItems(threads)
	} else {
		items, err = c.fetchDetailsSelected(ctx, svc, threads, selectedMessages)
		if err != nil {
			return err
		}
	}

	if outfmt.IsJSON(ctx) {
		if c.Compact {
			ctx = outfmt.WithUntrustedContentKeys(ctx, "from", "date", "labels")
		}
		payload := map[string]any{
			"threads":       items,
			"nextPageToken": nextPageToken,
		}
		if countReported {
			matchCount.apply(payload)
		}
		return writePagedJSONResult(ctx, payload, len(items), c.FailEmpty)
	}

	if len(items) == 0 {
		u.Err().Println("No results")
		printGmailSearchPageHint(u, nextPageToken, c.Newest)
		return failEmptyExit(c.FailEmpty)
	}

	columns := gmailThreadColumns()
	if c.IDsOnly {
		columns = gmailThreadIDColumns()
	}
	if err := outfmt.WriteTable(ctx, stdoutWriter(ctx), items, columns); err != nil {
		return err
	}
	// stderr, so the table on stdout stays parseable.
	if countReported {
		printGmailMatchCount(u, len(items), matchCount)
	}
	printGmailSearchPageHint(u, nextPageToken, c.Newest)
	return nil
}

func (c *GmailSearchCmd) fetchDetailsSelected(ctx context.Context, svc *gmail.Service, threads []*gmail.Thread, selected map[string]string) ([]threadItem, error) {
	idToName, err := fetchLabelIDToName(svc)
	if err != nil {
		return nil, err
	}
	loc, err := resolveOutputLocation(ctx, c.Timezone, c.Local, stderrWriter(ctx))
	if err != nil {
		return nil, err
	}
	return fetchThreadDetailsSelected(ctx, svc, threads, idToName, c.Oldest, loc, selected)
}

func threadIDItems(threads []*gmail.Thread) []threadItem {
	items := make([]threadItem, 0, len(threads))
	for _, t := range threads {
		if t == nil || t.Id == "" {
			continue
		}
		items = append(items, threadItem{ID: t.Id})
	}
	return items
}

func gmailFromContactQuery(ctx context.Context, account, selector string) (string, error) {
	selector = strings.TrimSpace(selector)
	if selector == "" {
		return "", usage("empty --from-contact")
	}
	svc, err := peopleContactsService(ctx, account)
	if err != nil {
		return "", err
	}
	warmSearchContactsCache(ctx, svc)
	resp, err := svc.People.SearchContacts().
		Query(selector).
		PageSize(10).
		ReadMask("names,emailAddresses").
		Context(ctx).
		Do()
	if err != nil {
		return "", fmt.Errorf("resolve --from-contact: %w", err)
	}

	matches := selectGmailFromContactPeople(selector, resp)
	if len(matches) == 0 {
		listed, listErr := listExactGmailFromContactPeople(ctx, svc, selector)
		if listErr != nil {
			return "", listErr
		}
		matches = listed
	}
	if len(matches) == 0 {
		return "", fmt.Errorf("resolve --from-contact: no contact found for %q", selector)
	}
	if len(matches) > 1 {
		names := make([]string, 0, len(matches))
		for _, p := range matches {
			names = append(names, firstNonEmpty(primaryName(p), primaryEmail(p), p.ResourceName))
		}
		return "", fmt.Errorf("resolve --from-contact: %q matched multiple contacts (%s); use a more specific name or email", selector, strings.Join(names, ", "))
	}
	emails := allContactEmails(matches[0])
	if len(emails) == 0 {
		return "", fmt.Errorf("resolve --from-contact: %q has no email addresses", selector)
	}
	return buildGmailFromEmailsQuery(emails), nil
}

func listExactGmailFromContactPeople(ctx context.Context, svc *people.Service, selector string) ([]*people.Person, error) {
	selectorLower := strings.ToLower(strings.TrimSpace(selector))
	fetch := func(pageToken string) ([]*people.Person, string, error) {
		call := svc.People.Connections.List(peopleMeResource).
			PersonFields("names,emailAddresses").
			PageSize(200).
			Context(ctx)
		if pageToken != "" {
			call = call.PageToken(pageToken)
		}
		resp, err := call.Do()
		if err != nil {
			return nil, "", fmt.Errorf("resolve --from-contact fallback list: %w", err)
		}
		var matches []*people.Person
		for _, p := range resp.Connections {
			if p == nil {
				continue
			}
			if strings.ToLower(primaryName(p)) == selectorLower || contactHasEmail(p, selectorLower) {
				matches = append(matches, p)
			}
		}
		return matches, resp.NextPageToken, nil
	}
	return collectAllPages("", fetch)
}

func selectGmailFromContactPeople(selector string, resp *people.SearchResponse) []*people.Person {
	if resp == nil {
		return nil
	}
	selectorLower := strings.ToLower(strings.TrimSpace(selector))
	exact := make([]*people.Person, 0, len(resp.Results))
	fallback := make([]*people.Person, 0, len(resp.Results))
	for _, result := range resp.Results {
		if result == nil || result.Person == nil {
			continue
		}
		p := result.Person
		fallback = append(fallback, p)
		if strings.ToLower(primaryName(p)) == selectorLower || contactHasEmail(p, selectorLower) {
			exact = append(exact, p)
		}
	}
	if len(exact) > 0 {
		return exact
	}
	if len(fallback) == 1 {
		return fallback
	}
	return fallback
}

func contactHasEmail(p *people.Person, emailLower string) bool {
	for _, email := range p.EmailAddresses {
		if email != nil && strings.ToLower(strings.TrimSpace(email.Value)) == emailLower {
			return true
		}
	}
	return false
}

func allContactEmails(p *people.Person) []string {
	seen := map[string]bool{}
	var emails []string
	for _, email := range p.EmailAddresses {
		if email == nil {
			continue
		}
		value := strings.TrimSpace(email.Value)
		key := strings.ToLower(value)
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		emails = append(emails, value)
	}
	return emails
}

func buildGmailFromEmailsQuery(emails []string) string {
	if len(emails) == 1 {
		return "from:" + emails[0]
	}
	return "from:(" + strings.Join(emails, " OR ") + ")"
}
