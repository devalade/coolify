package commands

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/console"
	"go.laravel.com/db"
	"go.laravel.com/model"

	laravel "go.laravel.com"

	"app/internal/stripe"
	"app/models"
	"app/services"
)

const (
	j05ApplicationMorph      = `App\Models\Application`
	j05ServiceMorph          = `App\Models\Service`
	j05ServerMorph           = `App\Models\Server`
	j05TeamMorph             = `App\Models\Team`
	j05StandaloneDockerMorph = `App\Models\StandaloneDocker`
	j05SwarmDockerMorph      = `App\Models\SwarmDocker`
)

// AdminDeleteUser deletes a user with a phase-by-phase cleanup of resources,
// servers, teams, the profile, and (on Cloud) Stripe subscriptions.
type AdminDeleteUser struct {
	DryRun        bool
	SkipStripe    bool
	SkipResources bool
	AutoConfirm   bool
	Force         bool

	state j05DeletionState
	user  *models.User
}

// errJ05Cancelled ends the run when the operator declines between phases: the
// command reports success, as the PHP command returns 0 there.
var errJ05Cancelled = errors.New("user deletion cancelled by operator")

type j05DeletionState struct {
	Overview    bool
	Resources   bool
	Servers     bool
	Teams       bool
	Profile     bool
	Stripe      bool
	DBCommitted bool
}

func (*AdminDeleteUser) Name() string { return "admin:delete-user" }

func (*AdminDeleteUser) Description() string {
	return "Delete a user with comprehensive resource cleanup and phase-by-phase confirmation (works on cloud and self-hosted)"
}

func (*AdminDeleteUser) Arguments() []laravel.Argument {
	return []laravel.Argument{{Name: "email", Description: "The email address of the user to delete", Required: true}}
}

func (c *AdminDeleteUser) Flags(flags *flag.FlagSet) {
	flags.BoolVar(&c.DryRun, "dry-run", false, "Preview what will be deleted without actually deleting")
	flags.BoolVar(&c.SkipStripe, "skip-stripe", false, "Skip Stripe subscription cancellation")
	flags.BoolVar(&c.SkipResources, "skip-resources", false, "Skip resource deletion")
	flags.BoolVar(&c.AutoConfirm, "auto-confirm", false, "Skip all confirmation prompts between phases")
	flags.BoolVar(&c.Force, "force", false, "Bypass the lock check and force deletion (use with caution)")
}

func (c *AdminDeleteUser) Run(ctx context.Context, con *console.Console) error {
	if len(con.Args) < 1 {
		return console.Usagef("the argument `email` is required")
	}

	email := con.Args[0]

	if c.Force {
		con.Warn("⚠️  FORCE MODE - Lock check will be bypassed")
		con.Warn("   Use this flag only if you are certain no other deletion is running")
		con.NewLine()
	}
	if c.DryRun {
		con.Info("🔍 DRY RUN MODE - No data will be deleted")
		con.NewLine()
	}
	if con.Verbosity >= console.Verbose {
		con.Info("📊 VERBOSE MODE - Full stack traces will be shown on errors")
		con.NewLine()
	} else {
		con.Info("💡 Tip: Use -v flag for detailed error stack traces")
		con.NewLine()
	}
	if !c.DryRun && !c.AutoConfirm {
		con.Info("🔄 INTERACTIVE MODE - You will be asked to confirm after each phase")
		con.Info("   Use --auto-confirm to skip phase confirmations")
		con.NewLine()
	}

	cloud := j05IsCloud(ctx)
	if cloud {
		con.Info("☁️  Cloud instance - Stripe subscriptions will be handled")
	} else {
		con.Info("🏠 Self-hosted instance - Stripe operations will be skipped")
	}
	con.NewLine()

	user, err := model.Query[models.User]().WhereEq("email", email).First(ctx)
	if err != nil {
		if db.IsNotFound(err) {
			con.Errorf("User with email '%s' not found.", email)

			return console.Exit(1)
		}

		return fmt.Errorf("load user %q: %w", email, err)
	}
	c.user = &user

	lock := cache.Lock(fmt.Sprintf("user_deletion_%d", user.ID), 10*time.Minute)
	acquired, err := lock.Acquire(ctx)
	if err != nil {
		return fmt.Errorf("take the deletion lock of user %d: %w", user.ID, err)
	}
	if !acquired {
		if !c.Force {
			con.Error("Another deletion process is already running for this user.")
			con.Error("Use --force to bypass this lock (use with extreme caution).")
			c.log(ctx, con, fmt.Sprintf("Deletion blocked for user %s: Another process is already running", email))

			return console.Exit(1)
		}
		con.Warn("⚠️  Lock exists but proceeding due to --force flag")
		con.Warn("   There may be another deletion process running!")
		con.NewLine()
	}
	defer func() { _, _ = lock.Release(ctx) }()

	c.log(ctx, con, "Starting user deletion process for: "+email)

	if !c.showUserOverview(ctx, con) {
		con.Info("User deletion cancelled by operator.")

		return nil
	}
	c.state.Overview = true

	if c.DryRun {
		return c.runDryPhases(ctx, con, email, cloud)
	}

	err = db.Transaction(ctx, func(txCtx context.Context) error {
		if !c.SkipResources {
			if !c.deleteResources(ctx, txCtx, con) {
				return fmt.Errorf("the resource deletion phase stopped")
			}
			c.state.Resources = true

			if !c.AutoConfirm {
				con.NewLine()
				confirmed, err := con.Confirm(ctx, "Phase 2 completed. Continue to Phase 3 (Delete Servers)?", true)
				if err != nil {
					return err
				}
				if !confirmed {
					con.Info("User deletion cancelled by operator after Phase 2.")
					con.Info("Database changes have been rolled back.")

					return errJ05Cancelled
				}
			}
		}

		if !c.deleteServers(ctx, con) {
			return fmt.Errorf("the server deletion phase stopped")
		}
		c.state.Servers = true

		if !c.AutoConfirm {
			con.NewLine()
			confirmed, err := con.Confirm(ctx, "Phase 3 completed. Continue to Phase 4 (Handle Teams)?", true)
			if err != nil {
				return err
			}
			if !confirmed {
				con.Info("User deletion cancelled by operator after Phase 3.")
				con.Info("Database changes have been rolled back.")

				return console.Exit(1)
			}
		}

		if !c.handleTeams(ctx, con) {
			return fmt.Errorf("the team handling phase stopped")
		}
		c.state.Teams = true

		if !c.AutoConfirm {
			con.NewLine()
			confirmed, err := con.Confirm(ctx, "Phase 4 completed. Continue to Phase 5 (Delete User Profile)?", true)
			if err != nil {
				return err
			}
			if !confirmed {
				con.Info("User deletion cancelled by operator after Phase 4.")
				con.Info("Database changes have been rolled back.")

				return console.Exit(1)
			}
		}

		if !c.deleteUserProfile(ctx, con) {
			return fmt.Errorf("the user profile deletion phase stopped")
		}
		c.state.Profile = true

		if !c.AutoConfirm {
			con.NewLine()
			con.Warn("⚠️  CRITICAL DECISION POINT")
			con.Warn("Next step: COMMIT database changes (PERMANENT and IRREVERSIBLE)")
			con.Warn("All resources, servers, teams, and user profile will be permanently deleted")
			con.NewLine()
			confirmed, err := con.Confirm(ctx, "Phase 5 completed. Commit database changes? (THIS IS PERMANENT)", false)
			if err != nil {
				return err
			}
			if !confirmed {
				con.Info("User deletion cancelled by operator before commit.")
				con.Info("Database changes have been rolled back.")

				return errJ05Cancelled
			}
		}

		return nil
	})
	if err != nil {
		if errors.Is(err, errJ05Cancelled) {
			return nil
		}
		if exit, ok := err.(*console.ExitError); ok {
			return exit
		}

		return c.fail(ctx, con, email, err)
	}

	c.state.DBCommitted = true

	con.NewLine()
	con.Info("✅ Database operations completed successfully!")
	con.Info("✅ Transaction committed - database changes are now PERMANENT.")
	c.log(ctx, con, "Database deletion completed for: "+email)

	if !c.SkipStripe && cloud {
		if !c.AutoConfirm {
			con.NewLine()
			con.Warn("⚠️  Database changes are committed (permanent)")
			con.Info("Next: Cancel Stripe subscriptions")
			confirmed, err := con.Confirm(ctx, "Continue to Phase 6 (Cancel Stripe Subscriptions)?", true)
			if err != nil {
				return err
			}
			if !confirmed {
				con.Warn("User deletion stopped after database commit.")
				con.Error("⚠️  IMPORTANT: User deleted from database but Stripe subscriptions remain active!")
				con.Error("You must cancel subscriptions manually in Stripe Dashboard.")
				con.Error("Go to: https://dashboard.stripe.com/")
				con.Error("Search for: " + email)

				return console.Exit(1)
			}
		}

		if !c.cancelStripeSubscriptions(ctx, con) {
			con.NewLine()
			con.Error("═══════════════════════════════════════")
			con.Error("⚠️  CRITICAL: INCONSISTENT STATE DETECTED")
			con.Error("═══════════════════════════════════════")
			con.Error("✓ User data DELETED from database (committed)")
			con.Error("✗ Stripe subscription cancellation FAILED")
			con.Error("MANUAL ACTION REQUIRED:")
			con.Error("1. Go to Stripe Dashboard: https://dashboard.stripe.com/")
			con.Error("2. Search for customer email: " + email)
			con.Error("3. Cancel all active subscriptions")
			con.Error("4. Check storage/logs/user-deletions.log for subscription IDs")
			c.log(ctx, con, "INCONSISTENT STATE: User "+email+" deleted but Stripe cancellation failed")

			return console.Exit(1)
		}
	}
	c.state.Stripe = true

	con.NewLine()
	con.Info("✅ User deletion completed successfully!")
	c.log(ctx, con, "User deletion completed for: "+email)

	return nil
}

