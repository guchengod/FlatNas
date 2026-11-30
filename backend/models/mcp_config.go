package models

import (
	"fmt"
	"net/url"
	"strings"
)

// MCPConfig is the non-secret runtime configuration for the MCP endpoint.
// The bearer value is a signed JWT; only its jti and policy metadata are stored.
type MCPConfig struct {
	Enabled              bool     `json:"enabled"`
	AuthMode             string   `json:"authMode"` // "token" or "jwt"
	ReadOnly             bool     `json:"readOnly"`
	AllowDestructive     bool     `json:"allowDestructive"`
	AllowedOrigins       []string `json:"allowedOrigins"`
	RateLimitPerMinute   int      `json:"rateLimitPerMinute"`
	IconLookupsPerMinute int      `json:"iconLookupsPerMinute"`
	DefaultTokenTTLDays  int      `json:"defaultTokenTtlDays"`
	MaxResults           int      `json:"maxResults"`
}

func DefaultMCPConfig() MCPConfig {
	return MCPConfig{
		Enabled:              false,
		AuthMode:             "token",
		ReadOnly:             true,
		AllowDestructive:     false,
		AllowedOrigins:       []string{},
		RateLimitPerMinute:   60,
		IconLookupsPerMinute: 20,
		DefaultTokenTTLDays:  90,
		MaxResults:           100,
	}
}

// NormalizeMCPConfig fills safe defaults for values that are absent or unusable.
// Booleans are intentionally preserved: ReadOnly=false is a valid explicit choice.
func NormalizeMCPConfig(c MCPConfig) MCPConfig {
	if strings.TrimSpace(c.AuthMode) == "" {
		c.AuthMode = "token"
	}
	c.AuthMode = strings.ToLower(strings.TrimSpace(c.AuthMode))
	if c.AllowedOrigins == nil {
		c.AllowedOrigins = []string{}
	}
	for i, origin := range c.AllowedOrigins {
		c.AllowedOrigins[i] = strings.TrimRight(strings.TrimSpace(origin), "/")
	}
	if c.RateLimitPerMinute <= 0 {
		c.RateLimitPerMinute = 60
	}
	if c.IconLookupsPerMinute <= 0 {
		c.IconLookupsPerMinute = 20
	}
	if c.DefaultTokenTTLDays <= 0 {
		c.DefaultTokenTTLDays = 90
	}
	if c.MaxResults <= 0 {
		c.MaxResults = 100
	}
	return c
}

func ValidateMCPConfig(c MCPConfig) error {
	if c.AuthMode != "token" && c.AuthMode != "jwt" {
		return fmt.Errorf("authMode must be token or jwt")
	}
	if c.RateLimitPerMinute < 1 || c.RateLimitPerMinute > 600 {
		return fmt.Errorf("rateLimitPerMinute must be between 1 and 600")
	}
	if c.IconLookupsPerMinute < 1 || c.IconLookupsPerMinute > 300 {
		return fmt.Errorf("iconLookupsPerMinute must be between 1 and 300")
	}
	if c.DefaultTokenTTLDays < 1 || c.DefaultTokenTTLDays > 365 {
		return fmt.Errorf("defaultTokenTtlDays must be between 1 and 365")
	}
	if c.MaxResults < 1 || c.MaxResults > 500 {
		return fmt.Errorf("maxResults must be between 1 and 500")
	}
	if len(c.AllowedOrigins) > 20 {
		return fmt.Errorf("allowedOrigins supports at most 20 entries")
	}
	for _, origin := range c.AllowedOrigins {
		if err := validateOrigin(origin); err != nil {
			return err
		}
	}
	return nil
}

func validateOrigin(raw string) error {
	if raw == "" {
		return fmt.Errorf("allowedOrigins must not contain an empty entry")
	}
	if len(raw) > 255 {
		return fmt.Errorf("allowedOrigins entry is too long")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid allowedOrigins entry: %w", err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return fmt.Errorf("allowedOrigins entry must use http or https")
	}
	if parsed.Host == "" || parsed.User != nil {
		return fmt.Errorf("allowedOrigins entry must contain only scheme and host")
	}
	if parsed.Path != "" && parsed.Path != "/" {
		return fmt.Errorf("allowedOrigins entry must not contain a path")
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" {
		return fmt.Errorf("allowedOrigins entry must not contain query or fragment")
	}
	return nil
}
