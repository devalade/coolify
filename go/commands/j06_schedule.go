package commands

// J-06: the schedule of J-01 names the cleanup commands. These runners run them
// in the scheduler process.

import (
	"context"
	"os"

	"go.laravel.com/console"
)

func init() {
	j01Runners["cleanup:redis --clear-locks"] = func(ctx context.Context) error {
		return (&CleanupRedis{ClearLocks: true}).Run(ctx, j06Console())
	}
	j01Runners["cleanup:stucked-resources"] = func(ctx context.Context) error {
		return (&CleanupStuckedResources{}).Run(ctx, j06Console())
	}
	j01Runners["cleanup:database-import-uploads"] = func(ctx context.Context) error {
		return (&CleanupDatabaseImportUploads{}).Run(ctx, j06Console())
	}
	j01Runners["dns:release-orphaned-records"] = func(ctx context.Context) error {
		return (&ReleaseOrphanedManagedDnsRecords{}).Run(ctx, j06Console())
	}
	j01Runners["cleanup:unreachable-servers"] = func(ctx context.Context) error {
		return (&CleanupUnreachableServers{}).Run(ctx, j06Console())
	}
	j01Runners["cleanup:database --yes"] = func(ctx context.Context) error {
		return (&CleanupDatabase{Yes: true, KeepDays: 60}).Run(ctx, j06Console())
	}
}

// j06Console is the console of a scheduled command.
func j06Console() *console.Console {
	return console.New(nil, os.Stdout, os.Stderr)
}
