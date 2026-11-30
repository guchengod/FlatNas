package mcp

import (
	"fmt"
	"net/url"
	"strings"

	"flatnasgo-backend/handlers"

	"github.com/gin-gonic/gin"
)

func (s *Server) handleSuggestIcons(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	title := argString(args, "title")
	rawURL := argString(args, "url")
	lanURL := argString(args, "lanUrl")
	projectID := argString(args, "projectId")

	if projectID != "" {
		snap, err := loadSnapshot(contextUsername(c))
		if err != nil {
			return nil, toolErrorFor(err)
		}
		_, item, _, _, err := findProject(snap.Data, projectID)
		if err != nil {
			return nil, toolErrorFor(err)
		}
		title = stringOf(item["title"])
		rawURL = stringOf(item["url"])
		lanURL = stringOf(item["lanUrl"])
	}
	if title == "" && rawURL == "" {
		return nil, badRequest("projectId or title/url is required")
	}
	limit := withinLimit(argInt(args, "limit", 5), 10)
	candidates := handlers.SuggestIconCandidates(title, rawURL, lanURL, argBool(args, "includeFavicon", true), limit)
	return map[string]interface{}{"candidates": candidates}, nil
}

func (s *Server) handleSetProjectIcon(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	projectID := argString(args, "projectId")
	iconSource := strings.TrimSpace(argString(args, "iconSource"))
	if projectID == "" || iconSource == "" {
		return nil, badRequest("projectId and iconSource are required")
	}
	cacheLocal := argBool(args, "cacheLocal", true)
	finalIcon := iconSource
	if cacheLocal {
		var (
			path string
			err  error
		)
		switch {
		case strings.HasPrefix(iconSource, "/icon-cache/"):
			path = iconSource
		case strings.HasPrefix(strings.ToLower(iconSource), "data:image/"):
			path, _, _, err = handlers.CacheIconSource("", iconSource)
		default:
			path, _, _, err = handlers.CacheIconSource(iconSource, "")
		}
		if err != nil {
			return nil, &toolError{Code: "icon_unavailable", Message: err.Error()}
		}
		finalIcon = path
	} else if !validIconReference(iconSource) {
		return nil, badRequest("iconSource must be an http(s) URL, data:image URL, or /icon-cache path")
	}

	version, err := updateData(contextUsername(c), optionalVersion(args), func(data map[string]interface{}) error {
		_, item, _, _, err := findProject(data, projectID)
		if err != nil {
			return err
		}
		item["icon"] = finalIcon
		return nil
	})
	if err != nil {
		return nil, toolErrorFor(err)
	}
	return map[string]interface{}{"projectId": projectID, "icon": finalIcon, "version": version}, nil
}

func (s *Server) handleFillProjectIcons(c *gin.Context, args map[string]interface{}) (interface{}, *toolError) {
	snap, err := loadSnapshot(contextUsername(c))
	if err != nil {
		return nil, toolErrorFor(err)
	}
	groupID := argString(args, "groupId")
	scope := strings.ToLower(argString(args, "scope"))
	if scope == "" {
		scope = "missing"
	}
	if scope != "missing" && scope != "all" {
		return nil, badRequest("scope must be missing or all")
	}
	dryRun := argBool(args, "dryRun", true)
	minScore := 0.75
	if value, ok := argNumber(args, "minScore"); ok {
		minScore = value
	}
	if minScore < 0 || minScore > 1 {
		return nil, badRequest("minScore must be between 0 and 1")
	}
	limit := withinLimit(argInt(args, "limit", 20), 100)
	cacheLocal := argBool(args, "cacheLocal", true)

	type target struct {
		GroupID string
		Item    map[string]interface{}
	}
	targets := make([]target, 0)
	groups, _ := groupsOf(snap.Data)
	for _, rawGroup := range groups {
		group, ok := mapOf(rawGroup)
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
			if scope == "missing" && strings.TrimSpace(stringOf(item["icon"])) != "" {
				continue
			}
			targets = append(targets, target{GroupID: currentGroupID, Item: item})
			if len(targets) >= limit {
				break
			}
		}
		if len(targets) >= limit {
			break
		}
	}

	type report struct {
		ProjectID  string                   `json:"projectId"`
		Title      string                   `json:"title"`
		Status     string                   `json:"status"`
		Chosen     interface{}              `json:"chosen,omitempty"`
		Candidates []handlers.IconCandidate `json:"candidates,omitempty"`
	}
	reports := make([]report, 0, len(targets))
	assignments := map[string]string{}
	updated := 0
	for _, target := range targets {
		projectID := stringOf(target.Item["id"])
		title := stringOf(target.Item["title"])
		rawURL := stringOf(target.Item["url"])
		lanURL := stringOf(target.Item["lanUrl"])
		candidates := handlers.SuggestIconCandidates(title, rawURL, lanURL, true, 3)
		entry := report{ProjectID: projectID, Title: title, Status: "unresolved"}
		if dryRun {
			entry.Candidates = candidates
		}
		for _, candidate := range candidates {
			if candidate.Score < minScore {
				continue
			}
			chosen := candidate
			if !dryRun && cacheLocal {
				path, _, _, err := handlers.CacheIconSource(candidate.URL, "")
				if err != nil {
					continue
				}
				chosen.URL = path
			}
			entry.Status = "selected"
			entry.Chosen = chosen
			if !dryRun {
				assignments[projectID] = chosen.URL
				entry.Status = "updated"
			}
			break
		}
		if entry.Status == "updated" {
			updated++
		}
		reports = append(reports, entry)
	}

	if !dryRun && len(assignments) > 0 {
		version, err := updateData(contextUsername(c), &snap.Version, func(data map[string]interface{}) error {
			for projectID, icon := range assignments {
				_, item, _, _, err := findProject(data, projectID)
				if err != nil {
					continue
				}
				item["icon"] = icon
			}
			return nil
		})
		if err != nil {
			return nil, toolErrorFor(err)
		}
		return map[string]interface{}{
			"dryRun":  false,
			"version": version,
			"summary": map[string]interface{}{"scanned": len(targets), "updated": updated, "unresolved": len(targets) - updated},
			"items":   reports,
		}, nil
	}

	return map[string]interface{}{
		"dryRun":  dryRun,
		"summary": map[string]interface{}{"scanned": len(targets), "updated": 0, "unresolved": len(targets)},
		"items":   reports,
	}, nil
}

func validIconReference(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	if strings.HasPrefix(raw, "/icon-cache/") {
		return true
	}
	if strings.HasPrefix(strings.ToLower(raw), "data:image/") {
		return true
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != ""
}

func iconErrorf(format string, args ...interface{}) error {
	return fmt.Errorf(format, args...)
}
