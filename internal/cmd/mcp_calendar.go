package cmd

import (
	"context"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/alecthomas/kong"
	"github.com/mark3labs/mcp-go/mcp"
	"google.golang.org/api/calendar/v3"

	"github.com/openclaw/gogcli/internal/app"
	"github.com/openclaw/gogcli/internal/outfmt"
)

func mcpCalendarReadTools() []mcpToolSpec {
	return []mcpToolSpec{mcpCalendarListCalendarsTool(), mcpCalendarGetEventTool(), mcpCalendarSearchEventsTool(), mcpCalendarFreeBusyTool()}
}

func mcpCalendarListCalendarsTool() mcpToolSpec {
	tool := mcpToolSpec{Name: "calendar_list_calendars", Service: "calendar", Risk: mcpRiskRead, Bounded: true, CommandPath: []string{"calendar", "calendars"}, Description: "List one page of visible calendars and its continuation token. Minimum output budget 4096 bytes.", Options: []mcp.ToolOption{mcp.WithInteger("max", mcp.DefaultNumber(100), mcp.Min(1), mcp.Max(250)), mcp.WithString("page")}}
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) {
		if err := mcpCheckKnownArguments(req, tool); err != nil {
			return nil, err
		}
		maximum, err := mcpBoundedInt(req, "max", 100, 1, 250)
		if err != nil {
			return nil, err
		}
		args := []string{"calendar", "calendars", "--max=" + strconv.FormatInt(maximum, 10)}
		page, err := mcpLiteralString(req, "page", "", false, 4096)
		if err != nil {
			return nil, err
		}
		if page != "" {
			args = append(args, "--page="+page)
		}
		return args, nil
	}
	return tool
}

func mcpCalendarGetEventTool() mcpToolSpec {
	tool := mcpToolSpec{Name: "calendar_get_event", Service: "calendar", Risk: mcpRiskRead, Bounded: true, CommandPath: []string{"calendar", "event"}, Description: "Read one event with existing timezone and password redaction. Minimum output budget 4096 bytes.", Options: []mcp.ToolOption{mcp.WithString("calendar_id", mcp.DefaultString("primary")), mcp.WithString("event_id", mcp.Required()), mcp.WithString("timezone")}}
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) {
		if err := mcpCheckKnownArguments(req, tool); err != nil {
			return nil, err
		}
		calendarID, err := mcpLiteralString(req, "calendar_id", "primary", true, 4096)
		if err != nil {
			return nil, err
		}
		eventID, err := mcpLiteralString(req, "event_id", "", true, 4096)
		if err != nil {
			return nil, err
		}
		args := []string{"calendar", "event"}
		zone, err := mcpLiteralString(req, "timezone", "", false, 4096)
		if err != nil {
			return nil, err
		}
		if zone != "" {
			if _, err = displayTimezoneOverride(zone); err != nil {
				return nil, err
			}
			args = append(args, "--timezone="+zone)
		}
		return append(args, "--", calendarID, eventID), nil
	}
	return tool
}

func mcpCalendarSearchEventsTool() mcpToolSpec {
	tool := mcpToolSpec{Name: "calendar_search_events", Service: "calendar", Risk: mcpRiskRead, Bounded: true, CommandPath: []string{"calendar", "search"}, Description: "Search event summaries, default window -30/+90 days. Use calendar_get_event for details. Follow nextPageToken. Lower max to fit a large MCP result. Minimum output budget 4096 bytes.", Options: []mcp.ToolOption{mcp.WithString("query", mcp.Required()), mcp.WithString("calendar_id", mcp.DefaultString("primary")), mcp.WithString("from"), mcp.WithString("to"), mcp.WithInteger("max", mcp.DefaultNumber(25), mcp.Min(1), mcp.Max(100)), mcp.WithString("page")}}
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) {
		if err := mcpCheckKnownArguments(req, tool); err != nil {
			return nil, err
		}
		query, err := mcpQuery(req, "query")
		if err != nil {
			return nil, err
		}
		calendarID, err := mcpLiteralString(req, "calendar_id", "primary", true, 4096)
		if err != nil {
			return nil, err
		}
		maximum, err := mcpBoundedInt(req, "max", 25, 1, 100)
		if err != nil {
			return nil, err
		}
		args := []string{"calendar", "search", "--calendar=" + calendarID, "--max=" + strconv.FormatInt(maximum, 10)}
		page, err := mcpLiteralString(req, "page", "", false, 4096)
		if err != nil {
			return nil, err
		}
		if page != "" {
			args = append(args, "--page="+page)
		}
		args, err = mcpOptionalStrings(req, args, [][2]string{{"from", "--from"}, {"to", "--to"}})
		if err != nil {
			return nil, err
		}
		return append(args, "--", query), nil
	}
	return tool
}

