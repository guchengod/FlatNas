package mcp

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"

	"flatnasgo-backend/models"

	"github.com/gin-gonic/gin"
)

const defaultProtocolVersion = "2025-06-18"

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

func (s *Server) RegisterRoutes(api *gin.RouterGroup, authorized *gin.RouterGroup) {
	api.POST("/mcp", AuthMiddleware(), s.HandleMCP)
	api.GET("/mcp", func(c *gin.Context) {
		c.Status(http.StatusMethodNotAllowed)
	})
	authorized.GET("/mcp/tokens", s.HandleListTokens)
	authorized.POST("/mcp/tokens", s.HandleCreateToken)
	authorized.DELETE("/mcp/tokens/:id", s.HandleRevokeToken)
	authorized.DELETE("/mcp/tokens/:id/permanent", s.HandleDeleteToken)
	authorized.GET("/mcp/runtime", s.HandleRuntime)
}

func (s *Server) HandleRuntime(c *gin.Context) {
	cfg, err := loadSystemConfig()
	mcpCfg := models.DefaultMCPConfig()
	if err == nil && cfg.MCP != nil {
		mcpCfg = models.NormalizeMCPConfig(*cfg.MCP)
	}
	forced := strings.TrimSpace(os.Getenv("FLATNAS_MCP_DISABLED")) == "1"
	c.JSON(http.StatusOK, gin.H{
		"forcedDisabled": forced,
		"enabled":        mcpCfg.Enabled,
		"authMode":       mcpCfg.AuthMode,
	})
}

func (s *Server) HandleMCP(c *gin.Context) {
	body, err := io.ReadAll(io.LimitReader(c.Request.Body, 2<<20))
	if err != nil {
		c.JSON(http.StatusOK, rpcFailure(nil, -32700, "parse error", nil))
		return
	}
	var request rpcRequest
	if err := json.Unmarshal(body, &request); err != nil {
		c.JSON(http.StatusOK, rpcFailure(nil, -32700, "parse error", nil))
		return
	}
	if request.JSONRPC != "2.0" || strings.TrimSpace(request.Method) == "" {
		c.JSON(http.StatusOK, rpcFailure(request.ID, -32600, "invalid request", nil))
		return
	}
	if len(request.ID) == 0 || string(request.ID) == "null" {
		c.Status(http.StatusAccepted)
		return
	}

	switch request.Method {
	case "initialize":
		c.JSON(http.StatusOK, rpcSuccess(request.ID, s.initializeResult(request.Params)))
	case "ping":
		c.JSON(http.StatusOK, rpcSuccess(request.ID, map[string]interface{}{}))
	case "tools/list":
		c.JSON(http.StatusOK, rpcSuccess(request.ID, s.toolsListResult(c)))
	case "tools/call":
		c.JSON(http.StatusOK, s.toolsCallResult(c, request.ID, request.Params))
	default:
		c.JSON(http.StatusOK, rpcFailure(request.ID, -32601, "method not found", nil))
	}
}

func (s *Server) initializeResult(params json.RawMessage) map[string]interface{} {
	version := defaultProtocolVersion
	if len(params) > 0 {
		var input struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		if json.Unmarshal(params, &input) == nil {
			value := strings.TrimSpace(input.ProtocolVersion)
			if value != "" && len(value) <= 32 {
				version = value
			}
		}
	}
	return map[string]interface{}{
		"protocolVersion": version,
		"capabilities": map[string]interface{}{
			"tools": map[string]interface{}{"listChanged": false},
		},
		"serverInfo": map[string]interface{}{
			"name":    "flatnas",
			"version": "1.0.0",
		},
		"instructions": "FlatNAS MCP server. Read tools are available by default. Write and destructive tools require configuration and token scopes.",
	}
}

func (s *Server) toolsListResult(c *gin.Context) map[string]interface{} {
	tools := s.visibleTools(c)
	items := make([]map[string]interface{}, 0, len(tools))
	for _, tool := range tools {
		annotations := map[string]interface{}{
			"readOnlyHint":    tool.ReadOnly,
			"destructiveHint": tool.Destructive,
			"openWorldHint":   tool.OpenWorld,
		}
		items = append(items, map[string]interface{}{
			"name":        tool.Name,
			"description": tool.Description,
			"inputSchema": tool.InputSchema,
			"annotations": annotations,
		})
	}
	return map[string]interface{}{"tools": items}
}

