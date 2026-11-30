package mcp

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"flatnasgo-backend/config"
	"flatnasgo-backend/models"

	"github.com/gin-gonic/gin"
)

func TestMCPInitializeAndToolsList(t *testing.T) {
	gin.SetMode(gin.TestMode)
	server := NewServer()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/mcp", bytes.NewReader([]byte(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
	)))
	c.Set("mcp_config", models.MCPConfig{Enabled: true, AuthMode: "token", ReadOnly: true})
	c.Set("mcp_username", "admin")
	c.Set("mcp_scopes", []string{"read"})
	server.HandleMCP(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("initialize status = %d", rec.Code)
	}
	var initResponse struct {
		Result struct {
			ServerInfo struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &initResponse); err != nil {
		t.Fatalf("decode initialize: %v", err)
	}
	if initResponse.Result.ServerInfo.Name != "flatnas" {
		t.Fatalf("server name = %q", initResponse.Result.ServerInfo.Name)
	}

	rec = httptest.NewRecorder()
	c, _ = gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/mcp", bytes.NewReader([]byte(
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
	)))
	c.Set("mcp_config", models.MCPConfig{Enabled: true, AuthMode: "token", ReadOnly: true})
	c.Set("mcp_username", "admin")
	c.Set("mcp_scopes", []string{"read"})
	server.HandleMCP(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("tools/list status = %d", rec.Code)
	}
	var listResponse struct {
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listResponse); err != nil {
		t.Fatalf("decode tools/list: %v", err)
	}
	names := make(map[string]bool)
	for _, tool := range listResponse.Result.Tools {
		names[tool.Name] = true
	}
	for _, expected := range []string{"flatnas_status", "flatnas_list_projects", "flatnas_get_card"} {
		if !names[expected] {
			t.Fatalf("missing read tool %s", expected)
		}
	}
	for _, hidden := range []string{"flatnas_delete_project", "flatnas_add_project"} {
		if names[hidden] {
			t.Fatalf("read-only tools/list exposed %s", hidden)
		}
	}
}

func TestTokenLifecycleDoesNotPersistBearer(t *testing.T) {
	oldDataDir := config.DataDir
	oldSecret := config.SecretKey
	config.DataDir = t.TempDir()
	config.SecretKey = []byte("test-secret")
	t.Cleanup(func() {
		config.DataDir = oldDataDir
		config.SecretKey = oldSecret
	})

	raw, public, err := CreateToken("admin", "test", []string{"read", "write"}, 30)
	if err != nil {
		t.Fatalf("CreateToken: %v", err)
	}
	if raw == "" || public.ID == "" {
		t.Fatal("empty token result")
	}
	stored, err := os.ReadFile(tokenFilePath())
	if err != nil {
		t.Fatalf("read token file: %v", err)
	}
	if strings.Contains(string(stored), raw) {
		t.Fatal("bearer token was persisted")
	}
	record, err := AuthenticateToken(raw)
	if err != nil {
		t.Fatalf("AuthenticateToken: %v", err)
	}
	if record.ID != public.ID {
		t.Fatalf("record id = %q, want %q", record.ID, public.ID)
	}
	if err := RevokeToken("admin", public.ID); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if _, err := AuthenticateToken(raw); err == nil {
		t.Fatal("revoked token still authenticates")
	}
}
