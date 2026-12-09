package commands

// J-06: ReleaseOrphanedManagedDnsRecords is the Go port of
// dns:release-orphaned-records. It releases the managed DNS records whose
// resources no longer exist.

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"go.laravel.com/console"

	"app/internal/dns"
)

// ReleaseOrphanedManagedDnsRecords releases the managed DNS records that no
// live resource uses.
type ReleaseOrphanedManagedDnsRecords struct{}

func (*ReleaseOrphanedManagedDnsRecords) Name() string { return "dns:release-orphaned-records" }

func (*ReleaseOrphanedManagedDnsRecords) Description() string {
	return "Release managed DNS records whose resources no longer exist (owned records are deleted in Cloudflare)"
}

func (c *ReleaseOrphanedManagedDnsRecords) Run(ctx context.Context, con *console.Console) error {
	cleanup := &dns.Cleanup{}

	counts, err := cleanup.ReleaseOrphanedRecords(ctx)
	if err != nil {
		return fmt.Errorf("release the orphaned managed DNS records: %w", err)
	}
	if len(counts) == 0 {
		con.Info("No orphaned managed DNS records found.")

		return nil
	}

	outcomes := make([]string, 0, len(counts))
	for outcome := range counts {
		outcomes = append(outcomes, outcome)
	}
	sort.Strings(outcomes)

	summary := make([]string, 0, len(outcomes))
	attributes := make([]any, 0, len(outcomes)*2)
	for _, outcome := range outcomes {
		summary = append(summary, fmt.Sprintf("%s: %d", outcome, counts[outcome]))
		attributes = append(attributes, outcome, counts[outcome])
	}

	con.Infof("Orphaned managed DNS records processed (%s).", strings.Join(summary, ", "))
	slog.InfoContext(ctx, "Orphaned managed DNS records processed.", attributes...)

	return nil
}
