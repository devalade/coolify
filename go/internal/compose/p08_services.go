package compose

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// LoadP08ServiceTemplates reads the `port` of every one-click template from the
// service templates bundle that the app serves to the UI.
func LoadP08ServiceTemplates(path string) (P08ServiceTemplates, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("load service templates %s: %w", path, err)
	}

	var bundle map[string]struct {
		Port json.RawMessage `json:"port"`
	}
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return nil, fmt.Errorf("decode service templates %s: %w", path, err)
	}

	templates := make(P08ServiceTemplates, len(bundle))
	for key, entry := range bundle {
		if port, ok := p08TemplatePort(entry.Port); ok {
			templates[key] = port
		}
	}

	return templates, nil
}

// p08TemplatePort reads a template port, which the bundle stores as a string.
func p08TemplatePort(raw json.RawMessage) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	text := strings.Trim(string(raw), `"`)
	port, err := strconv.Atoi(text)
	if err != nil || port < 1 || port > 65535 {
		return 0, false
	}

	return port, true
}

// p08ResolveServiceTemplateKey is resolve_service_template_key(): a renamed
// template keeps its old key as an alias.
func p08ResolveServiceTemplateKey(serviceType string, templates P08ServiceTemplates) string {
	if strings.TrimSpace(serviceType) == "" || serviceType != "denoKV" {
		return serviceType
	}
	if _, ok := templates[serviceType]; ok {
		return serviceType
	}

	return "deno-kv"
}

// p08ServiceSpecificFqdns is generateServiceSpecificFqdns() for the images that
// serve more than one port of the same container.
func (p *ServiceParser) p08ServiceSpecificFqdns(application *Application) []string {
	if application == nil || application.Image == nil || p.Server == nil {
		return nil
	}

	switch p08SpecificService(*application.Image) {
	case "minio":
		browser, ok := p.p08GeneratedURL("MINIO_BROWSER_REDIRECT_URL", "console-"+application.UUID, true)
		if !ok {
			return nil
		}
		server, ok := p.p08GeneratedURL("MINIO_SERVER_URL", "minio-"+application.UUID, true)
		if !ok {
			return nil
		}

		return []string{browser + ":9001", server + ":9000"}
	case "logto":
		endpoint, ok := p.p08GeneratedURL("LOGTO_ENDPOINT", "logto-"+application.UUID, false)
		if !ok {
			return nil
		}
		admin, ok := p.p08GeneratedURL("LOGTO_ADMIN_ENDPOINT", "logto-admin-"+application.UUID, false)
		if !ok {
			return nil
		}

		return []string{endpoint + ":3001", admin + ":3002"}
	case "garage":
		s3, ok := p.p08GeneratedURL("GARAGE_S3_API_URL", "s3-"+application.UUID, true)
		if !ok {
			return nil
		}
		web, ok := p.p08GeneratedURL("GARAGE_WEB_URL", "web-"+application.UUID, true)
		if !ok {
			return nil
		}
		admin, ok := p.p08GeneratedURL("GARAGE_ADMIN_URL", "admin-"+application.UUID, true)
		if !ok {
			return nil
		}

		return []string{s3 + ":3900", web + ":3902", admin + ":3903"}
	}

	return nil
}

// p08SpecificService is ServiceApplication::serviceType(): the image without its
// tag, when it is one of the images with dedicated domains.
func p08SpecificService(image string) string {
	name := image
	if tag := strings.Index(name, ":"); tag >= 0 {
		name = name[:tag]
	}

	switch name {
	case "quay.io/minio/minio", "minio/minio", "ghcr.io/coollabsio/minio", "coollabsio/minio", "pgsty/silo", "docker.io/pgsty/silo":
		return "minio"
	case "svhd/logto":
		return "logto"
	case "dxflrs/garage":
		return "garage"
	}

	return ""
}

// p08GeneratedURL returns the value of a URL variable, filled from the generated
// host when the stack declares it empty. It reports false when the stack does
// not declare the variable.
func (p *ServiceParser) p08GeneratedURL(key string, random string, forceHTTPS bool) (string, bool) {
	variable, ok := p.EnvironmentVariables[key]
	if !ok {
		return "", false
	}
	if variable.Value != nil && *variable.Value != "" {
		return *variable.Value, true
	}

	value := p.p08URL(random, forceHTTPS)
	variable.Value = &value

	return value, true
}

