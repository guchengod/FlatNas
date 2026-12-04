package handlers

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// RssSourceStatus is a cache-only health snapshot for one feed. It never hits
// the network, so the settings page can render instantly.
type RssSourceStatus struct {
	URL          string `json:"url"`
	HasCache     bool   `json:"hasCache"`
	Fresh        bool   `json:"fresh"`
	SourceStatus string `json:"sourceStatus"`
	ItemCount    int    `json:"itemCount"`
	LastFetched  int64  `json:"lastFetched,omitempty"`
	RetryAfter   int    `json:"retryAfter,omitempty"`
}

// GetRssStatus reports cached state and failure backoff for a set of feeds.
func GetRssStatus(c *gin.Context) {
	raw := c.QueryArray("url")
	if joined := strings.TrimSpace(c.Query("urls")); joined != "" {
		raw = append(raw, strings.Split(joined, ",")...)
	}

	seen := make(map[string]struct{}, len(raw))
	urls := make([]string, 0, len(raw))
	for _, candidate := range raw {
		urlStr := strings.TrimSpace(candidate)
		if urlStr == "" {
			continue
		}
		if _, duplicate := seen[urlStr]; duplicate {
			continue
		}
		seen[urlStr] = struct{}{}
		urls = append(urls, urlStr)
		if len(urls) >= rssBatchMaxURLs*4 {
			break
		}
	}
	if len(urls) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "urls is required"})
		return
	}

	results := make([]RssSourceStatus, 0, len(urls))
	for _, urlStr := range urls {
		status := RssSourceStatus{URL: urlStr}
		var items []UnifiedRssItem
		hasCache, fresh, item, err := sharedWidgetCache.Get(widgetCacheKindRSS, urlStr, &items)
		if err == nil && hasCache {
			status.HasCache = true
			status.Fresh = fresh
			status.ItemCount = len(items)
			if item != nil {
				status.SourceStatus = item.SourceStatus
				status.LastFetched = item.UpdatedAt
			}
		}
		if remaining := rssBackoffRemaining(urlStr); remaining > 0 {
			status.RetryAfter = int(remaining.Seconds()) + 1
		}
		results = append(results, status)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"feeds": results}})
}
