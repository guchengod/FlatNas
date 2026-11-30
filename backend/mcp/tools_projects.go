package mcp

import (
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

func (s *Server) handleStatus(c *gin.Context, _ map[string]interface{}) (interface{}, *toolError) {
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	groups, _ := groupsOf(snap.Data)
	widgets, _ := widgetsOf(snap.Data)
	projects := 0
	for _, raw := range groups {
		if group, ok := mapOf(raw); ok {
			projects += len(projectItems(group))
		}
	}
	cfg := contextConfig(c)
	return map[string]interface{}{
		"enabled":          cfg.Enabled,
		"authMode":         cfg.AuthMode,
		"readOnly":         cfg.ReadOnly,
		"allowDestructive": cfg.AllowDestructive,
		"version":          snap.Version,
		"counts": map[string]interface{}{
			"groups":   len(groups),
			"projects": projects,
			"cards":    len(widgets),
		},
	}, nil
}

func (s *Server) handleListGroups(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	query := strings.ToLower(argString(args, "query"))
	groups, _ := groupsOf(snap.Data)
	result := make([]map[string]interface{}, 0, len(groups))
	for _, raw := range groups {
		group, ok := mapOf(raw)
		if !ok {
			continue
		}
		title := stringOf(group["title"])
		if query != "" && !strings.Contains(strings.ToLower(title), query) {
			continue
		}
		result = append(result, map[string]interface{}{
			"id":       stringOf(group["id"]),
			"title":    title,
			"count":    len(projectItems(group)),
			"isPublic": boolOf(group["isPublic"]),
		})
	}
	return map[string]interface{}{"groups": result, "version": snap.Version}, nil
}

func (s *Server) handleListProjects(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	groupID := argString(args, "groupId")
	query := strings.ToLower(argString(args, "query"))
	limit := withinLimit(argInt(args, "limit", int(contextConfig(c).MaxResults)), contextConfig(c).MaxResults)
	groups, _ := groupsOf(snap.Data)
	result := make([]map[string]interface{}, 0)
	for _, raw := range groups {
		group, ok := mapOf(raw)
		if !ok {
			continue
		}
		currentGroupID := stringOf(group["id"])
		if groupID != "" && currentGroupID != groupID {
			continue
		}
		for _, rawItem := range projectItems(group) {
			item, ok := mapOf(rawItem)
			if !ok {
				continue
			}
			haystack := strings.ToLower(stringOf(item["title"]) + " " + stringOf(item["url"]))
			if query != "" && !strings.Contains(haystack, query) {
				continue
			}
			result = append(result, projectSummary(currentGroupID, item))
			if len(result) >= limit {
				return map[string]interface{}{"projects": result, "version": snap.Version, "hasMore": true}, nil
			}
		}
	}
	return map[string]interface{}{"projects": result, "version": snap.Version, "hasMore": false}, nil
}

func (s *Server) handleGetProject(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	projectID := argString(args, "projectId")
	if projectID == "" {
		return nil, badRequest("projectId is required")
	}
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	group, item, _, _, err := findProject(snap.Data, projectID)
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{
		"project": item,
		"groupId": stringOf(group["id"]),
		"version": snap.Version,
	}, nil
}

func (s *Server) handleAddProject(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	title := argString(args, "title")
	rawURL := argString(args, "url")
	if title == "" || len(title) > 120 {
		return nil, badRequest("title must be between 1 and 120 characters")
	}
	if err := validateHTTPURL(rawURL); err != nil {
		return nil, badRequest(err.Error())
	}
	if lanURL := argString(args, "lanUrl"); lanURL != "" {
		if err := validateHTTPURL(lanURL); err != nil {
			return nil, badRequest("lanUrl must be a valid http(s) URL")
		}
	}

	item := map[string]interface{}{
		"id":       uuid.NewString(),
		"title":    title,
		"url":      rawURL,
		"icon":     argString(args, "icon"),
		"isPublic": argBool(args, "isPublic", true),
	}
	copyFields(item, args, []string{
		"lanUrl", "description1", "description2", "description3", "color",
		"titleColor", "iconSize", "backupUrls", "backupLanUrls", "openInNewTab",
	})
	groupID := argString(args, "groupId")
	expected := optionalVersion(args)

	version, err := updateData(contextUsername(c), expected, func(data map[string]interface{}) error {
		group, err := ensureGroup(data, groupID)
		if err != nil {
			return err
		}
		items := projectItems(group)
		group["items"] = append(items, item)
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{
		"projectId": stringOf(item["id"]),
		"version":   version,
	}, nil
}

func (s *Server) handleUpdateProject(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	projectID := argString(args, "projectId")
	if projectID == "" {
		return nil, badRequest("projectId is required")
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
	if rawURL, ok := patch["url"]; ok {
		if err := validateHTTPURL(stringOf(rawURL)); err != nil {
			return nil, badRequest("url must be a valid http(s) URL")
		}
	}
	if lanURL, ok := patch["lanUrl"]; ok && strings.TrimSpace(stringOf(lanURL)) != "" {
		if err := validateHTTPURL(stringOf(lanURL)); err != nil {
			return nil, badRequest("lanUrl must be a valid http(s) URL")
		}
	}

	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		_, item, _, _, err := findProject(data, projectID)
		if err != nil {
			return err
		}
		copyFields(item, patch, []string{
			"title", "url", "lanUrl", "icon", "isPublic", "description1", "description2",
			"description3", "color", "titleColor", "iconSize", "backupUrls", "backupLanUrls",
			"openInNewTab", "backgroundImage", "backgroundBlur", "backgroundMask",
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
	_, updated, _, _, findErr := findProject(snap.Data, projectID)
	if findErr != nil {
		return nil, toolErrorFor(findErr)
	}
	return map[string]interface{}{"project": updated, "version": version}, nil
}

func (s *Server) handleDeleteProject(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	if !argBool(args, "confirm", false) {
		return nil, badRequest("confirm must be true")
	}
	projectID := argString(args, "projectId")
	if projectID == "" {
		return nil, badRequest("projectId is required")
	}
	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		group, _, _, itemIndex, err := findProject(data, projectID)
		if err != nil {
			return err
		}
		items := projectItems(group)
		if itemIndex < 0 || itemIndex >= len(items) {
			return errNotFound
		}
		group["items"] = append(items[:itemIndex], items[itemIndex+1:]...)
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"deleted": true, "version": version}, nil
}
