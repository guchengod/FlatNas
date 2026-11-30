package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"flatnasgo-backend/models"
	"flatnasgo-backend/utils"
	"flatnasgo-backend/ws"

	"github.com/google/uuid"
)

var (
	errNotFound        = errors.New("not_found")
	errVersionConflict = errors.New("version_conflict")
)

type snapshot struct {
	Username string
	File     string
	Version  int64
	Data     map[string]interface{}
}

func loadSnapshot(username string) (*snapshot, error) {
	cfg, err := loadSystemConfig()
	if err != nil {
		return nil, err
	}
	file := dataFileFor(username, cfg)
	data := map[string]interface{}{}
	if err := utils.ReadJSON(file, &data); err != nil {
		return nil, err
	}
	return &snapshot{
		Username: username,
		File:     file,
		Version:  versionOf(data["version"]),
		Data:     data,
	}, nil
}

func updateData(username string, expected *int64, mutate func(map[string]interface{}) error) (int64, error) {
	cfg, err := loadSystemConfig()
	if err != nil {
		return 0, err
	}
	file := dataFileFor(username, cfg)
	lock := utils.GetLock(file)
	lock.Lock()
	defer lock.Unlock()

	data := map[string]interface{}{}
	if err := utils.ReadJSONUnlocked(file, &data); err != nil {
		return 0, err
	}
	version := versionOf(data["version"])
	if expected != nil && *expected != version {
		return version, errVersionConflict
	}
	if err := mutate(data); err != nil {
		return version, err
	}

	next := version + 1
	data["version"] = next
	data["username"] = username
	if _, hasGroups := data["groups"]; hasGroups {
		delete(data, "items")
	}
	if err := utils.WriteJSONUnlocked(file, data); err != nil {
		return version, err
	}
	if broadcaster := ws.GetBroadcaster(); broadcaster != nil {
		broadcaster.BroadcastData(username, next, nil, nil, true)
	}
	return next, nil
}

func versionOf(value interface{}) int64 {
	switch v := value.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	case json.Number:
		n, _ := v.Int64()
		return n
	default:
		return 0
	}
}

func groupsOf(data map[string]interface{}) ([]interface{}, bool) {
	groups, ok := data["groups"].([]interface{})
	return groups, ok
}

func widgetsOf(data map[string]interface{}) ([]interface{}, bool) {
	widgets, ok := data["widgets"].([]interface{})
	return widgets, ok
}

func mapOf(value interface{}) (map[string]interface{}, bool) {
	m, ok := value.(map[string]interface{})
	return m, ok
}

func sliceOf(value interface{}) ([]interface{}, bool) {
	s, ok := value.([]interface{})
	return s, ok
}

func stringOf(value interface{}) string {
	s, _ := value.(string)
	return s
}

func boolOf(value interface{}) bool {
	b, _ := value.(bool)
	return b
}

func findGroup(data map[string]interface{}, groupID string) (map[string]interface{}, int, error) {
	groups, ok := groupsOf(data)
	if !ok {
		return nil, -1, errNotFound
	}
	for i, raw := range groups {
		group, ok := mapOf(raw)
		if !ok {
			continue
		}
		if stringOf(group["id"]) == groupID {
			return group, i, nil
		}
	}
	return nil, -1, errNotFound
}

func findProject(data map[string]interface{}, projectID string) (map[string]interface{}, map[string]interface{}, int, int, error) {
	groups, ok := groupsOf(data)
	if !ok {
		return nil, nil, -1, -1, errNotFound
	}
	for gi, rawGroup := range groups {
		group, ok := mapOf(rawGroup)
		if !ok {
			continue
		}
		items, ok := sliceOf(group["items"])
		if !ok {
			continue
		}
		for ii, rawItem := range items {
			item, ok := mapOf(rawItem)
			if !ok {
				continue
			}
			if stringOf(item["id"]) == projectID {
				return group, item, gi, ii, nil
			}
		}
	}
	return nil, nil, -1, -1, errNotFound
}

func findCard(data map[string]interface{}, cardID string) (map[string]interface{}, int, []interface{}, error) {
	widgets, ok := widgetsOf(data)
	if !ok {
		return nil, -1, nil, errNotFound
	}
	for i, raw := range widgets {
		widget, ok := mapOf(raw)
		if !ok {
			continue
		}
		if stringOf(widget["id"]) == cardID {
			return widget, i, widgets, nil
		}
	}
	return nil, -1, widgets, errNotFound
}

func ensureGroup(data map[string]interface{}, groupID string) (map[string]interface{}, error) {
	groups, ok := groupsOf(data)
	if !ok {
		groups = []interface{}{}
		data["groups"] = groups
	}
	if strings.TrimSpace(groupID) != "" {
		group, _, err := findGroup(data, groupID)
		return group, err
	}
	if len(groups) > 0 {
		if group, ok := mapOf(groups[0]); ok {
			return group, nil
		}
	}
	group := map[string]interface{}{
		"id":    uuid.NewString(),
		"title": "默认",
		"items": []interface{}{},
	}
	data["groups"] = append(groups, group)
	return group, nil
}

func projectItems(group map[string]interface{}) []interface{} {
	items, ok := sliceOf(group["items"])
	if !ok {
		items = []interface{}{}
		group["items"] = items
	}
	return items
}

func validateHTTPURL(raw string) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return fmt.Errorf("invalid url")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("url must use http or https")
	}
	return nil
}

func copyFields(dst map[string]interface{}, src map[string]interface{}, allowed []string) {
	for _, key := range allowed {
		value, ok := src[key]
		if !ok {
			continue
		}
		dst[key] = value
	}
}

func withinLimit(limit, maximum int) int {
	if limit <= 0 {
		return maximum
	}
	if limit > maximum {
		return maximum
	}
	return limit
}

func asStringSlice(value interface{}) ([]string, bool) {
	items, ok := sliceOf(value)
	if !ok {
		return nil, false
	}
	result := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok {
			result = append(result, text)
		}
	}
	return result, true
}

func projectSummary(groupID string, item map[string]interface{}) map[string]interface{} {
	icon := strings.TrimSpace(stringOf(item["icon"]))
	return map[string]interface{}{
		"id":       stringOf(item["id"]),
		"groupId":  groupID,
		"title":    stringOf(item["title"]),
		"url":      stringOf(item["url"]),
		"hasIcon":  icon != "",
		"isPublic": boolOf(item["isPublic"]),
	}
}

func cardSummary(widget map[string]interface{}) map[string]interface{} {
	title := ""
	if data, ok := mapOf(widget["data"]); ok {
		title = stringOf(data["title"])
	}
	return map[string]interface{}{
		"id":       stringOf(widget["id"]),
		"type":     stringOf(widget["type"]),
		"enable":   boolOf(widget["enable"]),
		"isPublic": boolOf(widget["isPublic"]),
		"title":    title,
	}
}

func defaultMCPConfig() models.MCPConfig {
	return models.DefaultMCPConfig()
}
