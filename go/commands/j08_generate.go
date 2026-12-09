package commands

// J-08: the generate: services and OpenAPI commands. generate:services builds
// the service template bundles from templates/compose; generate:openapi turns
// the OpenAPI YAML into the JSON copy that the API docs serve.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	laravelconfig "go.laravel.com/config"
	"go.laravel.com/console"
	"go.yaml.in/yaml/v3"

	appconfig "app/config"
	"app/internal/compose"
)

// GenerateServices writes the service template bundles from the compose
// templates.
type GenerateServices struct{}

func (*GenerateServices) Name() string { return "generate:services" }

func (*GenerateServices) Description() string {
	return "Generates service-templates json file based on /templates/compose directory"
}

func (c *GenerateServices) Run(ctx context.Context, con *console.Console) error {
	directory, err := j08TemplatesDir(ctx)
	if err != nil {
		return err
	}

	files, err := j08ComposeFiles(filepath.Join(directory, "compose"))
	if err != nil {
		return err
	}

	bundle, err := c.buildBundle(ctx, con, directory, files, false)
	if err != nil {
		return err
	}
	name := j08ServiceTemplatesFileName()
	if err := j08WriteJSON(filepath.Join(directory, name), bundle); err != nil {
		return err
	}

	withFqdn, err := c.buildBundle(ctx, con, directory, files, true)
	if err != nil {
		return err
	}
	if err := j08WriteJSON(filepath.Join(directory, "service-templates.json"), withFqdn); err != nil {
		return err
	}

	con.Successf("Wrote %d service templates to %s", len(bundle.names), name)

	return nil
}

// j08ServiceTemplate is one entry of a bundle. The name is the object key, not
// a field, because PHP pulls it out of the payload.
type j08ServiceTemplate struct {
	Documentation         string   `json:"documentation"`
	Slogan                string   `json:"slogan"`
	Compose               string   `json:"compose"`
	Tags                  []string `json:"tags"`
	Category              *string  `json:"category"`
	Logo                  string   `json:"logo"`
	MinVersion            string   `json:"minversion"`
	TemplateLastUpdatedAt *string  `json:"template_last_updated_at"`
	Port                  *string  `json:"port,omitempty"`
	Envs                  *string  `json:"envs,omitempty"`
	AmdOnly               bool     `json:"amd_only,omitempty"`
	ArmOnly               bool     `json:"arm_only,omitempty"`
	Outdated              bool     `json:"outdated,omitempty"`
}

// j08TemplateBundle keeps the file order of the templates, as the PHP
// collection does.
type j08TemplateBundle struct {
	names  []string
	byName map[string]j08ServiceTemplate
}

func (b j08TemplateBundle) MarshalJSON() ([]byte, error) {
	var buffer bytes.Buffer
	buffer.WriteByte('{')
	for index, name := range b.names {
		if index > 0 {
			buffer.WriteByte(',')
		}
		key, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		value, err := json.Marshal(b.byName[name])
		if err != nil {
			return nil, err
		}
		buffer.Write(key)
		buffer.WriteByte(':')
		buffer.Write(value)
	}
	buffer.WriteByte('}')

	return buffer.Bytes(), nil
}

// buildBundle parses each template. With withFqdn the compose and the env file
// carry SERVICE_FQDN in place of SERVICE_URL.
func (c *GenerateServices) buildBundle(ctx context.Context, con *console.Console, directory string, files []string, withFqdn bool) (j08TemplateBundle, error) {
	bundle := j08TemplateBundle{names: []string{}, byName: map[string]j08ServiceTemplate{}}

	for _, file := range files {
		template, ignored, err := c.processFile(ctx, con, directory, file, withFqdn)
		if err != nil {
			return j08TemplateBundle{}, err
		}
		if ignored {
			continue
		}

		name := strings.TrimSuffix(file, filepath.Ext(file))
		bundle.names = append(bundle.names, name)
		bundle.byName[name] = template
	}

	return bundle, nil
}

