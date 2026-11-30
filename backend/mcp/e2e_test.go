package mcp

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flatnasgo-backend/config"
	"flatnasgo-backend/models"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
)

// TestMCPClientEndToEnd runs a real MCP client (mcporter) against the FlatNAS
// endpoint. It is opt-in because it executes an external binary:
//
//	MCPORTER_BIN=/usr/bin/mcporter go test ./mcp -run TestMCPClientEndToEnd -v
//
// The bearer token is generated in memory and passed only through the child
// process environment. The temporary mcporter config contains a placeholder,
// never the token itself.
func TestMCPClientEndToEnd(t *testing.T) {
	if strings.TrimSpace(os.Getenv("RUN_MCP_E2E")) != "1" {
		t.Skip("set RUN_MCP_E2E=1 to run the real MCP client smoke test")
	}
	mcporter := strings.TrimSpace(os.Getenv("MCPORTER_BIN"))
	if mcporter == "" {
		var err error
		mcporter, err = exec.LookPath("mcporter")
		if err != nil {
			t.Skip("mcporter not installed; set MCPORTER_BIN to run this smoke test")
		}
	}

	oldDataDir := config.DataDir
	oldUsersDir := config.UsersDir
	oldSystemConfigFile := config.SystemConfigFile
	oldSecret := config.SecretKey
	temp := t.TempDir()
	config.DataDir = temp
	config.UsersDir = filepath.Join(temp, "users")
	config.SystemConfigFile = filepath.Join(temp, "system.json")
	config.SecretKey = []byte("flatnas-mcp-e2e-test-secret")
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.UsersDir = oldUsersDir
		config.SystemConfigFile = oldSystemConfigFile
		config.SecretKey = oldSecret
	})
	if err := os.MkdirAll(config.UsersDir, 0755); err != nil {
		t.Fatalf("create users dir: %v", err)
	}

	mcpConfig := models.DefaultMCPConfig()
	mcpConfig.Enabled = true
	mcpConfig.AuthMode = "jwt"
	mcpConfig.ReadOnly = true
	systemConfig := models.SystemConfig{AuthMode: "single", MCP: &mcpConfig}
	systemJSON, _ := json.Marshal(systemConfig)
	if err := os.WriteFile(config.SystemConfigFile, systemJSON, 0600); err != nil {
		t.Fatalf("write system config: %v", err)
	}
	data := map[string]interface{}{
		"username": "admin",
		"version":  1,
		"groups": []interface{}{
			map[string]interface{}{"id": "g1", "title": "E2E Group", "items": []interface{}{}},
		},
		"widgets": []interface{}{},
	}
	dataJSON, _ := json.Marshal(data)
	if err := os.WriteFile(filepath.Join(temp, "data.json"), dataJSON, 0600); err != nil {
		t.Fatalf("write data: %v", err)
	}

	now := time.Now()
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"username": "admin",
		"exp":      now.Add(time.Hour).Unix(),
	}).SignedString(config.SecretKey)
	if err != nil {
		t.Fatalf("sign JWT: %v", err)
	}

	gin.SetMode(gin.TestMode)
	router := gin.New()
	api := router.Group("/api")
	NewServer().RegisterRoutes(api, api.Group("/"))
	server := httptest.NewServer(router)
	defer server.Close()

	configPath := filepath.Join(temp, "mcporter.json")
	mcporterConfig := fmt.Sprintf(`{
  "mcpServers": {
    "flatnas": {
      "url": %q,
      "headers": {"Authorization": "Bearer ${FLATNAS_MCP_TOKEN}"}
    }
  }
}`, server.URL+"/api/mcp")
	if err := os.WriteFile(configPath, []byte(mcporterConfig), 0600); err != nil {
		t.Fatalf("write mcporter config: %v", err)
	}

	env := append(os.Environ(),
		"FLATNAS_MCP_TOKEN="+token,
		"NO_PROXY=127.0.0.1,localhost",
	)
	run := func(args ...string) string {
		cmd := exec.Command(mcporter, append([]string{"--config", configPath}, args...)...)
		cmd.Env = env
		output, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("mcporter %s failed: %v\n%s", strings.Join(args, " "), err, string(output))
		}
		return string(output)
	}

	listOutput := run("list", "flatnas", "--json")
	if !strings.Contains(listOutput, "flatnas_status") {
		t.Fatalf("tools/list did not expose flatnas_status:\n%s", listOutput)
	}

	callOutput := run("call", "flatnas.flatnas_status", "--output", "json")
	if !strings.Contains(callOutput, "groups") && !strings.Contains(callOutput, "version") {
		t.Fatalf("flatnas_status returned unexpected output:\n%s", callOutput)
	}
}
