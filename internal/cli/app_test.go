package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func testPrivateKeyPEM(t *testing.T) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	return string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
}

func TestRunRemindDryRunAndLivePublish(t *testing.T) {
	bankServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{
			"transactions": [
				{
					"transaction_id": "1",
					"booking_date": "2026-12-05",
					"status": "BOOK",
					"credit_debit_indicator": "CRDT",
					"transaction_amount": {"amount": "125.00", "currency": "PLN"},
					"debtor": {"name": "Anna Nowak"},
					"remittance_information": ["Medicover"]
				}
			]
		}`))
	}))
	defer bankServer.Close()

	var gistCalls int
	var gistContent string
	gistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gistCalls++
		var body struct {
			Files map[string]struct {
				Content string `json:"content"`
			} `json:"files"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gistContent = body.Files["reminders.json"].Content
		w.WriteHeader(http.StatusOK)
	}))
	defer gistServer.Close()

	t.Setenv("ENABLE_BANKING_BASE_URL", bankServer.URL)
	t.Setenv("ENABLE_BANKING_APP_ID", "app-123")
	t.Setenv("ENABLE_BANKING_PRIVATE_KEY", testPrivateKeyPEM(t))
	t.Setenv("ACCOUNT_UID", "uid-1")
	t.Setenv("GITHUB_API_BASE_URL", gistServer.URL)
	t.Setenv("GIST_ID", "gist-1")
	t.Setenv("GIST_TOKEN", "tok-1")
	t.Setenv("ADMIN_PHONE", "+48500000000")
	t.Setenv("MEMBERS_CONFIG_YAML", strings.Join([]string{
		"members:",
		"  - name: Anna Nowak",
		`    aliases: ["anna nowak"]`,
		`    phone: "+48500111222"`,
		"  - name: Jan Kowalski",
		`    aliases: ["jan kowalski"]`,
		`    phone: "+48500333444"`,
	}, "\n"))

	fixedNow := func() time.Time {
		return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--mode", "remind", "--dry-run"}, &stdout, &stderr, fixedNow, nil)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr.String())
	}
	if gistCalls != 0 {
		t.Fatalf("expected 0 gist updates on dry-run, got %d", gistCalls)
	}
	if !strings.Contains(stdout.String(), "+48500333444") || strings.Contains(stdout.String(), "+48500111222") {
		t.Fatalf("unexpected dry-run stdout: %s", stdout.String())
	}

	stdout.Reset()
	stderr.Reset()
	code = Run(context.Background(), []string{"--mode", "remind"}, &stdout, &stderr, fixedNow, nil)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr.String())
	}
	if gistCalls != 1 {
		t.Fatalf("expected 1 gist update, got %d", gistCalls)
	}
	if !strings.Contains(gistContent, "Jan Kowalski") {
		t.Fatalf("expected Jan Kowalski in gist content: %s", gistContent)
	}
	if strings.Contains(stderr.String(), "+48500333444") || strings.Contains(stderr.String(), "Jan Kowalski") {
		t.Fatalf("expected no PII in live stderr logs, got: %s", stderr.String())
	}
}