func (c *GenerateServices) processFile(ctx context.Context, con *console.Console, directory, file string, withFqdn bool) (j08ServiceTemplate, bool, error) {
	path := filepath.Join(directory, "compose", file)
	raw, err := os.ReadFile(path)
	if err != nil {
		return j08ServiceTemplate{}, false, fmt.Errorf("read %s: %w", path, err)
	}
	content := string(raw)
	header := j08TemplateHeader(content)

	if j08Truthy(header["ignore"]) {
		con.Infof("Ignoring %s", file)

		return j08ServiceTemplate{}, true, nil
	}

	con.Infof("Processing %s", file)

	documentation := "https://coolify.io/docs"
	if value := header["documentation"]; value != "" {
		documentation = value + "?utm_source=coolify.io"
	}

	parsed := content
	envContent := ""
	if withFqdn {
		parsed = strings.ReplaceAll(content, "SERVICE_URL", "SERVICE_FQDN")
	}

	composeText, err := j08ComposeYAML(parsed)
	if err != nil {
		return j08ServiceTemplate{}, false, fmt.Errorf("parse %s: %w", path, err)
	}

	template := j08ServiceTemplate{
		Documentation:         documentation,
		Slogan:                j08Slogan(header, file),
		Compose:               base64.StdEncoding.EncodeToString([]byte(composeText)),
		Tags:                  j08TemplateTags(header["tags"]),
		Category:              j08Optional(header["category"]),
		Logo:                  j08OrDefault(header["logo"], "svgs/default.webp"),
		MinVersion:            j08OrDefault(header["minversion"], "0.0.0"),
		TemplateLastUpdatedAt: j08TemplateLastUpdatedAt(ctx, directory, file),
		AmdOnly:               j08Truthy(header["amd_only"]),
		ArmOnly:               j08Truthy(header["arm_only"]),
		Outdated:              j08Truthy(header["outdated"]),
	}

	if port := header["port"]; port != "" {
		template.Port = &port
	}

	if envFile := header["env_file"]; envFile != "" {
		envPath := filepath.Join(directory, "compose", envFile)
		envRaw, err := os.ReadFile(envPath)
		if err != nil {
			return j08ServiceTemplate{}, false, fmt.Errorf("read the env file %s: %w", envPath, err)
		}
		if withFqdn {
			envContent = strings.ReplaceAll(string(envRaw), "SERVICE_URL", "SERVICE_FQDN")
		} else {
			envContent = string(envRaw)
		}
		encoded := base64.StdEncoding.EncodeToString([]byte(envContent))
		template.Envs = &encoded
	}

	return template, false, nil
}

// j08TemplateHeader reads the "#key: value" comment lines of a template.
func j08TemplateHeader(content string) map[string]string {
	header := map[string]string{}
	for _, line := range strings.Split(content, "\n") {
		key, value, ok := j08CommentPair(line)
		if !ok {
			continue
		}
		header[key] = value
	}

	return header
}

func j08CommentPair(line string) (string, string, bool) {
	if !strings.HasPrefix(line, "#") {
		return "", "", false
	}
	body := strings.TrimPrefix(line, "#")
	key, value, found := strings.Cut(body, ":")
	if !found {
		return "", "", false
	}

	return strings.TrimSpace(key), strings.TrimSpace(value), true
}

// j08ComposeYAML dumps a compose file the way Yaml::dump($json, 10, 2) does:
// two spaces of indentation and every key on its own line. The parser merges
// the sequence anchors that plain YAML rejects, so the document comes from it.
func j08ComposeYAML(content string) (string, error) {
	document, err := compose.ParseComposeDocument(content)
	if err != nil {
		return "", err
	}

	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(document.Root); err != nil {
		return "", err
	}
	if err := encoder.Close(); err != nil {
		return "", err
	}

	return buffer.String(), nil
}

// j08Slogan is the header slogan, or Str::headline() of the file name.
func j08Slogan(header map[string]string, file string) string {
	if slogan := header["slogan"]; slogan != "" {
		return slogan
	}

	name := strings.TrimSuffix(file, filepath.Ext(file))
	words := strings.FieldsFunc(name, func(char rune) bool {
		return char == '-' || char == '_' || char == '.' || char == ' '
	})
	for index, word := range words {
		runes := []rune(word)
		if len(runes) == 0 {
			continue
		}
		words[index] = strings.ToUpper(string(runes[0])) + strings.ToLower(string(runes[1:]))
	}

	return strings.Join(words, " ")
}

