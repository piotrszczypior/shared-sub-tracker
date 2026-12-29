package bank

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const maxTransactionPages = 50

type ConsentExpiredError struct {
	StatusCode int
	Body       string
}

func (e *ConsentExpiredError) Error() string {
	return fmt.Sprintf("Enable Banking API authorization failed with HTTP %d (PSD2 consent likely expired)", e.StatusCode)
}

func IsConsentExpired(err error) (*ConsentExpiredError, bool) {
	var target *ConsentExpiredError
	if errors.As(err, &target) {
		return target, true
	}
	return nil, false
}

type Amount struct {
	Value    string `json:"amount"`
	Currency string `json:"currency"`
}

type Party struct {
	Name string `json:"name"`
}

type Transaction struct {
	TransactionID         string          `json:"transaction_id"`
	EntryReference        string          `json:"entry_reference"`
	BookingDate           string          `json:"booking_date"`
	ValueDate             string          `json:"value_date"`
	TransactionDate       string          `json:"transaction_date"`
	Status                string          `json:"status"`
	Pending               bool            `json:"pending"`
	CreditDebitIndicator  string          `json:"credit_debit_indicator"`
	TransactionAmount     Amount          `json:"transaction_amount"`
	Debtor                *Party          `json:"debtor"`
	Creditor              *Party          `json:"creditor"`
	RemittanceInformation []string        `json:"remittance_information"`
	Note                  string          `json:"note"`
	Raw                   json.RawMessage `json:"-"`
}

func (t Transaction) ParsedAmount() (float64, error) {
	return strconv.ParseFloat(strings.TrimSpace(t.TransactionAmount.Value), 64)
}

func (t Transaction) IsBooked() bool {
	if t.Pending {
		return false
	}
	status := strings.TrimSpace(t.Status)
	return status == "" || strings.EqualFold(status, "BOOK")
}

func (t Transaction) IsIncoming() bool {
	amount, err := t.ParsedAmount()
	if err != nil {
		return false
	}
	indicator := strings.TrimSpace(t.CreditDebitIndicator)
	if strings.EqualFold(indicator, "DBIT") {
		return false
	}
	if strings.EqualFold(indicator, "CRDT") {
		return amount > 0
	}
	return amount > 0
}

