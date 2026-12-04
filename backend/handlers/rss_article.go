package handlers

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	rssArticleTTL      = 30 * time.Minute
	rssArticleMaxBody  = 4 << 20 // 4MB
	rssArticleMaxRunes = 40000
	rssArticleCacheCap = 200
)

// RssArticlePayload is the readable payload returned for in-app reading.
type RssArticlePayload struct {
	URL     string `json:"url"`
	Title   string `json:"title"`
	Site    string `json:"site"`
	Excerpt string `json:"excerpt"`
	HTML    string `json:"html"`
	Chars   int    `json:"chars"`
}

type rssArticleEntry struct {
	payload RssArticlePayload
	at      time.Time
}

var rssArticleCache = struct {
	sync.Mutex
	items map[string]rssArticleEntry
}{items: make(map[string]rssArticleEntry)}

var rssArticleAllowedTags = map[string]bool{
	"p": true, "br": true, "h1": true, "h2": true, "h3": true, "h4": true,
	"ul": true, "ol": true, "li": true, "blockquote": true, "pre": true, "code": true,
	"em": true, "strong": true, "b": true, "i": true, "a": true, "img": true,
	"figure": true, "figcaption": true, "hr": true, "table": true, "thead": true,
	"tbody": true, "tr": true, "td": true, "th": true,
}

var rssArticleSkipTags = map[string]bool{
	"script": true, "style": true, "nav": true, "aside": true, "footer": true,
	"header": true, "form": true, "iframe": true, "svg": true, "noscript": true,
	"template": true, "button": true, "input": true, "select": true, "textarea": true,
	"video": true, "audio": true, "canvas": true,
}

// GetRssArticle fetches a page and returns a sanitized readable version for the
// in-app reader modal.
func GetRssArticle(c *gin.Context) {
	rawURL := strings.TrimSpace(c.Query("url"))
	force := strings.EqualFold(c.Query("force"), "true") || c.Query("force") == "1"
	if rawURL == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "url is required"})
		return
	}
	target, err := normalizeArticleURL(rawURL)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	if !force {
		if cached, ok := rssArticleCacheGet(target); ok {
			c.JSON(http.StatusOK, gin.H{"success": true, "data": cached, "cached": true})
			return
		}
	}

	payload, err := buildRssArticle(target)
	if err != nil {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": err.Error()})
		return
	}
	rssArticleCachePut(target, payload)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": payload})
}

func normalizeArticleURL(raw string) (string, error) {
	candidate := raw
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, err := url.Parse(candidate)
	if err != nil {
		return "", fmt.Errorf("无效的链接")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", fmt.Errorf("仅支持 http/https 链接")
	}
	if parsed.Host == "" {
		return "", fmt.Errorf("链接缺少主机名")
	}
	return parsed.String(), nil
}

func rssArticleCacheGet(key string) (RssArticlePayload, bool) {
	rssArticleCache.Lock()
	defer rssArticleCache.Unlock()
	entry, ok := rssArticleCache.items[key]
	if !ok || time.Since(entry.at) > rssArticleTTL {
		return RssArticlePayload{}, false
	}
	return entry.payload, true
}

func rssArticleCachePut(key string, payload RssArticlePayload) {
	rssArticleCache.Lock()
	defer rssArticleCache.Unlock()
	if len(rssArticleCache.items) >= rssArticleCacheCap {
		var oldestKey string
		var oldestAt time.Time
		for k, v := range rssArticleCache.items {
			if oldestKey == "" || v.at.Before(oldestAt) {
				oldestKey, oldestAt = k, v.at
			}
		}
		delete(rssArticleCache.items, oldestKey)
	}
	rssArticleCache.items[key] = rssArticleEntry{payload: payload, at: time.Now()}
}

func buildRssArticle(target string) (RssArticlePayload, error) {
	body, contentType, err := fetchRssPageBytes(target)
	if err != nil {
		return RssArticlePayload{}, err
	}
	reader, err := charset.NewReader(bytes.NewReader(body), contentType)
	if err != nil {
		reader = bytes.NewReader(body)
	}
	doc, err := html.Parse(reader)
	if err != nil {
		return RssArticlePayload{}, fmt.Errorf("页面解析失败: %w", err)
	}

	base, _ := url.Parse(target)
	payload := RssArticlePayload{
		URL:   target,
		Title: firstNonEmpty(rssMetaContent(doc, "og:title"), rssNodeText(rssFindTag(doc, "title"))),
		Site:  firstNonEmpty(rssMetaContent(doc, "og:site_name"), base.Hostname()),
	}

	content := rssPickContent(doc)
	text := strings.TrimSpace(rssNodeText(content))
	payload.Chars = utf8.RuneCountInString(text)
	payload.Excerpt = rssTrimRunes(text, 120)

	var builder strings.Builder
	rssRenderNode(content, base, &builder, 0)
	htmlOut := strings.TrimSpace(builder.String())
	if htmlOut == "" {
		if text == "" {
			return RssArticlePayload{}, fmt.Errorf("页面没有可读内容")
		}
		htmlOut = "<p>" + html.EscapeString(payload.Excerpt) + "</p>"
	}
	payload.HTML = rssTrimHTML(htmlOut, rssArticleMaxRunes)
	return payload, nil
}

