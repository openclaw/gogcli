package cmd

import (
	"fmt"
	"net/mail"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"

	"github.com/openclaw/gogcli/internal/config"
)

func mcpNamedActions() []mcpToolSpec {
	return []mcpToolSpec{
		mcpCalendarAction("calendar_create_event", "create", "Create an event. With send_updates none, external guests may not receive or sync the invitation.", ""),
		mcpCalendarAction("calendar_update_event", "update", "Edit an event by ID. A series ID edits the whole series.", ""),
		mcpCalendarAction("calendar_move_event", "move", "Move an event and change its organizer calendar.", ""),
		mcpCalendarAction("calendar_cancel_event", "delete", "Cancel an event. A series ID cancels the whole series.", mcpCapabilityCalendarDelete),
		mcpCalendarAction("calendar_respond", "respond", "RSVP on your primary calendar. The organizer may be notified even with send_updates none.", mcpCapabilityCalendarNotify),
		mcpGmailAction("gmail_rename_label", "labels", "rename", "Rename a user label.", "", "label", "new_name"),
		mcpGmailAction("gmail_delete_label", "labels", "delete", "Permanently delete a user label.", mcpCapabilityGmailSettingsDelete, "label"),
		mcpGmailAction("gmail_delete_filter", "filters", "delete", "Delete a filter by ID.", mcpCapabilityGmailSettingsDelete, "filter_id"),
		mcpGmailCreateFilterTool(),
		mcpGmailListFiltersTool(),
	}
}

func mcpNotificationDenied(tool mcpToolSpec, mode string) bool {
	exists, anyValue := bakedSafetyDeniedValueRule(tool.CommandPath, "send-updates")
	return exists && deniedFlagMatches(tool.CommandPath, "send-updates", []string{mode}, anyValue)
}

func (c McpCmd) configureAction(tool mcpToolSpec, policy config.MCPPolicy, saved bool, flags *RootFlags) mcpToolSpec {
	if tool.Service == "calendar" {
		modes := []string{"none"}
		if c.canNotify(policy, saved) {
			for _, mode := range []string{"all", "externalOnly"} {
				if !mcpNotificationDenied(tool, mode) {
					modes = append(modes, mode)
				}
			}
			tool.CanNotify = true
			if len(modes) > 1 {
				tool.Description += " Guest notifications default to none."
			} else {
				tool.Description += " Guest notification modes are restricted by the safety profile."
			}
			if tool.Name == "calendar_create_event" || tool.Name == "calendar_update_event" {
				tool.Options = append(tool.Options, mcp.WithArray("attendees", mcp.WithStringItems(), mcp.MaxItems(100), mcp.Description("Guest email addresses. Replaces the guest list on update. Send [] to clear it.")))
			}
		} else {
			tool.Description += " Guest notifications are disabled."
		}
		tool.Options = append(tool.Options, mcp.WithString("send_updates", mcp.Enum(modes...), mcp.DefaultString("none")))
	}
	if flags != nil && flags.DryRun && tool.Risk == mcpRiskWrite {
		tool.Description += " Dry run only. No changes will be made."
	}
	if bakedSafetyEnabled() {
		tool.Options = append(tool.Options, mcpRestrictActionSchema(tool.Name, tool.CommandPath))
	}
	return tool
}

var mcpCalendarEventStringFlags = [][2]string{{"summary", "--summary"}, {"start", "--from"}, {"end", "--to"}, {"description", "--description"}, {"location", "--location"}, {"visibility", "--visibility"}, {"transparency", "--transparency"}, {"color", "--event-color"}}

func mcpCalendarAction(name, verb, description string, capability mcpToolCapability) mcpToolSpec {
	tool := mcpToolSpec{Name: name, Service: "calendar", Risk: mcpRiskWrite, Bounded: true, NamedAction: true, Capability: capability, CommandPath: []string{"calendar", verb}, Description: description}
	positions := []string{"calendar_id"}
	calendarOptions := []mcp.PropertyOption{mcp.DefaultString("primary")}
	if verb == "respond" {
		calendarOptions = append(calendarOptions, mcp.Enum("primary"))
	}
	tool.Options = []mcp.ToolOption{mcp.WithString("calendar_id", calendarOptions...)}
	if verb != "create" {
		positions = append(positions, "event_id")
		tool.Options = append(tool.Options, mcp.WithString("event_id", mcp.Required()))
	}
	switch verb {
	case "create", "update":
		for _, field := range mcpCalendarEventStringFlags {
			var opts []mcp.PropertyOption
			if verb == "create" && (field[0] == "summary" || field[0] == "start" || field[0] == "end") {
				opts = append(opts, mcp.Required())
			}
			if field[0] == "color" {
				opts = append(opts, mcp.Enum("1", "2", "3", "4", "5", "6", "7", "8", "9", "10", "11"))
			}
			tool.Options = append(tool.Options, mcp.WithString(field[0], opts...))
		}
		tool.Options = append(tool.Options, mcpActionBoolean("all_day", mcp.Description("Supply both start and end. Use dates for all-day events and RFC3339 timestamps for timed events.")), mcpActionBoolean("no_reminders", mcp.Description("True disables reminders. False uses calendar defaults. Omit on update to preserve reminders.")))
	case "move":
		positions = append(positions, "destination_calendar_id")
		tool.Options = append(tool.Options, mcp.WithString("destination_calendar_id", mcp.Required()))
	case "respond":
		tool.Options = append(tool.Options, mcp.WithString("status", mcp.Required(), mcp.Enum("accepted", "declined", "tentative", "needsAction")), mcp.WithString("comment", mcp.MinLength(1)))
	}
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) {
		mode, err := mcpCalendarNotificationMode(req)
		if err != nil {
			return nil, err
		}
		args := []string{"calendar", verb, "--send-updates=" + mode}
		switch verb {
		case "create", "update":
			args, err = mcpEventArguments(req, args, verb)
		case "respond":
			if id, e := mcpLiteralString(req, "calendar_id", "primary", true, 4096); e != nil || id != "primary" {
				return nil, fmt.Errorf("RSVP requires the primary calendar")
			}
			args, err = mcpOptionalStrings(req, args, [][2]string{{"status", "--status"}, {"comment", "--comment"}})
		}
		if err != nil {
			return nil, err
		}
		return mcpActionPositionals(req, args, positions)
	}
	return tool
}

