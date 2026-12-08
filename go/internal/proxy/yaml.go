// Package proxy holds the proxy rules of Coolify: the port syntax Docker Compose
// accepts in the proxy file, the Traefik and Caddy proxy configurations, the
// traffic analytics changes to them, and the Traefik ACME certificate file.
//
// The compose value model keeps Docker Compose merge tags such as !override and
// !reset, because the proxy file is written back and Compose rejects the wrong
// value type for a list.
package proxy

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Tagged is a YAML value with a Docker Compose merge tag, such as !override or
// !reset. Tag keeps the leading exclamation mark.
type Tagged struct {
	Tag   string
	Value any
}

// ParseYAML reads a compose file into maps, lists, scalars and Tagged values.
// An empty document is nil.
func ParseYAML(source string) (any, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(source), &node); err != nil {
		return nil, err
	}
	if node.Kind == 0 {
		return nil, nil
	}

	return decodeNode(&node)
}

// ParseComposeYAML parses a proxy compose file, which must be a mapping.
func ParseComposeYAML(source string) (map[string]any, error) {
	value, err := ParseYAML(source)
	if err != nil {
		return nil, err
	}

	switch typed := value.(type) {
	case map[string]any:
		return typed, nil
	default:
		return nil, ErrNotMapping
	}
}

// ErrNotMapping is returned when a proxy compose file is not a YAML mapping.
var ErrNotMapping = errors.New("Proxy configuration must be a YAML mapping.")

func decodeNode(node *yaml.Node) (any, error) {
	if node.Kind == yaml.AliasNode {
		if node.Alias == nil {
			return nil, errors.New("yaml alias without target")
		}
		return decodeNode(node.Alias)
	}

	if strings.HasPrefix(node.Tag, "!") && !strings.HasPrefix(node.Tag, "!!") {
		value, err := decodeNode(bodyOf(node))
		if err != nil {
			return nil, err
		}

		return Tagged{Tag: node.Tag, Value: value}, nil
	}

	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil, nil
		}
		return decodeNode(node.Content[0])
	case yaml.MappingNode:
		mapping := make(map[string]any, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, err := decodeNode(node.Content[i])
			if err != nil {
				return nil, err
			}
			value, err := decodeNode(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			mapping[fmt.Sprint(key)] = value
		}
		return mapping, nil
	case yaml.SequenceNode:
		list := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			value, err := decodeNode(child)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}
		return list, nil
	case yaml.ScalarNode:
		return decodeScalar(node)
	default:
		return nil, nil
	}
}

// bodyOf returns a copy of a tagged node without its custom tag, so its value
// decodes as the scalar, list or map it holds.
func bodyOf(node *yaml.Node) *yaml.Node {
	copied := *node
	copied.Tag = ""

	return &copied
}

func decodeScalar(node *yaml.Node) (any, error) {
	quoted := node.Style&(yaml.DoubleQuotedStyle|yaml.SingleQuotedStyle|yaml.LiteralStyle|yaml.FoldedStyle) != 0

	switch node.Tag {
	case "!!null":
		return nil, nil
	case "!!bool":
		return node.Value == "true" || node.Value == "True" || node.Value == "TRUE", nil
	case "!!int":
		var number int
		if err := node.Decode(&number); err != nil {
			return node.Value, nil
		}
		return number, nil
	case "!!float":
		var number float64
		if err := node.Decode(&number); err != nil {
			return node.Value, nil
		}
		return number, nil
	case "!!str":
		return node.Value, nil
	default:
		// A custom tag keeps its plain value unresolved, so apply the core
		// schema here. A quoted value stays a string.
		if !quoted {
			return resolvePlainScalar(node.Value), nil
		}
		return node.Value, nil
	}
}

// resolvePlainScalar applies the YAML core schema to a scalar that carried a
// custom tag, which yaml/v3 does not resolve.
func resolvePlainScalar(value string) any {
	switch value {
	case "", "~", "null", "Null", "NULL":
		return nil
	case "true", "True", "TRUE":
		return true
	case "false", "False", "FALSE":
		return false
	}

	var number int
	if _, err := fmt.Sscan(value, &number); err == nil && fmt.Sprint(number) == value {
		return number
	}
	var float float64
	if _, err := fmt.Sscan(value, &float); err == nil && strings.ContainsAny(value, ".eE") {
		return float
	}

	return value
}

