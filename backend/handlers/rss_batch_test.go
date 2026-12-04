package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/gin-gonic/gin"
)

const testRssXML = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0"><channel><title>测试源</title>
<item><title>第一篇</title><link>https://example.com/a</link><pubDate>Mon, 02 Jan 2006 15:04:05 GMT</pubDate><description>摘要 A</description></item>
<item><title>第二篇</title><link>https://example.com/b</link><pubDate>Tue, 03 Jan 2006 15:04:05 GMT</pubDate><description>摘要 B</description></item>
</channel></rss>`

func TestGetRssBatchIsolatesSourceFailures(t *testing.T) {
	gin.SetMode(gin.TestMode)
	sharedWidgetCache.filePath = filepath.Join(t.TempDir(), "widget_cache.json")
	sharedWidgetCache.cache = make(map[string]map[string]*WidgetCacheItem)

	mux := http.NewServeMux()
	mux.HandleFunc("/feed", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/rss+xml; charset=utf-8")
		_, _ = fmt.Fprint(w, testRssXML)
	})
	mux.HandleFunc("/boom", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream error", http.StatusInternalServerError)
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	okURL := server.URL + "/feed"
	badURL := server.URL + "/boom"
	defer rssBackoffReset(badURL)

	engine := gin.New()
	engine.GET("/api/rss/batch", GetRssBatch)

	query := url.Values{}
	query.Set("urls", okURL+","+badURL)
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/rss/batch?"+query.Encode(), nil)
	engine.ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", recorder.Code, recorder.Body.String())
	}

	var payload struct {
		Success bool `json:"success"`
		Data    struct {
			Feeds []RssBatchFeed `json:"feeds"`
		} `json:"data"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if !payload.Success || len(payload.Data.Feeds) != 2 {
		t.Fatalf("expected 2 feeds, got %+v", payload)
	}

	byURL := make(map[string]RssBatchFeed, len(payload.Data.Feeds))
	for _, feed := range payload.Data.Feeds {
		byURL[feed.URL] = feed
	}

	good, exists := byURL[okURL]
	if !exists || !good.OK {
		t.Fatalf("expected %s to succeed, got %+v", okURL, good)
	}
	if len(good.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(good.Items))
	}
	if good.Items[0].Title != "第一篇" {
		t.Fatalf("unexpected first item title: %q", good.Items[0].Title)
	}

	bad, exists := byURL[badURL]
	if !exists {
		t.Fatalf("missing entry for %s", badURL)
	}
	if bad.OK || bad.Error == "" {
		t.Fatalf("expected failure entry with error message, got %+v", bad)
	}
	if bad.RetryAfter <= 0 {
		t.Fatalf("expected retryAfter for failed source, got %d", bad.RetryAfter)
	}

	// 第二次请求应命中失败的退避窗口，但仍然返回 200 而不是整批失败
	second := httptest.NewRecorder()
	engine.ServeHTTP(second, httptest.NewRequest(http.MethodGet, "/api/rss/batch?"+query.Encode(), nil))
	if second.Code != http.StatusOK {
		t.Fatalf("expected 200 on backoff retry, got %d", second.Code)
	}
	var secondPayload struct {
		Data struct {
			Feeds []RssBatchFeed `json:"feeds"`
		} `json:"data"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &secondPayload); err != nil {
		t.Fatalf("decode second response: %v", err)
	}
	for _, feed := range secondPayload.Data.Feeds {
		if feed.URL == okURL && !feed.OK {
			t.Fatalf("healthy source should keep working during backoff: %+v", feed)
		}
	}
}

func TestGetRssBatchRequiresURLs(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.GET("/api/rss/batch", GetRssBatch)
	recorder := httptest.NewRecorder()
	engine.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/rss/batch", nil))
	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", recorder.Code)
	}
}
