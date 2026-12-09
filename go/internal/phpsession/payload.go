package phpsession

import (
	"fmt"
	"strconv"
	"strings"

	"go.laravel.com/session"
)

const (
	// phpTokenKey is the session's CSRF token in the PHP session array.
	phpTokenKey = "_token"
	// phpFlashKey holds the two lists of flash keys PHP ages on every save.
	phpFlashKey = "_flash"
	// phpPreviousKey holds the URL and route of the last GET request.
	phpPreviousKey = "_previous"
	// phpAuthKey is where the PHP "web" guard keeps the signed-in user's ID.
	// Illuminate\Auth\SessionGuard::getName builds it from the guard name and
	// sha1(Illuminate\Auth\SessionGuard); Coolify's only guard is "web".
	phpAuthKey = "login_web_59ba36addc2b2f9401580f014c7f58ea4e30989d"
	// fingerprintKey is the Go guard's signed password hash, stored beside the
	// user ID. It mirrors auth's private key, so a session written by Go keeps
	// the Go guard signed in.
	fingerprintKey = "_auth.web.fingerprint"
)

// encodedSession is the JSON a session store keeps for one visitor: the same
// document Laravel Go encodes in session.Store. Its data is nested by the dots
// in a key, as Session.Put stores it.
type encodedSession struct {
	Token       string         `json:"token"`
	Data        map[string]any `json:"data"`
	FlashNew    []string       `json:"flash_new"`
	FlashOld    []string       `json:"flash_old"`
	PreviousURL string         `json:"previous_url"`
}

// sessionFromPHP turns the attribute array PHP stored into the document the Go
// session expects. The second result reports that the session carries a Go user
// ID without its password fingerprint, which a PHP login never writes.
func sessionFromPHP(attributes map[string]any) (*encodedSession, bool) {
	s := &encodedSession{Data: map[string]any{}}

	for key, value := range attributes {
		switch key {
		case phpTokenKey:
			s.Token, _ = value.(string)
		case phpFlashKey:
			s.FlashOld, s.FlashNew = flashKeys(value)
		case phpPreviousKey:
			url, rest := splitPrevious(value)
			s.PreviousURL = url
			if len(rest) > 0 {
				s.Data[phpPreviousKey] = rest
			}
		case phpAuthKey:
			setPath(s.Data, session.UserIDKey, text(value))
		case fingerprintKey:
			// A row Go wrote keeps its fingerprint beside the PHP key, so a
			// session that travels back and forth does not lose it.
			setPath(s.Data, fingerprintKey, text(value))
		default:
			s.Data[key] = value
		}
	}

	if _, signedIn := getPath(s.Data, session.UserIDKey); signedIn {
		if _, fingerprinted := getPath(s.Data, fingerprintKey); !fingerprinted {
			return s, true
		}
	}

	return s, false
}

// phpAttributes turns the Go session document into the attribute array PHP
// stores, including the keys the PHP guard and CSRF middleware read.
func (s *encodedSession) phpAttributes() map[string]any {
	attributes := map[string]any{}
	previous := map[string]any{}

	id, signedIn := getPath(s.Data, session.UserIDKey)
	fingerprint, fingerprinted := getPath(s.Data, fingerprintKey)

	for key, value := range s.Data {
		switch key {
		case phpPreviousKey:
			if rest, ok := value.(map[string]any); ok {
				for name, item := range rest {
					previous[name] = item
				}
			}
		case phpTokenKey, phpFlashKey, "_auth":
			// Written below, so a stale copy cannot win.
		default:
			attributes[key] = value
		}
	}

	if signedIn {
		attributes[phpAuthKey] = phpIdentifier(id)
	}
	if fingerprinted {
		attributes[fingerprintKey] = fingerprint
	}
	if s.Token != "" {
		attributes[phpTokenKey] = s.Token
	}
	if s.PreviousURL != "" {
		previous["url"] = s.PreviousURL
	}
	if len(previous) > 0 {
		attributes[phpPreviousKey] = previous
	}
	attributes[phpFlashKey] = map[string]any{
		"old": keys(s.FlashOld),
		"new": keys(s.FlashNew),
	}

	return attributes
}

// getPath reads a value by the same dotted path Session.Put nests it under.
func getPath(data any, path string) (any, bool) {
	current := data
	for segment := range strings.SplitSeq(path, ".") {
		node, ok := current.(map[string]any)
		if !ok {
			return nil, false
		}
		current, ok = node[segment]
		if !ok {
			return nil, false
		}
	}

	return current, true
}

// setPath stores a value under a dotted path, creating the maps along the way.
func setPath(data map[string]any, path string, value any) {
	segments := strings.Split(path, ".")
	for _, segment := range segments[:len(segments)-1] {
		next, ok := data[segment].(map[string]any)
		if !ok {
			next = map[string]any{}
			data[segment] = next
		}
		data = next
	}
	data[segments[len(segments)-1]] = value
}

// forgetPath removes a value by dotted path and the maps it leaves empty.
func forgetPath(data map[string]any, path string) {
	segments := strings.Split(path, ".")
	nodes := []map[string]any{data}
	for _, segment := range segments[:len(segments)-1] {
		next, ok := nodes[len(nodes)-1][segment].(map[string]any)
		if !ok {
			return
		}
		nodes = append(nodes, next)
	}
	delete(nodes[len(nodes)-1], segments[len(segments)-1])

	for i := len(nodes) - 1; i > 0; i-- {
		if len(nodes[i]) > 0 {
			break
		}
		delete(nodes[i-1], segments[i-1])
	}
}

// flashKeys reads PHP's _flash array. The keys are listed under "old" (valid
// for this request) and "new" (functional for the next one too).
func flashKeys(value any) (old, new []string) {
	arrays, ok := value.(map[string]any)
	if !ok {
		return nil, nil
	}

	return stringList(arrays["old"]), stringList(arrays["new"])
}

// splitPrevious reads the URL from PHP's _previous array and returns the rest,
// which is the route name and anything a later Laravel version adds.
func splitPrevious(value any) (string, map[string]any) {
	previous, ok := value.(map[string]any)
	if !ok {
		return "", nil
	}

	url, _ := previous["url"].(string)
	rest := make(map[string]any, len(previous))
	for key, item := range previous {
		if key != "url" {
			rest[key] = item
		}
	}

	return url, rest
}

// text renders a PHP scalar as the string the Go guard reads.
func text(value any) string {
	if value == nil {
		return ""
	}

	return fmt.Sprint(value)
}

// phpIdentifier writes the user ID as PHP's guard stores it: an integer when
// the ID is one, so the column comparison stays an integer comparison.
func phpIdentifier(value any) any {
	text := text(value)
	if id, err := strconv.ParseInt(text, 10, 64); err == nil {
		return id
	}

	return text
}

func stringList(value any) []string {
	switch value := value.(type) {
	case []any:
		items := make([]string, 0, len(value))
		for _, item := range value {
			items = append(items, text(item))
		}

		return items
	case map[string]any:
		items := make([]string, 0, len(value))
		for _, item := range value {
			items = append(items, text(item))
		}

		return items
	case []string:
		return value
	default:
		return nil
	}
}

func keys(items []string) []any {
	list := make([]any, len(items))
	for i, item := range items {
		list[i] = item
	}

	return list
}
