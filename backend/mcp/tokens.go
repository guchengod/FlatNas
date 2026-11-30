package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"flatnasgo-backend/config"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const tokenPrefix = "fnmcp_"

var (
	tokenMu        sync.Mutex
	ErrTokenAbsent = errors.New("token is required")
	ErrTokenBad    = errors.New("token is invalid")
	ErrTokenGone   = errors.New("token is expired or revoked")
)

// TokenRecord contains only non-secret metadata. The bearer value is a signed
// JWT and is never persisted; only its jti and policy are stored here.
type TokenRecord struct {
	ID         string   `json:"id"`
	Username   string   `json:"username"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"createdAt"`
	ExpiresAt  int64    `json:"expiresAt"`
	LastUsedAt int64    `json:"lastUsedAt,omitempty"`
	RevokedAt  int64    `json:"revokedAt,omitempty"`
}

type PublicToken struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Prefix     string   `json:"prefix"`
	Scopes     []string `json:"scopes"`
	CreatedAt  int64    `json:"createdAt"`
	ExpiresAt  int64    `json:"expiresAt"`
	LastUsedAt int64    `json:"lastUsedAt,omitempty"`
	RevokedAt  int64    `json:"revokedAt,omitempty"`
}

type tokenFile struct {
	Tokens []TokenRecord `json:"tokens"`
}

func tokenFilePath() string {
	return filepath.Join(config.DataDir, "mcp_tokens.json")
}

func loadTokenFileLocked() (tokenFile, error) {
	var file tokenFile
	data, err := os.ReadFile(tokenFilePath())
	if err != nil {
		if os.IsNotExist(err) {
			return file, nil
		}
		return file, err
	}
	if len(data) == 0 {
		return file, nil
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return file, err
	}
	return file, nil
}

func saveTokenFileLocked(file tokenFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}
	path := tokenFilePath()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return err
	}
	return os.Chmod(path, 0600)
}

func normalizeScopes(raw []string) ([]string, error) {
	allowed := map[string]struct{}{
		"read": {}, "write": {}, "icons": {}, "destructive": {},
	}
	seen := make(map[string]struct{}, len(raw))
	scopes := make([]string, 0, len(raw))
	for _, item := range raw {
		scope := strings.ToLower(strings.TrimSpace(item))
		if _, ok := allowed[scope]; !ok {
			return nil, errors.New("invalid scope: " + scope)
		}
		if _, ok := seen[scope]; ok {
			continue
		}
		seen[scope] = struct{}{}
		scopes = append(scopes, scope)
	}
	if len(scopes) == 0 {
		return nil, errors.New("at least one scope is required")
	}
	sort.Strings(scopes)
	return scopes, nil
}

func tokenPublic(record TokenRecord) PublicToken {
	return PublicToken{
		ID:         record.ID,
		Name:       record.Name,
		Prefix:     record.Prefix,
		Scopes:     append([]string(nil), record.Scopes...),
		CreatedAt:  record.CreatedAt,
		ExpiresAt:  record.ExpiresAt,
		LastUsedAt: record.LastUsedAt,
		RevokedAt:  record.RevokedAt,
	}
}

