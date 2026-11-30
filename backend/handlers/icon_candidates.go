package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// IconCandidate is a suggestion returned to MCP clients. It is not cached or
// written until the caller explicitly selects it.
type IconCandidate struct {
	Source string  `json:"source"`
	Label  string  `json:"label"`
	URL    string  `json:"url"`
	Score  float64 `json:"score"`
}

var (
	suggestIconsMu       sync.Mutex
	suggestIconsData     []aliIconRecord
	suggestIconsLoadedAt time.Time
)

func normalizeIconKeyword(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	replacer := strings.NewReplacer(" ", "", "_", "", "-", "", ".", "")
	return replacer.Replace(value)
}

func domainKeyword(rawURL string) string {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Hostname() == "" {
		return ""
	}
	host := strings.TrimPrefix(strings.ToLower(parsed.Hostname()), "www.")
	if ip := strings.Split(host, "."); len(ip) > 0 && strings.Count(host, ".") == 3 {
		return ""
	}
	parts := strings.Split(host, ".")
	if len(parts) > 1 {
		parts = parts[:len(parts)-1]
	}
	return normalizeIconKeyword(strings.Join(parts, ""))
}

func loadIconsForSuggestion() []aliIconRecord {
	suggestIconsMu.Lock()
	defer suggestIconsMu.Unlock()
	if len(suggestIconsData) > 0 && time.Since(suggestIconsLoadedAt) < aliIconsCacheDuration {
		return append([]aliIconRecord(nil), suggestIconsData...)
	}

	client := getSharedProxyClientOrDefault()
	result := make([]aliIconRecord, 0)
	seen := map[string]struct{}{}
	for _, sourceURL := range aliIconsSourceURLs {
		icons, err := fetchAliIconsFromSource(client, sourceURL)
		if err != nil {
			continue
		}
		for _, icon := range icons {
			key := strings.TrimSpace(icon.DownloadURL)
			if key == "" {
				key = strings.TrimSpace(icon.URL)
			}
			if key == "" {
				key = icon.Name + "|" + icon.CnName
			}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			result = append(result, icon)
		}
		if len(result) > 0 {
			break
		}
	}
	if len(result) > 0 {
		suggestIconsData = result
		suggestIconsLoadedAt = time.Now()
	}
	return append([]aliIconRecord(nil), result...)
}

func getSharedProxyClientOrDefault() *http.Client {
	client, err := getSharedProxyClient()
	if err == nil && client != nil {
		return client
	}
	return &http.Client{Timeout: 6 * time.Second}
}

func scoreAliIcon(icon aliIconRecord, keyword string) float64 {
	if keyword == "" {
		return 0
	}
	name := normalizeIconKeyword(icon.CnName)
	english := normalizeIconKeyword(icon.Name)
	domain := normalizeIconKeyword(strings.TrimPrefix(strings.ToLower(icon.Domain), "www."))
	filename := normalizeIconKeyword(icon.Filename)

	switch {
	case name == keyword || english == keyword:
		return 0.98
	case strings.Contains(name, keyword) || strings.Contains(english, keyword):
		return 0.92
	case domain != "" && (strings.Contains(domain, keyword) || strings.Contains(keyword, domain)):
		return 0.88
	case filename != "" && strings.Contains(filename, keyword):
		return 0.78
	default:
		return 0
	}
}

// SuggestIconCandidates returns icon-library and favicon candidates for a
// project. It performs network reads but never writes to disk.
func SuggestIconCandidates(title, rawURL, lanURL string, includeFavicon bool, limit int) []IconCandidate {
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}
	keyword := normalizeIconKeyword(title)
	domain := domainKeyword(rawURL)
	if domain == "" {
		domain = domainKeyword(lanURL)
	}
	if keyword == "" {
		keyword = domain
	}

	candidates := make([]IconCandidate, 0, limit)
	if keyword != "" {
		for _, icon := range loadIconsForSuggestion() {
			score := scoreAliIcon(icon, keyword)
			if domain != "" {
				if domainScore := scoreAliIcon(icon, domain); domainScore > score {
					score = domainScore
				}
			}
			if score <= 0 {
				continue
			}
			label := strings.TrimSpace(icon.CnName)
			if label == "" {
				label = strings.TrimSpace(icon.Name)
			}
			iconURL := strings.TrimSpace(icon.DownloadURL)
			if iconURL == "" {
				iconURL = strings.TrimSpace(icon.URL)
			}
			if iconURL == "" {
				continue
			}
			candidates = append(candidates, IconCandidate{
				Source: "ali",
				Label:  label,
				URL:    iconURL,
				Score:  score,
			})
		}
	}

	sort.SliceStable(candidates, func(i, j int) bool {
		return candidates[i].Score > candidates[j].Score
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}

	if includeFavicon && len(candidates) < limit {
		target := strings.TrimSpace(rawURL)
		if target == "" {
			target = strings.TrimSpace(lanURL)
		}
		if parsed, err := url.Parse(target); err == nil && (parsed.Scheme == "http" || parsed.Scheme == "https") && parsed.Host != "" {
			encoded := url.QueryEscape(target)
			origin := parsed.Scheme + "://" + parsed.Host + "/favicon.ico"
			favicons := []IconCandidate{
				{Source: "favicon", Label: "favicon.vip", URL: "https://www.favicon.vip/get.php?url=" + encoded, Score: 0.68},
				{Source: "favicon", Label: "icon.bqb.cool", URL: "https://icon.bqb.cool?url=" + encoded, Score: 0.64},
				{Source: "favicon", Label: "afmax", URL: "https://api.afmax.cn/so/ico/index.php?r=" + encoded, Score: 0.6},
				{Source: "favicon", Label: "quickso", URL: "https://api.quickso.cn/api/favicon/index.php?url=" + encoded, Score: 0.58},
				{Source: "favicon", Label: "origin", URL: origin, Score: 0.55},
			}
			for _, candidate := range favicons {
				if len(candidates) >= limit {
					break
				}
				candidates = append(candidates, candidate)
			}
		}
	}
	return candidates
}

// CacheIconSource validates and stores one icon, returning its local
// /icon-cache path. Exactly one of rawURL or dataURL must be provided.
func CacheIconSource(rawURL, dataURL string) (string, string, int, error) {
	rawURL = strings.TrimSpace(rawURL)
	dataURL = strings.TrimSpace(dataURL)
	if (rawURL == "" && dataURL == "") || (rawURL != "" && dataURL != "") {
		return "", "", 0, fmt.Errorf("exactly one of url or dataUrl is required")
	}
	var (
		content     []byte
		contentType string
		iconErr     *iconError
	)
	if rawURL != "" {
		content, contentType, iconErr = fetchIconFromURL(rawURL)
	} else {
		content, contentType, iconErr = decodeIconDataURL(dataURL)
	}
	if iconErr != nil {
		return "", "", 0, iconErr
	}
	path, _, iconErr := cacheNormalizedIconContent(content, contentType)
	if iconErr != nil {
		return "", "", 0, iconErr
	}
	return path, contentType, len(content), nil
}
