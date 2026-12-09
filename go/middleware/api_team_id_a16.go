package middleware

import "context"

// A16TeamID returns the team of the personal access token of the request, as
// getTeamIdFromToken() reads it in the PHP API controllers. A token whose team
// column is not a number reports false.
func A16TeamID(ctx context.Context) (int64, bool) {
	token := CurrentAPIToken(ctx)
	if token == nil {
		return 0, false
	}

	return tokenTeamID(token)
}
