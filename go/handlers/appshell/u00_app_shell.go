// Package appshell serves the U-00 application shell: the navbar data every
// signed-in page renders, the dashboard it frames, and the small actions of the
// shell itself (team switch, global search, feedback, upgrade banner).
package appshell

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"go.laravel.com/cache"
	"go.laravel.com/config"
	"go.laravel.com/date"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/starui"
	"app/internal/avatar"
	"app/internal/teamscope"
	"app/internal/versions"
	"app/models"
	"app/policies"
)

// u00NoShell says the database has no Coolify schema to build the shell from,
// as a narrow test fixture does. teamscope reads a missing team table the same
// way: the page still renders, without chrome.
var u00NoShell = errors.New("the database has no application shell schema")

// U00Team is a team of the navbar switcher.
type U00Team struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

// U00User is the account of the account menu.
type U00User struct {
	Name    string `json:"name"`
	Email   string `json:"email"`
	Initial string `json:"initial"`
	// AvatarURL is the profile picture, or an empty string without one.
	AvatarURL string `json:"avatarUrl"`
}

// U00Deployment is one running or queued deployment of the indicator.
type U00Deployment struct {
	ID              int64  `json:"id"`
	ApplicationName string `json:"applicationName"`
	Status          string `json:"status"`
	URL             string `json:"url"`
}

// U00Upgrade is the state of the upgrade banner.
type U00Upgrade struct {
	Available      bool   `json:"available"`
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	CanUpgrade     bool   `json:"canUpgrade"`
}

// U00Shell is the shared prop every signed-in page reads. It carries only what
// the navbar, the team switcher, the account menu, the search palette, the
// deployment indicator and the popups draw.
type U00Shell struct {
	User                 U00User         `json:"user"`
	Team                 U00Team         `json:"team"`
	Teams                []U00Team       `json:"teams"`
	Deployments          []U00Deployment `json:"deployments"`
	Upgrade              U00Upgrade      `json:"upgrade"`
	ChangelogUnread      int             `json:"changelogUnread"`
	NotificationsEnabled bool            `json:"notificationsEnabled"`
	SponsorshipPopup     bool            `json:"sponsorshipPopup"`
	Dev                  bool            `json:"dev"`
	Cloud                bool            `json:"cloud"`
	InstanceAdmin        bool            `json:"instanceAdmin"`
	TeamWide             bool            `json:"teamWide"`
	// TerminalAccess shows the Terminal entry: the user is an admin or owner
	// of the team (the canAccessTerminal gate).
	TerminalAccess bool   `json:"terminalAccess"`
	Version        string `json:"version"`
	// AdminLink shows the Admin entry: the root user on Cloud or a dev instance.
	AdminLink bool `json:"adminLink"`
	// BillingLink is the Subscription entry on Coolify Cloud, or empty.
	BillingLink string `json:"billingLink"`
	// Star is the star button of a resource or server page, or null.
	Star *starui.U26State `json:"star"`
}

// U00Share returns the shell prop of the request. A guest gets no shell, so
// the signed-out pages keep their own layout.
func U00Share(r *web.Request) (inertia.Props, error) {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return nil, nil
	}

	shell, err := u00Shell(r, user)
	if errors.Is(err, u00NoShell) {
		return nil, nil
	}
	if err != nil {
		// A narrow fixture, such as the broadcasting tests, has no Coolify
		// tables beyond the ones it seeds: the request still runs, without the
		// navbar.
		if teamscope.U006MissingTeamSchema(err) {
			return nil, nil
		}

		return nil, err
	}

	return inertia.Props{"shell": shell}, nil
}

