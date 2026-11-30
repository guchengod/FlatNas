package mcp

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

var groupWritableFields = []string{
	"icon", "isPublic", "titleColor", "preset", "cardLayout", "iconShape",
	"cardBgColor", "cardTitleColor", "cardTitleSize", "showCardBackground",
	"backgroundImage", "backgroundBlur", "backgroundMask", "autoHideTitle",
	"gridGap", "cardSize", "gap", "minWidth", "height", "iconSize",
}

func groupPatchProperties() map[string]interface{} {
	return map[string]interface{}{
		"title":              prop("string", "Group title."),
		"icon":               prop("string", "Optional group icon."),
		"isPublic":           prop("boolean", "Whether guests may see it."),
		"titleColor":         prop("string", "Optional title color."),
		"preset":             prop("boolean", "Whether this is a preset group."),
		"cardLayout":         prop("string", "Card layout."),
		"iconShape":          prop("string", "Icon shape."),
		"cardBgColor":        prop("string", "Card background color."),
		"cardTitleColor":     prop("string", "Card title color."),
		"cardTitleSize":      prop("integer", "Card title size."),
		"showCardBackground": prop("boolean", "Show card background."),
		"backgroundImage":    prop("string", "Group background image."),
		"backgroundBlur":     prop("integer", "Background blur."),
		"backgroundMask":     prop("number", "Background mask."),
		"autoHideTitle":      prop("boolean", "Auto-hide the group title."),
		"gridGap":            prop("integer", "Grid gap."),
		"cardSize":           prop("integer", "Card size."),
		"gap":                prop("integer", "Group gap."),
		"minWidth":           prop("integer", "Minimum width."),
		"height":             prop("integer", "Height."),
		"iconSize":           prop("integer", "Icon size."),
	}
}

func (s *Server) handleAddGroup(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	title := argString(args, "title")
	if title == "" || len(title) > 120 {
		return nil, badRequest("title must be between 1 and 120 characters")
	}
	group := map[string]interface{}{
		"id":    uuid.NewString(),
		"title": title,
		"items": []interface{}{},
	}
	copyFields(group, args, groupWritableFields)
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		groups, _ := groupsOf(data)
		data["groups"] = append(groups, group)
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"groupId": stringOf(group["id"]), "group": group, "version": version}, nil
}

func (s *Server) handleUpdateGroup(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	groupID := argString(args, "groupId")
	if groupID == "" {
		return nil, badRequest("groupId is required")
	}
	patch, patchErr := mapArg(args, "patch")
	if patchErr != nil {
		return nil, patchErr
	}
	if title, ok := patch["title"]; ok {
		text := strings.TrimSpace(stringOf(title))
		if text == "" || len(text) > 120 {
			return nil, badRequest("title must be between 1 and 120 characters")
		}
		patch["title"] = text
	}
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		group, _, err := findGroup(data, groupID)
		if err != nil {
			return err
		}
		copyFields(group, patch, append([]string{"title"}, groupWritableFields...))
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	group, _, findErr := findGroup(snap.Data, groupID)
	if findErr != nil {
		return nil, toolErrorFor(findErr)
	}
	return map[string]interface{}{"group": group, "version": version}, nil
}

func (s *Server) handleDeleteGroup(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	if !argBool(args, "confirm", false) {
		return nil, badRequest("confirm must be true")
	}
	groupID := argString(args, "groupId")
	if groupID == "" {
		return nil, badRequest("groupId is required")
	}
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		_, index, err := findGroup(data, groupID)
		if err != nil {
			return err
		}
		groups, _ := groupsOf(data)
		if index < 0 || index >= len(groups) {
			return errNotFound
		}
		data["groups"] = append(groups[:index], groups[index+1:]...)
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"deleted": true, "version": version}, nil
}