func (c *AdminDeleteUser) runDryPhases(ctx context.Context, con *console.Console, email string, cloud bool) error {
	if !c.SkipResources {
		if !c.deleteResources(ctx, ctx, con) {
			con.Info("User deletion would be cancelled at resource deletion phase.")

			return nil
		}
	}
	if !c.deleteServers(ctx, con) {
		con.Info("User deletion would be cancelled at server deletion phase.")

		return nil
	}
	if !c.handleTeams(ctx, con) {
		con.Info("User deletion would be cancelled at team handling phase.")

		return nil
	}
	if !c.deleteUserProfile(ctx, con) {
		con.Info("User deletion would be cancelled at user profile deletion phase.")

		return nil
	}
	if !c.SkipStripe && cloud {
		if !c.cancelStripeSubscriptions(ctx, con) {
			con.Info("User deletion would be cancelled at Stripe cancellation phase.")

			return nil
		}
	}

	con.NewLine()
	con.Info("✅ DRY RUN completed successfully! No data was deleted.")

	return nil
}

func (c *AdminDeleteUser) fail(ctx context.Context, con *console.Console, email string, err error) error {
	con.NewLine()
	con.Error("═══════════════════════════════════════")
	con.Error("❌ EXCEPTION DURING USER DELETION")
	con.Error("═══════════════════════════════════════")
	con.Errorf("Message: %v", err)
	con.NewLine()
	c.displayErrorState(con, "Exception during execution")
	c.log(ctx, con, fmt.Sprintf("User deletion failed for %s: %v", email, err))

	_ = ctx

	return console.Exit(1)
}

// showUserOverview prints the account and its data, and asks to continue.
func (c *AdminDeleteUser) showUserOverview(ctx context.Context, con *console.Console) bool {
	con.Info("═══════════════════════════════════════")
	con.Info("PHASE 1: USER OVERVIEW")
	con.Info("═══════════════════════════════════════")
	con.NewLine()

	teams, err := j05LoadUserTeams(ctx, c.user.ID)
	if err != nil {
		return false
	}

	owned, member := 0, 0
	for _, team := range teams {
		if team.Role.IsOwner() {
			owned++
		} else {
			member++
		}
	}

	applications, databases, servicesCount, servers := 0, 0, 0, 0
	for _, team := range teams {
		if !team.Role.IsOwner() || team.MemberCount() > 1 {
			continue
		}

		resources, err := j05LoadTeamResources(ctx, team.ID)
		if err != nil {
			return false
		}
		applications += len(resources.Applications)
		databases += len(resources.Databases)
		servicesCount += len(resources.Services)
		servers += len(resources.Servers)
	}

	rows := [][]string{
		{"User", c.user.Email},
		{"User ID", fmt.Sprint(c.user.ID)},
		{"Created", j05FormatTime(c.user.CreatedAt)},
		{"Last Login", j05FormatTime(c.user.UpdatedAt)},
		{"Teams (Total)", fmt.Sprint(len(teams))},
		{"Teams (Owner)", fmt.Sprint(owned)},
		{"Teams (Member)", fmt.Sprint(member)},
		{"Servers", fmt.Sprint(servers)},
		{"Applications", fmt.Sprint(applications)},
		{"Databases", fmt.Sprint(databases)},
		{"Services", fmt.Sprint(servicesCount)},
	}
	if j05IsCloud(ctx) {
		rows = append(rows, []string{"Active Stripe Subscriptions", fmt.Sprint(j05ActiveSubscriptionCount(ctx, c.user.ID))})
	}

	con.Table([]string{"Property", "Value"}, rows)
	con.NewLine()
	con.Warn("⚠️  WARNING: This will permanently delete the user and all associated data!")
	con.NewLine()

	confirmed, err := con.Confirm(ctx, "Do you want to continue with the deletion process?", false)

	return err == nil && confirmed
}

