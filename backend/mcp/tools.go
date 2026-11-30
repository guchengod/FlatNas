package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"flatnasgo-backend/models"

	"github.com/gin-gonic/gin"
)

type toolError struct {
	Code    string      `json:"code"`
	Message string      `json:"message"`
	Details interface{} `json:"details,omitempty"`
}

func (e *toolError) Error() string { return e.Message }

func badRequest(message string) *toolError {
	return &toolError{Code: "invalid_params", Message: message}
}

type toolHandler func(c *gin.Context, args map[string]interface{}) (interface{}, *toolError)

type toolSpec struct {
	Name        string
	Description string
	InputSchema map[string]interface{}
	Scope       string
	ReadOnly    bool
	Destructive bool
	OpenWorld   bool
	Handler     toolHandler
}

type Server struct {
	tools []toolSpec
}

func NewServer() *Server {
	server := &Server{}
	server.registerTools()
	return server
}

func (s *Server) registerTools() {
	s.tools = []toolSpec{
		{
			Name:        "flatnas_status",
			Description: "Return FlatNAS MCP status, data version, and group/project/card counts.",
			InputSchema: objectSchema(map[string]interface{}{}),
			Scope:       "read",
			ReadOnly:    true,
			Handler:     s.handleStatus,
		},
		{
			Name:        "flatnas_list_groups",
			Description: "List navigation groups.",
			InputSchema: objectSchema(map[string]interface{}{
				"query": prop("string", "Optional case-insensitive title filter."),
			}),
			Scope:    "read",
			ReadOnly: true,
			Handler:  s.handleListGroups,
		},
		{
			Name:        "flatnas_add_group",
			Description: "Create a navigation group.",
			InputSchema: objectSchema(groupPatchProperties(), "title"),
			Scope:       "write",
			Handler:     s.handleAddGroup,
		},
		{
			Name:        "flatnas_update_group",
			Description: "Patch a navigation group; fields not supplied are unchanged.",
			InputSchema: objectSchema(map[string]interface{}{
				"groupId":         prop("string", "Group id."),
				"patch":           objectSchema(groupPatchProperties()),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "groupId", "patch"),
			Scope:   "write",
			Handler: s.handleUpdateGroup,
		},
		{
			Name:        "flatnas_delete_group",
			Description: "Delete a navigation group. Requires confirm=true and destructive permission.",
			InputSchema: objectSchema(map[string]interface{}{
				"groupId":         prop("string", "Group id."),
				"confirm":         prop("boolean", "Must be true."),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "groupId", "confirm"),
			Scope:       "destructive",
			Destructive: true,
			Handler:     s.handleDeleteGroup,
		},
		{
			Name:        "flatnas_list_projects",
			Description: "List navigation projects, optionally filtered by group or text.",
			InputSchema: objectSchema(map[string]interface{}{
				"groupId": prop("string", "Optional group id."),
				"query":   prop("string", "Optional title/url filter."),
				"limit":   prop("integer", "Maximum results (1-100)."),
			}),
			Scope:    "read",
			ReadOnly: true,
			Handler:  s.handleListProjects,
		},
		{
			Name:        "flatnas_get_project",
			Description: "Return one project with all fields.",
			InputSchema: objectSchema(map[string]interface{}{
				"projectId": prop("string", "Project id."),
			}, "projectId"),
			Scope:    "read",
			ReadOnly: true,
			Handler:  s.handleGetProject,
		},
		{
			Name:        "flatnas_list_cards",
			Description: "List dashboard widget cards.",
			InputSchema: objectSchema(map[string]interface{}{
				"type":  prop("string", "Optional widget type."),
				"query": prop("string", "Optional title filter."),
				"limit": prop("integer", "Maximum results (1-100)."),
			}),
			Scope:    "read",
			ReadOnly: true,
			Handler:  s.handleListCards,
		},
		{
			Name:        "flatnas_get_card",
			Description: "Return one dashboard card configuration.",
			InputSchema: objectSchema(map[string]interface{}{
				"cardId": prop("string", "Card id."),
			}, "cardId"),
			Scope:    "read",
			ReadOnly: true,
			Handler:  s.handleGetCard,
		},
		{
			Name:        "flatnas_add_project",
			Description: "Create a navigation project in a group. Icons are not generated automatically.",
			InputSchema: objectSchema(map[string]interface{}{
				"groupId":         prop("string", "Optional group id; defaults to the first group."),
				"title":           prop("string", "Project title."),
				"url":             prop("string", "HTTP or HTTPS URL."),
				"lanUrl":          prop("string", "Optional LAN URL."),
				"icon":            prop("string", "Optional icon URL, /icon-cache path, or data URL."),
				"isPublic":        prop("boolean", "Whether guests may see it."),
				"description1":    prop("string", "Optional first description line."),
				"description2":    prop("string", "Optional second description line."),
				"description3":    prop("string", "Optional third description line."),
				"color":           prop("string", "Optional card color class."),
				"titleColor":      prop("string", "Optional title color."),
				"iconSize":        prop("integer", "Optional icon size."),
				"backupUrls":      prop("array", "Optional backup URLs."),
				"backupLanUrls":   prop("array", "Optional backup LAN URLs."),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "title", "url"),
			Scope:    "write",
			ReadOnly: false,
			Handler:  s.handleAddProject,
		},
		{
			Name:        "flatnas_update_project",
			Description: "Patch fields of an existing project; fields not supplied are unchanged.",
			InputSchema: objectSchema(map[string]interface{}{
				"projectId":       prop("string", "Project id."),
				"patch":           objectSchema(projectPatchProperties()),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "projectId", "patch"),
			Scope:    "write",
			ReadOnly: false,
			Handler:  s.handleUpdateProject,
		},
		{
			Name:        "flatnas_delete_project",
			Description: "Delete a project. Requires confirm=true and destructive permission.",
			InputSchema: objectSchema(map[string]interface{}{
				"projectId":       prop("string", "Project id."),
				"confirm":         prop("boolean", "Must be true."),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "projectId", "confirm"),
			Scope:       "destructive",
			Destructive: true,
			Handler:     s.handleDeleteProject,
		},
		{
			Name:        "flatnas_add_card",
			Description: "Create a dashboard widget card.",
			InputSchema: objectSchema(map[string]interface{}{
				"type":     prop("string", "Widget type."),
				"data":     prop("object", "Optional widget data."),
				"enable":   prop("boolean", "Whether the card is enabled."),
				"isPublic": prop("boolean", "Whether guests may see it."),
				"x":        prop("number", "Optional grid x."),
				"y":        prop("number", "Optional grid y."),
				"w":        prop("number", "Optional grid width."),
				"h":        prop("number", "Optional grid height."),
			}, "type"),
			Scope:    "write",
			ReadOnly: false,
			Handler:  s.handleAddCard,
		},
		{
			Name:        "flatnas_update_card",
			Description: "Patch a dashboard card configuration.",
			InputSchema: objectSchema(map[string]interface{}{
				"cardId":          prop("string", "Card id."),
				"patch":           objectSchema(cardPatchProperties()),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "cardId", "patch"),
			Scope:    "write",
			ReadOnly: false,
			Handler:  s.handleUpdateCard,
		},
		{
			Name:        "flatnas_delete_card",
			Description: "Delete a dashboard card. Requires confirm=true and destructive permission.",
			InputSchema: objectSchema(map[string]interface{}{
				"cardId":          prop("string", "Card id."),
				"confirm":         prop("boolean", "Must be true."),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "cardId", "confirm"),
			Scope:       "destructive",
			Destructive: true,
			Handler:     s.handleDeleteCard,
		},
		{
			Name:        "flatnas_suggest_icons",
			Description: "Suggest icons from the configured icon library and favicon services. Does not write data.",
			InputSchema: objectSchema(map[string]interface{}{
				"projectId":      prop("string", "Optional project id; title/url are read from it."),
				"title":          prop("string", "Project title."),
				"url":            prop("string", "Project URL."),
				"lanUrl":         prop("string", "Optional LAN URL."),
				"limit":          prop("integer", "Maximum candidates (1-10)."),
				"includeFavicon": prop("boolean", "Include favicon service candidates."),
			}),
			Scope:     "icons",
			ReadOnly:  true,
			OpenWorld: true,
			Handler:   s.handleSuggestIcons,
		},
		{
			Name:        "flatnas_set_project_icon",
			Description: "Set a project icon, optionally caching it under /icon-cache first.",
			InputSchema: objectSchema(map[string]interface{}{
				"projectId":       prop("string", "Project id."),
				"iconSource":      prop("string", "HTTP(S) URL, data URL, or /icon-cache path."),
				"cacheLocal":      prop("boolean", "Cache remote/data icons locally (default true)."),
				"expectedVersion": prop("integer", "Optional optimistic-lock version."),
			}, "projectId", "iconSource"),
			Scope:    "write",
			ReadOnly: false,
			Handler:  s.handleSetProjectIcon,
		},
		{
			Name:        "flatnas_fill_project_icons",
			Description: "Find icons for projects missing one. Defaults to dryRun=true and never writes unless dryRun=false.",
			InputSchema: objectSchema(map[string]interface{}{
				"groupId":    prop("string", "Optional group id."),
				"scope":      prop("string", "missing or all."),
				"dryRun":     prop("boolean", "Report only; defaults to true."),
				"minScore":   prop("number", "Minimum candidate score (0-1)."),
				"limit":      prop("integer", "Maximum projects to scan (1-100)."),
				"cacheLocal": prop("boolean", "Cache selected icons locally."),
			}),
			Scope:     "write",
			ReadOnly:  false,
			OpenWorld: true,
			Handler:   s.handleFillProjectIcons,
		},
	}
}

func (s *Server) visibleTools(c *gin.Context) []toolSpec {
	cfg := contextConfig(c)
	result := make([]toolSpec, 0, len(s.tools))
	for _, tool := range s.tools {
		if cfg.ReadOnly && !tool.ReadOnly {
			continue
		}
		if tool.Destructive && !cfg.AllowDestructive {
			continue
		}
		if tool.Scope != "" && !hasScope(c, tool.Scope) {
			continue
		}
		result = append(result, tool)
	}
	return result
}

func (s *Server) findTool(name string) (toolSpec, bool) {
	for _, tool := range s.tools {
		if tool.Name == name {
			return tool, true
		}
	}
	return toolSpec{}, false
}

func (s *Server) executeTool(c *gin.Context, tool toolSpec, args map[string]interface{}) (interface{}, *toolError) {
	cfg := contextConfig(c)
	if cfg.ReadOnly && !tool.ReadOnly {
		return nil, &toolError{Code: "mcp_readonly", Message: "MCP is read-only"}
	}
	if tool.Destructive && !cfg.AllowDestructive {
		return nil, &toolError{Code: "destructive_disabled", Message: "Destructive tools are disabled"}
	}
	if tool.Scope != "" && !hasScope(c, tool.Scope) {
		return nil, &toolError{Code: "scope_denied", Message: "Token scope does not allow this tool"}
	}
	if tool.OpenWorld && !allowRate("icons:"+contextUsername(c), cfg.IconLookupsPerMinute) {
		return nil, &toolError{Code: "rate_limited", Message: "Icon lookup rate limit reached"}
	}

	var result interface{}
	var toolErr *toolError
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				toolErr = &toolError{Code: "internal_error", Message: fmt.Sprintf("tool panic: %v", recovered)}
			}
		}()
		result, toolErr = tool.Handler(c, args)
	}()
	return result, toolErr
}

func (s *Server) callWithContext(c *gin.Context, tool toolSpec, args map[string]interface{}) (interface{}, *toolError) {
	_ = context.Background()
	return s.executeTool(c, tool, args)
}

func objectSchema(properties map[string]interface{}, required ...string) map[string]interface{} {
	schema := map[string]interface{}{
		"type":                 "object",
		"additionalProperties": false,
		"properties":           properties,
	}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func prop(kind, description string) map[string]interface{} {
	return map[string]interface{}{"type": kind, "description": description}
}

func projectPatchProperties() map[string]interface{} {
	return map[string]interface{}{
		"title":         prop("string", "Project title."),
		"url":           prop("string", "HTTP or HTTPS URL."),
		"lanUrl":        prop("string", "Optional LAN URL."),
		"icon":          prop("string", "Icon URL, /icon-cache path, or data URL."),
		"isPublic":      prop("boolean", "Whether guests may see it."),
		"description1":  prop("string", "Optional description line."),
		"description2":  prop("string", "Optional description line."),
		"description3":  prop("string", "Optional description line."),
		"color":         prop("string", "Optional color class."),
		"titleColor":    prop("string", "Optional title color."),
		"iconSize":      prop("integer", "Optional icon size."),
		"backupUrls":    prop("array", "Optional backup URLs."),
		"backupLanUrls": prop("array", "Optional backup LAN URLs."),
		"openInNewTab":  prop("boolean", "Open in a new tab."),
	}
}

func cardPatchProperties() map[string]interface{} {
	return map[string]interface{}{
		"enable":       prop("boolean", "Whether the card is enabled."),
		"isPublic":     prop("boolean", "Whether guests may see it."),
		"x":            prop("number", "Grid x."),
		"y":            prop("number", "Grid y."),
		"w":            prop("number", "Grid width."),
		"h":            prop("number", "Grid height."),
		"colSpan":      prop("number", "Column span."),
		"rowSpan":      prop("number", "Row span."),
		"opacity":      prop("number", "Opacity."),
		"textColor":    prop("string", "Text color."),
		"hideOnMobile": prop("boolean", "Hide on mobile."),
		"data":         prop("object", "Widget data."),
	}
}

func argString(args map[string]interface{}, key string) string {
	value, _ := args[key].(string)
	return strings.TrimSpace(value)
}

func argBool(args map[string]interface{}, key string, fallback bool) bool {
	value, ok := args[key].(bool)
	if !ok {
		return fallback
	}
	return value
}

func argInt(args map[string]interface{}, key string, fallback int) int {
	value, ok := args[key]
	if !ok {
		return fallback
	}
	switch v := value.(type) {
	case float64:
		return int(v)
	case int:
		return v
	case json.Number:
		n, _ := v.Int64()
		return int(n)
	default:
		return fallback
	}
}

func argNumber(args map[string]interface{}, key string) (float64, bool) {
	value, ok := args[key]
	if !ok {
		return 0, false
	}
	switch v := value.(type) {
	case float64:
		return v, true
	case int:
		return float64(v), true
	case json.Number:
		n, err := v.Float64()
		return n, err == nil
	default:
		return 0, false
	}
}

func optionalVersion(args map[string]interface{}) *int64 {
	value, ok := args["expectedVersion"]
	if !ok {
		return nil
	}
	switch v := value.(type) {
	case float64:
		n := int64(v)
		return &n
	case int64:
		return &v
	case json.Number:
		n, err := v.Int64()
		if err == nil {
			return &n
		}
	}
	return nil
}

func mapArg(args map[string]interface{}, key string) (map[string]interface{}, *toolError) {
	value, ok := args[key]
	if !ok {
		return nil, badRequest(key + " is required")
	}
	m, ok := mapOf(value)
	if !ok || len(m) == 0 {
		return nil, badRequest(key + " must be a non-empty object")
	}
	return m, nil
}

func toolErrorFor(err error) *toolError {
	switch {
	case errorsIs(err, errNotFound):
		return &toolError{Code: "not_found", Message: "not found"}
	case errorsIs(err, errVersionConflict):
		return &toolError{Code: "version_conflict", Message: "version conflict"}
	default:
		return &toolError{Code: "storage_error", Message: err.Error()}
	}
}

func errorsIs(err, target error) bool {
	return err == target
}

func configForStatus() models.MCPConfig {
	return currentMCPConfig()
}
