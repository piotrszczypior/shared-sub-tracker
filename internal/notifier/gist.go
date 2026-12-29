package notifier

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"shared-sub-tracker/internal/config"
	"shared-sub-tracker/internal/matcher"
)

type Reminder struct {
	Name    string `json:"name"`
	Phone   string `json:"phone"`
	Message string `json:"message"`
}

func BuildMemberReminders(month string, unpaid []matcher.MemberStatus, messages config.Messages) []Reminder {
	reminders := make([]Reminder, 0, len(unpaid))
	for _, status := range unpaid {
		replacer := strings.NewReplacer(
			"{name}", status.Member.Name,
			"{first_name}", firstWord(status.Member.Name),
			"{amount}", formatAmount(status.Member.ExpectedAmount),
			"{month}", month,
		)
		reminders = append(reminders, Reminder{
			Name:    status.Member.Name,
			Phone:   status.Member.Phone,
			Message: replacer.Replace(messages.Remind),
		})
	}
	return reminders
}

func BuildAdminAlert(adminPhone string, month string, unpaid []matcher.MemberStatus, messages config.Messages) []Reminder {
	if len(unpaid) == 0 {
		return make([]Reminder, 0)
	}
	items := make([]string, 0, len(unpaid))
	for _, status := range unpaid {
		items = append(items, fmt.Sprintf("%s (%s zł)", status.Member.Name, formatAmount(status.Member.ExpectedAmount)))
	}
	replacer := strings.NewReplacer(
		"{month}", month,
		"{unpaid_list}", strings.Join(items, ", "),
		"{count}", strconv.Itoa(len(unpaid)),
	)
	return []Reminder{
		{
			Name:    "Admin",
			Phone:   adminPhone,
			Message: replacer.Replace(messages.AdminAlert),
		},
	}
}

func BuildConsentExpiredAlert(adminPhone string, statusCode int, messages config.Messages) []Reminder {
	replacer := strings.NewReplacer(
		"{status_code}", strconv.Itoa(statusCode),
	)
	return []Reminder{
		{
			Name:    "Admin",
			Phone:   adminPhone,
			Message: replacer.Replace(messages.ConsentExpired),
		},
	}
}

func MarshalReminders(reminders []Reminder) ([]byte, error) {
	if reminders == nil {
		reminders = make([]Reminder, 0)
	}
	return json.MarshalIndent(reminders, "", "  ")
}

type GistClient struct {
	baseURL    string
	gistID     string
	token      string
	filename   string
	httpClient *http.Client
}

func NewGistClient(baseURL, gistID, token, filename string, httpClient *http.Client) *GistClient {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 30 * time.Second}
	}
	return &GistClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		gistID:     gistID,
		token:      token,
		filename:   filename,
		httpClient: httpClient,
	}
}

func (c *GistClient) Publish(ctx context.Context, reminders []Reminder) error {
	content, err := MarshalReminders(reminders)
	if err != nil {
		return fmt.Errorf("marshal reminders: %w", err)
	}

	bodyPayload, err := json.Marshal(map[string]any{
		"files": map[string]map[string]string{
			c.filename: {
				"content": string(content),
			},
		},
	})
	if err != nil {
		return fmt.Errorf("marshal gist patch body: %w", err)
	}

	endpoint := fmt.Sprintf("%s/gists/%s", c.baseURL, url.PathEscape(c.gistID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(bodyPayload))
	if err != nil {
		return fmt.Errorf("create gist request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("update gist: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read gist response: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("github gist API returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	return nil
}

func firstWord(name string) string {
	fields := strings.Fields(name)
	if len(fields) == 0 {
		return name
	}
	return fields[0]
}

func formatAmount(amount float64) string {
	if math.Mod(amount, 1) == 0 {
		return strconv.FormatInt(int64(amount), 10)
	}
	return fmt.Sprintf("%.2f", amount)
}