// deleteResources deletes the applications, databases, and services of the
// teams that the user alone owns.
func (c *AdminDeleteUser) deleteResources(ctx, txCtx context.Context, con *console.Console) bool {
	con.NewLine()
	con.Info("═══════════════════════════════════════")
	con.Info("PHASE 2: DELETE RESOURCES")
	con.Info("═══════════════════════════════════════")
	con.NewLine()

	teams, err := j05LoadUserTeams(ctx, c.user.ID)
	if err != nil {
		return false
	}

	var resources j05TeamResources
	for _, team := range teams {
		if !team.Role.IsOwner() || team.MemberCount() > 1 {
			continue
		}

		teamResources, err := j05LoadTeamResources(ctx, team.ID)
		if err != nil {
			return false
		}
		resources.Applications = append(resources.Applications, teamResources.Applications...)
		resources.Databases = append(resources.Databases, teamResources.Databases...)
		resources.Services = append(resources.Services, teamResources.Services...)
	}

	if len(resources.Applications)+len(resources.Databases)+len(resources.Services) == 0 {
		con.Info("No resources to delete.")

		return true
	}

	con.Info("Resources to be deleted:")
	con.NewLine()

	if len(resources.Applications) > 0 {
		con.Warnf("Applications to be deleted (%d):", len(resources.Applications))
		rows := make([][]string, 0, len(resources.Applications))
		for _, application := range resources.Applications {
			rows = append(rows, []string{application.Name, application.UUID, application.ServerName, application.Status})
		}
		con.Table([]string{"Name", "UUID", "Server", "Status"}, rows)
		con.NewLine()
	}

	if len(resources.Databases) > 0 {
		con.Warnf("Databases to be deleted (%d):", len(resources.Databases))
		rows := make([][]string, 0, len(resources.Databases))
		for _, database := range resources.Databases {
			rows = append(rows, []string{database.Name, database.Model, database.UUID, database.ServerName})
		}
		con.Table([]string{"Name", "Type", "UUID", "Server"}, rows)
		con.NewLine()
	}

	if len(resources.Services) > 0 {
		con.Warnf("Services to be deleted (%d):", len(resources.Services))
		rows := make([][]string, 0, len(resources.Services))
		for _, service := range resources.Services {
			rows = append(rows, []string{service.Name, service.UUID, service.ServerName})
		}
		con.Table([]string{"Name", "UUID", "Server"}, rows)
		con.NewLine()
	}

	con.Error("⚠️  THIS ACTION CANNOT BE UNDONE!")
	confirmed, err := con.Confirm(ctx, "Are you sure you want to delete all these resources?", false)
	if err != nil || !confirmed {
		return false
	}

	if c.DryRun {
		return true
	}

	con.Info("Deleting resources...")

	for _, application := range resources.Applications {
		if err := j05DeleteApplication(txCtx, application.ID, application.UUID); err != nil {
			con.Error("Failed to delete resources:")
			con.Errorf("Message: %v", err)

			return false
		}
	}
	for _, database := range resources.Databases {
		if err := j05DeleteDatabase(txCtx, database.Table, database.Morph, database.ID); err != nil {
			con.Error("Failed to delete resources:")
			con.Errorf("Message: %v", err)

			return false
		}
	}
	for _, service := range resources.Services {
		if _, err := db.Table("services").WhereEq("id", service.ID).Delete(txCtx); err != nil {
			con.Error("Failed to delete resources:")
			con.Errorf("Message: %v", err)

			return false
		}
	}

	con.Infof("✓ Deleted: %d applications, %d databases, %d services",
		len(resources.Applications), len(resources.Databases), len(resources.Services))
	c.log(ctx, con, fmt.Sprintf("Deleted resources for user %s: %d apps, %d databases, %d services",
		c.user.Email, len(resources.Applications), len(resources.Databases), len(resources.Services)))

	return true
}

// deleteServers deletes the servers of the teams that the user owns or
// administers, except the Coolify host itself.
func (c *AdminDeleteUser) deleteServers(ctx context.Context, con *console.Console) bool {
	con.NewLine()
	con.Info("═══════════════════════════════════════")
	con.Info("PHASE 3: DELETE SERVERS")
	con.Info("═══════════════════════════════════════")
	con.NewLine()

	teams, err := j05LoadUserTeams(ctx, c.user.ID)
	if err != nil {
		return false
	}

	seen := map[int64]bool{}
	var servers []j05Server
	for _, team := range teams {
		if !team.Role.IsAdmin() {
			continue
		}

		teamServers, err := db.Table("servers").
			Select("id", "name", "ip", "description").
			WhereEq("team_id", team.ID).
			OrderBy("id").
			Get[j05Server](ctx)
		if err != nil {
			return false
		}
		for _, server := range teamServers {
			if seen[server.ID] {
				continue
			}
			seen[server.ID] = true
			servers = append(servers, server)
		}
	}

	if len(servers) == 0 {
		con.Info("No servers to delete.")

		return true
	}

	con.Warnf("Servers to be deleted (%d):", len(servers))
	rows := make([][]string, 0, len(servers))
	for _, server := range servers {
		description := "-"
		if server.Description != nil && *server.Description != "" {
			description = *server.Description
		}
		rows = append(rows, []string{
			fmt.Sprint(server.ID), server.Name, server.IP, description,
			fmt.Sprint(j05ServerResourceCount(ctx, server.ID)),
		})
	}
	con.Table([]string{"ID", "Name", "IP", "Description", "Resources Count"}, rows)
	con.NewLine()

	con.Error("⚠️  WARNING: Deleting servers will remove all server configurations!")
	confirmed, err := con.Confirm(ctx, "Are you sure you want to delete all these servers?", false)
	if err != nil || !confirmed {
		return false
	}

	if c.DryRun {
		return true
	}

	con.Info("Deleting servers...")

	deleted := 0
	for _, server := range servers {
		if server.ID == models.LocalhostServerID {
			con.Info("Skipping deletion of Coolify host server (ID: 0)")

			continue
		}
		if err := j05DeleteServer(ctx, server.ID); err != nil {
			con.Error("Failed to delete servers:")
			con.Errorf("Message: %v", err)

			return false
		}
		deleted++
	}

	con.Infof("✓ Deleted %d servers", deleted)
	c.log(ctx, con, fmt.Sprintf("Deleted %d servers for user %s", deleted, c.user.Email))

	return true
}

