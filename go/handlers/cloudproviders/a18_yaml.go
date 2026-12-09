package cloudproviders

import "go.yaml.in/yaml/v3"

// a18ParseYAML parses a cloud-init document. The PHP rule uses Symfony's
// parser; the documents the API accepts are read the same way here.
func a18ParseYAML(document string) (any, error) {
	var value any
	if err := yaml.Unmarshal([]byte(document), &value); err != nil {
		return nil, err
	}

	return value, nil
}
