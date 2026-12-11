package config

import laravelconfig "go.laravel.com/config"

// TerminalFromEnv is the terminal section of config/constants.php. Callers
// that need only this section use it instead of loading every constant, which
// also reads release.json.
func TerminalFromEnv(env *laravelconfig.Env) TerminalConstants {
	return TerminalConstants{
		Protocol:            env.String("TERMINAL_PROTOCOL", ""),
		Host:                env.String("TERMINAL_HOST", ""),
		Port:                env.String("TERMINAL_PORT", ""),
		CommandTimeout:      0,
		DetachKeys:          "ctrl-p,ctrl-q",
		ConsoleHistoryLines: 200,
	}
}
