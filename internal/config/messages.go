package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type Messages struct {
	Remind         string `yaml:"remind"`
	AdminAlert     string `yaml:"admin_alert"`
	ConsentExpired string `yaml:"consent_expired"`
}

type wrappedMessages struct {
	Messages *Messages `yaml:"messages"`
}

func LoadMessages(path string, explicitPath bool, inlineYAML string) (Messages, error) {
	if !explicitPath && strings.TrimSpace(inlineYAML) != "" {
		return parseInlineMessages(inlineYAML)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if !explicitPath && errors.Is(err, os.ErrNotExist) && strings.TrimSpace(inlineYAML) != "" {
			return parseInlineMessages(inlineYAML)
		}
		return Messages{}, fmt.Errorf("read messages config %q: %w", path, err)
	}
	return ParseMessages(data)
}

func parseInlineMessages(inlineYAML string) (Messages, error) {
	msgs, err := ParseMessages([]byte(inlineYAML))
	if err == nil {
		return msgs, nil
	}
	decoded, decErr := base64.StdEncoding.DecodeString(strings.TrimSpace(inlineYAML))
	if decErr != nil {
		return Messages{}, err
	}
	return ParseMessages(decoded)
}

func ParseMessages(data []byte) (Messages, error) {
	var wrapped wrappedMessages
	if err := yaml.Unmarshal(data, &wrapped); err != nil {
		return Messages{}, fmt.Errorf("parse messages yaml: %w", err)
	}

	var msgs Messages
	if wrapped.Messages != nil {
		msgs = *wrapped.Messages
	} else {
		if err := yaml.Unmarshal(data, &msgs); err != nil {
			return Messages{}, fmt.Errorf("parse messages yaml: %w", err)
		}
	}

	msgs.Remind = strings.TrimSpace(msgs.Remind)
	msgs.AdminAlert = strings.TrimSpace(msgs.AdminAlert)
	msgs.ConsentExpired = strings.TrimSpace(msgs.ConsentExpired)

	var missing []string
	if msgs.Remind == "" {
		missing = append(missing, "remind")
	}
	if msgs.AdminAlert == "" {
		missing = append(missing, "admin_alert")
	}
	if msgs.ConsentExpired == "" {
		missing = append(missing, "consent_expired")
	}
	if len(missing) > 0 {
		return Messages{}, fmt.Errorf("missing required message templates: %s", strings.Join(missing, ", "))
	}

	return msgs, nil
}
