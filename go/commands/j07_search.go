package commands

// J-07: search:clear is App\Console\Commands\ClearGlobalSearchCache. It drops
// the cached search items of a team so the next search rebuilds them.

import (
	"context"
	"flag"
	"fmt"

	"go.laravel.com/cache"
	"go.laravel.com/console"
	"go.laravel.com/model"

	"app/models"
)

// ClearGlobalSearchCache clears the global search cache.
type ClearGlobalSearchCache struct {
	teamID int64
	all    bool
}

func (*ClearGlobalSearchCache) Name() string { return "search:clear" }

func (*ClearGlobalSearchCache) Description() string {
	return "Clear the global search cache for testing or manual refresh"
}

func (c *ClearGlobalSearchCache) Flags(flags *flag.FlagSet) {
	flags.Int64Var(&c.teamID, "team", 0, "Clear the cache of this `team` ID")
	flags.BoolVar(&c.all, "all", false, "Clear the cache of every team")
}

func (c *ClearGlobalSearchCache) Run(ctx context.Context, con *console.Console) error {
	if c.all {
		return j07ClearAllTeamsSearchCache(ctx, con)
	}

	if c.teamID != 0 {
		return j07ClearTeamSearchCache(ctx, con, c.teamID)
	}

	// A console command has no signed-in user, so the fallback of the PHP
	// command cannot resolve a team.
	con.Error("No authenticated user found. Use --team=ID or --all option.")

	return console.Exit(1)
}

// j07ClearTeamSearchCache forgets the items of one team.
func j07ClearTeamSearchCache(ctx context.Context, con *console.Console, teamID int64) error {
	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil {
		con.Errorf("Team with ID %d not found.", teamID)

		return console.Exit(1)
	}

	if err := j07ForgetSearchCache(ctx, teamID); err != nil {
		return err
	}

	con.Infof("✓ Cleared global search cache for team: %s (ID: %d)", team.Name, teamID)

	return nil
}

// j07ClearAllTeamsSearchCache forgets the items of every team.
func j07ClearAllTeamsSearchCache(ctx context.Context, con *console.Console) error {
	teams, err := model.Query[models.Team]().Get(ctx)
	if err != nil {
		return fmt.Errorf("list the teams: %w", err)
	}

	if len(teams) == 0 {
		con.Warn("No teams found.")

		return nil
	}

	for _, team := range teams {
		if err := j07ForgetSearchCache(ctx, team.ID); err != nil {
			return err
		}
	}

	con.Infof("✓ Cleared global search cache for %d team(s)", len(teams))

	return nil
}

// j07ForgetSearchCache is GlobalSearch::clearTeamCache().
func j07ForgetSearchCache(ctx context.Context, teamID int64) error {
	key := "global_search_items_" + fmt.Sprint(teamID)
	if err := cache.From(ctx).Forget(ctx, key); err != nil {
		return fmt.Errorf("forget %s: %w", key, err)
	}

	return nil
}
