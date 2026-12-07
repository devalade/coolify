package golden

import (
	"encoding/base64"
	"fmt"
	"math"
	"os"
	"strconv"
	"strings"

	yaml "go.yaml.in/yaml/v3"
)

// Pair is one entry of a Map.
type Pair struct {
	Key   string
	Value any
}

// Map is a decoded YAML mapping in source order. The golden format is compared byte for byte, so the
// order of the keys is part of the output.
type Map []Pair

// Get returns the value of key.
func (m Map) Get(key string) (any, bool) {
	for _, pair := range m {
		if pair.Key == key {
			return pair.Value, true
		}
	}

	return nil, false
}

// String returns the string value of key, or "" when it is missing or has another type.
func (m Map) String(key string) string {
	value, ok := m.Get(key)
	if !ok {
		return ""
	}
	text, _ := value.(string)

	return text
}

// Int returns the integer value of key, or 0 when it is missing or has another type.
func (m Map) Int(key string) int {
	value, ok := m.Get(key)
	if !ok {
		return 0
	}

	switch number := value.(type) {
	case int64:
		return int(number)
	case float64:
		return int(number)
	}

	return 0
}

// Bool returns the boolean value of key, or false when it is missing or has another type.
func (m Map) Bool(key string) bool {
	value, _ := m.Get(key)
	flag, _ := value.(bool)

	return flag
}

// Map returns the mapping value of key, or nil when it is missing or has another type.
func (m Map) Map(key string) Map {
	value, _ := m.Get(key)
	section, _ := value.(Map)

	return section
}

// List returns the sequence value of key, or nil when it is missing or has another type.
func (m Map) List(key string) []any {
	value, _ := m.Get(key)
	list, _ := value.([]any)

	return list
}

// set replaces the value of key in place, or appends it.
func (m *Map) set(key string, value any) {
	for i := range *m {
		if (*m)[i].Key == key {
			(*m)[i].Value = value

			return
		}
	}

	*m = append(*m, Pair{Key: key, Value: value})
}

// delete removes key when it exists.
func (m *Map) delete(key string) {
	for i := range *m {
		if (*m)[i].Key == key {
			*m = append((*m)[:i], (*m)[i+1:]...)

			return
		}
	}
}

// Parse decodes YAML into Map, []any, string, int64, float64, bool or nil, keeping the order of the keys.
func Parse(data []byte) (any, error) {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, err
	}
	if len(document.Content) == 0 {
		return nil, nil
	}

	return fromNode(document.Content[0])
}

// ParseFile reads and decodes a YAML file.
func ParseFile(path string) (any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	value, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}

	return value, nil
}

func fromNode(node *yaml.Node) (any, error) {
	switch node.Kind {
	case yaml.DocumentNode:
		if len(node.Content) == 0 {
			return nil, nil
		}

		return fromNode(node.Content[0])
	case yaml.AliasNode:
		return fromNode(node.Alias)
	case yaml.SequenceNode:
		list := make([]any, 0, len(node.Content))
		for _, child := range node.Content {
			value, err := fromNode(child)
			if err != nil {
				return nil, err
			}
			list = append(list, value)
		}

		return list, nil
	case yaml.MappingNode:
		if len(node.Content)%2 != 0 {
			return nil, fmt.Errorf("mapping with an odd number of nodes at line %d", node.Line)
		}
		mapping := make(Map, 0, len(node.Content)/2)
		for i := 0; i+1 < len(node.Content); i += 2 {
			value, err := fromNode(node.Content[i])
			if err != nil {
				return nil, err
			}
			key, ok := value.(string)
			if !ok {
				key = fmt.Sprint(value)
			}
			child, err := fromNode(node.Content[i+1])
			if err != nil {
				return nil, err
			}
			mapping = append(mapping, Pair{Key: key, Value: child})
		}

		return mapping, nil
	case yaml.ScalarNode:
		return fromScalar(node)
	}

	return nil, fmt.Errorf("unsupported YAML node %d at line %d", node.Kind, node.Line)
}

func fromScalar(node *yaml.Node) (any, error) {
	switch node.Tag {
	case "!!null":
		return nil, nil
	case "!!bool":
		flag, err := strconv.ParseBool(node.Value)
		if err != nil {
			return nil, fmt.Errorf("parse %q at line %d: %w", node.Value, node.Line, err)
		}

		return flag, nil
	case "!!int":
		number, err := strconv.ParseInt(strings.ReplaceAll(node.Value, "_", ""), 0, 64)
		if err != nil {
			// A YAML integer that does not fit int64 (or uses a notation base 0 does not know) stays
			// text, which keeps the byte comparison honest.
			return node.Value, nil
		}

		return number, nil
	case "!!float":
		switch strings.ToLower(node.Value) {
		case ".inf", "+.inf":
			return math.Inf(1), nil
		case "-.inf":
			return math.Inf(-1), nil
		case ".nan":
			return math.NaN(), nil
		}
		number, err := strconv.ParseFloat(strings.ReplaceAll(node.Value, "_", ""), 64)
		if err != nil {
			return node.Value, nil
		}

		return number, nil
	case "!!timestamp":
		// Keep the text: fixtures fix `now` as a string.
		return node.Value, nil
	case "!!binary":
		data, err := base64.StdEncoding.DecodeString(node.Value)
		if err != nil {
			return node.Value, nil
		}

		return string(data), nil
	}

	return node.Value, nil
}
