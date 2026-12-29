package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseValidConfigAndDefaults(t *testing.T) {
	input := strings.Join([]string{
		"members:",
		"  - name: Jan Kowalski",
		"    aliases:",
		"      - Jan Kowalski",
		`      - "@jankowalski"`,
		`    phone: "+48500111222"`,
		"  - name: Anna Nowak",
		"    expected_amount: 140.5",
		"    aliases:",
		"      - Anna Nowak",
		"      - medicover ania",
		`    phone: "+48600333444"`,
	}, "\n")
	cfg, err := Parse([]byte(input))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.Members) != 2 {
		t.Fatalf("expected 2 members, got %d", len(cfg.Members))
	}
	if cfg.Members[0].ExpectedAmount != DefaultExpectedAmount {
		t.Fatalf("expected default amount %.2f, got %.2f", DefaultExpectedAmount, cfg.Members[0].ExpectedAmount)
	}
	if cfg.Members[1].ExpectedAmount != 140.5 {
		t.Fatalf("expected amount 140.5, got %.2f", cfg.Members[1].ExpectedAmount)
	}
}

func TestParseValidationErrors(t *testing.T) {
	cases := []struct {
		name string
		yaml string
	}{
		{
			name: "empty members",
			yaml: "members: []\n",
		},
		{
			name: "invalid phone",
			yaml: "members:\n  - name: Jan\n    aliases: [jan]\n    phone: '500111222'\n",
		},
		{
			name: "non-positive amount",
			yaml: "members:\n  - name: Jan\n    expected_amount: 0\n    aliases: [jan]\n    phone: '+48500111222'\n",
		},
		{
			name: "empty aliases",
			yaml: "members:\n  - name: Jan\n    aliases: ['  ']\n    phone: '+48500111222'\n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Parse([]byte(tc.yaml)); err == nil {
				t.Fatalf("expected validation error for case %s", tc.name)
			}
		})
	}
}

func TestLoadInlineYAMLPrecedence(t *testing.T) {
	inline := strings.Join([]string{
		"members:",
		"  - name: Inline User",
		"    aliases: [inline]",
		`    phone: "+48500111222"`,
	}, "\n")
	cfg, err := Load("nonexistent.yaml", false, inline)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Members[0].Name != "Inline User" {
		t.Fatalf("expected Inline User, got %s", cfg.Members[0].Name)
	}
}

func TestLoadDotEnv(t *testing.T) {
	dir := t.TempDir()
	envPath := filepath.Join(dir, ".env")
	content := "# comment\nTEST_DOTENV_A=hello\nexport TEST_DOTENV_B=\"world\"\n"
	if err := os.WriteFile(envPath, []byte(content), 0o600); err != nil {
		t.Fatalf("write env file: %v", err)
	}

	t.Setenv("TEST_DOTENV_A", "preset")
	if err := LoadDotEnv(envPath); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := os.Getenv("TEST_DOTENV_A"); got != "preset" {
		t.Fatalf("expected existing env to stay preset, got %q", got)
	}
	if got := os.Getenv("TEST_DOTENV_B"); got != "world" {
		t.Fatalf("expected TEST_DOTENV_B=world, got %q", got)
	}
}

func TestResolveEnableBankingPrivateKeyFromFile(t *testing.T) {
	dir := t.TempDir()
	pemPath := filepath.Join(dir, "key.pem")
	pemBody := "-----BEGIN PRIVATE KEY-----\nTEST\n-----END PRIVATE KEY-----\n"
	if err := os.WriteFile(pemPath, []byte(pemBody), 0o600); err != nil {
		t.Fatalf("write pem: %v", err)
	}

	s1 := Settings{EnableBankingPrivateKey: pemPath}
	got, err := s1.ResolveEnableBankingPrivateKey()
	if err != nil || got != pemBody {
		t.Fatalf("expected key from ENABLE_BANKING_PRIVATE_KEY path, got %q err=%v", got, err)
	}

	s2 := Settings{EnableBankingPrivateKeyPath: pemPath}
	got, err = s2.ResolveEnableBankingPrivateKey()
	if err != nil || got != pemBody {
		t.Fatalf("expected key from ENABLE_BANKING_PRIVATE_KEY_PATH, got %q err=%v", got, err)
	}
}
