package routes

import (
	"strconv"

	"go.laravel.com/routing"
	"go.laravel.com/web"

	"app/models"
)

// Channels authorizes the private channels that the frontend subscribes to.
//
// team.{teamId} is a team's channel: only that team's members may listen, so a
// page of one team never receives another team's events. user.{userId} is a
// user's own channel, for events that belong to one person rather than a team.
func Channels(channel *routing.Channels) {
	channel.Private("team.{teamId}", f12TeamMember)
	channel.Private("user.{userId}", f12SameUser)
}

func f12TeamMember(r *web.Request, user *models.User) (bool, error) {
	teamID, err := strconv.ParseInt(r.PathValue("teamId"), 10, 64)
	if err != nil {
		return false, nil
	}

	role, err := user.RoleInTeam(r.Context(), teamID)
	if err != nil {
		return false, err
	}

	return role != "", nil
}

func f12SameUser(r *web.Request, user *models.User) (bool, error) {
	userID, err := strconv.ParseInt(r.PathValue("userId"), 10, 64)
	if err != nil {
		return false, nil
	}

	return user.ID == userID, nil
}
