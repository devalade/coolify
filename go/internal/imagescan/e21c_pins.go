package imagescan

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.laravel.com/cache"
	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

// E21cPinTTL is how long a start pin waits for the next start.
const E21cPinTTL = 6 * time.Hour

// E21cPin is the exact build of a "Pull latest" security update.
type E21cPin struct {
	Ref  string `json:"ref"`
	Pull string `json:"pull"`
}

// E21cPutPin is ImageStartPin::put.
func E21cPutPin(ctx context.Context, owner E21dOwner, ref, digest string) error {
	image, err := ParseImageRef(ref)
	if err != nil {
		return fmt.Errorf("parse the pinned image %q: %w", ref, err)
	}
	if image.Digest != nil || !IsValidImageDigest(digest) {
		return fmt.Errorf("a pin needs an image tag and a digest")
	}
	pins, _ := E21cPeekPins(ctx, owner)
	pins[E21cNormalizePin(ref)] = E21cPin{Ref: ref, Pull: image.QualifiedName() + "@" + digest}
	if err := cache.Put(ctx, e21cPinKey(owner), pins, E21cPinTTL); err != nil {
		return fmt.Errorf("store the start pin of %s: %w", owner.Name, err)
	}

	return nil
}

// E21cTakePins is ImageStartPin::take. With a server, each server takes the
// same pins once.
func E21cTakePins(ctx context.Context, owner E21dOwner, serverID *int64) (map[string]E21cPin, error) {
	if serverID == nil {
		pins, ok, err := cache.Pull[map[string]E21cPin](ctx, e21cPinKey(owner))
		if err != nil || !ok {
			return map[string]E21cPin{}, err
		}

		return pins, nil
	}
	pins, err := E21cPeekPins(ctx, owner)
	if err != nil || len(pins) == 0 {
		return map[string]E21cPin{}, err
	}
	taken := e21cPinKey(owner) + ":taken:" + fmt.Sprintf("%d", *serverID) + ":" + e21cPinFingerprint(pins)
	added, err := cache.Add(ctx, taken, true, E21cPinTTL)
	if err != nil {
		return map[string]E21cPin{}, err
	}
	if !added {
		return map[string]E21cPin{}, nil
	}

	return pins, nil
}

// E21cForgetPins is ImageStartPin::forget.
func E21cForgetPins(ctx context.Context, owner E21dOwner) error {
	return cache.Forget(ctx, e21cPinKey(owner))
}

// E21cPinsFor is ImageStartPin::for.
func E21cPinsFor(pins map[string]E21cPin, images []string) map[string]E21cPin {
	names := map[string]bool{}
	for _, image := range images {
		names[E21cNormalizePin(image)] = true
	}
	result := map[string]E21cPin{}
	for key, pin := range pins {
		if names[key] {
			result[key] = pin
		}
	}

	return result
}