func mcpEventArguments(req mcp.CallToolRequest, args []string, verb string) ([]string, error) {
	before := len(args)
	for _, field := range mcpCalendarEventStringFlags {
		key := field[0]
		if _, ok := req.GetArguments()[key]; !ok {
			continue
		}
		clearable := verb == "update" && (key == "summary" || key == "location" || key == "description")
		value, err := mcpLiteralString(req, key, "", !clearable, 4096)
		if err != nil {
			return nil, err
		}
		args = append(args, field[1]+"="+value)
	}
	allDay, dayPresent, err := mcpEffectiveBool(req, "all_day")
	if err != nil {
		return nil, err
	}
	layout := time.RFC3339Nano
	if allDay {
		layout = time.DateOnly
	}
	var start time.Time
	for _, key := range []string{"start", "end"} {
		raw, present := req.GetArguments()[key].(string)
		if !present && verb == "update" && !dayPresent {
			continue
		}
		instant, parseErr := time.Parse(layout, raw)
		if parseErr != nil || (key == "end" && !start.IsZero() && !instant.After(start)) {
			return nil, fmt.Errorf("invalid event time")
		}
		start = instant
	}
	if dayPresent && !allDay && verb == "update" {
		args = append(args, "--all-day=false")
	}
	args, err = mcpActionBooleans(req, args, "all_day", "no_reminders")
	if err != nil {
		return nil, err
	}
	if disabled, present := req.GetArguments()["no_reminders"].(bool); verb == "update" && present && !disabled {
		args = append(args, "--reminder=")
	}
	if _, ok := req.GetArguments()["attendees"]; ok {
		guests, e := mcpLiteralStrings(req, "attendees", 100)
		if e != nil {
			return nil, fmt.Errorf("missing guests")
		}
		for _, guest := range guests {
			addr, e := mail.ParseAddress(guest)
			if e != nil || addr.Address != guest || strings.ContainsAny(guest, ",;") {
				return nil, fmt.Errorf("invalid guest")
			}
		}
		args = append(args, "--attendees="+strings.Join(guests, ","))
	}
	if len(args) == before {
		return nil, fmt.Errorf("no fields to change")
	}
	return args, nil
}

func mcpActionBoolean(key string, opts ...mcp.PropertyOption) mcp.ToolOption {
	if value, locked := bakedSafetyLockedFlag(strings.ReplaceAll(key, "_", "-")); locked {
		enabled := value == boolTrue
		opts = append(opts, mcp.DefaultBool(enabled), func(property map[string]any) { property["enum"] = []bool{enabled} })
	}
	return mcp.WithBoolean(key, opts...)
}

func mcpEffectiveBool(req mcp.CallToolRequest, key string) (bool, bool, error) {
	raw, present := req.GetArguments()[key]
	enabled, valid := raw.(bool)
	if present && !valid {
		return false, false, fmt.Errorf("invalid %s", key)
	}
	if value, locked := bakedSafetyLockedFlag(strings.ReplaceAll(key, "_", "-")); locked {
		if present && enabled != (value == boolTrue) {
			return false, false, fmt.Errorf("%s conflicts with a profile lock", key)
		}
		return value == boolTrue, true, nil
	}
	return enabled, present, nil
}

func mcpActionBooleans(req mcp.CallToolRequest, args []string, keys ...string) ([]string, error) {
	for _, key := range keys {
		enabled, _, err := mcpEffectiveBool(req, key)
		if err != nil {
			return nil, err
		}
		if enabled {
			args = append(args, "--"+strings.ReplaceAll(key, "_", "-"))
		}
	}
	return args, nil
}

func mcpActionPositionals(req mcp.CallToolRequest, args, keys []string) ([]string, error) {
	args = append(args, "--")
	for _, key := range keys {
		fallback := ""
		if key == "calendar_id" {
			fallback = "primary"
		}
		value, err := mcpLiteralString(req, key, fallback, true, 4096)
		if err != nil {
			return nil, err
		}
		args = append(args, value)
	}
	return args, nil
}

func mcpCalendarNotificationMode(req mcp.CallToolRequest) (string, error) {
	mode, err := mcpLiteralString(req, "send_updates", "none", true, 64)
	if err != nil {
		return "", err
	}
	if mode != "none" && mode != "all" && mode != "externalOnly" {
		return "", fmt.Errorf("invalid send_updates")
	}
	return mode, nil
}