// handleTeams deletes the teams the user alone owns, transfers the ones with
// an admin to replace them, and removes the user from the rest.
func (c *AdminDeleteUser) handleTeams(ctx context.Context, con *console.Console) bool {
	con.NewLine()
	con.Info("═══════════════════════════════════════")
	con.Info("PHASE 4: HANDLE TEAMS")
	con.Info("═══════════════════════════════════════")
	con.NewLine()

	plan, err := c.teamPlan(ctx)
	if err != nil {
		return false
	}

	if len(plan.EdgeCases) > 0 {
		con.Error("═══════════════════════════════════════")
		con.Error("⚠️  EDGE CASES DETECTED - CANNOT PROCEED")
		con.Error("═══════════════════════════════════════")
		con.NewLine()

		for _, edgeCase := range plan.EdgeCases {
			con.Errorf("Team: %s (ID: %d)", edgeCase.Team.Name, edgeCase.Team.ID)
			con.Errorf("Issue: %s", edgeCase.Reason)
			con.Info("Current members:")
			for _, member := range edgeCase.Team.Members {
				con.Linef("  - %s (%s) - Role: %s", member.Name, member.Email, member.Role)
			}
			con.NewLine()
		}

		con.Error("Please resolve these issues manually before retrying:")
		con.Error("USER DELETION ABORTED DUE TO EDGE CASES")
		c.log(ctx, con, fmt.Sprintf("User deletion aborted for %s: Edge cases in team handling", c.user.Email))

		return false
	}

	if len(plan.Delete)+len(plan.Transfer)+len(plan.Leave) == 0 {
		con.Info("No team changes needed.")

		return true
	}

	if len(plan.Delete) > 0 {
		con.Warn("Teams to be DELETED (user is the only member):")
		rows := make([][]string, 0, len(plan.Delete))
		for _, team := range plan.Delete {
			subscription := "No"
			if team.StripeSubscriptionID != nil && *team.StripeSubscriptionID != "" {
				subscription = "⚠️ YES - " + *team.StripeSubscriptionID
			}
			rows = append(rows, []string{
				fmt.Sprint(team.ID), team.Name,
				fmt.Sprint(j05TeamResourceCount(ctx, team.ID)),
				subscription,
			})
		}
		con.Table([]string{"ID", "Name", "Resources", "Subscription"}, rows)
		con.NewLine()
	}

	if len(plan.Transfer) > 0 {
		con.Warn("Teams where ownership will be TRANSFERRED:")
		rows := make([][]string, 0, len(plan.Transfer))
		for _, item := range plan.Transfer {
			rows = append(rows, []string{
				fmt.Sprint(item.Team.ID), item.Team.Name,
				item.NewOwner.Name, item.NewOwner.Email,
			})
		}
		con.Table([]string{"Team ID", "Team Name", "New Owner", "New Owner Email"}, rows)
		con.NewLine()
	}

	if len(plan.Leave) > 0 {
		con.Warn("Teams where user will be REMOVED (other owners/admins exist):")
		rows := make([][]string, 0, len(plan.Leave))
		for _, team := range plan.Leave {
			rows = append(rows, []string{
				fmt.Sprint(team.ID), team.Name, string(team.Role),
				fmt.Sprint(team.MemberCount() - 1),
			})
		}
		con.Table([]string{"ID", "Name", "User Role", "Other Members"}, rows)
		con.NewLine()
	}

	con.Error("⚠️  WARNING: Team changes affect access control and ownership!")
	confirmed, err := con.Confirm(ctx, "Are you sure you want to proceed with these team changes?", false)
	if err != nil || !confirmed {
		return false
	}

	if c.DryRun {
		return true
	}

	con.Info("Processing team changes...")

	for _, team := range plan.Delete {
		if err := j05DeleteTeam(ctx, team.ID); err != nil {
			con.Error("Failed to process team changes:")
			con.Errorf("Message: %v", err)

			return false
		}
	}
	for _, item := range plan.Transfer {
		if _, err := db.Table("team_user").
			WhereEq("team_id", item.Team.ID).
			WhereEq("user_id", item.NewOwner.ID).
			Update(ctx, db.Values{"role": string(models.RoleOwner)}); err != nil {
			con.Errorf("Failed to transfer team %d: %v", item.Team.ID, err)

			return false
		}
		if _, err := db.Table("team_user").WhereEq("team_id", item.Team.ID).WhereEq("user_id", c.user.ID).Delete(ctx); err != nil {
			con.Errorf("Message: %v", err)

			return false
		}
		if _, err := j05RevokeTeamTokens(ctx, c.user.ID, item.Team.ID); err != nil {
			con.Errorf("Message: %v", err)

			return false
		}
	}
	for _, team := range plan.Leave {
		if _, err := db.Table("team_user").WhereEq("team_id", team.ID).WhereEq("user_id", c.user.ID).Delete(ctx); err != nil {
			con.Errorf("Message: %v", err)

			return false
		}
		if _, err := j05RevokeTeamTokens(ctx, c.user.ID, team.ID); err != nil {
			con.Errorf("Message: %v", err)

			return false
		}
	}

	con.Infof("✓ Teams deleted: %d, ownership transferred: %d, left: %d",
		len(plan.Delete), len(plan.Transfer), len(plan.Leave))
	c.log(ctx, con, fmt.Sprintf("Team changes for user %s: deleted %d, transferred %d, left %d",
		c.user.Email, len(plan.Delete), len(plan.Transfer), len(plan.Leave)))

	return true
}

// deleteUserProfile asks for the final confirmation and deletes the account.
func (c *AdminDeleteUser) deleteUserProfile(ctx context.Context, con *console.Console) bool {
	con.NewLine()
	con.Info("═══════════════════════════════════════")
	con.Info("PHASE 5: DELETE USER PROFILE")
	con.Info("═══════════════════════════════════════")
	con.NewLine()

	con.Warn("⚠️  FINAL STEP - This action is IRREVERSIBLE!")
	con.NewLine()

	verified, twoFactor := "No", "No"
	if c.user.EmailVerifiedAt != nil {
		verified = "Yes"
	}
	if c.user.TwoFactorConfirmedAt != nil {
		twoFactor = "Yes"
	}

	con.Info("User profile to be deleted:")
	con.Table([]string{"Property", "Value"}, [][]string{
		{"Email", c.user.Email},
		{"Name", c.user.Name},
		{"User ID", fmt.Sprint(c.user.ID)},
		{"Created", j05FormatTime(c.user.CreatedAt)},
		{"Email Verified", verified},
		{"2FA Enabled", twoFactor},
	})
	con.NewLine()

	con.Warnf("Type 'DELETE %s' to confirm final deletion:", c.user.Email)
	confirmation, err := con.Ask(ctx, "Confirmation")
	if err != nil {
		return false
	}
	if confirmation != "DELETE "+c.user.Email {
		con.Error("Confirmation text does not match. Deletion cancelled.")

		return false
	}

	if c.DryRun {
		return true
	}

	con.Info("Deleting user profile...")

	if err := j05DeleteUser(ctx, c.user); err != nil {
		con.Error("Failed to delete user profile:")
		con.Errorf("Message: %v", err)

		return false
	}

	con.Info("✓ User profile deleted successfully.")
	c.log(ctx, con, "User profile deleted: "+c.user.Email)

	return true
}

// cancelStripeSubscriptions cancels the subscriptions that the user pays for.
func (c *AdminDeleteUser) cancelStripeSubscriptions(ctx context.Context, con *console.Console) bool {
	con.NewLine()
	con.Info("═══════════════════════════════════════")
	con.Info("PHASE 6: CANCEL STRIPE SUBSCRIPTIONS")
	con.Info("═══════════════════════════════════════")
	con.NewLine()

	billing := services.From(ctx).Billing
	subscriptions, err := stripe.OwnerSubscriptions(ctx, c.user.ID)
	if err != nil {
		con.Errorf("Failed to load the subscriptions: %v", err)

		return false
	}
	if len(subscriptions) == 0 {
		con.Info("No Stripe subscriptions to cancel.")

		return true
	}

	con.Info("Verifying subscriptions in Stripe...")

	verification, err := billing.VerifySubscriptionsInStripe(ctx, c.user.ID)
	if err != nil {
		con.Errorf("Failed to verify the subscriptions: %v", err)

		return false
	}

	if len(verification.Errors) > 0 {
		con.Warn("⚠️  Errors occurred during verification:")
		for _, message := range verification.Errors {
			con.Warnf("  - %s", message)
		}
		con.NewLine()
	}

	if len(verification.NotFound) > 0 {
		con.Warn("⚠️  Subscriptions not found or inactive in Stripe:")
		for _, item := range verification.NotFound {
			con.Linef("  - %s (Team: %s) - %s",
				j05PtrValue(item.Subscription.StripeSubscriptionID),
				j05TeamName(ctx, item.Subscription.TeamID),
				item.Reason)
		}
		con.NewLine()
	}

	if len(verification.Verified) == 0 {
		con.Info("No active subscriptions found in Stripe to cancel.")

		return true
	}

	con.Info("Active Stripe subscriptions to cancel:")
	con.NewLine()

	for _, item := range verification.Verified {
		subscription := item.Subscription
		con.Linef("  - %s (Team: %s)", j05PtrValue(subscription.StripeSubscriptionID), j05TeamName(ctx, subscription.TeamID))
		con.Linef("    Stripe Status: %s", item.StripeStatus)
		if subscription.StripeCancelAtPeriodEnd {
			con.Line("    ⚠️  Already set to cancel at period end")
		}
	}

	con.NewLine()
	con.Error("⚠️  WARNING: Subscriptions will be cancelled IMMEDIATELY (not at period end)!")
	con.Warn("⚠️  NOTE: This operation happens AFTER database commit and cannot be rolled back!")
	confirmed, err := con.Confirm(ctx, "Are you sure you want to cancel all these subscriptions immediately?", false)
	if err != nil || !confirmed {
		return false
	}

	if c.DryRun {
		return true
	}

	con.Info("Cancelling subscriptions...")

	summary, err := billing.CancelAllSubscriptions(ctx, c.user.ID)
	if err != nil {
		con.Errorf("Failed to cancel the subscriptions: %v", err)

		return false
	}

	con.Infof("Cancelled %d subscriptions, %d failed", summary.Cancelled, summary.Failed)
	if summary.Failed > 0 {
		for _, message := range summary.Errors {
			con.Errorf("  - %s", message)
		}

		return false
	}
	c.log(ctx, con, fmt.Sprintf("Cancelled %d Stripe subscriptions for user %s", summary.Cancelled, c.user.Email))

	return true
}

