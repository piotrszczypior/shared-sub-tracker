package notifier

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"shared-sub-tracker/internal/config"
	"shared-sub-tracker/internal/matcher"
)

func TestBuildPayloads(t *testing.T) {
	unpaid := []matcher.MemberStatus{
		{
			Member: config.Member{
				Name:           "Jan Kowalski",
				ExpectedAmount: 125.0,
				Phone:          "+48500111222",
			},
		},
	}

	reminders := BuildMemberReminders(unpaid)
	if len(reminders) != 1 {
		t.Fatalf("expected 1 reminder, got %d", len(reminders))
	}
	if reminders[0].Phone != "+48500111222" || !strings.Contains(reminders[0].Message, "125 zł") {
		t.Fatalf("unexpected reminder: %+v", reminders[0])
	}

	emptyBytes, err := MarshalReminders(BuildMemberReminders(nil))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if string(emptyBytes) != "[]" {
		t.Fatalf("expected empty JSON array [], got %s", string(emptyBytes))
	}

	adminEmpty := BuildAdminAlert("+48500000000", "2026-12", nil)
	if len(adminEmpty) != 0 {
		t.Fatalf("expected empty admin alert when all paid, got %d", len(adminEmpty))
	}

	adminAlert := BuildAdminAlert("+48500000000", "2026-12", unpaid)
	if len(adminAlert) != 1 || adminAlert[0].Phone != "+48500000000" || !strings.Contains(adminAlert[0].Message, "Jan Kowalski") {
		t.Fatalf("unexpected admin alert: %+v", adminAlert)
	}

	consentAlert := BuildConsentExpiredAlert("+48500000000", http.StatusForbidden)
	if len(consentAlert) != 1 || !strings.Contains(consentAlert[0].Message, "403") {
		t.Fatalf("unexpected consent alert: %+v", consentAlert)
	}
}

func TestGistClientPublish(t *testing.T) {
	var receivedContent string
	var receivedMethod string
	var receivedAuth string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedMethod = r.Method
		receivedAuth = r.Header.Get("Authorization")
		var payload struct {
			Files map[string]struct {
				Content string `json:"content"`
			} `json:"files"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode gist body: %v", err)
		}
		receivedContent = payload.Files["reminders.json"].Content
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"id": "gist-1"}`))
	}))
	defer server.Close()

	client := NewGistClient(server.URL, "gist-1", "ghp_test", "reminders.json", server.Client())
	err := client.Publish(context.Background(), []Reminder{
		{Name: "Jan Kowalski", Phone: "+48500111222", Message: "Test"},
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if receivedMethod != http.MethodPatch {
		t.Fatalf("expected PATCH, got %s", receivedMethod)
	}
	if receivedAuth != "Bearer ghp_test" {
		t.Fatalf("unexpected auth header: %s", receivedAuth)
	}
	if !strings.Contains(receivedContent, "+48500111222") {
		t.Fatalf("unexpected gist content: %s", receivedContent)
	}
}
