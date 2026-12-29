package matcher

import (
	"fmt"
	"strings"
	"time"

	"shared-sub-tracker/internal/bank"
	"shared-sub-tracker/internal/config"
)

type MemberStatus struct {
	Member             config.Member
	Paid               bool
	MatchedTransaction *bank.Transaction
}

type Report struct {
	Month  string
	Paid   []MemberStatus
	Unpaid []MemberStatus
}

func DateRange(monthFlag string, now time.Time) (time.Time, time.Time, string, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)

	trimmed := strings.TrimSpace(monthFlag)
	if trimmed == "" {
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
		return start, today, start.Format("2006-01"), nil
	}

	if len(trimmed) != 7 {
		return time.Time{}, time.Time{}, "", fmt.Errorf("invalid month %q: expected YYYY-MM", monthFlag)
	}
	parsed, err := time.Parse("2006-01", trimmed)
	if err != nil {
		return time.Time{}, time.Time{}, "", fmt.Errorf("invalid month %q: expected YYYY-MM", monthFlag)
	}

	start := time.Date(parsed.Year(), parsed.Month(), 1, 0, 0, 0, 0, time.UTC)
	var end time.Time
	if parsed.Year() == now.Year() && parsed.Month() == now.Month() {
		end = today
	} else {
		end = start.AddDate(0, 1, -1)
	}
	return start, end, trimmed, nil
}

func FilterIncoming(transactions []bank.Transaction, start, end time.Time) []bank.Transaction {
	filtered := make([]bank.Transaction, 0, len(transactions))
	for _, tx := range transactions {
		if !tx.IsBooked() || !tx.IsIncoming() {
			continue
		}
		txDate, err := time.Parse("2006-01-02", tx.EffectiveDate())
		if err != nil {
			continue
		}
		if txDate.Before(start) || txDate.After(end) {
			continue
		}
		filtered = append(filtered, tx)
	}
	return filtered
}

func Evaluate(members []config.Member, incoming []bank.Transaction, monthLabel string) Report {
	report := Report{
		Month:  monthLabel,
		Paid:   make([]MemberStatus, 0, len(members)),
		Unpaid: make([]MemberStatus, 0, len(members)),
	}

	for _, member := range members {
		matched := findMatchingTransaction(member, incoming)
		status := MemberStatus{
			Member:             member,
			Paid:               matched != nil,
			MatchedTransaction: matched,
		}
		if status.Paid {
			report.Paid = append(report.Paid, status)
		} else {
			report.Unpaid = append(report.Unpaid, status)
		}
	}

	return report
}

func findMatchingTransaction(member config.Member, incoming []bank.Transaction) *bank.Transaction {
	for i := range incoming {
		tx := incoming[i]
		amount, err := tx.ParsedAmount()
		if err != nil || amount < member.ExpectedAmount {
			continue
		}
		combined := strings.ToLower(tx.DebtorName() + " " + tx.RemittanceText())
		for _, alias := range member.Aliases {
			if strings.Contains(combined, strings.ToLower(alias)) {
				matched := tx
				return &matched
			}
		}
	}
	return nil
}
