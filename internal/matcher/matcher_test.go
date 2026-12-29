package matcher

import (
	"testing"
	"time"

	"shared-sub-tracker/internal/bank"
	"shared-sub-tracker/internal/config"
)

func TestDateRange(t *testing.T) {
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	start, end, label, err := DateRange("", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if label != "2026-12" || start.Format("2006-01-02") != "2026-12-01" || end.Format("2006-01-02") != "2026-12-13" {
		t.Fatalf("unexpected current month range: %s %s %s", label, start, end)
	}

	start, end, label, err = DateRange("2026-02", now)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if label != "2026-02" || start.Format("2006-01-02") != "2026-02-01" || end.Format("2006-01-02") != "2026-02-28" {
		t.Fatalf("unexpected past month range: %s %s %s", label, start, end)
	}
}

func TestFilterIncomingAndEvaluate(t *testing.T) {
	start := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	end := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)

	txs := []bank.Transaction{
		{
			BookingDate:           "2026-12-02",
			Status:                "BOOK",
			CreditDebitIndicator:  "CRDT",
			TransactionAmount:     bank.Amount{Value: "125.00", Currency: "PLN"},
			Debtor:                &bank.Party{Name: "JAN KOWALSKI"},
			RemittanceInformation: []string{"za sport"},
		},
		{
			BookingDate:           "2026-12-03",
			Status:                "BOOK",
			CreditDebitIndicator:  "CRDT",
			TransactionAmount:     bank.Amount{Value: "100.00", Currency: "PLN"},
			Debtor:                &bank.Party{Name: "Anna Nowak"},
			RemittanceInformation: []string{"Medicover"},
		},
		{
			BookingDate:           "2026-12-04",
			Status:                "BOOK",
			CreditDebitIndicator:  "DBIT",
			TransactionAmount:     bank.Amount{Value: "125.00", Currency: "PLN"},
			Debtor:                &bank.Party{Name: "Piotr Zielinski"},
			RemittanceInformation: []string{"outgoing debit"},
		},
		{
			BookingDate:           "2026-11-30",
			Status:                "BOOK",
			CreditDebitIndicator:  "CRDT",
			TransactionAmount:     bank.Amount{Value: "125.00", Currency: "PLN"},
			Debtor:                &bank.Party{Name: "Piotr Zielinski"},
			RemittanceInformation: []string{"old month"},
		},
		{
			BookingDate:           "2026-12-05",
			Status:                "BOOK",
			CreditDebitIndicator:  "CRDT",
			TransactionAmount:     bank.Amount{Value: "150.00", Currency: "PLN"},
			Debtor:                &bank.Party{Name: "Revolut"},
			RemittanceInformation: []string{"From @marta_rev", "medicover"},
		},
		{
			BookingDate:           "2026-12-06",
			Status:                "PDNG",
			Pending:               true,
			CreditDebitIndicator:  "CRDT",
			TransactionAmount:     bank.Amount{Value: "125.00", Currency: "PLN"},
			Debtor:                &bank.Party{Name: "Piotr Zielinski"},
			RemittanceInformation: []string{"pending"},
		},
	}

	members := []config.Member{
		{Name: "Jan Kowalski", ExpectedAmount: 125.0, Aliases: []string{"jan kowalski"}, Phone: "+48500111222"},
		{Name: "Anna Nowak", ExpectedAmount: 125.0, Aliases: []string{"anna nowak"}, Phone: "+48500222333"},
		{Name: "Piotr Zielinski", ExpectedAmount: 125.0, Aliases: []string{"piotr zielinski"}, Phone: "+48500333444"},
		{Name: "Marta Lis", ExpectedAmount: 125.0, Aliases: []string{"@marta_rev"}, Phone: "+48500444555"},
	}

	incoming := FilterIncoming(txs, start, end)
	if len(incoming) != 3 {
		t.Fatalf("expected 3 incoming transactions in range, got %d", len(incoming))
	}

	report := Evaluate(members, incoming, "2026-12")
	if len(report.Paid) != 2 {
		t.Fatalf("expected 2 paid members, got %d", len(report.Paid))
	}
	if len(report.Unpaid) != 2 {
		t.Fatalf("expected 2 unpaid members, got %d", len(report.Unpaid))
	}
	if report.Unpaid[0].Member.Name != "Anna Nowak" || report.Unpaid[1].Member.Name != "Piotr Zielinski" {
		t.Fatalf("unexpected unpaid members: %+v", report.Unpaid)
	}
}
