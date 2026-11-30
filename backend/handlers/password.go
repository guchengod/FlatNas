package handlers

import (
	"crypto/subtle"
	"errors"
	"path/filepath"
	"strings"

	"flatnasgo-backend/config"
	"flatnasgo-backend/models"
	"flatnasgo-backend/utils"

	"golang.org/x/crypto/bcrypt"
)

func verifyAdminPassword(username, password string, cfg models.SystemConfig) error {
	username = strings.TrimSpace(username)
	if username != "admin" || password == "" {
		return errors.New("invalid credentials")
	}
	file := filepath.Join(config.UsersDir, "admin.json")
	if cfg.AuthMode == "single" {
		file = filepath.Join(config.DataDir, "data.json")
	}
	var data map[string]interface{}
	if err := utils.ReadJSON(file, &data); err != nil {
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