// E21cPinCommands is ImageStartPin::commands.
func E21cPinCommands(pins map[string]E21cPin, prefix string) []string {
	keys := make([]string, 0, len(pins))
	for key := range pins {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	commands := []string{}
	for _, key := range keys {
		pin := pins[key]
		commands = append(commands, "echo "+shellQuote("Pulling the scanned build of "+pin.Ref+"."))
		commands = append(commands, prefix+"docker pull "+shellQuote(pin.Pull)+" && "+prefix+"docker tag "+shellQuote(pin.Pull)+" "+shellQuote(pin.Ref)+" || "+prefix+"docker pull "+shellQuote(pin.Ref))
	}

	return commands
}

// E21cNormalizePin is ImageStartPin::normalize.
func E21cNormalizePin(ref string) string {
	image, err := ParseImageRef(strings.TrimSpace(ref))
	if err != nil {
		return strings.TrimSpace(ref)
	}
	if image.Digest != nil {
		return image.QualifiedName() + "@" + *image.Digest
	}
	tag := "latest"
	if image.Tag != nil {
		tag = *image.Tag
	}

	return image.QualifiedName() + ":" + tag
}

func E21cPeekPins(ctx context.Context, owner E21dOwner) (map[string]E21cPin, error) {
	pins, ok, err := cache.Get[map[string]E21cPin](ctx, e21cPinKey(owner))
	if err != nil || !ok || pins == nil {
		return map[string]E21cPin{}, err
	}

	return pins, nil
}

func e21cPinKey(owner E21dOwner) string {
	return "image-scan:start-pin:" + owner.MorphType + ":" + fmt.Sprintf("%d", e21cOwnerID(owner))
}

func e21cPinFingerprint(pins map[string]E21cPin) string {
	keys := make([]string, 0, len(pins))
	for key := range pins {
		keys = append(keys, key+"|"+pins[key].Pull)
	}
	sort.Strings(keys)

	return fmt.Sprintf("%x", len(keys)+len(strings.Join(keys, ","))) + "-" + strings.ReplaceAll(strings.Join(keys, ","), " ", "")
}

func shellQuote(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}

// E21cDockerfileBaseImage is DockerfileBaseImage::finalStage.
func E21cDockerfileBaseImage(dockerfile string, target *string) *string {
	stages := e21cDockerfileStages(dockerfile)
	if len(stages) == 0 {
		return nil
	}
	index := len(stages) - 1
	if target != nil && strings.TrimSpace(*target) != "" {
		found := -1
		for stageIndex, stage := range stages {
			if stage.name != nil && *stage.name == strings.ToLower(strings.TrimSpace(*target)) {
				found = stageIndex

				break
			}
		}
		if found < 0 {
			return nil
		}
		index = found
	}

	return e21cResolveBaseImage(stages, index)
}

type e21cDockerfileStage struct {
	name  *string
	image string
}

const e21cDockerfileMaxStages = 100

func e21cResolveBaseImage(stages []e21cDockerfileStage, index int) *string {
	for depth := 0; depth <= e21cDockerfileMaxStages; depth++ {
		image := stages[index].image
		if strings.Contains(image, "$") {
			return nil
		}
		alias := -1
		for earlier := index - 1; earlier >= 0; earlier-- {
			if stages[earlier].name != nil && *stages[earlier].name == strings.ToLower(image) {
				alias = earlier

				break
			}
		}
		if alias < 0 {
			break
		}
		index = alias
	}
	image := stages[index].image
	if strings.ToLower(image) == "scratch" {
		return nil
	}
	if _, err := ParseImageRef(image); err != nil {
		return nil
	}

	return &image
}

var e21cHeredocPattern = regexp.MustCompile(`(?i)<<-?["']?([A-Za-z_][A-Za-z0-9_]*)["']?`)
var e21cEscapeDirective = regexp.MustCompile(`(?i)^#\s*([A-Za-z]+)\s*=\s*(\S+)\s*$`)

func e21cDockerfileStages(dockerfile string) []e21cDockerfileStage {
	lines := strings.FieldsFunc(dockerfile, func(r rune) bool { return r == '\n' || r == '\r' })
	escape := "\\"
	for _, line := range lines {
		match := e21cEscapeDirective.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			break
		}
		if strings.EqualFold(match[1], "escape") && (match[2] == "\\" || match[2] == "`") {
			escape = match[2]
		}
	}
	stages := []e21cDockerfileStage{}
	instruction := ""
	heredocs := []string{}
	for _, line := range lines {
		if len(heredocs) > 0 {
			if strings.TrimSpace(line) == heredocs[0] {
				heredocs = heredocs[1:]
			}

			continue
		}
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasSuffix(trimmed, escape) {
			instruction += strings.TrimSuffix(trimmed, escape) + " "

			continue
		}
		instruction += trimmed
		heredocs = e21cDockerfileInstruction(instruction, &stages)
		instruction = ""
	}
	if instruction != "" {
		e21cDockerfileInstruction(instruction, &stages)
	}
	if len(stages) > e21cDockerfileMaxStages {
		stages = stages[:e21cDockerfileMaxStages]
	}

	return stages
}

func e21cDockerfileInstruction(instruction string, stages *[]e21cDockerfileStage) []string {
	parts := strings.Fields(strings.TrimSpace(instruction))
	if len(parts) == 0 {
		return nil
	}
	if !strings.EqualFold(parts[0], "FROM") {
		matches := e21cHeredocPattern.FindAllStringSubmatch(instruction, -1)
		names := make([]string, 0, len(matches))
		for _, match := range matches {
			names = append(names, match[1])
		}

		return names
	}
	arguments := []string{}
	for _, part := range parts[1:] {
		if !strings.HasPrefix(part, "--") {
			arguments = append(arguments, part)
		}
	}
	if len(arguments) == 0 {
		return nil
	}
	stage := e21cDockerfileStage{image: arguments[0]}
	if len(arguments) >= 3 && strings.EqualFold(arguments[1], "as") {
		name := strings.ToLower(arguments[2])
		stage.name = &name
	}
	*stages = append(*stages, stage)

	return nil
}

// E21cSetOverrides writes the image overrides of a Compose application. A nil
// map clears the column.
func E21cSetOverrides(ctx context.Context, application *models.Application, overrides map[string]E21dComposeOverride) error {
	var value *db.JSON[map[string]any]
	if len(overrides) > 0 {
		payload := map[string]any{}
		for name, override := range overrides {
			payload[name] = map[string]any{"from": override.From, "to": override.To}
		}
		value = e21bJSONMap(payload)
	}
	if err := model.Update(ctx, application, db.Values{"docker_compose_image_overrides": value}); err != nil {
		return fmt.Errorf("save the image overrides of application %d: %w", application.ID, err)
	}
	application.DockerComposeImageOverrides = value

	return nil
}
