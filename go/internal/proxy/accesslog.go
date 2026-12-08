package proxy

import "strings"

// TraefikAccessLogCommands returns the Traefik flags that write the JSON access
// log traffic analytics reads.
func TraefikAccessLogCommands(enabled bool) []string {
	if !enabled {
		return nil
	}

	return []string{
		"--accesslog=true",
		"--accesslog.filepath=/traefik/access.log",
		"--accesslog.format=json",
		"--accesslog.fields.headers.names.Cf-Connecting-Ip=keep",
		"--accesslog.fields.headers.names.Cf-Ipcountry=keep",
		"--accesslog.fields.headers.names.Cf-Cache-Status=keep",
		"--accesslog.fields.headers.names.Cf-Verified-Bot=keep",
		"--accesslog.fields.headers.names.Cf-Ray=keep",
		// Kept so Sentinel can resolve the real client IP behind a non-Cloudflare
		// reverse proxy (leftmost X-Forwarded-For entry) and report
		// User-Agents/referrers.
		"--accesslog.fields.headers.names.X-Forwarded-For=keep",
		"--accesslog.fields.headers.names.User-Agent=keep",
		"--accesslog.fields.headers.names.Referer=keep",
	}
}

// TraefikAccessLogRotationScript rotates the access log with BusyBox tools from
// the Alpine base image only (no package install, no network).
//
// It uses copytruncate semantics: Traefik keeps its file handle and Sentinel's
// tailer handles the truncation. At most five gzip-compressed rotations are
// kept (access.log.1.gz .. 5.gz). The environment overrides exist for tests; the
// sidecar does not set them.
func TraefikAccessLogRotationScript() string {
	return `log="${TRAEFIK_ACCESS_LOG:-/traefik/access.log}"
max_bytes="${TRAEFIK_ACCESS_LOG_MAX_BYTES:-20971520}"
interval="${TRAEFIK_ACCESS_LOG_ROTATE_INTERVAL:-60}"
keep=5
while true; do
  size=$(stat -c %s "$log" 2>/dev/null || echo 0)
  if [ "$size" -gt "$max_bytes" ]; then
    rm -f "$log.$keep.gz"
    i=$((keep - 1))
    while [ "$i" -ge 1 ]; do
      if [ -f "$log.$i.gz" ]; then mv -f "$log.$i.gz" "$log.$((i + 1)).gz"; fi
      i=$((i - 1))
    done
    if cp "$log" "$log.1"; then
      : > "$log"
      gzip -f "$log.1"
    fi
  fi
  sleep "$interval"
done`
}

// IsTraefikAccessLogCommand reports a Traefik --accesslog flag.
func IsTraefikAccessLogCommand(command any) bool {
	text, ok := command.(string)
	if !ok {
		return false
	}

	flag := strings.ToLower(strings.SplitN(text, "=", 2)[0])

	return flag == "--accesslog" || strings.HasPrefix(flag, "--accesslog.")
}

// ApplyTraefikAccessLogCommands replaces the user's own access log flags with
// the managed set while analytics is enabled, and restores them exactly when it
// is disabled. Flags that were never added by Coolify are kept.
func ApplyTraefikAccessLogCommands(state *ServerState, commands []any, enabled bool) []any {
	managedCommands := TraefikAccessLogCommands(true)
	hasStoredUserCommands := state.UserAccessLogCommandsSet
	userCommands := make([]string, 0, len(state.UserAccessLogCommands))
	if hasStoredUserCommands {
		userCommands = append(userCommands, state.UserAccessLogCommands...)
	}

	// Managed flags are Coolify's when their user flags were remembered on
	// enable, or (analytics enabled before flags were remembered) when the
	// complete managed set is present. Otherwise a matching flag such as
	// --accesslog=true belongs to the user and is kept.
	managedCommandsAddedByCoolify := hasStoredUserCommands || containsEveryString(commands, managedCommands)
	if managedCommandsAddedByCoolify {
		filtered := make([]any, 0, len(commands))
		for _, command := range commands {
			if text, ok := command.(string); ok && containsString(managedCommands, text) {
				continue
			}
			filtered = append(filtered, command)
		}
		commands = filtered
	}

	if enabled {
		for _, command := range commands {
			text, ok := command.(string)
			if !ok || !IsTraefikAccessLogCommand(command) {
				continue
			}
			if !containsString(userCommands, text) {
				userCommands = append(userCommands, text)
			}
		}

		updated := make([]any, 0, len(commands)+len(managedCommands))
		for _, command := range commands {
			if !IsTraefikAccessLogCommand(command) {
				updated = append(updated, command)
			}
		}
		for _, command := range managedCommands {
			updated = append(updated, command)
		}
		commands = updated

		if !hasStoredUserCommands || !equalStrings(state.UserAccessLogCommands, userCommands) {
			state.UserAccessLogCommands = userCommands
			state.UserAccessLogCommandsSet = true
		}
	} else if hasStoredUserCommands {
		for _, command := range userCommands {
			if !containsAnyString(commands, command) {
				commands = append(commands, command)
			}
		}

		state.UserAccessLogCommands = nil
		state.UserAccessLogCommandsSet = false
	}

	return commands
}

func containsEveryString(values []any, wanted []string) bool {
	for _, entry := range wanted {
		if !containsAnyString(values, entry) {
			return false
		}
	}

	return true
}

func containsAnyString(values []any, wanted string) bool {
	for _, value := range values {
		if text, ok := value.(string); ok && text == wanted {
			return true
		}
	}

	return false
}

func equalStrings(first []string, second []string) bool {
	if len(first) != len(second) {
		return false
	}
	for index := range first {
		if first[index] != second[index] {
			return false
		}
	}

	return true
}
