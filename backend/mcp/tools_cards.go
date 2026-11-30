package mcp

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (s *Server) handleListCards(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	widgetType := strings.ToLower(argString(args, "type"))
	query := strings.ToLower(argString(args, "query"))
	limit := withinLimit(argInt(args, "limit", int(contextConfig(c).MaxResults)), contextConfig(c).MaxResults)
	widgets, _ := widgetsOf(snap.Data)
	result := make([]map[string]interface{}, 0)
	for _, raw := range widgets {
		widget, ok := mapOf(raw)
		if !ok {
			continue
		}
		if widgetType != "" && strings.ToLower(stringOf(widget["type"])) != widgetType {
			continue
		}
		summary := cardSummary(widget)
		if query != "" && !strings.Contains(strings.ToLower(stringOf(summary["title"])), query) {
			continue
		}
		result = append(result, summary)
		if len(result) >= limit {
			return map[string]interface{}{"cards": result, "version": snap.Version, "hasMore": true}, nil
		}
	}
	return map[string]interface{}{"cards": result, "version": snap.Version, "hasMore": false}, nil
}

func (s *Server) handleGetCard(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	cardID := argString(args, "cardId")
	if cardID == "" {
		return nil, badRequest("cardId is required")
	}
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	widget, _, _, err := findCard(snap.Data, cardID)
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"card": widget, "version": snap.Version}, nil
}

func (s *Server) handleAddCard(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	widgetType := strings.TrimSpace(argString(args, "type"))
	if widgetType == "" || len(widgetType) > 64 {
		return nil, badRequest("type must be between 1 and 64 characters")
	}
	widget := map[string]interface{}{
		"id":       uuid.NewString(),
		"type":     widgetType,
		"enable":   argBool(args, "enable", true),
		"isPublic": argBool(args, "isPublic", false),
	}
	for _, key := range []string{"x", "y", "w", "h", "colSpan", "rowSpan", "opacity"} {
		if value, ok := argNumber(args, key); ok {
			widget[key] = value
		}
	}
	if value, ok := args["data"]; ok {
		widget["data"] = value
	}
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		widgets, ok := widgetsOf(data)
		if !ok {
			widgets = []interface{}{}
		}
		data["widgets"] = append(widgets, widget)
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"cardId": stringOf(widget["id"]), "version": version}, nil
}

func (s *Server) handleUpdateCard(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	cardID := argString(args, "cardId")
	if cardID == "" {
		return nil, badRequest("cardId is required")
	}
	patch, patchErr := mapArg(args, "patch")
	if patchErr != nil {
		return nil, patchErr
	}
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		widget, _, _, err := findCard(data, cardID)
		if err != nil {
			return err
		}
		copyFields(widget, patch, []string{
			"enable", "isPublic", "x", "y", "w", "h", "colSpan", "rowSpan",
			"opacity", "textColor", "hideOnMobile", "data", "layouts",
		})
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	widget, _, _, findErr := findCard(snap.Data, cardID)
	if findErr != nil {
		return nil, toolErrorFor(findErr)
	}
	return map[string]interface{}{"card": widget, "version": version}, nil
}

func (s *Server) handleDeleteCard(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	if !argBool(args, "confirm", false) {
		return nil, badRequest("confirm must be true")
	}
	cardID := argString(args, "cardId")
	if cardID == "" {
		return nil, badRequest("cardId is required")
	}
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		_, index, widgets, err := findCard(data, cardID)
		if err != nil {
			return err
		}
		if index < 0 || index >= len(widgets) {
			return errNotFound
		}
		data["widgets"] = append(widgets[:index], widgets[index+1:]...)
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"deleted": true, "version": version}, nil
}