func mcpCalendarFreeBusyTool() mcpToolSpec {
	tool := mcpToolSpec{Name: "calendar_freebusy", Service: "calendar", Risk: mcpRiskRead, Bounded: true, CommandPath: []string{"calendar", "freebusy"}, Description: "Read busy intervals and per-calendar errors for at most 50 literal calendars. No invitations are sent. Minimum output budget 4096 bytes.", Options: []mcp.ToolOption{mcp.WithString("from", mcp.Required()), mcp.WithString("to", mcp.Required()), mcp.WithArray("calendars", mcp.WithStringItems(), mcp.MaxItems(50))}}
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) {
		if err := mcpCheckKnownArguments(req, tool); err != nil {
			return nil, err
		}
		from, err := mcpLiteralString(req, "from", "", true, 4096)
		if err != nil {
			return nil, err
		}
		to, err := mcpLiteralString(req, "to", "", true, 4096)
		if err != nil {
			return nil, err
		}
		if isRFC3339Instant(from) && isRFC3339Instant(to) {
			start, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(from))
			end, _ := time.Parse(time.RFC3339Nano, strings.TrimSpace(to))
			if !end.After(start) {
				return nil, fmt.Errorf("window end must follow start")
			}
		}
		args := []string{"calendar", "freebusy", "--from=" + from, "--to=" + to}
		calendars, err := mcpLiteralStrings(req, "calendars", 50)
		if err != nil {
			return nil, err
		}
		for _, calendarID := range calendars {
			escaped := kong.JoinEscaped([]string{calendarID}, ',')
			if values := kong.SplitEscaped(escaped, ','); len(values) != 1 || values[0] != calendarID {
				return nil, fmt.Errorf("invalid calendar ID")
			}
			args = append(args, "--cal="+escaped)
		}
		return args, nil
	}
	return tool
}

func omitCalendarCustomData(event *calendar.Event) {
	event.ExtendedProperties = nil
	event.Gadget = nil
	event.ConferenceData = nil
}

func withMCPCalendarContent(ctx context.Context) context.Context {
	return outfmt.WithUntrustedContentKeys(ctx, "label", "declineMessage", "summaryOverride", "notes",
		"buildingId", "deskId", "floorId", "floorSectionId", "iCalUID", "recurrence",
		"fileUrl", "iconLink", "url", "uri", "meetingCode", "conferenceId", "address")
}

func (rt *mcpToolRuntime) runCalendarSearch(reqCtx context.Context, args []string, output io.Writer) error {
	ctx, cancel := rt.readContext(reqCtx)
	defer cancel()
	parser, cli, err := newParserWithWriters(baseDescription(), io.Discard, io.Discard)
	if err != nil {
		return err
	}
	kctx, err := parser.Parse(args)
	if err != nil {
		return err
	}
	search, ok := kctx.Selected().Target.Addr().Interface().(*CalendarSearchCmd)
	if !ok {
		return fmt.Errorf("expected calendar search")
	}
	if err = enforceBakedSafetyProfile(kctx); err != nil {
		return err
	}
	if err = enforceBakedFlagPolicy(ctx, kctx); err != nil {
		return err
	}
	if !cli.JSON || !cli.WrapUntrusted || cli.ResultsOnly || cli.Select != "" {
		return fmt.Errorf("calendar search requires complete wrapped JSON")
	}
	runtime, ok := app.FromContext(ctx)
	if !ok {
		return fmt.Errorf("missing server runtime")
	}
	local := *runtime
	local.IO.Out = output
	local.IO.Err = io.Discard
	ctx = app.WithRuntime(ctx, &local)
	ctx = outfmt.WithMode(ctx, outfmt.Mode{JSON: true})
	ctx = outfmt.WithUntrustedWrapper(ctx, outfmt.UntrustedWrapOptions{Enabled: true, Source: "google_api"})
	return search.run(withMCPCalendarContent(ctx), &rt.flags, true)
}