// j08TemplateTags is the lowercased comma-separated tag list, or nil.
func j08TemplateTags(raw string) []string {
	if raw == "" {
		return nil
	}

	tags := []string{}
	for _, tag := range strings.Split(strings.ToLower(raw), ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	if len(tags) == 0 {
		return nil
	}

	return tags
}

// j08TemplateLastUpdatedAt is the commit time of the template in this checkout.
func j08TemplateLastUpdatedAt(ctx context.Context, directory, file string) *string {
	relative := filepath.Join("compose", file)

	command := exec.CommandContext(ctx, "git", "-C", directory, "log", "-1", "--format=%cI", "--", relative)
	output, err := command.Output()
	if err != nil {
		return nil
	}

	value := strings.TrimSpace(string(output))
	if value == "" {
		return nil
	}

	return &value
}

// j08ComposeFiles lists the template files in the order that PHP's two globs
// see them.
func j08ComposeFiles(directory string) ([]string, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("read the compose templates %s: %w", directory, err)
	}

	files := []string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		extension := filepath.Ext(entry.Name())
		if extension == ".yaml" || extension == ".yml" {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)

	yaml := []string{}
	yml := []string{}
	for _, file := range files {
		if filepath.Ext(file) == ".yml" {
			yml = append(yml, file)
		} else {
			yaml = append(yaml, file)
		}
	}

	return append(yaml, yml...), nil
}

// j08TemplatesDir is base_path('templates'). A Go checkout keeps the templates
// of the PHP application one level above the Go module until the port moves
// them.
func j08TemplatesDir(ctx context.Context) (string, error) {
	base := laravelconfig.From(ctx).App.BasePath
	direct := filepath.Join(base, "templates")
	if info, err := os.Stat(filepath.Join(direct, "compose")); err == nil && info.IsDir() {
		return direct, nil
	}

	parent := filepath.Join(base, "..", "templates")
	if info, err := os.Stat(filepath.Join(parent, "compose")); err == nil && info.IsDir() {
		absolute, err := filepath.Abs(parent)
		if err != nil {
			return "", fmt.Errorf("resolve %s: %w", parent, err)
		}

		return absolute, nil
	}

	return "", fmt.Errorf("the compose templates are missing: neither %s nor %s exists", filepath.Join(direct, "compose"), filepath.Join(parent, "compose"))
}

// j08ServiceTemplatesFileName is constants.services.file_name.
func j08ServiceTemplatesFileName() string {
	root := laravelconfig.Root()
	if constants, err := appconfig.Load(laravelconfig.ReadEnv(root), root); err == nil {
		return constants.Constants.Services.FileName
	}

	return "service-templates-latest.json"
}

// j08WriteJSON writes a bundle with PHP's JSON_PRETTY_PRINT layout.
func j08WriteJSON(path string, bundle j08TemplateBundle) error {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(bundle); err != nil {
		return fmt.Errorf("encode %s: %w", path, err)
	}

	if err := os.WriteFile(path, buffer.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}

	return nil
}

// GenerateOpenAPI turns the OpenAPI YAML into the JSON copy.
type GenerateOpenAPI struct{}

func (*GenerateOpenAPI) Name() string { return "generate:openapi" }

func (*GenerateOpenAPI) Description() string { return "Generate OpenApi file." }

func (c *GenerateOpenAPI) Run(ctx context.Context, con *console.Console) error {
	base := laravelconfig.From(ctx).App.BasePath
	input := filepath.Join(base, "openapi.yaml")
	output := filepath.Join(base, "openapi.json")

	raw, err := os.ReadFile(input)
	if err != nil {
		return fmt.Errorf("read %s: %w (the Go annotation scan is task A-21)", input, err)
	}

	var document any
	if err := yaml.Unmarshal(raw, &document); err != nil {
		return fmt.Errorf("parse %s: %w", input, err)
	}
	document = j08PlainJSON(document)

	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "    ")
	if err := encoder.Encode(document); err != nil {
		return fmt.Errorf("encode %s: %w", output, err)
	}
	if err := os.WriteFile(output, buffer.Bytes(), 0o644); err != nil {
		return fmt.Errorf("write %s: %w", output, err)
	}

	con.Success("Converted OpenAPI YAML to JSON.")

	return nil
}

// j08PlainJSON turns the maps that yaml.v3 decodes into the maps that
// encoding/json writes.
func j08PlainJSON(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		converted := make(map[string]any, len(typed))
		for key, item := range typed {
			converted[key] = j08PlainJSON(item)
		}

		return converted
	case map[any]any:
		converted := make(map[string]any, len(typed))
		for key, item := range typed {
			converted[fmt.Sprintf("%v", key)] = j08PlainJSON(item)
		}

		return converted
	case []any:
		converted := make([]any, len(typed))
		for index, item := range typed {
			converted[index] = j08PlainJSON(item)
		}

		return converted
	default:
		return value
	}
}

// j08Truthy is Str::toBoolean() for the header values.
func j08Truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "1", "true", "on", "yes":
		return true
	}

	return false
}

func j08Optional(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

func j08OrDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}

	return value
}
