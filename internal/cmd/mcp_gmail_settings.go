package cmd

import (
	"fmt"
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

func mcpGmailAction(name, group, verb, description string, capability mcpToolCapability, keys ...string) mcpToolSpec {
	path := []string{"gmail", group, verb}
	if group == "filters" {
		path = []string{"gmail", "settings", group, verb}
	}
	tool := mcpToolSpec{Name: name, Service: "gmail", Risk: mcpRiskWrite, Bounded: true, NamedAction: true, CommandPath: path, Description: description, Capability: capability}
	for _, key := range keys {
		tool.Options = append(tool.Options, mcp.WithString(key, mcp.Required()))
	}
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) { return mcpActionPositionals(req, path, keys) }
	return tool
}

func mcpGmailCreateFilterTool() mcpToolSpec {
	tool := mcpGmailAction("gmail_create_filter", "filters", "create", "Apply labels, archive, star or mark future matching messages read. No forwarding or trash.", "")
	criteria := [][2]string{{"from", "--from"}, {"to", "--to"}, {"subject", "--subject"}, {"query", "--query"}}
	for _, field := range criteria {
		tool.Options = append(tool.Options, mcp.WithString(field[0]))
	}
	for _, key := range []string{"has_attachment", "archive", "mark_read", "star", "important"} {
		tool.Options = append(tool.Options, mcpActionBoolean(key))
	}
	tool.Options = append(tool.Options, mcp.WithArray("add_labels", mcp.WithStringItems(), mcp.MaxItems(1), mcp.Description("One user label ID or name without commas.")))
	tool.BuildArgs = func(req mcp.CallToolRequest) ([]string, error) {
		args, err := mcpOptionalStrings(req, tool.CommandPath, criteria)
		if err != nil {
			return nil, err
		}
		args, err = mcpActionBooleans(req, args, "has_attachment")
		if err != nil || len(args) == len(tool.CommandPath) {
			return nil, fmt.Errorf("filter requires a criterion")
		}
		before := len(args)
		args, err = mcpActionBooleans(req, args, "archive", "mark_read", "star", "important")
		if err != nil {
			return nil, err
		}
		labels, err := mcpLiteralStrings(req, "add_labels", 1)
		if err != nil {
			return nil, err
		}
		for _, label := range labels {
			if strings.Contains(label, ",") || strings.EqualFold(strings.TrimSpace(label), "TRASH") {
				return nil, fmt.Errorf("invalid label")
			}
		}
		if len(labels) > 0 {
			args = append(args, "--add-label="+strings.Join(labels, ","))
		}
		if before == len(args) {
			return nil, fmt.Errorf("filter requires an action")
		}
		return args, nil
	}
	return tool
}

func mcpGmailListFiltersTool() mcpToolSpec {
	tool := mcpGmailAction("gmail_list_filters", "filters", "list", "Read Gmail filter criteria, actions and IDs. Requires explicit settings access.", "")
	tool.Risk = mcpRiskRead
	tool.BuildArgs = func(_ mcp.CallToolRequest) ([]string, error) { return tool.CommandPath, nil }
	return tool
}