func fetchRssPageBytes(target string) ([]byte, string, error) {
	var lastErr error
	for _, attempt := range buildRssAttempts(target) {
		req, err := http.NewRequest("GET", target, nil)
		if err != nil {
			return nil, "", err
		}
		for k, v := range attempt.headers {
			req.Header.Set(k, v)
		}
		resp, err := attempt.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			lastErr = fmt.Errorf("HTTP status %d", resp.StatusCode)
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, rssArticleMaxBody))
		contentType := resp.Header.Get("Content-Type")
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		return body, contentType, nil
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("抓取失败")
	}
	return nil, "", lastErr
}

func rssMetaContent(root *html.Node, property string) string {
	var found string
	rssWalk(root, func(n *html.Node) {
		if found != "" || n.Type != html.ElementNode || n.Data != "meta" {
			return
		}
		key := strings.ToLower(rssAttr(n, "property"))
		if key == "" {
			key = strings.ToLower(rssAttr(n, "name"))
		}
		if key == property {
			found = strings.TrimSpace(rssAttr(n, "content"))
		}
	})
	return found
}

func rssFindTag(root *html.Node, tag string) *html.Node {
	var found *html.Node
	rssWalk(root, func(n *html.Node) {
		if found == nil && n.Type == html.ElementNode && n.Data == tag {
			found = n
		}
	})
	return found
}

func rssWalk(root *html.Node, visit func(*html.Node)) {
	if root == nil {
		return
	}
	visit(root)
	for child := root.FirstChild; child != nil; child = child.NextSibling {
		rssWalk(child, visit)
	}
}

func rssAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

func rssNodeText(n *html.Node) string {
	if n == nil {
		return ""
	}
	var builder strings.Builder
	rssWalk(n, func(node *html.Node) {
		if node.Type == html.TextNode {
			builder.WriteString(node.Data)
			builder.WriteString(" ")
		}
	})
	return builder.String()
}

func rssPickContent(root *html.Node) *html.Node {
	var best *html.Node
	bestScore := 0
	rssWalk(root, func(n *html.Node) {
		if n.Type != html.ElementNode {
			return
		}
		switch n.Data {
		case "article", "main", "div", "section":
		default:
			return
		}
		score := utf8.RuneCountInString(rssNodeText(n))
		switch n.Data {
		case "article":
			score = score * 3 / 2
		case "main":
			score = score * 4 / 3
		}
		if score > bestScore {
			bestScore = score
			best = n
		}
	})
	if best == nil || utf8.RuneCountInString(rssNodeText(best)) < 200 {
		return rssFindTag(root, "body")
	}
	return best
}

func rssRenderNode(n *html.Node, base *url.URL, builder *strings.Builder, depth int) {
	if n == nil || depth > 80 || builder.Len() > rssArticleMaxRunes*4 {
		return
	}
	switch n.Type {
	case html.TextNode:
		text := strings.Join(strings.Fields(n.Data), " ")
		if text != "" {
			builder.WriteString(html.EscapeString(text))
		}
		return
	case html.ElementNode:
	default:
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			rssRenderNode(child, base, builder, depth+1)
		}
		return
	}

	if rssArticleSkipTags[n.Data] {
		return
	}

	// Unwrap layout-only containers so the reader shows clean prose.
	if n.Data == "div" || n.Data == "span" {
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			rssRenderNode(child, base, builder, depth+1)
		}
		return
	}

	if !rssArticleAllowedTags[n.Data] {
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			rssRenderNode(child, base, builder, depth+1)
		}
		return
	}

	tag := n.Data
	switch tag {
	case "img":
		src := rssAbsoluteURL(base, rssAttr(n, "src"))
		if src == "" {
			src = rssAbsoluteURL(base, rssAttr(n, "data-src"))
		}
		if src == "" {
			return
		}
		builder.WriteString(`<img src="` + html.EscapeString(src) + `" alt="` + html.EscapeString(rssAttr(n, "alt")) + `" loading="lazy" referrerpolicy="no-referrer">`)
		return
	case "br", "hr":
		builder.WriteString("<" + tag + ">")
		return
	case "a":
		href := rssAbsoluteURL(base, rssAttr(n, "href"))
		if href == "" {
			for child := n.FirstChild; child != nil; child = child.NextSibling {
				rssRenderNode(child, base, builder, depth+1)
			}
			return
		}
		builder.WriteString(`<a href="` + html.EscapeString(href) + `" target="_blank" rel="noopener noreferrer">`)
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			rssRenderNode(child, base, builder, depth+1)
		}
		builder.WriteString("</a>")
		return
	}

	builder.WriteString("<" + tag + ">")
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		rssRenderNode(child, base, builder, depth+1)
	}
	builder.WriteString("</" + tag + ">")
}

func rssAbsoluteURL(base *url.URL, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "data:") || strings.HasPrefix(raw, "javascript:") || strings.HasPrefix(raw, "#") {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	if parsed.IsAbs() {
		if parsed.Scheme != "http" && parsed.Scheme != "https" {
			return ""
		}
		return parsed.String()
	}
	if base == nil {
		return ""
	}
	return base.ResolveReference(parsed).String()
}

func rssTrimRunes(text string, limit int) string {
	runes := []rune(strings.TrimSpace(text))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

func rssTrimHTML(markup string, limit int) string {
	if utf8.RuneCountInString(markup) <= limit*2 {
		return markup
	}
	runes := []rune(markup)
	cut := string(runes[:limit*2])
	if idx := strings.LastIndex(cut, "</p>"); idx > 0 {
		cut = cut[:idx+4]
	}
	return cut + "<p>（内容过长，已截断，可点击“在浏览器打开”阅读全文）</p>"
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