func (c *AdminDeleteUser) displayErrorState(con *console.Console, failedAt string) {
	con.Error("DELETION STATE AT FAILURE")
	con.Errorf("Failed at: %s", failedAt)
	if c.state.DBCommitted {
		con.Error("⚠️  DATABASE COMMITTED - Changes CANNOT be rolled back!")
	} else {
		con.Info("✓ Database changes were ROLLED BACK")
	}
	con.Errorf("User email: %s", c.user.Email)
	con.Errorf("User ID: %d", c.user.ID)
}

// log writes a line about the deletion to the application log and to the
// dedicated deletion log file, as the PHP command does.
func (c *AdminDeleteUser) log(ctx context.Context, con *console.Console, message string) {
	prefix := "[CloudDeleteUser] "
	if c.DryRun {
		prefix = "[DRY RUN] " + prefix
	}
	line := prefix + message

	slog.InfoContext(ctx, line)
	con.Verbose(line)

	path := config.From(ctx).App.StoragePath("logs", "user-deletions.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = file.Close() }()

	_, _ = fmt.Fprintf(file, "[%s] %s\n", time.Now().Format("2006-01-02 15:04:05"), line)
}

// j05Team is a team the user belongs to, with its members.
type j05Team struct {
	ID                   int64
	Name                 string
	Role                 models.Role
	Members              []j05Member
	StripeSubscriptionID *string
}

type j05Member struct {
	ID    int64  `db:"id"`
	Name  string `db:"name"`
	Email string `db:"email"`
	Role  models.Role
}

func (t j05Team) MemberCount() int { return len(t.Members) }

type j05TeamPlan struct {
	Delete    []j05Team
	Transfer  []j05Transfer
	Leave     []j05Team
	EdgeCases []j05EdgeCase
}

type j05Transfer struct {
	Team     j05Team
	NewOwner j05Member
}

type j05EdgeCase struct {
	Team   j05Team
	Reason string
}

func (c *AdminDeleteUser) teamPlan(ctx context.Context) (j05TeamPlan, error) {
	var plan j05TeamPlan

	teams, err := j05LoadUserTeams(ctx, c.user.ID)
	if err != nil {
		return plan, err
	}

	for _, team := range teams {
		if team.ID == models.RootTeamID {
			continue
		}

		switch {
		case team.MemberCount() == 1:
			plan.Delete = append(plan.Delete, team)
		case team.Role.IsOwner():
			otherOwners := 0
			for _, member := range team.Members {
				if member.ID != c.user.ID && member.Role.IsOwner() {
					otherOwners++
				}
			}
			if otherOwners > 0 {
				if j05UserPaysForTeam(team) {
					plan.EdgeCases = append(plan.EdgeCases, j05EdgeCase{
						Team:   team,
						Reason: "User is paying for the team's Stripe subscription but there are other owners. The subscription needs to be cancelled or transferred to another owner's payment method.",
					})
				} else {
					plan.Leave = append(plan.Leave, team)
				}

				continue
			}

			var newOwner *j05Member
			for i := range team.Members {
				member := team.Members[i]
				if member.ID != c.user.ID && member.Role.IsAdmin() {
					newOwner = &team.Members[i]

					break
				}
			}
			if newOwner == nil {
				plan.EdgeCases = append(plan.EdgeCases, j05EdgeCase{
					Team:   team,
					Reason: "No suitable owner replacement found. Team has only regular members without admin privileges.",
				})

				continue
			}
			plan.Transfer = append(plan.Transfer, j05Transfer{Team: team, NewOwner: *newOwner})
		default:
			plan.Leave = append(plan.Leave, team)
		}
	}

	return plan, nil
}

func j05UserPaysForTeam(team j05Team) bool {
	return team.StripeSubscriptionID != nil && *team.StripeSubscriptionID != ""
}

func j05LoadUserTeams(ctx context.Context, userID int64) ([]j05Team, error) {
	type membership struct {
		TeamID int64  `db:"team_id"`
		Role   string `db:"role"`
	}

	memberships, err := db.Table("team_user").
		Select("team_id", "role").
		WhereEq("user_id", userID).
		OrderBy("team_id").
		Get[membership](ctx)
	if err != nil {
		return nil, fmt.Errorf("load the teams of user %d: %w", userID, err)
	}

	teams := make([]j05Team, 0, len(memberships))
	for _, row := range memberships {
		team, err := model.Find[models.Team](ctx, row.TeamID)
		if err != nil {
			if db.IsNotFound(err) {
				continue
			}

			return nil, fmt.Errorf("load team %d: %w", row.TeamID, err)
		}

		members, err := db.Table("team_user").
			Select("team_user.user_id as id", "users.name", "users.email", "team_user.role").
			Join("users", "users.id", "=", "team_user.user_id").
			WhereEq("team_user.team_id", row.TeamID).
			OrderBy("team_user.user_id").
			Get[j05Member](ctx)
		if err != nil {
			return nil, fmt.Errorf("load the members of team %d: %w", row.TeamID, err)
		}

		var subscriptionID *string
		subscription, err := db.Table("subscriptions").
			Select("stripe_subscription_id").
			WhereEq("team_id", row.TeamID).
			First[struct {
			StripeSubscriptionID *string `db:"stripe_subscription_id"`
		}](ctx)
		if err == nil {
			subscriptionID = subscription.StripeSubscriptionID
		} else if !db.IsNotFound(err) {
			return nil, fmt.Errorf("load the subscription of team %d: %w", row.TeamID, err)
		}

		teams = append(teams, j05Team{
			ID:                   team.ID,
			Name:                 team.Name,
			Role:                 models.Role(row.Role),
			Members:              members,
			StripeSubscriptionID: subscriptionID,
		})
	}

	return teams, nil
}

// j05Server is a server row of the deletion preview.
type j05Server struct {
	ID          int64   `db:"id"`
	Name        string  `db:"name"`
	IP          string  `db:"ip"`
	Description *string `db:"description"`
}

// j05Resource is one application, database, or service of a team.
type j05Resource struct {
	ID              int64   `db:"id"`
	UUID            string  `db:"uuid"`
	Name            string  `db:"name"`
	Status          string  `db:"status"`
	Table           string  `db:"-"`
	Morph           string  `db:"-"`
	Model           string  `db:"-"`
	DestinationType *string `db:"destination_type"`
	DestinationID   *int64  `db:"destination_id"`
	ServerName      string  `db:"-"`
}

// j05TeamResources holds the resources of one team.
type j05TeamResources struct {
	Servers      []j05Server
	Applications []j05Resource
	Databases    []j05Resource
	Services     []j05Resource
}

var j05DatabaseTables = []struct{ Table, Morph, Model string }{
	{"standalone_postgresqls", `App\Models\StandalonePostgresql`, "StandalonePostgresql"},
	{"standalone_mysqls", `App\Models\StandaloneMysql`, "StandaloneMysql"},
	{"standalone_mariadbs", `App\Models\StandaloneMariadb`, "StandaloneMariadb"},
	{"standalone_mongodbs", `App\Models\StandaloneMongodb`, "StandaloneMongodb"},
	{"standalone_redis", `App\Models\StandaloneRedis`, "StandaloneRedis"},
	{"standalone_keydbs", `App\Models\StandaloneKeydb`, "StandaloneKeydb"},
	{"standalone_dragonflies", `App\Models\StandaloneDragonfly`, "StandaloneDragonfly"},
	{"standalone_clickhouses", `App\Models\StandaloneClickhouse`, "StandaloneClickhouse"},
	{"standalone_sqlites", `App\Models\StandaloneSqlite`, "StandaloneSqlite"},
}

// j05LoadTeamResources reads the servers and the resources of a team. A
// resource belongs to the team of its environment's project.
func j05LoadTeamResources(ctx context.Context, teamID int64) (j05TeamResources, error) {
	var resources j05TeamResources

	servers, err := db.Table("servers").
		Select("id", "name", "ip", "description").
		WhereEq("team_id", teamID).
		OrderBy("id").
		Get[j05Server](ctx)
	if err != nil {
		return resources, fmt.Errorf("load the servers of team %d: %w", teamID, err)
	}
	resources.Servers = servers

	environmentIDs, err := db.Select[int64](ctx,
		"select id from environments where project_id in (select id from projects where team_id = ?)", teamID)
	if err != nil {
		return resources, fmt.Errorf("load the environments of team %d: %w", teamID, err)
	}
	if len(environmentIDs) == 0 {
		return resources, nil
	}

	directory, err := j05LoadServerDirectory(ctx)
	if err != nil {
		return resources, err
	}

	applications, err := db.Table("applications").
		Select("id", "uuid", "name", "status", "destination_type", "destination_id").
		WhereIn("environment_id", environmentIDs).
		OrderBy("id").
		Get[j05Resource](ctx)
	if err != nil {
		return resources, fmt.Errorf("load the applications of team %d: %w", teamID, err)
	}
	for i := range applications {
		applications[i].ServerName = directory.serverName(applications[i].DestinationType, applications[i].DestinationID)
	}
	resources.Applications = applications

	services, err := db.Table("services").
		Select("id", "uuid", "name", "destination_type", "destination_id").
		WhereIn("environment_id", environmentIDs).
		OrderBy("id").
		Get[j05Resource](ctx)
	if err != nil {
		return resources, fmt.Errorf("load the services of team %d: %w", teamID, err)
	}
	for i := range services {
		services[i].ServerName = directory.serverName(services[i].DestinationType, services[i].DestinationID)
	}
	resources.Services = services

	for _, database := range j05DatabaseTables {
		query := db.Table(database.Table).
			Select("id", "uuid", "name", "destination_type", "destination_id").
			WhereIn("environment_id", environmentIDs)
		if database.Table == "standalone_postgresqls" {
			// The instance database is a sentinel row at id 0.
			query = query.WhereNe("id", int64(0))
		}

		rows, err := query.OrderBy("id").Get[j05Resource](ctx)
		if err != nil {
			return resources, fmt.Errorf("load %s of team %d: %w", database.Table, teamID, err)
		}
		for i := range rows {
			rows[i].Table = database.Table
			rows[i].Morph = database.Morph
			rows[i].Model = database.Model
			rows[i].ServerName = directory.serverName(rows[i].DestinationType, rows[i].DestinationID)
		}
		resources.Databases = append(resources.Databases, rows...)
	}

	return resources, nil
}

// j05ServerDirectory maps a destination to its server.
type j05ServerDirectory struct {
	names         map[int64]string
	byDestination map[string]map[int64]int64
}

func j05LoadServerDirectory(ctx context.Context) (*j05ServerDirectory, error) {
	directory := &j05ServerDirectory{
		names:         map[int64]string{},
		byDestination: map[string]map[int64]int64{},
	}

	type serverRow struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	servers, err := db.Table("servers").Select("id", "name").Get[serverRow](ctx)
	if err != nil {
		return nil, fmt.Errorf("load the servers: %w", err)
	}
	for _, server := range servers {
		directory.names[server.ID] = server.Name
	}

	type destinationRow struct {
		ID       int64 `db:"id"`
		ServerID int64 `db:"server_id"`
	}
	for morph, table := range map[string]string{
		j05StandaloneDockerMorph: "standalone_dockers",
		j05SwarmDockerMorph:      "swarm_dockers",
	} {
		destinations, err := db.Table(table).Select("id", "server_id").Get[destinationRow](ctx)
		if err != nil {
			return nil, fmt.Errorf("load the %s destinations: %w", table, err)
		}
		directory.byDestination[morph] = map[int64]int64{}
		for _, destination := range destinations {
			directory.byDestination[morph][destination.ID] = destination.ServerID
		}
	}

	return directory, nil
}

func (d *j05ServerDirectory) serverName(destinationType *string, destinationID *int64) string {
	if destinationType == nil || destinationID == nil {
		return "-"
	}
	serverID, ok := d.byDestination[*destinationType][*destinationID]
	if !ok {
		return "-"
	}

	return d.names[serverID]
}

func j05DeleteApplication(ctx context.Context, applicationID int64, uuid string) error {
	deletes := []struct {
		table  string
		column string
		value  any
	}{
		{"application_settings", "application_id", applicationID},
		{"application_previews", "application_id", applicationID},
		{"application_deployment_queues", "application_id", uuid},
		{"scheduled_tasks", "application_id", applicationID},
		{"environment_variables", "resourceable_id", applicationID},
		{"local_persistent_volumes", "resource_id", applicationID},
		{"secret_manager_links", "resourceable_id", applicationID},
		{"taggables", "taggable_id", applicationID},
	}

	for _, statement := range deletes {
		query := db.Table(statement.table).WhereEq(statement.column, statement.value)
		switch statement.table {
		case "environment_variables":
			query = query.WhereEq("resourceable_type", j05ApplicationMorph)
		case "local_persistent_volumes":
			query = query.WhereEq("resource_type", j05ApplicationMorph)
		case "secret_manager_links":
			query = query.WhereEq("resourceable_type", j05ApplicationMorph)
		case "taggables":
			query = query.WhereEq("taggable_type", j05ApplicationMorph)
		}

		if _, err := query.Delete(ctx); err != nil {
			return fmt.Errorf("delete the %s rows of application %d: %w", statement.table, applicationID, err)
		}
	}

	if _, err := db.Table("applications").WhereEq("id", applicationID).Delete(ctx); err != nil {
		return fmt.Errorf("delete application %d: %w", applicationID, err)
	}

	return nil
}

func j05DeleteDatabase(ctx context.Context, table, morph string, databaseID int64) error {
	deletes := []struct {
		table  string
		column string
		value  any
	}{
		{"local_persistent_volumes", "resource_id", databaseID},
		{"scheduled_database_backups", "database_id", databaseID},
		{"environment_variables", "resourceable_id", databaseID},
		{"taggables", "taggable_id", databaseID},
	}

	for _, statement := range deletes {
		query := db.Table(statement.table).WhereEq(statement.column, statement.value)
		switch statement.table {
		case "local_persistent_volumes":
			query = query.WhereEq("resource_type", morph)
		case "scheduled_database_backups":
			query = query.WhereEq("database_type", morph)
		case "environment_variables":
			query = query.WhereEq("resourceable_type", morph)
		case "taggables":
			query = query.WhereEq("taggable_type", morph)
		}

		if _, err := query.Delete(ctx); err != nil {
			return fmt.Errorf("delete the %s rows of %s %d: %w", statement.table, table, databaseID, err)
		}
	}

	if _, err := db.Table(table).WhereEq("id", databaseID).Delete(ctx); err != nil {
		return fmt.Errorf("delete %s %d: %w", table, databaseID, err)
	}

	return nil
}

// j05DeleteServer deletes a server and the records that belong to it.
func j05DeleteServer(ctx context.Context, serverID int64) error {
	for _, statement := range []struct{ table, column string }{
		{"standalone_dockers", "server_id"},
		{"swarm_dockers", "server_id"},
		{"github_runner_executions", "server_id"},
		{"github_runner_configs", "server_id"},
		{"server_settings", "server_id"},
		{"ssl_certificates", "server_id"},
		{"notification_throttles", "notifiable_id"},
		{"image_scan_policies", "scope_id"},
	} {
		query := db.Table(statement.table).WhereEq(statement.column, serverID)
		switch statement.table {
		case "notification_throttles":
			query = query.WhereEq("notifiable_type", j05ServerMorph)
		case "image_scan_policies":
			query = query.WhereEq("scope_type", j05ServerMorph)
		}

		if _, err := query.Delete(ctx); err != nil {
			return fmt.Errorf("delete the %s rows of server %d: %w", statement.table, serverID, err)
		}
	}

	// Queued deployments can never start once their server is gone.
	if _, err := db.Table("application_deployment_queues").
		WhereEq("server_id", serverID).
		WhereEq("status", "queued").
		Update(ctx, db.Values{"status": "failed", "finished_at": time.Now()}); err != nil {
		return fmt.Errorf("fail the queued deployments of server %d: %w", serverID, err)
	}

	if _, err := db.Table("servers").WhereEq("id", serverID).Delete(ctx); err != nil {
		return fmt.Errorf("delete server %d: %w", serverID, err)
	}

	return nil
}

// j05DeleteTeam deletes a team and the records that its model deletes.
func j05DeleteTeam(ctx context.Context, teamID int64) error {
	type sourceRow struct {
		ID           int64 `db:"id"`
		IsSystemWide bool  `db:"is_system_wide"`
	}

	for _, table := range []string{"github_apps", "gitlab_apps", "gitea_apps"} {
		sources, err := db.Table(table).Select("id", "is_system_wide").WhereEq("team_id", teamID).Get[sourceRow](ctx)
		if err != nil {
			return fmt.Errorf("load the %s of team %d: %w", table, teamID, err)
		}
		for _, source := range sources {
			if source.IsSystemWide {
				// Instance-wide sources stay available to the root team.
				if _, err := db.Table(table).WhereEq("id", source.ID).Update(ctx, db.Values{"team_id": models.RootTeamID}); err != nil {
					return fmt.Errorf("move %s %d to the root team: %w", table, source.ID, err)
				}

				continue
			}
			if _, err := db.Table(table).WhereEq("id", source.ID).Delete(ctx); err != nil {
				return fmt.Errorf("delete %s %d: %w", table, source.ID, err)
			}
		}
	}

	if _, err := j05RevokeAllTeamTokens(ctx, teamID); err != nil {
		return err
	}

	tagIDs, err := db.Table("tags").Select("id").WhereEq("team_id", teamID).Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("load the tags of team %d: %w", teamID, err)
	}
	if len(tagIDs) > 0 {
		if _, err := db.Table("taggables").WhereIn("tag_id", tagIDs).Delete(ctx); err != nil {
			return fmt.Errorf("delete the tag links of team %d: %w", teamID, err)
		}
		if _, err := db.Table("tags").WhereEq("team_id", teamID).Delete(ctx); err != nil {
			return fmt.Errorf("delete the tags of team %d: %w", teamID, err)
		}
	}

	for _, statement := range []string{"private_keys", "s3_storages"} {
		if _, err := db.Table(statement).WhereEq("team_id", teamID).Delete(ctx); err != nil {
			return fmt.Errorf("delete the %s of team %d: %w", statement, teamID, err)
		}
	}

	if _, err := db.Table("shared_environment_variables").
		WhereEq("team_id", teamID).
		WhereEq("type", "team").
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the shared variables of team %d: %w", teamID, err)
	}

	if _, err := db.Table("image_scan_policies").
		WhereEq("scope_type", j05TeamMorph).
		WhereEq("scope_id", teamID).
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the image scan policies of team %d: %w", teamID, err)
	}
	if _, err := db.Table("image_scan_ignores").WhereEq("team_id", teamID).Delete(ctx); err != nil {
		return fmt.Errorf("delete the image scan ignores of team %d: %w", teamID, err)
	}

	if _, err := db.Table("teams").WhereEq("id", teamID).Delete(ctx); err != nil {
		return fmt.Errorf("delete team %d: %w", teamID, err)
	}

	return nil
}

