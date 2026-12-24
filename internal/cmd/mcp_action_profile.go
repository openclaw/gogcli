package cmd

import (
	"strings"

	"github.com/mark3labs/mcp-go/mcp"
)

// Keep discovery and argument admission consistent. The child still enforces
// the native policy against the complete set of parsed and defaulted flags.
func mcpRestrictActionSchema(name string, path []string) mcp.ToolOption {
	return func(tool *mcp.Tool) {
		props := tool.InputSchema.Properties
		for key, raw := range props {
			flag := mcpActionFlag(key)
			if mcpDeniedActionInput(name, path, flag, "") {
				delete(props, key)
				continue
			}
			schema, _ := raw.(map[string]any)
			if values, ok := schema["enum"].([]string); ok {
				allowed := make([]string, 0, len(values))
				for _, value := range values {
					if !mcpDeniedActionInput(name, path, flag, value) {
						allowed = append(allowed, value)
					}
				}
				if len(allowed) == 0 {
					delete(props, key)
				} else {
					schema["enum"] = allowed
				}
			}
		}
		if name == "calendar_update_event" {
			// Native updates require both times when all-day is explicitly set or locked.
			if _, locked := bakedSafetyLockedFlag("all-day"); locked {
				tool.InputSchema.Required = append(tool.InputSchema.Required, "start", "end")
			}
			// A false input resets defaults via --reminder=, which cannot be
			// combined with a profile-supplied --no-reminders, even when false.
			if value, locked := bakedSafetyLockedFlag("no-reminders"); locked && value != boolTrue {
				delete(props, "no_reminders")
			} else if mcpDeniedActionInput(name, path, "reminder", "") {
				if schema, ok := props["no_reminders"].(map[string]any); ok {
					schema["enum"] = []bool{true}
				}
			}
		}
	}
}

func mcpActionFlag(key string) string {
	switch key {
	case "start":
		return "from"
	case "end":
		return "to"
	case "color":
		return "event-color"
	case "add_labels":
		return "add-label"
	default:
		return strings.ReplaceAll(key, "_", "-")
	}
}

func mcpDeniedActionInput(name string, path []string, flag, value string) bool {
	denied := func(command []string) bool {
		exists, anyValue := bakedSafetyDeniedValueRule(command, flag)
		return exists && (anyValue || value != "" && deniedFlagMatches(command, flag, []string{value}, false))
	}
	return denied(path) || name == "gmail_create_filter" && denied([]string{"gmail", "filters", "create"})
}

func mcpRequiredInputsAvailable(tool mcpToolSpec) bool {
	if !bakedSafetyEnabled() {
		return true
	}
	schema := newMCPTool(tool).InputSchema
	for _, key := range schema.Required {
		if _, ok := schema.Properties[key]; !ok {
			return false
		}
	}
	return true
}
