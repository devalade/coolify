package golden

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

// RecordedProcess is one call through the remote transport, as the adapter's fake records it.
type RecordedProcess struct {
	// Command is the whole process invocation, for example `ssh ... -- 'ubuntu'@'10.0.0.1' sh -c ...`.
	Command string
	// Input is what the process receives on stdin, nil when it receives nothing.
	Input *string
	// Uploads maps a local source path to its content, read while the scp call ran.
	Uploads map[string]string
}

// Call is one entry of the transcript: what the server receives.
type Call struct {
	Via     string
	Host    string
	Script  string
	Command string
	Input   string
	Upload  string
}

// File is one written file, in the order it was first written.
type File struct {
	Path    string
	Content string
}

// Transcript is the decoded and normalized set of calls and files of one run.
type Transcript struct {
	Calls []Call
	Files []File
}

// setFile stores content for path, keeping the position of the first write.
func (t *Transcript) setFile(path, content string) {
	for i := range t.Files {
		if t.Files[i].Path == path {
			t.Files[i].Content = content

			return
		}
	}
	t.Files = append(t.Files, File{Path: path, Content: content})
}

// batchShell is the remote command that runs a script from stdin.
const batchShell = `sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"`

var (
	timeoutPrefix = regexp.MustCompile(`^timeout \d+ `)

	base64Write = regexp.MustCompile(`echo '([A-Za-z0-9+/=]*)' \| ((?:sudo )?base64 -d \| (?:sudo )?tee (?:-a )?)('(?:[^']|'\\'')*'|[^\s;|&>]+)`)
	textWrite   = regexp.MustCompile(`echo '((?:[^']|'\\'')*)' \| ((?:sudo )?tee (?:-a )?)('(?:[^']|'\\'')*'|[^\s;|&>]+)`)

	containerShellLine = regexp.MustCompile(`(?m)^(?:sudo )?docker exec (?:-i )?\S+ (?:bash|sh) -c '.*$`)
	quotedBase64Write  = regexp.MustCompile(`echo '\\''([A-Za-z0-9+/=]*)'\\'' \| ((?:sudo )?base64 -d \| (?:sudo )?tee (?:-a )?)([^\s;|&>']+)`)

	containerStdinWrite = regexp.MustCompile(`^(?:sudo )?docker exec -i \S+ tee (\S+)(?: > /dev/null)?$`)
	stdinWrite          = regexp.MustCompile(`^(?:sudo )?tee ('(?:[^']|'\\'')*'|\S+)(?: > /dev/null)?$`)
)

// Decode turns recorded processes into what the server receives: ordered calls and the files written.
// hostNames maps a server address to the name used in the transcript.
func Decode(processes []RecordedProcess, hostNames map[string]string) (Transcript, error) {
	transcript := Transcript{}
	for _, process := range processes {
		call, err := decodeProcess(process, hostNames, &transcript)
		if err != nil {
			return Transcript{}, err
		}
		transcript.Calls = append(transcript.Calls, call)
	}

	return transcript, nil
}

func decodeProcess(process RecordedProcess, hostNames map[string]string, transcript *Transcript) (Call, error) {
	command := timeoutPrefix.ReplaceAllString(strings.TrimSpace(process.Command), "")
	program := command
	if index := strings.IndexByte(program, ' '); index >= 0 {
		program = program[:index]
	}

	if (program != "ssh" && program != "scp") || !strings.Contains(command, " -- ") {
		call := Call{Via: "local", Command: command}
		if process.Input != nil {
			call.Input = *process.Input
		}

		return call, nil
	}

	separator := strings.Index(command, " -- ")
	arguments := ShellWords(command[separator+4:])
	if len(arguments) == 0 {
		return Call{}, fmt.Errorf("golden: %s call without arguments: %q", program, command)
	}

	if program == "scp" {
		if len(arguments) < 2 {
			return Call{}, fmt.Errorf("golden: scp call without a target: %q", command)
		}
		source, target := arguments[0], arguments[1]
		address, path, found := strings.Cut(target, ":")
		if !found {
			return Call{}, fmt.Errorf("golden: scp target without a path: %q", target)
		}
		host := hostName(address, hostNames)
		transcript.setFile(host+":"+path, process.Uploads[source])

		return Call{Via: "scp", Host: host, Upload: path}, nil
	}

	host := hostName(arguments[0], hostNames)
	remoteCommand := ""
	if len(arguments) > 1 {
		remoteCommand = arguments[1]
	}

	if remoteCommand == batchShell {
		input := ""
		if process.Input != nil {
			input = *process.Input
		}

		return Call{
			Via:    "batch",
			Host:   host,
			Script: decodeScript(strings.TrimRight(input, "\n"), host, transcript),
		}, nil
	}

	if process.Input != nil {
		if match := containerStdinWrite.FindStringSubmatch(remoteCommand); match != nil {
			transcript.setFile("helper:"+match[1], *process.Input)

			return Call{Via: "stdin", Host: host, Command: remoteCommand, Input: "<file " + match[1] + ">"}, nil
		}
		if match := stdinWrite.FindStringSubmatch(remoteCommand); match != nil {
			path := unquote(match[1])
			transcript.setFile(host+":"+path, *process.Input)

			return Call{Via: "stdin", Host: host, Command: remoteCommand, Input: "<file " + path + ">"}, nil
		}
	}

	call := Call{Via: "stdin", Host: host, Command: remoteCommand}
	if process.Input != nil {
		call.Input = *process.Input
	}

	return call, nil
}