func CreateToken(username string, name string, scopes []string, ttlDays int) (string, PublicToken, error) {
	username = cleanUsername(username)
	name = strings.TrimSpace(name)
	if !validUsername(username) {
		return "", PublicToken{}, errors.New("invalid username")
	}
	if name == "" || len(name) > 64 {
		return "", PublicToken{}, errors.New("token name must be between 1 and 64 characters")
	}
	if ttlDays < 1 || ttlDays > 365 {
		return "", PublicToken{}, errors.New("token ttl must be between 1 and 365 days")
	}
	normalizedScopes, err := normalizeScopes(scopes)
	if err != nil {
		return "", PublicToken{}, err
	}

	now := time.Now()
	record := TokenRecord{
		ID:        uuid.NewString(),
		Username:  username,
		Name:      name,
		Scopes:    normalizedScopes,
		CreatedAt: now.Unix(),
		ExpiresAt: now.AddDate(0, 0, ttlDays).Unix(),
	}
	claims := jwt.MapClaims{
		"sub":    username,
		"jti":    record.ID,
		"scopes": normalizedScopes,
		"aud":    "flatnas-mcp",
		"iat":    now.Unix(),
		"exp":    record.ExpiresAt,
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString([]byte(config.GetSecretKeyString()))
	if err != nil {
		return "", PublicToken{}, err
	}
	raw := tokenPrefix + signed
	record.Prefix = tokenPrefix + record.ID[:8]

	tokenMu.Lock()
	defer tokenMu.Unlock()
	file, err := loadTokenFileLocked()
	if err != nil {
		return "", PublicToken{}, err
	}
	file.Tokens = append(file.Tokens, record)
	if err := saveTokenFileLocked(file); err != nil {
		return "", PublicToken{}, err
	}
	return raw, tokenPublic(record), nil
}

func AuthenticateToken(raw string) (TokenRecord, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return TokenRecord{}, ErrTokenAbsent
	}
	if !strings.HasPrefix(raw, tokenPrefix) {
		return TokenRecord{}, ErrTokenBad
	}
	signed := strings.TrimPrefix(raw, tokenPrefix)
	parsed, err := jwt.Parse(
		signed,
		func(token *jwt.Token) (interface{}, error) {
			if token.Method == nil || token.Method.Alg() != jwt.SigningMethodHS256.Alg() {
				return nil, errors.New("unexpected signing method")
			}
			return []byte(config.GetSecretKeyString()), nil
		},
		jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}),
	)
	if err != nil || parsed == nil || !parsed.Valid {
		return TokenRecord{}, ErrTokenBad
	}
	claims, ok := parsed.Claims.(jwt.MapClaims)
	if !ok {
		return TokenRecord{}, ErrTokenBad
	}
	jti, _ := claims["jti"].(string)
	subject, _ := claims["sub"].(string)
	if jti == "" || !validUsername(subject) {
		return TokenRecord{}, ErrTokenBad
	}

	tokenMu.Lock()
	defer tokenMu.Unlock()
	file, err := loadTokenFileLocked()
	if err != nil {
		return TokenRecord{}, err
	}
	now := time.Now().Unix()
	for i := range file.Tokens {
		record := &file.Tokens[i]
		if record.ID != jti {
			continue
		}
		if record.Username != subject {
			return TokenRecord{}, ErrTokenBad
		}
		if record.RevokedAt != 0 || record.ExpiresAt <= now {
			return *record, ErrTokenGone
		}
		if now-record.LastUsedAt >= 60 {
			record.LastUsedAt = now
			_ = saveTokenFileLocked(file)
		}
		return *record, nil
	}
	return TokenRecord{}, ErrTokenBad
}

func ListTokens(username string) ([]PublicToken, error) {
	username = cleanUsername(username)
	if !validUsername(username) {
		return nil, errors.New("invalid username")
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	file, err := loadTokenFileLocked()
	if err != nil {
		return nil, err
	}
	result := make([]PublicToken, 0)
	for _, record := range file.Tokens {
		if record.Username != username {
			continue
		}
		result = append(result, tokenPublic(record))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CreatedAt > result[j].CreatedAt })
	return result, nil
}

func RevokeToken(username, id string) error {
	username = cleanUsername(username)
	id = strings.TrimSpace(id)
	if !validUsername(username) || id == "" {
		return errors.New("invalid token id")
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	file, err := loadTokenFileLocked()
	if err != nil {
		return err
	}
	for i := range file.Tokens {
		record := &file.Tokens[i]
		if record.ID != id || record.Username != username {
			continue
		}
		if record.RevokedAt == 0 {
			record.RevokedAt = time.Now().Unix()
			return saveTokenFileLocked(file)
		}
		return nil
	}
	return errors.New("token not found")
}

func DeleteToken(username, id string) error {
	username = cleanUsername(username)
	id = strings.TrimSpace(id)
	if !validUsername(username) || id == "" {
		return errors.New("invalid token id")
	}
	tokenMu.Lock()
	defer tokenMu.Unlock()
	file, err := loadTokenFileLocked()
	if err != nil {
		return err
	}
	for i := range file.Tokens {
		record := &file.Tokens[i]
		if record.ID != id || record.Username != username {
			continue
		}
		if record.RevokedAt == 0 {
			return errors.New("token must be revoked before deletion")
		}
		file.Tokens = append(file.Tokens[:i], file.Tokens[i+1:]...)
		return saveTokenFileLocked(file)
	}
	return errors.New("token not found")
}
