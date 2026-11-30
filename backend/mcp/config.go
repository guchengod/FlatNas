package mcp

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"flatnasgo-backend/config"
	"flatnasgo-backend/models"
	"flatnasgo-backend/utils"
)

var usernamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

func loadSystemConfig() (models.SystemConfig, error) {
	var cfg models.SystemConfig
	if err := utils.ReadJSON(config.SystemConfigFile, &cfg); err != nil {
		if os.IsNotExist(err) {
			return cfg, nil
		}
		return cfg, err
	}
	if cfg.MCP == nil {
		defaults := models.DefaultMCPConfig()
		cfg.MCP = &defaults
	} else {
		normalized := models.NormalizeMCPConfig(*cfg.MCP)
		cfg.MCP = &normalized
	}
	return cfg, nil
}

func currentMCPConfig() models.MCPConfig {
	cfg, err := loadSystemConfig()
	if err != nil || cfg.MCP == nil {
		return models.DefaultMCPConfig()
	}
	return models.NormalizeMCPConfig(*cfg.MCP)
}

func dataFileFor(username string, cfg models.SystemConfig) string {
	if username == "admin" && cfg.AuthMode == "single" {
		return filepath.Join(config.DataDir, "data.json")
	}
	return filepath.Join(config.UsersDir, username+".json")
}

func validUsername(username string) bool {
	return usernamePattern.MatchString(strings.TrimSpace(username))
}

func cleanUsername(username string) string {
	return strings.TrimSpace(username)
}