// j05DeleteUser deletes the account and finishes its remaining teams, as the
// PHP user model's deleting hook does.
func j05DeleteUser(ctx context.Context, user *models.User) error {
	if _, err := j05RevokeUserTokens(ctx, user.ID, "user_deleted"); err != nil {
		return err
	}

	teams, err := j05LoadUserTeams(ctx, user.ID)
	if err != nil {
		return err
	}

	for _, team := range teams {
		if team.MemberCount() == 1 {
			if team.ID == models.RootTeamID {
				return fmt.Errorf("user is alone in the root team, cannot delete")
			}
			if err := j05FinalizeTeamDeletion(ctx, user, team.ID); err != nil {
				return err
			}
			if _, err := db.Table("team_invitations").WhereEq("email", user.Email).Delete(ctx); err != nil {
				return fmt.Errorf("delete the invitations of %s: %w", user.Email, err)
			}

			continue
		}

		if team.Role.IsOwner() {
			var replacement *j05Member
			for i := range team.Members {
				member := team.Members[i]
				if member.ID == user.ID {
					continue
				}
				if member.Role.IsAdmin() {
					replacement = &team.Members[i]

					break
				}
			}

			if replacement == nil {
				for i := range team.Members {
					member := team.Members[i]
					if member.ID != user.ID && member.Role.IsMember() {
						replacement = &team.Members[i]

						break
					}
				}
			}

			if replacement != nil {
				if replacement.Role.IsMember() {
					if _, err := db.Table("team_user").
						WhereEq("team_id", team.ID).
						WhereEq("user_id", replacement.ID).
						Update(ctx, db.Values{"role": string(models.RoleOwner)}); err != nil {
						return fmt.Errorf("make user %d the owner of team %d: %w", replacement.ID, team.ID, err)
					}
				}
				if _, err := db.Table("team_user").WhereEq("team_id", team.ID).WhereEq("user_id", user.ID).Delete(ctx); err != nil {
					return fmt.Errorf("remove user %d from team %d: %w", user.ID, team.ID, err)
				}

				continue
			}

			if err := j05FinalizeTeamDeletion(ctx, user, team.ID); err != nil {
				return err
			}

			continue
		}

		if _, err := db.Table("team_user").WhereEq("team_id", team.ID).WhereEq("user_id", user.ID).Delete(ctx); err != nil {
			return fmt.Errorf("remove user %d from team %d: %w", user.ID, team.ID, err)
		}
	}

	if _, err := db.Table("users").WhereEq("id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("delete user %d: %w", user.ID, err)
	}

	return nil
}