// p08URL is generateUrl(server, random, forceHttps).
func (p *ServiceParser) p08URL(random string, forceHTTPS bool) string {
	parts := parseURL(p.Server.FQDN())
	path := ""
	if parts.Path != "/" {
		path = parts.Path
	}
	scheme := parts.Scheme
	if forceHTTPS {
		scheme = "https"
	}

	return scheme + "://" + random + "." + parts.Host + path
}

// p08UnmarshalCompose decodes a compose document. A merge key whose anchor is a
// sequence is not valid YAML, but the PHP parser merges it, and one template in
// templates/compose uses it to share a volume list between services.
func p08UnmarshalCompose(raw []byte, target any) error {
	err := yamlUnmarshal(raw, target)
	if err == nil {
		return nil
	}

	node, parseErr := yamlNode(raw)
	if parseErr != nil {
		return err
	}
	root := p08MergeSequenceNodes(documentNode(node))
	if root == nil {
		return err
	}
	if decodeErr := root.Decode(target); decodeErr != nil {
		return err
	}

	return nil
}

// p08MergeSequenceNodes replaces a merge of a sequence with that sequence, the
// way the PHP YAML parser reads it: alone as the value of its key, or spread
// into the keys of the mapping as list entries.
func p08MergeSequenceNodes(node *yamlNodeT) *yamlNodeT {
	node = resolveNode(node)
	if node == nil {
		return nil
	}

	switch node.Kind {
	case yamlNodeMapping:
		for i := 0; i+1 < len(node.Content); i += 2 {
			if node.Content[i].Value != "<<" {
				continue
			}
			merged := resolveNode(node.Content[i+1])
			if merged == nil || merged.Kind != yaml.SequenceNode {
				continue
			}
			if len(node.Content) == 2 {
				return p08MergeSequenceNodes(merged)
			}
			sequence := &yamlNodeT{Kind: yaml.SequenceNode, Tag: "!!seq"}
			sequence.Content = append(sequence.Content, merged.Content...)
			for j := 0; j+1 < len(node.Content); j += 2 {
				if node.Content[j].Value == "<<" {
					continue
				}
				key, value := node.Content[j], resolveNode(node.Content[j+1])
				if value != nil && value.Kind == yaml.ScalarNode && value.Tag != "!!null" && value.Value != "" {
					sequence.Content = append(sequence.Content, &yamlNodeT{
						Kind:  yaml.ScalarNode,
						Tag:   "!!str",
						Value: key.Value + "=" + value.Value,
					})

					continue
				}
				sequence.Content = append(sequence.Content, &yamlNodeT{
					Kind:    yaml.MappingNode,
					Tag:     "!!map",
					Content: []*yamlNodeT{key, node.Content[j+1]},
				})
			}

			return p08MergeSequenceNodes(sequence)
		}
		for i := 1; i < len(node.Content); i += 2 {
			node.Content[i] = p08MergeSequenceNodes(node.Content[i])
		}
	case yaml.SequenceNode:
		for i := range node.Content {
			node.Content[i] = p08MergeSequenceNodes(node.Content[i])
		}
	}

	return node
}

// p08StripVolumeContent is removeComposeVolumeFieldsPreservingComments(): the
// PHP parser stores the content of a file volume once and removes it from
// docker_compose_raw, so a later parse does not read the file content again.
func p08StripVolumeContent(raw string) string {
	var tree map[string]any
	if err := p08UnmarshalCompose([]byte(raw), &tree); err != nil {
		return raw
	}
	if !p08DeleteVolumeContentFields(tree) {
		return raw
	}

	candidate := p08RemoveVolumeFieldLines(raw)
	var check map[string]any
	if err := p08UnmarshalCompose([]byte(candidate), &check); err == nil && reflect.DeepEqual(check, tree) {
		return candidate
	}

	dumped, err := yaml.Marshal(tree)
	if err != nil {
		return raw
	}

	return string(dumped)
}

// p08DeleteVolumeContentFields removes the one-time fields from the parsed
// volumes of every service. It reports whether it removed one.
func p08DeleteVolumeContentFields(tree map[string]any) bool {
	removed := false
	services, ok := tree["services"].(map[string]any)
	if !ok {
		return false
	}
	for _, service := range services {
		config, ok := service.(map[string]any)
		if !ok {
			continue
		}
		volumes, ok := config["volumes"].([]any)
		if !ok {
			continue
		}
		for _, volume := range volumes {
			mapping, ok := volume.(map[string]any)
			if !ok {
				continue
			}
			for _, field := range []string{"content", "isDirectory", "is_directory"} {
				if _, exists := mapping[field]; exists {
					delete(mapping, field)
					removed = true
				}
			}
		}
	}

	return removed
}