// WithoutTags drops every Docker Compose merge tag, for reading a configuration.
func WithoutTags(value any) any {
	switch typed := value.(type) {
	case Tagged:
		return WithoutTags(typed.Value)
	case map[string]any:
		mapping := make(map[string]any, len(typed))
		for key, item := range typed {
			mapping[key] = WithoutTags(item)
		}
		return mapping
	case []any:
		list := make([]any, len(typed))
		for i, item := range typed {
			list[i] = WithoutTags(item)
		}
		return list
	default:
		return value
	}
}

// DumpYAML writes a compose value back with two-space indentation.
func DumpYAML(value any) (string, error) {
	node, err := encodeNode(value)
	if err != nil {
		return "", err
	}

	var builder strings.Builder
	encoder := yaml.NewEncoder(&builder)
	encoder.SetIndent(2)
	if err := encoder.Encode(node); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}

	return builder.String(), nil
}

func encodeNode(value any) (*yaml.Node, error) {
	switch typed := value.(type) {
	case Tagged:
		body, err := encodeNode(typed.Value)
		if err != nil {
			return nil, err
		}
		body.Tag = typed.Tag
		body.Style |= yaml.TaggedStyle

		return body, nil
	case nil:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!null", Value: "null"}, nil
	case bool:
		if typed {
			return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"}, nil
		}
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "false"}, nil
	case int:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(typed)}, nil
	case int64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: fmt.Sprint(typed)}, nil
	case float64:
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: fmt.Sprint(typed)}, nil
	case string:
		node := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: typed}
		if needsQuoting(typed) {
			node.Style = yaml.SingleQuotedStyle
		}
		return node, nil
	case map[string]any:
		node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		for _, key := range sortedKeys(typed) {
			keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
			valueNode, err := encodeNode(typed[key])
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, keyNode, valueNode)
		}
		return node, nil
	case []any:
		node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		for _, item := range typed {
			itemNode, err := encodeNode(item)
			if err != nil {
				return nil, err
			}
			node.Content = append(node.Content, itemNode)
		}
		return node, nil
	case []string:
		list := make([]any, len(typed))
		for i, item := range typed {
			list[i] = item
		}
		return encodeNode(list)
	default:
		return nil, fmt.Errorf("encode YAML value of type %T", value)
	}
}

// needsQuoting keeps Docker port and URL values strings when read back.
func needsQuoting(value string) bool {
	if value == "" {
		return true
	}
	var probe any
	if err := yaml.Unmarshal([]byte(value), &probe); err != nil {
		return true
	}
	_, isString := probe.(string)

	return !isString
}

func deepCopy(value any) any {
	switch typed := value.(type) {
	case Tagged:
		return Tagged{Tag: typed.Tag, Value: deepCopy(typed.Value)}
	case map[string]any:
		mapping := make(map[string]any, len(typed))
		for key, item := range typed {
			mapping[key] = deepCopy(item)
		}
		return mapping
	case []any:
		list := make([]any, len(typed))
		for i, item := range typed {
			list[i] = deepCopy(item)
		}
		return list
	default:
		return value
	}
}

func dataGet(value any, path string, fallback any) any {
	current := value
	for _, segment := range strings.Split(path, ".") {
		mapping, ok := current.(map[string]any)
		if !ok {
			return fallback
		}
		next, ok := mapping[segment]
		if !ok {
			return fallback
		}
		current = next
	}

	return current
}

func dataSet(root map[string]any, path string, value any) {
	segments := strings.Split(path, ".")
	current := root
	for _, segment := range segments[:len(segments)-1] {
		next, ok := current[segment].(map[string]any)
		if !ok {
			next = map[string]any{}
			current[segment] = next
		}
		current = next
	}
	current[segments[len(segments)-1]] = value
}

func stringList(value any) ([]any, bool) {
	if value == nil {
		return []any{}, true
	}
	list, ok := value.([]any)

	return list, ok
}

func sortedKeys(mapping map[string]any) []string {
	keys := make([]string, 0, len(mapping))
	for key := range mapping {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	return keys
}