func u00Shell(r *web.Request, user *models.User) (U00Shell, error) {
	cfg := config.From(r)
	shell := U00Shell{
		User: U00User{
			Name:      user.Name,
			Email:     user.Email,
			Initial:   u00Initial(user.Name, user.Email),
			AvatarURL: avatar.UserURL(r, user, user.ID),
		},
		Version: os.Getenv("COOLIFY_VERSION"),
		Dev:     cfg.App.Env == "local",
		Cloud:   u00Cloud(),
	}

	loaded, err := model.Query[models.User]().With("teams").WhereEq("id", user.ID).First(r)
	if err != nil {
		if teamscope.U006MissingTeamSchema(err) {
			return U00Shell{}, u00NoShell
		}
		return U00Shell{}, fmt.Errorf("load the teams of user %d: %w", user.ID, err)
	}
	for _, membership := range loaded.Teams {
		shell.Teams = append(shell.Teams, U00Team{ID: membership.ID, Name: membership.Name})
	}

	teamID, hasTeam := teamscope.U006SessionTeamID(r)
	if hasTeam {
		team, err := teamscope.U006Team(r, teamID)
		if err != nil {
			return U00Shell{}, err
		}
		shell.Team = U00Team{ID: team.ID, Name: team.Name}
	} else if len(shell.Teams) > 0 {
		shell.Team = shell.Teams[0]
	}

	admin, err := user.IsInstanceAdmin(r)
	if err != nil {
		return U00Shell{}, fmt.Errorf("read the instance role of user %d: %w", user.ID, err)
	}
	shell.InstanceAdmin = admin

	settings, err := models.InstanceSettingsFor(r)
	if err != nil && !db.IsNotFound(err) && !teamscope.U006MissingTeamSchema(err) {
		return U00Shell{}, fmt.Errorf("load the instance settings: %w", err)
	}
	if settings != nil {
		shell.Upgrade = u00Upgrade(r, settings, admin, shell.Cloud)
		shell.SponsorshipPopup = settings.IsSponsorshipPopupEnabled && !shell.Dev && !shell.Cloud
	}

	if hasTeam {
		wide, err := u00CanSeeTeam(r, user, teamID)
		if err != nil {
			return U00Shell{}, err
		}
		shell.TeamWide = wide

		terminal, err := user.IsAdminOfTeam(r, teamID)
		if err != nil {
			return U00Shell{}, fmt.Errorf("read the team role of user %d: %w", user.ID, err)
		}
		shell.TerminalAccess = terminal

		notifications, err := models.LoadTeamNotificationSettings(r, teamID)
		if err != nil {
			return U00Shell{}, err
		}
		for _, channel := range models.NotificationChannels() {
			if notifications.IsEnabled(channel) {
				shell.NotificationsEnabled = true

				break
			}
		}
	}

	if err := u26Extend(r, user, &shell, teamID, hasTeam); err != nil {
		return U00Shell{}, err
	}
	if err := u25Extend(r, user, &shell, teamID, hasTeam); err != nil {
		return U00Shell{}, err
	}

	shell.ChangelogUnread, err = u00ChangelogUnread(r, user, cfg)
	if err != nil {
		return U00Shell{}, err
	}

	if shell.TeamWide {
		shell.Deployments, err = u00Deployments(r, teamID)
		if err != nil {
			return U00Shell{}, err
		}
	}

	return shell, nil
}

// u00CanSeeTeam reports whether the user may work on the whole team. A member
// whose grants cover only some projects sees no team-wide list, as
// EnsureTeamWideAccess keeps them out of the PHP team pages.
func u00CanSeeTeam(r *web.Request, user *models.User, teamID int64) (bool, error) {
	if user == nil {
		return false, nil
	}
	if _, ok := teamscope.U006SessionTeamID(r); !ok {
		return false, nil
	}

	return policies.NewResolver(r.Context()).CoversWholeTeam(r, user, teamID)
}

func u00Initial(name, email string) string {
	value := strings.TrimSpace(name)
	if value == "" {
		value = strings.TrimSpace(email)
	}
	runes := []rune(value)
	if len(runes) == 0 {
		return "A"
	}

	return strings.ToUpper(string(runes[0]))
}

func u00Upgrade(r *web.Request, settings *models.InstanceSettings, admin, cloud bool) U00Upgrade {
	upgrade := U00Upgrade{
		CurrentVersion: os.Getenv("COOLIFY_VERSION"),
		CanUpgrade:     admin && !cloud,
	}
	if cloud || !settings.NewVersionAvailable {
		return upgrade
	}

	upgrade.Available = true
	upgrade.LatestVersion = u00CachedLatestVersion(r)

	return upgrade
}

// u00Cloud is isCloud(): an instance image sets SELF_HOSTED=false. Anything
// else, including a development checkout, is self-hosted.
func u00Cloud() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("SELF_HOSTED"))) {
	case "false", "0":
		return true
	}

	return false
}

