package factories

import (
	"strings"

	"go.laravel.com/crypt"
	"go.laravel.com/factory"

	"app/models"
)

var TeamInvitation = factory.New(func(fake *factory.Faker) models.TeamInvitation {
	return models.TeamInvitation{
		UUID:  strings.ToLower(fake.Alphanumeric(24)),
		Email: fake.Unique().Email(),
		Role:  string(models.RoleMember),
		Link:  crypt.NewEncrypted(fake.URL()),
		Via:   "link",
	}
}).For("team", Team)
