package backup

import (
	"regexp"
	"strings"
)

var supabaseImagePattern = regexp.MustCompile(`(?:^|/)supabase/postgres(?::|@|$)`)

// PostgresEnvNames are the container environment variables that name the
// PostgreSQL user, in the order that the resolution reads them.
var PostgresEnvNames = []string{"POSTGRES_USER", "PGUSER", "POSTGRESQL_USERNAME"}

// PostgresDefaultUser is the user of the official PostgreSQL image when no
// environment variable names one. It is a guess for other images, so a caller
// must check the connection before it changes data.
const PostgresDefaultUser = "postgres"

// PostgresSupabaseAdmin is the superuser of Supabase images: their init script
// connects as this user and demotes "postgres".
const PostgresSupabaseAdmin = "supabase_admin"

// IsSupabaseImage reports whether a database image is a Supabase PostgreSQL
// image.
func IsSupabaseImage(image *string) bool {
	value := ""
	if image != nil {
		value = *image
	}

	return supabaseImagePattern.MatchString(value)
}

// PostgresClientHost is the host for the clients that Coolify runs inside the
// container (health check, backup, restore), or nil for the socket. Supabase
// images accept socket logins only from postgres and supabase_admin, so every
// other user fails with "Peer authentication failed"; those images trust
// 127.0.0.1.
func PostgresClientHost(image *string) *string {
	if !IsSupabaseImage(image) {
		return nil
	}

	host := "127.0.0.1"

	return &host
}

// PostgresShellExpression is the shell parameter expansion that resolves the
// user from the container environment.
func PostgresShellExpression() string {
	expression := PostgresDefaultUser
	for index := len(PostgresEnvNames) - 1; index >= 0; index-- {
		expression = "${" + PostgresEnvNames[index] + ":-" + expression + "}"
	}

	return expression
}

// PostgresUserFromEnvLines resolves the user from the `env` output lines of the
// container, in NAME=value form.
func PostgresUserFromEnvLines(lines []string) string {
	values := make(map[string]string, len(lines))
	for _, line := range lines {
		name, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		values[name] = value
	}

	for _, name := range PostgresEnvNames {
		if values[name] != "" {
			return values[name]
		}
	}

	return PostgresDefaultUser
}