func TestRunConsentExpiredPublishesAdminAlert(t *testing.T) {
	bankServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message": "Consent expired"}`))
	}))
	defer bankServer.Close()

	var gistContent string
	gistServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Files map[string]struct {
				Content string `json:"content"`
			} `json:"files"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		gistContent = body.Files["reminders.json"].Content
		w.WriteHeader(http.StatusOK)
	}))
	defer gistServer.Close()

	t.Setenv("ENABLE_BANKING_BASE_URL", bankServer.URL)
	t.Setenv("ENABLE_BANKING_APP_ID", "app-123")
	t.Setenv("ENABLE_BANKING_PRIVATE_KEY", testPrivateKeyPEM(t))
	t.Setenv("ACCOUNT_UID", "uid-1")
	t.Setenv("GITHUB_API_BASE_URL", gistServer.URL)
	t.Setenv("GIST_ID", "gist-1")
	t.Setenv("GIST_TOKEN", "tok-1")
	t.Setenv("ADMIN_PHONE", "+48500000000")
	t.Setenv("MEMBERS_CONFIG_YAML", strings.Join([]string{
		"members:",
		"  - name: Jan Kowalski",
		`    aliases: ["jan kowalski"]`,
		`    phone: "+48500333444"`,
	}, "\n"))

	fixedNow := func() time.Time {
		return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	}

	var stdout, stderr bytes.Buffer
	code := Run(context.Background(), []string{"--mode", "remind"}, &stdout, &stderr, fixedNow, nil)
	if code == 0 {
		t.Fatalf("expected non-zero exit on consent expiration")
	}
	if !strings.Contains(gistContent, "+48500000000") || !strings.Contains(gistContent, "403") {
		t.Fatalf("expected urgent consent alert in gist, got: %s", gistContent)
	}
}

func TestRunDisabledKillSwitch(t *testing.T) {
	var bankCalls int
	bankServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bankCalls++
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bankServer.Close()

	fixedNow := func() time.Time {
		return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	}

	t.Run("flag", func(t *testing.T) {
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"--mode", "remind", "--disabled"}, &stdout, &stderr, fixedNow, nil)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr.String())
		}
		if bankCalls != 0 || !strings.Contains(stderr.String(), "disabled=true") {
			t.Fatalf("expected skipped execution, bankCalls=%d stderr=%s", bankCalls, stderr.String())
		}
	})

	t.Run("TRACKER_ENABLED=false", func(t *testing.T) {
		t.Setenv("TRACKER_ENABLED", "false")
		t.Setenv("ENABLE_BANKING_BASE_URL", bankServer.URL)
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"--mode", "remind"}, &stdout, &stderr, fixedNow, nil)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr.String())
		}
		if bankCalls != 0 || !strings.Contains(stderr.String(), "disabled=true") {
			t.Fatalf("expected skipped execution, bankCalls=%d stderr=%s", bankCalls, stderr.String())
		}
	})

	t.Run("TRACKER_DISABLED=true", func(t *testing.T) {
		t.Setenv("TRACKER_DISABLED", "true")
		t.Setenv("ENABLE_BANKING_BASE_URL", bankServer.URL)
		var stdout, stderr bytes.Buffer
		code := Run(context.Background(), []string{"--mode", "alert-admin"}, &stdout, &stderr, fixedNow, nil)
		if code != 0 {
			t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr.String())
		}
		if bankCalls != 0 || !strings.Contains(stderr.String(), "disabled=true") {
			t.Fatalf("expected skipped execution, bankCalls=%d stderr=%s", bankCalls, stderr.String())
		}
	})
}

func TestRunAuthFlowWithCodeAndURL(t *testing.T) {
	bankServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/sessions":
			var body struct {
				Code string `json:"code"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body.Code != "secret-code-123" {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{
				"session_id": "sess-1",
				"accounts": [
					{
						"uid": "acc-pln-uid",
						"currency": "PLN",
						"name": "Revolut PLN",
						"account_id": {"iban": "LT123456"}
					}
				]
			}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer bankServer.Close()

	t.Setenv("ENABLE_BANKING_BASE_URL", bankServer.URL)
	t.Setenv("ENABLE_BANKING_APP_ID", "app-123")
	t.Setenv("ENABLE_BANKING_PRIVATE_KEY", testPrivateKeyPEM(t))

	fixedNow := func() time.Time {
		return time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	}

	var stdout, stderr bytes.Buffer
	code := Run(
		context.Background(),
		[]string{"--mode", "auth", "--code", "http://localhost:8080/callback?code=secret-code-123&state=medicover-tracker"},
		&stdout,
		&stderr,
		fixedNow,
		nil,
	)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "ACCOUNT_UID=acc-pln-uid") || !strings.Contains(stdout.String(), "currency=PLN") {
		t.Fatalf("unexpected auth stdout: %s", stdout.String())
	}
}
