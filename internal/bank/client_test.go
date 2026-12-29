package bank

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func generateTestKeys(t *testing.T) (*rsa.PrivateKey, string, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pkcs1 := string(pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	}))
	pkcs8Bytes, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal pkcs8 key: %v", err)
	}
	pkcs8 := string(pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8Bytes,
	}))
	return key, pkcs1, pkcs8
}

func TestParsePrivateKeyFormatsAndSignJWT(t *testing.T) {
	key, pkcs1, pkcs8 := generateTestKeys(t)
	escaped := strings.ReplaceAll(pkcs1, "\n", `\n`)
	b64 := base64.StdEncoding.EncodeToString([]byte(pkcs8))

	for _, candidate := range []string{pkcs1, pkcs8, escaped, b64} {
		parsed, err := ParseRSAPrivateKey(candidate)
		if err != nil {
			t.Fatalf("failed to parse valid private key: %v", err)
		}
		if parsed.N.Cmp(key.N) != 0 {
			t.Fatalf("parsed key modulus mismatch")
		}
	}

	fixedNow := time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)
	token, err := SignJWT("app-123", key, fixedNow, 10*time.Minute)
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("expected 3 JWT parts, got %d", len(parts))
	}

	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		t.Fatalf("decode header: %v", err)
	}
	var hdr jwtHeader
	if err := json.Unmarshal(headerBytes, &hdr); err != nil {
		t.Fatalf("unmarshal header: %v", err)
	}
	if hdr.Type != "JWT" || hdr.Algorithm != "RS256" || hdr.KeyID != "app-123" {
		t.Fatalf("unexpected jwt header: %+v", hdr)
	}

	claimsBytes, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatalf("decode claims: %v", err)
	}
	var claims jwtClaims
	if err := json.Unmarshal(claimsBytes, &claims); err != nil {
		t.Fatalf("unmarshal claims: %v", err)
	}
	if claims.Issuer != "enablebanking.com" || claims.Audience != "api.enablebanking.com" {
		t.Fatalf("unexpected jwt claims: %+v", claims)
	}
	if claims.IssuedAt != fixedNow.Unix() || claims.ExpiresAt != fixedNow.Add(10*time.Minute).Unix() {
		t.Fatalf("unexpected jwt timestamps: %+v", claims)
	}

	sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatalf("decode signature: %v", err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sigBytes); err != nil {
		t.Fatalf("signature verification failed: %v", err)
	}
}

func TestFetchBookedTransactionsSuccessAndPagination(t *testing.T) {
	_, pkcs1, _ := generateTestKeys(t)
	var requests int

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.URL.Path != "/accounts/uid-123/transactions" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.URL.Query().Get("date_from") != "2026-12-01" || r.URL.Query().Get("transaction_status") != "BOOK" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("continuation_key") == "" {
			_, _ = w.Write([]byte(`{
				"continuation_key": "page-2",
				"transactions": [
					{
						"transaction_id": "tx-1",
						"booking_date": "2026-12-05",
						"status": "BOOK",
						"credit_debit_indicator": "CRDT",
						"transaction_amount": {"amount": "125.00", "currency": "PLN"},
						"debtor": {"name": "Jan Kowalski"},
						"remittance_information": ["Medicover"]
					},
					{
						"transaction_id": "tx-pending",
						"booking_date": "2026-12-06",
						"status": "PDNG",
						"pending": true,
						"credit_debit_indicator": "CRDT",
						"transaction_amount": {"amount": "125.00", "currency": "PLN"},
						"debtor": {"name": "Pending User"}
					}
				]
			}`))
			return
		}

		_, _ = w.Write([]byte(`{
			"transactions": [
				{
					"transaction_id": "tx-2",
					"booking_date": "2026-12-07",
					"status": "BOOK",
					"credit_debit_indicator": "CRDT",
					"transaction_amount": {"amount": "130.00", "currency": "PLN"},
					"debtor": {"name": "Anna Nowak"},
					"remittance_information": ["sport"]
				}
			]
		}`))
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "app-1", pkcs1, server.Client(), time.Now)
	if err != nil {
		t.Fatalf("new client: %v", err)
	}
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

	txs, err := client.FetchBookedTransactions(context.Background(), "uid-123", start, end)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 paginated requests, got %d", requests)
	}
	if len(txs) != 2 {
		t.Fatalf("expected 2 booked transactions, got %d", len(txs))
	}
	if txs[0].DebtorName() != "Jan Kowalski" || txs[1].DebtorName() != "Anna Nowak" {
		t.Fatalf("unexpected debtor names: %+v", txs)
	}
	if len(txs[0].Raw) == 0 {
		t.Fatalf("expected raw json to be preserved")
	}
}

func TestFetchBookedTransactionsConsentExpired(t *testing.T) {
	_, pkcs1, _ := generateTestKeys(t)

	for _, statusCode := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(statusCode), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(statusCode)
				_, _ = w.Write([]byte(`{"message": "Session expired"}`))
			}))
			defer server.Close()

			client, err := NewClient(server.URL, "app-1", pkcs1, server.Client(), time.Now)
			if err != nil {
				t.Fatalf("new client: %v", err)
			}
			start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
			end := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)

			_, err = client.FetchBookedTransactions(context.Background(), "uid-123", start, end)
			consentErr, ok := IsConsentExpired(err)
			if !ok {
				t.Fatalf("expected ConsentExpiredError, got %v", err)
			}
			if consentErr.StatusCode != statusCode {
				t.Fatalf("expected status %d, got %d", statusCode, consentErr.StatusCode)
			}
		})
	}
}
