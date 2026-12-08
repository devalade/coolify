package compose

import "go.yaml.in/yaml/v3"

// yamlUnmarshal is yaml.Unmarshal with the any target.
func yamlUnmarshal(raw []byte, target any) error {
	return yaml.Unmarshal(raw, target)
}

// yamlNodeT is a yaml.Node under a shorter name.
type yamlNodeT = yaml.Node

const (
	yamlNodeDocument = yaml.DocumentNode
	yamlNodeMapping  = yaml.MappingNode
)

// yamlNode parses the first document node of a compose file.
func yamlNode(raw []byte) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal(raw, &node); err != nil {
		return nil, err
	}

	return &node, nil
}

func documentNode(node *yaml.Node) *yaml.Node {
	if node == nil {
		return nil
	}
	if node.Kind == yaml.DocumentNode {
		if len(node.Content) == 0 {
			return nil
		}

		return node.Content[0]
	}

	return node
}

// mappingValue reads one key of a mapping node.
func mappingValue(node *yaml.Node, key string) *yaml.Node {
	node = resolveNode(node)
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return resolveNode(node.Content[i+1])
		}
	}

	return nil
}

// resolveNode follows an alias to its target.
func resolveNode(node *yaml.Node) *yaml.Node {
	for node != nil && node.Kind == yaml.AliasNode {
		node = node.Alias
	}

	return node
}