// j05FinalizeTeamDeletion deletes the resources, servers, and projects of a
// team before deleting the team itself.
func j05FinalizeTeamDeletion(ctx context.Context, user *models.User, teamID int64) error {
	resources, err := j05LoadTeamResources(ctx, teamID)
	if err != nil {
		return err
	}

	for _, server := range resources.Servers {
		serverResources, err := j05LoadServerResources(ctx, server.ID)
		if err != nil {
			return err
		}
		for _, application := range serverResources.Applications {
			if err := j05DeleteApplication(ctx, application.ID, application.UUID); err != nil {
				return err
			}
		}
		for _, database := range serverResources.Databases {
			if err := j05DeleteDatabase(ctx, database.Table, database.Morph, database.ID); err != nil {
				return err
			}
		}
		if err := j05DeleteServer(ctx, server.ID); err != nil {
			return err
		}
	}

	if err := j05DeleteTeamProjects(ctx, teamID); err != nil {
		return err
	}

	if _, err := db.Table("team_user").WhereEq("team_id", teamID).WhereEq("user_id", user.ID).Delete(ctx); err != nil {
		return fmt.Errorf("remove user %d from team %d: %w", user.ID, teamID, err)
	}

	return j05DeleteTeam(ctx, teamID)
}

// j05LoadServerResources reads the resources deployed to one server.
func j05LoadServerResources(ctx context.Context, serverID int64) (j05TeamResources, error) {
	var resources j05TeamResources

	directory, err := j05LoadServerDirectory(ctx)
	if err != nil {
		return resources, err
	}

	destinations := map[string][]int64{}
	for morph, byDestination := range directory.byDestination {
		for destinationID, destinationServerID := range byDestination {
			if destinationServerID == serverID {
				destinations[morph] = append(destinations[morph], destinationID)
			}
		}
	}

	load := func(table string) ([]j05Resource, error) {
		var rows []j05Resource
		for morph, ids := range destinations {
			found, err := db.Table(table).
				Select("id", "uuid", "name", "destination_type", "destination_id").
				WhereEq("destination_type", morph).
				WhereIn("destination_id", ids).
				Get[j05Resource](ctx)
			if err != nil {
				return nil, fmt.Errorf("load %s of server %d: %w", table, serverID, err)
			}
			rows = append(rows, found...)
		}

		return rows, nil
	}

	applications, err := load("applications")
	if err != nil {
		return resources, err
	}
	resources.Applications = applications

	for _, database := range j05DatabaseTables {
		rows, err := load(database.Table)
		if err != nil {
			return resources, err
		}
		for i := range rows {
			rows[i].Table = database.Table
			rows[i].Morph = database.Morph
			rows[i].Model = database.Model
		}
		resources.Databases = append(resources.Databases, rows...)
	}

	return resources, nil
}