// u00CachedLatestVersion reads the versions.json copy that CheckForUpdates
// stores, as get_latest_version_of_coolify does from the cache.
func u00CachedLatestVersion(r *web.Request) string {
	cfg := config.From(r)
	settings, err := models.InstanceSettingsFor(r)
	if err != nil {
		return ""
	}
	upstream, err := versions.ReadUpstream(cfg.App.BasePath + "/upstream.json")
	if err != nil {
		return ""
	}
	previous := ""
	if settings.PreviousUpdateChannel != nil {
		previous = *settings.PreviousUpdateChannel
	}
	snapshot, err := versions.Config{CurrentVersion: os.Getenv("COOLIFY_VERSION")}.
		Load(cfg.App.StoragePath("app", "versions.json"), versions.Settings{
			UpdateChannel:         settings.UpdateChannel,
			PreviousUpdateChannel: previous,
			HelperVersion:         settings.HelperVersion,
		}, upstream)
	if err != nil {
		return ""
	}

	return snapshot.Coolify.Version
}

func u00ChangelogUnread(r *web.Request, user *models.User, cfg *config.Config) (int, error) {
	return cache.Remember(r, versions.UnreadCountCacheKey(user.ID), versions.UnreadCountCacheTTL, func(ctx context.Context) (int, error) {
		entries, err := versions.AllEntries(cfg.App.BasePath, date.Now(ctx))
		if err != nil {
			return 0, fmt.Errorf("read the changelog: %w", err)
		}
		read, err := models.ChangelogReadIdentifiers(ctx, user.ID)
		if err != nil {
			if teamscope.U006MissingTeamSchema(err) {
				return 0, nil
			}
			return 0, fmt.Errorf("read the changelog reads of user %d: %w", user.ID, err)
		}

		return versions.UnreadCount(entries, read), nil
	})
}

func u00Deployments(r *web.Request, teamID int64) ([]U00Deployment, error) {
	applications, err := models.ApplicationIDsOwnedByTeam(r, teamID)
	if err != nil {
		return nil, err
	}
	if len(applications) == 0 {
		return []U00Deployment{}, nil
	}

	queues, err := model.Query[models.ApplicationDeploymentQueue]().
		WhereIn("application_id", applications).
		WhereIn("status", []models.ApplicationDeploymentStatus{
			models.DeploymentQueued,
			models.DeploymentInProgress,
		}).
		OrderBy("id").
		Get(r)
	if err != nil {
		return nil, fmt.Errorf("list the running deployments of team %d: %w", teamID, err)
	}

	deployments := make([]U00Deployment, 0, len(queues))
	for _, queue := range queues {
		name := ""
		if queue.ApplicationName != nil {
			name = *queue.ApplicationName
		}
		url := ""
		if queue.DeploymentURL != nil {
			url = *queue.DeploymentURL
		}
		deployments = append(deployments, U00Deployment{
			ID:              queue.ID,
			ApplicationName: name,
			Status:          string(queue.Status),
			URL:             url,
		})
	}

	return deployments, nil
}

// U00Deployments answers GET /deployments for the indicator's poll.
func U00Deployments(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.JSON([]U00Deployment{})
	}
	teamID, ok := teamscope.U006SessionTeamID(r)
	if !ok {
		return web.JSON([]U00Deployment{})
	}
	deployments, err := u00Deployments(r, teamID)
	if err != nil {
		return web.Fail(err)
	}

	return web.JSON(deployments)
}

// U00TeamRequest is the New team form of the switcher.
type U00TeamRequest struct {
	Name string `json:"name"`
}

// U00TeamStore answers POST /team: a new team with the user as its owner,
// which then becomes the active team, and the team page opens as PHP's
// Team\Create does.
func U00TeamStore(r *web.Request) *web.Response {
	user := models.CurrentUser(r.Context())
	if user == nil {
		return web.RedirectRoute("login")
	}
	form, err := r.Validate[U00TeamRequest]()
	if err != nil {
		return web.Fail(err)
	}
	name := strings.TrimSpace(form.Name)
	if name == "" {
		return web.Invalid("name", "The name field is required.")
	}

	team := models.Team{
		Name:                         name,
		IsMcpServerEnabled:           true,
		IsBuildServerFallbackEnabled: true,
	}
	if err := model.Create(r, &team); err != nil {
		return web.Fail(fmt.Errorf("create the team %q: %w", name, err))
	}
	if err := db.Table("team_user").Insert(r, db.Values{
		"team_id": team.ID,
		"user_id": user.ID,
		"role":    models.RoleOwner,
	}); err != nil {
		return web.Fail(fmt.Errorf("make user %d the owner of team %d: %w", user.ID, team.ID, err))
	}
	if err := teamscope.U006Remember(r, user, &team); err != nil {
		return web.Fail(err)
	}

	return web.RedirectRoute("team.index")
}
