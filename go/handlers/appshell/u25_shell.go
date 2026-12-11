package appshell

import (
	"go.laravel.com/web"

	"app/models"
	"app/services"
)

// u25Extend adds the Subscription entry of the navbar on Coolify Cloud: the
// plan page for an admin of a paying team, and the pricing page for any member
// of a team that has no paid plan.
func u25Extend(r *web.Request, user *models.User, shell *U00Shell, teamID int64, hasTeam bool) error {
	billing := services.From(r).Billing
	if !billing.IsCloud() || !hasTeam {
		return nil
	}

	active, err := billing.IsSubscriptionActive(r, teamID)
	if err != nil {
		return err
	}
	grace, err := billing.IsSubscriptionOnGracePeriod(r, teamID)
	if err != nil {
		return err
	}
	if !active && !grace {
		shell.BillingLink = "/subscription/new"

		return nil
	}

	role, err := user.RoleInTeam(r, teamID)
	if err != nil {
		return err
	}
	if role.IsAdmin() && shell.TeamWide {
		shell.BillingLink = "/subscription"
	}

	return nil
}