func (t Transaction) EffectiveDate() string {
	for _, candidate := range []string{t.BookingDate, t.ValueDate, t.TransactionDate} {
		if trimmed := strings.TrimSpace(candidate); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func (t Transaction) DebtorName() string {
	if t.Debtor != nil {
		return strings.TrimSpace(t.Debtor.Name)
	}
	return ""
}

func (t Transaction) RemittanceText() string {
	parts := make([]string, 0, len(t.RemittanceInformation)+1)
	for _, entry := range t.RemittanceInformation {
		if trimmed := strings.TrimSpace(entry); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	if note := strings.TrimSpace(t.Note); note != "" {
		parts = append(parts, note)
	}
	return strings.Join(parts, " ")
}

type transactionsPage struct {
	Transactions    []json.RawMessage `json:"transactions"`
	ContinuationKey string            `json:"continuation_key"`
}

type Client struct {
	baseURL    string
	appID      string
	privateKey *rsa.PrivateKey
	httpClient *http.Client
	now        func() time.Time
}

func NewClient(baseURL, appID, privateKeyPEM string, httpClient *http.Client, now func() time.Time) (*Client, error) {
	key, err := ParseRSAPrivateKey(privateKeyPEM)
	if err != nil {
		return nil, fmt.Errorf("load Enable Banking private key: %w", err)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	if now == nil {
		now = time.Now
	}
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		appID:      strings.TrimSpace(appID),
		privateKey: key,
		httpClient: httpClient,
		now:        now,
	}, nil
}

type SessionAccount struct {
	UID       string `json:"uid"`
	Currency  string `json:"currency"`
	Name      string `json:"name"`
	AccountID struct {
		IBAN string `json:"iban"`
	} `json:"account_id"`
}

type authResponse struct {
	URL string `json:"url"`
}

type sessionResponse struct {
	SessionID string           `json:"session_id"`
	Accounts  []SessionAccount `json:"accounts"`
}

func (c *Client) StartAuthorization(ctx context.Context, aspspName, country, redirectURL string) (string, error) {
	token, err := SignJWT(c.appID, c.privateKey, c.now(), jwtTTL)
	if err != nil {
		return "", err
	}

	validUntil := c.now().UTC().AddDate(0, 0, 89).Format(time.RFC3339)
	payload, err := json.Marshal(map[string]any{
		"access": map[string]any{
			"balances":     true,
			"transactions": true,
			"valid_until":  validUntil,
		},
		"aspsp": map[string]string{
			"name":    aspspName,
			"country": country,
		},
		"psu_type":     "personal",
		"redirect_url": redirectURL,
		"state":        "medicover-tracker",
	})
	if err != nil {
		return "", fmt.Errorf("marshal auth request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/auth", bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("create auth request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("start authorization: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("read auth response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("auth endpoint returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var parsed authResponse
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode auth response: %w", err)
	}
	if parsed.URL == "" {
		return "", errors.New("auth response contained empty url")
	}
	return parsed.URL, nil
}

func (c *Client) CreateSession(ctx context.Context, code string) (string, []SessionAccount, error) {
	token, err := SignJWT(c.appID, c.privateKey, c.now(), jwtTTL)
	if err != nil {
		return "", nil, err
	}

	payload, err := json.Marshal(map[string]string{
		"code": code,
	})
	if err != nil {
		return "", nil, fmt.Errorf("marshal session request: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/sessions", bytes.NewReader(payload))
	if err != nil {
		return "", nil, fmt.Errorf("create session request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", nil, fmt.Errorf("create session: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", nil, fmt.Errorf("read session response: %w", err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", nil, fmt.Errorf("sessions endpoint returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	var parsed sessionResponse
	if err := json.Unmarshal(bodyBytes, &parsed); err != nil {
		return "", nil, fmt.Errorf("decode session response: %w", err)
	}
	return parsed.SessionID, parsed.Accounts, nil
}

func (c *Client) FetchBookedTransactions(ctx context.Context, accountUID string, dateFrom, dateTo time.Time) ([]Transaction, error) {
	token, err := SignJWT(c.appID, c.privateKey, c.now(), jwtTTL)
	if err != nil {
		return nil, err
	}

	all := make([]Transaction, 0)
	continuationKey := ""

	for page := 0; page < maxTransactionPages; page++ {
		txs, nextKey, err := c.fetchPage(ctx, token, accountUID, dateFrom, dateTo, continuationKey)
		if err != nil {
			return nil, err
		}
		all = append(all, txs...)
		if nextKey == "" {
			return all, nil
		}
		continuationKey = nextKey
	}

	return all, nil
}

func (c *Client) fetchPage(
	ctx context.Context,
	token string,
	accountUID string,
	dateFrom time.Time,
	dateTo time.Time,
	continuationKey string,
) ([]Transaction, string, error) {
	query := url.Values{}
	query.Set("date_from", dateFrom.Format("2006-01-02"))
	query.Set("date_to", dateTo.Format("2006-01-02"))
	query.Set("transaction_status", "BOOK")
	if continuationKey != "" {
		query.Set("continuation_key", continuationKey)
	}

	endpoint := fmt.Sprintf(
		"%s/accounts/%s/transactions?%s",
		c.baseURL,
		url.PathEscape(accountUID),
		query.Encode(),
	)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, "", fmt.Errorf("create transactions request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, "", fmt.Errorf("fetch transactions: %w", err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, "", fmt.Errorf("read transactions response: %w", err)
	}
	bodyStr := string(bodyBytes)

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", &ConsentExpiredError{StatusCode: resp.StatusCode, Body: bodyStr}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, "", fmt.Errorf("transactions endpoint returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(bodyStr))
	}

	var page transactionsPage
	if err := json.Unmarshal(bodyBytes, &page); err != nil {
		return nil, "", fmt.Errorf("decode transactions response: %w", err)
	}

	result := make([]Transaction, 0, len(page.Transactions))
	for _, raw := range page.Transactions {
		var tx Transaction
		if err := json.Unmarshal(raw, &tx); err != nil {
			return nil, "", fmt.Errorf("decode transaction: %w", err)
		}
		if !tx.IsBooked() {
			continue
		}
		tx.Raw = raw
		result = append(result, tx)
	}

	return result, strings.TrimSpace(page.ContinuationKey), nil
}
