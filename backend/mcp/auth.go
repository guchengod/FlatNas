package mcp

import (
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"flatnasgo-backend/config"
	"flatnasgo-backend/models"
	"flatnasgo-backend/utils"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

type rateBucket struct {
	count int
	reset time.Time
}

var (
	rateMu      sync.Mutex
	rateBuckets = map[string]*rateBucket{}
)

func allowRate(key string, perMinute int) bool {
	if perMinute <= 0 {
		perMinute = 60
	}
	now := time.Now()
	rateMu.Lock()
	defer rateMu.Unlock()
	if len(rateBuckets) > 4096 {
		for k, bucket := range rateBuckets {
			if bucket.reset.Before(now) {
				delete(rateBuckets, k)
			}
		}
	}
	bucket, ok := rateBuckets[key]
	if !ok || bucket.reset.Before(now) {
		rateBuckets[key] = &rateBucket{count: 1, reset: now.Add(time.Minute)}
		return true
	}
	bucket.count++
	return bucket.count <= perMinute
}

func originAllowed(origin string, allowed []string) bool {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" || len(allowed) == 0 {
		return true
	}
	for _, item := range allowed {
		if strings.EqualFold(strings.TrimRight(strings.TrimSpace(item), "/"), origin) {
			return true
		}
	}
	return false
}

func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if strings.TrimSpace(os.Getenv("FLATNAS_MCP_DISABLED")) == "1" {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}

		sysConfig, err := loadSystemConfig()
		if err != nil || sysConfig.MCP == nil {
			c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{"error": "MCP config unavailable"})
			return
		}
		cfg := models.NormalizeMCPConfig(*sysConfig.MCP)
		if !cfg.Enabled {
			c.AbortWithStatus(http.StatusNotFound)
			return
		}
		if !originAllowed(c.GetHeader("Origin"), cfg.AllowedOrigins) {
			c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "origin_not_allowed"})
			return
		}

		rawAuth := strings.TrimSpace(c.GetHeader("Authorization"))
		if rawAuth == "" || !strings.HasPrefix(strings.ToLower(rawAuth), "bearer ") {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		credential := strings.TrimSpace(rawAuth[len("Bearer "):])
		if credential == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		username := ""
		scopes := []string{"read", "write", "icons", "destructive"}
		tokenID := ""

		switch cfg.AuthMode {
		case "jwt":
			claims, err := parseJWT(credential)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
				return
			}
			username, _ = claims["username"].(string)
			if !validUsername(username) {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
				return
			}
		case "token":
			record, err := AuthenticateToken(credential)
			if err != nil {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
				return
			}
			username = record.Username
			scopes = record.Scopes
			tokenID = record.ID
		default:
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}

		rateKey := tokenID
		if rateKey == "" {
			rateKey = "user:" + username
		}
		if !allowRate(rateKey, cfg.RateLimitPerMinute) {
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "rate_limited"})
			return
		}

		c.Set("mcp_config", cfg)
		c.Set("mcp_username", username)
		c.Set("mcp_scopes", scopes)
		c.Set("mcp_token_id", tokenID)
		c.Next()
	}
}

func parseJWT(raw string) (jwt.MapClaims, error) {
	parsed, err := jwt.Parse(
		raw,
		func(token *jwt.Token) (interface{}, error) {
			if token.Method == nil || token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, errors.New("unexpected signing method")
			}
			return []byte(config.GetSecretKeyString()), nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil || parsed == nil || !parsed.Valid {
		return nil, errors.New("invalid token")
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return nil, errors.New("invalid claims")
	}
	return claims, nil
}

func verifyPassword(username, password string, cfg models.SystemConfig) error {
	username = cleanUsername(username)
	if !validUsername(username) || password == "" {
		return errors.New("invalid credentials")
	}
	var data map[string]interface{}
	if err := utils.ReadJSON(dataFileFor(username, cfg), &data); err != nil {
		return errors.New("invalid credentials")
	}
	stored, _ := data["password"].(string)
	if stored == "" {
		return errors.New("invalid credentials")
	}
	if strings.HasPrefix(stored, "$") {
		if err := bcrypt.CompareHashAndPassword([]byte(stored), []byte(password)); err != nil {
			return errors.New("invalid credentials")
		}
		return nil
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(password)) != 1 {
		return errors.New("invalid credentials")
	}
	return nil
}

func contextUsername(c *gin.Context) string {
	username, _ := c.Get("mcp_username")
	value, _ := username.(string)
	return value
}

func contextConfig(c *gin.Context) models.MCPConfig {
	value, _ := c.Get("mcp_config")
	cfg, _ := value.(models.MCPConfig)
	return models.NormalizeMCPConfig(cfg)
}

func contextScopes(c *gin.Context) []string {
	value, _ := c.Get("mcp_scopes")
	scopes, _ := value.([]string)
	return scopes
}

func hasScope(c *gin.Context, scope string) bool {
	if scope == "" {
		return true
	}
	for _, item := range contextScopes(c) {
		if item == scope {
			return true
		}
	}
	return false
}
