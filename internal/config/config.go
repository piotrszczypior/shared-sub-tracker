package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

const DefaultExpectedAmount = 125.0

type Member struct {
	Name           string
	ExpectedAmount float64
	Aliases        []string
	Phone          string
}

type Config struct {
	Members []Member
}

type rawMember struct {
	Name           string   `yaml:"name"`
	ExpectedAmount *float64 `yaml:"expected_amount"`
	Aliases        []string `yaml:"aliases"`
	Phone          string   `yaml:"phone"`
}

type rawConfig struct {
	Members []rawMember `yaml:"members"`
}

func Load(path string, explicitPath bool, inlineYAML string) (*Config, error) {
	if !explicitPath && strings.TrimSpace(inlineYAML) != "" {
		return parseInline(inlineYAML)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !explicitPath && errors.Is(err, os.ErrNotExist) && strings.TrimSpace(inlineYAML) != "" {
			return parseInline(inlineYAML)
		}
		return nil, fmt.Errorf("read config %q: %w", path, err)
	}
	return Parse(data)
}

func parseInline(inlineYAML string) (*Config, error) {
	cfg, err := Parse([]byte(inlineYAML))
	if err == nil {
		return cfg, nil
	}
	decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(inlineYAML))
	if decErr != nil {
		return nil, err
	}
	return Parse(decoded)
}

func Parse(data []byte) (*Config, error) {
	var raw rawConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse config yaml: %w", err)
	}
	if len(raw.Members) == 0 {
		return nil, errors.New("config must define at least one member")
	}

	members := make([]Member, 0, len(raw.Members))
	for i, rm := range raw.Members {
		name := strings.TrimSpace(rm.Name)
		if name == "" {
			return nil, fmt.Errorf("member[%d]: name is required", i)
		}

		expected := DefaultExpectedAmount
		if rm.ExpectedAmount != nil {
			expected = *rm.ExpectedAmount
		}
		if expected <= 0 {
			return nil, fmt.Errorf("member[%d] (%s): expected_amount must be positive", i, name)
		}

		aliases := make([]string, 0, len(rm.Aliases))
		for _, a := range rm.Aliases {
			trimmed := strings.TrimSpace(a)
			if trimmed != "" {
				aliases = append(aliases, trimmed)
			}
		}
		if len(aliases) == 0 {
			return nil, fmt.Errorf("member[%d] (%s): at least one non-empty alias is required", i, name)
		}

		phone := strings.TrimSpace(rm.Phone)
		if !ValidateE164(phone) {
			return nil, fmt.Errorf("member[%d] (%s): phone must be in E.164 format (e.g. +48500111222)", i, name)
		}

		members = append(members, Member{
			Name:           name,
			ExpectedAmount: expected,
			Aliases:        aliases,
			Phone:          phone,
		})
	}

	return &Config{Members: members}, nil
}

func ValidateE164(phone string) bool {
	if len(phone) < 8 || len(phone) > 16 || phone[0] != '+' {
		return false
	}
	if phone[1] < '1' || phone[1] > '9' {
		return false
	}
	for i := 1; i < len(phone); i++ {
		if phone[i] < '0' || phone[i] > '9' {
			return false
		}
	}
	return true
}
