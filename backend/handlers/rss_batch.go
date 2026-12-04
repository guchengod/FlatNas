package handlers

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	rssBatchMaxURLs     = 24
	rssBatchConcurrency = 4
	rssBatchTimeout     = 12 * time.Second
)

var rssBackoffSteps = []time.Duration{60 * time.Second, 5 * time.Minute, 15 * time.Minute}

// RssBatchFeed is the per-source result of a batch fetch. Failures are reported
// inline so one broken feed never hides the rest.
type RssBatchFeed struct {
	URL         string           `json:"url"`
	OK          bool             `json:"ok"`
	Error       string           `json:"error,omitempty"`
	Items       []UnifiedRssItem `json:"items"`
	FromCache   bool             `json:"fromCache"`
	LastFetched int64            `json:"lastFetched,omitempty"`
	RetryAfter  int              `json:"retryAfter,omitempty"`
}

type rssBackoffEntry struct {
	failures int
	next     time.Time
}

var rssBatchBackoff = struct {
	sync.Mutex
	items map[string]rssBackoffEntry
}{items: make(map[string]rssBackoffEntry)}

func rssBackoffRemaining(urlStr string) time.Duration {
	rssBatchBackoff.Lock()
	defer rssBatchBackoff.Unlock()
	entry, ok := rssBatchBackoff.items[urlStr]
	if !ok {
		return 0
	}
	return time.Until(entry.next)
}

func rssBackoffFail(urlStr string) time.Duration {
	rssBatchBackoff.Lock()
	defer rssBatchBackoff.Unlock()
	entry := rssBatchBackoff.items[urlStr]
	entry.failures++
	step := rssBackoffSteps[len(rssBackoffSteps)-1]
	if entry.failures <= len(rssBackoffSteps) {
		step = rssBackoffSteps[entry.failures-1]
	}
	entry.next = time.Now().Add(step)
	rssBatchBackoff.items[urlStr] = entry
	return step
}

func rssBackoffReset(urlStr string) {
	rssBatchBackoff.Lock()
	defer rssBatchBackoff.Unlock()
	delete(rssBatchBackoff.items, urlStr)
}

func rssCachedItems(urlStr string) ([]UnifiedRssItem, int64) {
	var cached []UnifiedRssItem
	hasCache, _, item, err := sharedWidgetCache.Get(widgetCacheKindRSS, urlStr, &cached)
	if err != nil || !hasCache || len(cached) == 0 {
		return nil, 0
	}
	var lastFetched int64
	if item != nil {
		lastFetched = item.UpdatedAt
	}
	return cached, lastFetched
}

func fetchRssForBatch(urlStr string, force bool) ([]UnifiedRssItem, bool, error) {
	if !force {
		var cached []UnifiedRssItem
		hasCache, isFresh, _, err := sharedWidgetCache.Get(widgetCacheKindRSS, urlStr, &cached)
		if err == nil && hasCache && len(cached) > 0 {
			if !isFresh {
				go refreshRssHTTP(urlStr)
			}
			return cached, true, nil
		}
	}

	type fetchResult struct {
		items []UnifiedRssItem
		err   error
	}
	done := make(chan fetchResult, 1)
	go func() {
		items, err := fetchRssFeed(urlStr)
		done <- fetchResult{items: items, err: err}
	}()

	select {
	case result := <-done:
		if result.err != nil {
			_ = sharedWidgetCache.MarkStatus(widgetCacheKindRSS, urlStr, "error")
			return nil, false, result.err
		}
		if len(result.items) == 0 {
			return nil, false, fmt.Errorf("订阅源没有条目")
		}
		_ = sharedWidgetCache.Set(widgetCacheKindRSS, urlStr, result.items, rssCacheTTL, "ok")
		return result.items, false, nil
	case <-time.After(rssBatchTimeout):
		_ = sharedWidgetCache.MarkStatus(widgetCacheKindRSS, urlStr, "error")
		return nil, false, fmt.Errorf("请求超时")
	}
}

// GetRssBatch fetches several feeds at once so the widget needs one request no
// matter how many sources are enabled. It always answers 200 and reports each
// source separately.
func GetRssBatch(c *gin.Context) {
	raw := c.QueryArray("url")
	if joined := strings.TrimSpace(c.Query("urls")); joined != "" {
		raw = append(raw, strings.Split(joined, ",")...)
	}
	force := strings.EqualFold(c.Query("force"), "true") || c.Query("force") == "1"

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
		if len(urls) >= rssBatchMaxURLs {
			break
		}
	}
	if len(urls) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "urls is required"})
		return
	}

	results := make([]RssBatchFeed, len(urls))
	sem := make(chan struct{}, rssBatchConcurrency)
	var wg sync.WaitGroup

	for index, urlStr := range urls {
		wg.Add(1)
		go func(index int, urlStr string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			feed := RssBatchFeed{URL: urlStr}
			if remaining := rssBackoffRemaining(urlStr); remaining > 0 && !force {
				feed.Error = "该源刚失败过，稍后自动重试"
				feed.RetryAfter = int(remaining.Seconds()) + 1
				feed.Items, feed.LastFetched = rssCachedItems(urlStr)
				feed.FromCache = len(feed.Items) > 0
				results[index] = feed
				return
			}

			items, fromCache, err := fetchRssForBatch(urlStr, force)
			if err != nil {
				feed.Error = err.Error()
				feed.RetryAfter = int(rssBackoffFail(urlStr).Seconds())
				feed.Items, feed.LastFetched = rssCachedItems(urlStr)
				feed.FromCache = len(feed.Items) > 0
				results[index] = feed
				return
			}

			rssBackoffReset(urlStr)
			_, lastFetched := rssCachedItems(urlStr)
			feed.OK = true
			feed.Items = items
			feed.FromCache = fromCache
			feed.LastFetched = lastFetched
			results[index] = feed
		}(index, urlStr)
	}

	wg.Wait()
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{"feeds": results}})
}