func (s *Server) toolsCallResult(c *gin.Context, id json.RawMessage, params json.RawMessage) map[string]interface{} {
	var input struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	if err := json.Unmarshal(params, &input); err != nil || strings.TrimSpace(input.Name) == "" {
		return rpcFailure(id, -32602, "invalid params", nil)
	}
	if input.Arguments == nil {
		input.Arguments = map[string]interface{}{}
	}
	tool, ok := s.findTool(input.Name)
	if !ok {
		return rpcFailure(id, -32602, "unknown tool", nil)
	}
	result, toolErr := s.executeTool(c, tool, input.Arguments)
	if toolErr != nil {
		payload := map[string]interface{}{
			"ok":    false,
			"error": toolErr,
		}
		return rpcSuccess(id, map[string]interface{}{
			"content":           []map[string]interface{}{{"type": "text", "text": toolErr.Message}},
			"structuredContent": payload,
			"isError":           true,
		})
	}
	text := summarizeResult(result)
	return rpcSuccess(id, map[string]interface{}{
		"content":           []map[string]interface{}{{"type": "text", "text": text}},
		"structuredContent": result,
		"isError":           false,
	})
}

func summarizeResult(result interface{}) string {
	data, err := json.Marshal(result)
	if err != nil {
		return "ok"
	}
	if len(data) > 4000 {
		data = append(data[:4000], []byte("…")...)
	}
	return string(data)
}

func rpcSuccess(id json.RawMessage, result interface{}) map[string]interface{} {
	return map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      rawID(id),
		"result":  result,
	}
}

func rpcFailure(id json.RawMessage, code int, message string, data interface{}) map[string]interface{} {
	return map[string]interface{}{
		"jsonrpc": "2.0",
		"id":      rawID(id),
		"error":   rpcError{Code: code, Message: message, Data: data},
	}
}

func rawID(id json.RawMessage) interface{} {
	if len(id) == 0 {
		return nil
	}
	return json.RawMessage(id)
}

func (s *Server) HandleListTokens(c *gin.Context) {
	tokens, err := ListTokens(c.GetString("username"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read tokens"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"tokens": tokens})
}

func (s *Server) HandleCreateToken(c *gin.Context) {
	var payload struct {
		Name          string   `json:"name"`
		Scopes        []string `json:"scopes"`
		ExpiresAtDays int      `json:"expiresAtDays"`
		Password      string   `json:"password"`
	}
	if err := c.ShouldBindJSON(&payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	cfg, err := loadSystemConfig()
	if err != nil || cfg.MCP == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MCP config unavailable"})
		return
	}
	if !cfg.MCP.Enabled {
		c.JSON(http.StatusForbidden, gin.H{"error": "mcp_disabled"})
		return
	}
	if cfg.MCP.AuthMode != "token" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "token auth is not enabled"})
		return
	}
	username := c.GetString("username")
	if err := verifyPassword(username, payload.Password, cfg); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password incorrect"})
		return
	}
	ttl := payload.ExpiresAtDays
	if ttl == 0 {
		ttl = models.NormalizeMCPConfig(*cfg.MCP).DefaultTokenTTLDays
	}
	raw, info, err := CreateToken(username, payload.Name, payload.Scopes, ttl)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"success":   true,
		"token":     raw,
		"tokenInfo": info,
	})
}

func (s *Server) HandleRevokeToken(c *gin.Context) {
	var payload struct {
		Password string `json:"password"`
	}
	_ = c.ShouldBindJSON(&payload)
	cfg, err := loadSystemConfig()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MCP config unavailable"})
		return
	}
	username := c.GetString("username")
	if err := verifyPassword(username, payload.Password, cfg); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password incorrect"})
		return
	}
	if err := RevokeToken(username, c.Param("id")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "token not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "revoked": true})
}

func (s *Server) HandleDeleteToken(c *gin.Context) {
	var payload struct {
		Password string `json:"password"`
	}
	_ = c.ShouldBindJSON(&payload)
	cfg, err := loadSystemConfig()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "MCP config unavailable"})
		return
	}
	username := c.GetString("username")
	if err := verifyPassword(username, payload.Password, cfg); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "password incorrect"})
		return
	}
	if err := DeleteToken(username, c.Param("id")); err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "not found") {
			status = http.StatusNotFound
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "deleted": true})
}
