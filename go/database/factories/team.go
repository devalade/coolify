package factories

import (
	"go.laravel.com/factory"

	"app/models"
)

var Team = factory.New(func(fake *factory.Faker) models.Team {
	return models.Team{
		Name:                         fake.Words(2) + " Team",
		IsMcpServerEnabled:           true,
		IsBuildServerFallbackEnabled: true,
	}
})

// Personal marks the team as a user's personal team, which shows the boarding
// screen until it is dismissed.
func Personal(_ *factory.Faker, team *models.Team) {
	team.PersonalTeam = true
	team.ShowBoarding = true
}
