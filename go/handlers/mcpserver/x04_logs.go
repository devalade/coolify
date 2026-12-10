package mcpserver

import (
	"encoding/json"
	"strings"

	"app/internal/scheduledjobs"
)

// x04MaxLogChars caps the build output a log summary carries.
const x04MaxLogChars = 8000

// x04DeploymentLogSummary reads the tail of a deployment's stored log, with
// the same shape the PHP tool returns: {available, lines, truncated, text}.
// The text is best-effort redacted, never the full log.
func x04DeploymentLogSummary(logs *string, lines int) map[string]any {
	if logs == nil || strings.TrimSpace(*logs) == "" {
		return map[string]any{"available": false, "lines": 0, "truncated": false, "text": nil}
	}

	raw := *logs
	var entries []map[string]any
	if err := json.Unmarshal([]byte(raw), &entries); err != nil || entries == nil {
		text := x04RedactLogText(raw)
		return x04LogTail(strings.Fields(x04NormalizeNewlines(text)), lines, true)
	}

	outputs := make([]string, 0, len(entries))
	for _, entry := range entries {
		if hidden, _ := entry["hidden"].(bool); hidden {
			continue
		}
		output, _ := entry["output"].(string)
		output = x04RedactLogText(output)
		if strings.TrimSpace(output) == "" {
			continue
		}
		if kind, _ := entry["type"].(string); kind == "stderr" || kind == "error" {
			output = "[err] " + output
		}
		outputs = append(outputs, output)
	}

	start := len(outputs) - lines
	if start < 0 {
		start = 0
	}
	tail := outputs[start:]
	text := x04TruncateTail(strings.Join(tail, "\n"))

	return map[string]any{
		"available": true,
		"lines":     len(tail),
		"truncated": len(outputs) > lines || len(strings.Join(tail, "\n")) > x04MaxLogChars,
		"text":      text,
	}
}

// x04LogTail builds a summary from plain text lines.
func x04LogTail(lines []string, keep int, redact bool) map[string]any {
	start := len(lines) - keep
	if start < 0 {
		start = 0
	}
	tail := lines[start:]
	text := strings.Join(tail, "\n")
	if redact {
		text = x04RedactLogText(text)
	}
	truncated := len(lines) > keep || len(text) > x04MaxLogChars
	text = x04TruncateTail(text)

	return map[string]any{
		"available": true,
		"lines":     len(tail),
		"truncated": truncated,
		"text":      text,
	}
}

func x04NormalizeNewlines(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")

	return strings.ReplaceAll(text, "\r", "\n")
}

func x04TruncateTail(text string) string {
	if len(text) <= x04MaxLogChars {
		return text
	}

	return text[len(text)-x04MaxLogChars:]
}

// x04RedactLogText hides the patterns a log line may carry (tokens,
// passwords, connection strings). It is best-effort, never a guarantee.
func x04RedactLogText(text string) string {
	return scheduledjobs.Secrets{}.Redact(text)
}