// j05DeleteTeamProjects deletes the projects of a team and their environments.
func j05DeleteTeamProjects(ctx context.Context, teamID int64) error {
	projectIDs, err := db.Table("projects").Select("id").WhereEq("team_id", teamID).Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("load the projects of team %d: %w", teamID, err)
	}
	if len(projectIDs) == 0 {
		return nil
	}

	environmentIDs, err := db.Table("environments").Select("id").WhereIn("project_id", projectIDs).Pluck[int64](ctx, "id")
	if err != nil {
		return fmt.Errorf("load the environments of team %d: %w", teamID, err)
	}

	if len(environmentIDs) > 0 {
		if _, err := db.Table("shared_environment_variables").
			WhereEq("type", "environment").
			WhereIn("environment_id", environmentIDs).
			Delete(ctx); err != nil {
			return fmt.Errorf("delete the shared variables of the environments of team %d: %w", teamID, err)
		}
		if _, err := db.Table("environments").WhereIn("id", environmentIDs).Delete(ctx); err != nil {
			return fmt.Errorf("delete the environments of team %d: %w", teamID, err)
		}
	}

	if _, err := db.Table("project_settings").WhereIn("project_id", projectIDs).Delete(ctx); err != nil {
		return fmt.Errorf("delete the project settings of team %d: %w", teamID, err)
	}
	if _, err := db.Table("shared_environment_variables").
		WhereEq("type", "project").
		WhereIn("project_id", projectIDs).
		Delete(ctx); err != nil {
		return fmt.Errorf("delete the shared variables of the projects of team %d: %w", teamID, err)
	}
	if _, err := db.Table("projects").WhereIn("id", projectIDs).Delete(ctx); err != nil {
		return fmt.Errorf("delete the projects of team %d: %w", teamID, err)
	}

	return nil
}

func j05ServerResourceCount(ctx context.Context, serverID int64) int {
	resources, err := j05LoadServerResources(ctx, serverID)
	if err != nil {
		return 0
	}

	return len(resources.Applications) + len(resources.Databases)
}

func j05TeamResourceCount(ctx context.Context, teamID int64) int {
	resources, err := j05LoadTeamResources(ctx, teamID)
	if err != nil {
		return 0
	}

	return len(resources.Applications) + len(resources.Databases) + len(resources.Services)
}

func j05FormatTime(value *time.Time) string {
	if value == nil {
		return ""
	}

	return value.Format("2006-01-02 15:04:05")
}

func j05IsCloud(ctx context.Context) bool {
	return services.From(ctx).Billing.IsCloud()
}

func j05ActiveSubscriptionCount(ctx context.Context, userID int64) int {
	subscriptions, err := stripe.OwnerSubscriptions(ctx, userID)
	if err != nil {
		return 0
	}

	return len(subscriptions)
}

func j05TeamName(ctx context.Context, teamID int64) string {
	team, err := model.Find[models.Team](ctx, teamID)
	if err != nil {
		return fmt.Sprintf("#%d", teamID)
	}

	return team.Name
}

func j05PtrValue(value *string) string {
	if value == nil {
		return ""
	}

	return *value
}