// decodeScript moves the content of `echo ... | tee <path>` writes into the transcript, so the script
// keeps the order of the writes while the content lives in File.
func decodeScript(script, host string, transcript *Transcript) string {
	script = containerShellLine.ReplaceAllStringFunc(script, func(line string) string {
		return quotedBase64Write.ReplaceAllStringFunc(line, func(match string) string {
			parts := quotedBase64Write.FindStringSubmatch(match)
			transcript.setFile("helper:"+parts[3], decodeBase64(parts[1]))

			return "echo '\\''<file " + parts[3] + ">'\\'' | " + parts[2] + parts[3]
		})
	})

	script = base64Write.ReplaceAllStringFunc(script, func(match string) string {
		parts := base64Write.FindStringSubmatch(match)
		path := unquote(parts[3])
		transcript.setFile(host+":"+path, decodeBase64(parts[1]))

		return "echo '<file " + path + ">' | " + parts[2] + parts[3]
	})

	return textWrite.ReplaceAllStringFunc(script, func(match string) string {
		parts := textWrite.FindStringSubmatch(match)
		path := unquote(parts[3])
		transcript.setFile(host+":"+path, strings.ReplaceAll(parts[1], `'\''`, `'`)+"\n")

		return "echo '<file " + path + ">' | " + parts[2] + parts[3]
	})
}

func decodeBase64(value string) string {
	decoded, err := base64.StdEncoding.DecodeString(value)
	if err != nil {
		return ""
	}

	return string(decoded)
}

// ShellWords splits a POSIX shell word list: single quotes, double quotes, backslash escapes.
func ShellWords(line string) []string {
	words := []string{}
	var word strings.Builder
	inWord := false

	for i := 0; i < len(line); i++ {
		char := line[i]
		switch {
		case char == '\'':
			inWord = true
			end := strings.IndexByte(line[i+1:], '\'')
			if end < 0 {
				word.WriteString(line[i+1:])
				i = len(line)

				continue
			}
			word.WriteString(line[i+1 : i+1+end])
			i += 1 + end
		case char == '"':
			inWord = true
			for i++; i < len(line) && line[i] != '"'; i++ {
				if line[i] == '\\' && i+1 < len(line) {
					next := line[i+1]
					if next == '"' || next == '\\' || next == '$' || next == '`' {
						i++
					}
				}
				word.WriteByte(line[i])
			}
		case char == '\\':
			inWord = true
			if i+1 < len(line) {
				i++
				word.WriteByte(line[i])
			}
		case char == ' ' || char == '\t' || char == '\n' || char == '\r' || char == '\v' || char == '\f':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			inWord = true
			word.WriteByte(char)
		}
	}

	if inWord {
		words = append(words, word.String())
	}

	return words
}

func unquote(path string) string {
	if words := ShellWords(path); len(words) > 0 {
		return words[0]
	}

	return path
}

func hostName(address string, hostNames map[string]string) string {
	if index := strings.LastIndex(address, "@"); index >= 0 {
		address = address[index+1:]
	}
	address = strings.Trim(address, "[]")
	if name, ok := hostNames[address]; ok {
		return name
	}

	return address
}
