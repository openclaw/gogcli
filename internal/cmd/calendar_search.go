package cmd

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"text/tabwriter"
	"time"

	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/outfmt"
	"github.com/openclaw/gogcli/internal/ui"
)

type CalendarSearchCmd struct {
	Query string `arg:"" name:"query" help:"Search query"`
	TimeRangeFlags
	CalendarID string `name:"calendar" help:"Calendar ID" default:"primary"`
	Max        int64  `name:"max" aliases:"limit" help:"Max results" default:"25"`
	Page       string `name:"page" hidden:"" help:"Internal MCP search continuation"`
}

func (c *CalendarSearchCmd) Run(ctx context.Context, flags *RootFlags) error {
	return c.run(ctx, flags, false)
}

func (c *CalendarSearchCmd) run(ctx context.Context, flags *RootFlags, bounded bool) error {
	if c.Page != "" && !bounded {
		return usage("--page requires MCP search")
	}
	u := ui.FromContext(ctx)
	query := strings.TrimSpace(c.Query)
	if query == "" {
		return usage("search query cannot be empty")
	}
	if c.Max <= 0 {
		return usage("max must be > 0")
	}

	_, svc, err := requireCalendarService(ctx, flags)
	if err != nil {
		return err
	}
	store, err := commandConfigStore(ctx)
	if err != nil {
		return err
	}
	calendarID, err := resolveCalendarSelector(ctx, store, svc, c.CalendarID, true)
	if err != nil {
		return err
	}

	page, err := c.searchWindow(ctx, svc, calendarID, query)
	if err != nil {
		return err
	}
	newCall := func() *calendar.EventsListCall {
		return svc.Events.List(calendarID).Q(query).TimeMin(page.From).TimeMax(page.To).SingleEvents(true).OrderBy("startTime")
	}
	var items []*calendar.Event
	var more bool
	var nextPageToken string
	if bounded {
		resp, pageErr := newCall().Context(ctx).MaxResults(page.ProviderMax).PageToken(page.Token).
			Fields("kind,nextPageToken,items(id,summary,start,end,location,status,updated,htmlLink,recurringEventId)").Do()
		if pageErr != nil {
			return pageErr
		}
		if resp == nil || resp.HTTPStatusCode != http.StatusOK || (resp.Items == nil && resp.Kind != "calendar#events") {
			return fmt.Errorf("missing calendar search response")
		}
		items, nextPageToken, err = takeCalendarPage(page, resp.Items, resp.NextPageToken, c.Max, func(e *calendar.Event) string { return e.Id })
		for _, event := range items {
			omitCalendarCustomData(event)
		}
	} else {
		items, more, err = listCalendarEventsUpTo(ctx, newCall, c.Max)
	}
	if err != nil {
		return err
	}
	redactCalendarEventsForOutput(ctx, items)
	if more {
		u.Err().Linef("# More results: raise --max (currently %d) to see more matching events", c.Max)
	}

	if outfmt.IsJSON(ctx) {
		payload := map[string]any{
			"events": wrapEventsWithDays(items),
			"query":  query,
		}
		if bounded {
			payload["nextPageToken"] = nextPageToken
		}
		return outfmt.WriteJSON(ctx, stdoutWriter(ctx), payload)
	}

	if len(items) == 0 {
		u.Err().Println("No events found")
		return nil
	}

	tw := tabwriter.NewWriter(stdoutWriter(ctx), 0, 4, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTART\tEND\tSUMMARY")
	for _, e := range items {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", e.Id, eventStart(e), eventEnd(e), e.Summary)
	}
	_ = tw.Flush()
	return nil
}

func (c *CalendarSearchCmd) searchWindow(ctx context.Context, svc *calendar.Service, calendarID, query string) (calendarReadPage, error) {
	var page calendarReadPage
	params, err := json.Marshal([]any{calendarID, query, c.TimeRangeFlags})
	if err != nil {
		return page, err
	}
	key := fmt.Sprintf("%x", sha256.Sum256(params))
	if c.Page != "" {
		page, err = parseCalendarPage(c.Page, key, 100)
		if err != nil {
			return page, err
		}
		from, e1 := time.Parse(time.RFC3339, page.From)
		to, e2 := time.Parse(time.RFC3339, page.To)
		if e1 != nil || e2 != nil || !from.Before(to) {
			return page, usage("invalid calendar search cursor window")
		}
		return page, nil
	}
	tr, err := ResolveTimeRangeWithDefaults(ctx, svc, c.TimeRangeFlags, TimeRangeDefaults{
		FromOffset: -30 * 24 * time.Hour, ToOffset: 90 * 24 * time.Hour, ToFromOffsetIfInvalid: 90 * 24 * time.Hour,
	})
	if err != nil {
		return page, err
	}
	page.From, page.To = tr.FormatRFC3339()
	page.Request = key
	page.ProviderMax = min(c.Max, 100)
	return page, nil
}