var (
	p08VolumeKeyPattern   = regexp.MustCompile(`^([\w.-]+|"[^"]+"|'[^']+')\s*:(.*)$`)
	p08VolumeBlockPattern = regexp.MustCompile(`^[|>][+-]?(?:\s+#.*)?$`)
)

// p08RemoveVolumeFieldLines removes the volume content lines of a compose file
// and leaves every other line as written.
func p08RemoveVolumeFieldLines(raw string) string {
	fields := map[string]bool{"content": true, "isDirectory": true, "is_directory": true}
	type p08ContextEntry struct {
		indent int
		key    string
	}
	context := []p08ContextEntry{}
	removeIndent := -1
	blockIndent := -1
	result := make([]string, 0, 64)

	for _, line := range strings.SplitAfter(raw, "\n") {
		text := strings.TrimRight(line, "\r\n")
		indent := len(text) - len(strings.TrimLeft(text, " "))

		if removeIndent >= 0 {
			if strings.TrimSpace(text) == "" || indent > removeIndent {
				continue
			}
			removeIndent = -1
		}
		if blockIndent >= 0 {
			if strings.TrimSpace(text) == "" || indent > blockIndent {
				result = append(result, line)

				continue
			}
			blockIndent = -1
		}
		if strings.TrimSpace(text) == "" || strings.HasPrefix(strings.TrimLeft(text, " "), "#") {
			result = append(result, line)

			continue
		}

		for len(context) > 0 && context[len(context)-1].indent >= indent {
			context = context[:len(context)-1]
		}
		body := text[indent:]
		isListItem := strings.HasPrefix(body, "- ")
		if isListItem {
			context = append(context, p08ContextEntry{indent: indent, key: "[]"})
			body = strings.TrimPrefix(body, "- ")
		}

		if match := p08VolumeKeyPattern.FindStringSubmatch(body); match != nil {
			key := strings.Trim(match[1], `"'`)
			path := make([]string, 0, len(context))
			for _, entry := range context {
				path = append(path, entry.key)
			}
			if !isListItem && len(path) == 4 && path[0] == "services" && path[2] == "volumes" && path[3] == "[]" && fields[key] {
				removeIndent = indent

				continue
			}

			value := strings.TrimSpace(match[2])
			if value == "" || strings.HasPrefix(value, "#") {
				context = append(context, p08ContextEntry{indent: indent, key: key})
			} else if p08VolumeBlockPattern.MatchString(value) {
				blockIndent = indent
			}
		}

		result = append(result, line)
	}

	return strings.Join(result, "")
}

// p08VolumeSlug is Str::slug() as the volume name uses it. Laravel passes the
// name through its ASCII transliteration first, which drops most punctuation
// ("mautic_data/config" becomes "mautic-dataconfig").
func p08VolumeSlug(source string) string {
	var builder strings.Builder
	for _, char := range source {
		switch {
		case char >= 'a' && char <= 'z', char >= 'A' && char <= 'Z', char >= '0' && char <= '9', char == '_', char == ' ', char == '-':
			builder.WriteRune(char)
		case char == '@':
			builder.WriteString(" at ")
		}
	}

	return slug(builder.String(), "-")
}

// p08SupabaseJWT is the SUPABASEANON and SUPABASESERVICE value of
// generateEnvValue(): a JWT signed with the stack's SERVICE_PASSWORD_JWT.
func (p *ServiceParser) p08SupabaseJWT(role string) *string {
	key, ok := p.EnvironmentVariables["SERVICE_PASSWORD_JWT"]
	if !ok || key.Value == nil {
		return nil
	}

	now := time.Now().UTC().Truncate(time.Minute)
	claims, err := json.Marshal(struct {
		IssuedBy  string `json:"iss"`
		IssuedAt  int64  `json:"iat"`
		ExpiresAt int64  `json:"exp"`
		Role      string `json:"role"`
	}{
		IssuedBy:  "supabase",
		IssuedAt:  now.Unix(),
		ExpiresAt: now.AddDate(100, 0, 0).Unix(),
		Role:      role,
	})
	if err != nil {
		return nil
	}

	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	payload := base64.RawURLEncoding.EncodeToString(claims)
	mac := hmac.New(sha256.New, []byte(*key.Value))
	mac.Write([]byte(header + "." + payload))
	token := header + "." + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))

	return &token
}
