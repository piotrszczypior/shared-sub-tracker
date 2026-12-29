package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	DefaultEnableBankingBaseURL = "https://api.enablebanking.com"
	DefaultGitHubAPIBaseURL     = "https://api.github.com"
	DefaultGistFilename         = "reminders.json"
)

type Settings struct {
	Disabled                    bool
	EnableBankingAppID          string
	EnableBankingPrivateKey     string
	EnableBankingPrivateKeyPath string
	EnableBankingRedirectURL    string
	AccountUID                  string
	EnableBankingBaseURL        string
	GistID                      string
	GistToken                   string
	GistFilename                string
	GitHubAPIBaseURL            string
	AdminPhone                  string
	MembersConfigYAML           string
	MessagesConfigYAML          string
}

func LoadDotEnv(path string) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("open env file: %w", err)
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		idx := strings.IndexByte(line, '=')
		if idx <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:idx])
		val := strings.TrimSpace(line[idx+1:])
		if len(val) >= 2 {
			if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
				val = val[1 : len(val)-1]
			}
		}
		if key == "" {
			continue
		}
		if _, exists := os.LookupEnv(key); !exists {
			if err := os.Setenv(key, val); err != nil {
				return fmt.Errorf("set env %s: %w", key, err)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Errorf("scan env file: %w", err)
	}
	return nil
}

func LoadSettings() Settings {
	return Settings{
		Disabled:                    isTrackerDisabled(),
		EnableBankingAppID:          strings.TrimSpace(os.Getenv("ENABLE_BANKING_APP_ID")),
		EnableBankingPrivateKey:     strings.TrimSpace(os.Getenv("ENABLE_BANKING_PRIVATE_KEY")),
		EnableBankingPrivateKeyPath: strings.TrimSpace(os.Getenv("ENABLE_BANKING_PRIVATE_KEY_PATH")),
		EnableBankingRedirectURL:    strings.TrimSpace(os.Getenv("ENABLE_BANKING_REDIRECT_URL")),
		AccountUID:                  strings.TrimSpace(os.Getenv("ACCOUNT_UID")),
		EnableBankingBaseURL:        envOrDefault("ENABLE_BANKING_BASE_URL", DefaultEnableBankingBaseURL),
		GistID:                      strings.TrimSpace(os.Getenv("GIST_ID")),
		GistToken:                   strings.TrimSpace(os.Getenv("GIST_TOKEN")),
		GistFilename:                envOrDefault("GIST_FILENAME", DefaultGistFilename),
		GitHubAPIBaseURL:            envOrDefault("GITHUB_API_BASE_URL", DefaultGitHubAPIBaseURL),
		AdminPhone:                  strings.TrimSpace(os.Getenv("ADMIN_PHONE")),
		MembersConfigYAML:           os.Getenv("MEMBERS_CONFIG_YAML"),
		MessagesConfigYAML:          os.Getenv("MESSAGES_CONFIG_YAML"),
	}
}

func (s Settings) ValidateAuth() error {
	var missing []string
	if s.EnableBankingAppID == "" {
		missing = append(missing, "ENABLE_BANKING_APP_ID")
	}
	if s.EnableBankingPrivateKey == "" && s.EnableBankingPrivateKeyPath == "" {
		missing = append(missing, "ENABLE_BANKING_PRIVATE_KEY (or ENABLE_BANKING_PRIVATE_KEY_PATH)")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required bank environment variables: %s", strings.Join(missing, ", "))
	}
	return nil
}

func (s Settings) ResolveEnableBankingPrivateKey() (string, error) {
	if s.EnableBankingPrivateKey != "" {
		if !strings.Contains(s.EnableBankingPrivateKey, "-----BEGIN") {
			if data, err := os.ReadFile(s.EnableBankingPrivateKey); err == nil {
				return string(data), nil
			}
		}
		return s.EnableBankingPrivateKey, nil
	}
	if s.EnableBankingPrivateKeyPath != "" {
		data, err := os.ReadFile(s.EnableBankingPrivateKeyPath)
		if err != nil {
			return "", fmt.Errorf("read ENABLE_BANKING_PRIVATE_KEY_PATH %q: %w", s.EnableBankingPrivateKeyPath, err)
		}
		return string(data), nil
	}
	return "", errors.New("missing ENABLE_BANKING_PRIVATE_KEY or ENABLE_BANKING_PRIVATE_KEY_PATH")
}

func (s Settings) ValidateBank() error {
	var missing []string
	if s.EnableBankingAppID == "" {
		missing = append(missing, "ENABLE_BANKING_APP_ID")
	}
	if s.EnableBankingPrivateKey == "" && s.EnableBankingPrivateKeyPath == "" {
		missing = append(missing, "ENABLE_BANKING_PRIVATE_KEY (or ENABLE_BANKING_PRIVATE_KEY_PATH)")
	}
	if s.AccountUID == "" {
		missing = append(missing, "ACCOUNT_UID")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required bank environment variables: %s", strings.Join(missing, ", "))
	}
	return nil
}

func (s Settings) ValidateGist() error {
	var missing []string
	if s.GistID == "" {
		missing = append(missing, "GIST_ID")
	}
	if s.GistToken == "" {
		missing = append(missing, "GIST_TOKEN")
	}
	if len(missing) > 0 {
		return fmt.Errorf("missing required gist environment variables: %s", strings.Join(missing, ", "))
	}
	return nil
}

func (s Settings) ValidateAdminPhone() error {
	if s.AdminPhone == "" {
		return errors.New("missing required environment variable: ADMIN_PHONE")
	}
	if !ValidateE164(s.AdminPhone) {
		return fmt.Errorf("invalid ADMIN_PHONE format: expected E.164 format (e.g. +48500111222)")
	}
	return nil
}

func isTrackerDisabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TRACKER_DISABLED"))) {
	case "true", "1", "yes", "on":
		return true
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv("TRACKER_ENABLED"))) {
	case "false", "0", "no", "off":
		return true
	}
	return false
}

func envOrDefault(key, fallback string) string {
	val := strings.TrimSpace(os.Getenv(key))
	if val == "" {
		return fallback
	}
	return val
}
