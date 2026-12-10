package mcp

import "context"

// Actor is the token and user of one MCP request. The tool registry uses it to
// hide the tools a token cannot use, and the tools read the team from it.
type Actor struct {
	// UserID is the owner of the token.
	UserID int64
	// TeamID is the team of the token.
	TeamID int64
	// Abilities are the token abilities, as personal_access_tokens stores them.
	Abilities []string
	// WholeTeam is true when the token and its owner cover the whole team, so
	// a team-level tool is available.
	WholeTeam bool
}

// Can reports whether the token holds an ability. A root token holds every
// ability, as PersonalAccessToken::can() returns.
func (a Actor) Can(ability string) bool {
	for _, held := range a.Abilities {
		if held == "root" || held == ability {
			return true
		}
	}

	return false
}

type actorKey struct{}

// WithActor attaches the actor of an MCP request to its context.
func WithActor(ctx context.Context, actor Actor) context.Context {
	return context.WithValue(ctx, actorKey{}, actor)
}

// ActorFrom returns the actor attached with WithActor.
func ActorFrom(ctx context.Context) (Actor, bool) {
	actor, ok := ctx.Value(actorKey{}).(Actor)

	return actor, ok
}
