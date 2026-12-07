package factories

import (
	"strconv"

	"go.laravel.com/db"
	"go.laravel.com/factory"

	"app/models"
)

var PersonalAccessToken = factory.New(func(fake *factory.Faker) models.PersonalAccessToken {
	return models.PersonalAccessToken{
		TokenableType: models.UserMorphName,
		Name:          fake.Words(2),
		Token:         models.HashToken(models.GenerateTokenSecret()),
		TeamID:        "1",
		Abilities:     new(db.NewJSON([]string{"read"})),
	}
})

// ForUser makes the token belong to user, and to their current team when they
// have one.
func ForUser(user *models.User) func(*factory.Faker, *models.PersonalAccessToken) {
	return func(_ *factory.Faker, token *models.PersonalAccessToken) {
		token.TokenableID = user.ID
		if user.CurrentTeamID != nil {
			token.TeamID = strconv.FormatInt(*user.CurrentTeamID, 10)
		}
	}
}
