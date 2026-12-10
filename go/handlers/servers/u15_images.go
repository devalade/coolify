package servers

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/inertia"
	"go.laravel.com/validation"
	"go.laravel.com/validation/rule"
	"go.laravel.com/web"

	"app/internal/docker"
	"app/models"
)

// U15's Docker images page: App\Livewire\Server\DockerImages.

// U15Image is one image of the server.
type U15Image struct {
	ID         string   `json:"id"`
	ShortID    string   `json:"shortId"`
	Repository string   `json:"repository"`
	Tag        string   `json:"tag"`
	Dangling   bool     `json:"dangling"`
	Reference  string   `json:"reference"`
	Size       string   `json:"size"`
	SizeBytes  int64    `json:"sizeBytes"`
	Created    string   `json:"created"`
	CreatedAt  int64    `json:"createdAt"`
	Containers []string `json:"containers"`
}

// U15ImagesProps is the Docker images page.
type U15ImagesProps struct {
	Server     U13ServerSummary  `json:"server"`
	Images     []U15Image        `json:"images"`
	Usage      map[string]string `json:"usage"`
	Loaded     bool              `json:"loaded"`
	Error      string            `json:"error"`
	Functional bool              `json:"functional"`
	CanManage  bool              `json:"canManage"`
}

// U15DockerImagesPage answers GET /server/{server_uuid}/images. The images are
// read from the server only when the page is opened with ?load=1, as the PHP
// page loads them on demand.
func U15DockerImagesPage(r *web.Request) *web.Response {
	teamID, ok := u13TeamID(r)
	if !ok {
		return web.RedirectRoute("dashboard")
	}
	server, failure := u13RequireServer(r, teamID)
	if failure != nil {
		return failure
	}
	if failure := u15RequireView(r, server); failure != nil {
		return failure
	}
	canManage, err := u15CanManage(r, server)
	if err != nil {
		return web.Fail(err)
	}
	props := U15ImagesProps{
		Server:     u13Summary(server),
		Images:     []U15Image{},
		Usage:      map[string]string{},
		Functional: server.IsFunctional(),
		CanManage:  canManage,
	}
	if r.URL.Query().Get("load") == "1" {
		props.Loaded = true
		if server.IsFunctional() {
			images, usage, err := u15LoadImages(r.Context(), server)
			if err != nil {
				props.Error = "Could not read the Docker images on this server."
			} else {
				props.Images = images
				props.Usage = usage
			}
		}
	}

	return inertia.Render("Server/DockerImages", inertia.Props{
		"server":     props.Server,
		"images":     props.Images,
		"usage":      props.Usage,
		"loaded":     props.Loaded,
		"error":      props.Error,
		"functional": props.Functional,
		"canManage":  props.CanManage,
	})
}

// u15LoadImages reads the images, the containers of each image, and the disk
// usage of Docker on the server.
func u15LoadImages(ctx context.Context, server *models.Server) ([]U15Image, map[string]string, error) {
	containersOutput, _ := u15RunCommand(ctx, server, `docker ps -a --no-trunc --format '{{.ID}}' | xargs -r docker container inspect --format '{{.Image}}#{{.Name}}' 2>/dev/null || true`)
	containers := map[string][]string{}
	for _, line := range strings.Split(containersOutput, "\n") {
		parts := strings.SplitN(strings.TrimSpace(line), "#", 2)
		if len(parts) != 2 || parts[0] == "" {
			continue
		}
		containers[parts[0]] = append(containers[parts[0]], strings.TrimPrefix(parts[1], "/"))
	}
	for id := range containers {
		sort.Strings(containers[id])
	}

	output, err := u15RunCommand(ctx, server, `docker image ls --no-trunc --format '{{json .}}'`)
	if err != nil {
		return nil, nil, fmt.Errorf("list the images of server %d: %w", server.ID, err)
	}
	images := []U15Image{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var row map[string]any
		if json.Unmarshal([]byte(line), &row) != nil {
			continue
		}
		images = append(images, u15SummarizeImage(row, containers))
	}

	usage := map[string]string{}
	if dfOutput, err := u15RunCommand(ctx, server, `docker system df --format '{{json .}}'`); err == nil {
		for _, line := range strings.Split(dfOutput, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			var row map[string]any
			if json.Unmarshal([]byte(line), &row) != nil || u15AnyString(row["Type"]) != "Images" {
				continue
			}
			usage["size"] = u15AnyString(row["Size"])
			usage["reclaimable"] = u15AnyString(row["Reclaimable"])
		}
	}

	return images, usage, nil
}

// u15SummarizeImage is DockerImages::summarize.
func u15SummarizeImage(row map[string]any, containers map[string][]string) U15Image {
	repository := u15AnyString(row["Repository"])
	tag := u15AnyString(row["Tag"])
	id := u15AnyString(row["ID"])
	dangling := repository == "<none>" || tag == "<none>"
	short := strings.TrimPrefix(id, "sha256:")
	if len(short) > 12 {
		short = short[:12]
	}
	reference := id
	if !dangling {
		reference = repository + ":" + tag
	}
	image := U15Image{
		ID:         id,
		ShortID:    short,
		Repository: repository,
		Tag:        tag,
		Dangling:   dangling,
		Reference:  reference,
		Size:       u15AnyString(row["Size"]),
		SizeBytes:  u15SizeToBytes(u15AnyString(row["Size"])),
		Created:    u15AnyString(row["CreatedSince"]),
		CreatedAt:  u15ImageCreatedAt(u15AnyString(row["CreatedAt"])),
		Containers: containers[id],
	}
	if image.Containers == nil {
		image.Containers = []string{}
	}

	return image
}

// u15SizeToBytes reads a Docker size such as "512kB" or "1.2GB".
var u15SizePattern = regexp.MustCompile(`^([\d.]+)\s*([kKMGTP]?)B$`)

func u15SizeToBytes(size string) int64 {
	matches := u15SizePattern.FindStringSubmatch(strings.TrimSpace(size))
	if matches == nil {
		return 0
	}
	value, err := strconv.ParseFloat(matches[1], 64)
	if err != nil {
		return 0
	}
	unit := strings.TrimSpace(matches[2])
	exponent := 0
	if unit != "" {
		exponent = strings.Index("KMGTP", strings.ToUpper(unit)) + 1
	}
	for step := 0; step < exponent; step++ {
		value *= 1000
	}

	return int64(value + 0.5)
}

// u15ImageCreatedAt reads the CreatedAt column, whose trailing zone name
// breaks strtotime().
func u15ImageCreatedAt(value string) int64 {
	value = strings.TrimSpace(value)
	if index := strings.LastIndex(value, " "); index >= 0 {
		value = value[:index]
	}
	for _, layout := range []string{"2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Unix()
		}
	}

	return 0
}

// U15ImageDeleteRequest names one image.
type U15ImageDeleteRequest struct {
	Reference string `json:"reference"`
}

func (f *U15ImageDeleteRequest) Rules() validation.Rules {
	return validation.For(f, rule.Field(&f.Reference, rule.Required))
}

// U15DockerImageDelete answers POST /server/{server_uuid}/images/delete.
func U15DockerImageDelete(r *web.Request) *web.Response {
	form, err := r.Validate[U15ImageDeleteRequest]()
	if err != nil {
		return web.Fail(err)
	}
	server, failure := u15PatchServer(r)
	if failure != nil {
		return failure
	}
	images, _, err := u15LoadImages(r.Context(), server)
	if err != nil {
		return web.Fail(err)
	}
	var image *U15Image
	for index := range images {
		if images[index].Reference == form.Reference {
			image = &images[index]
			break
		}
	}
	if image == nil {
		return web.Invalid("reference", "Unknown image, refresh the page and try again.")
	}
	if len(image.Containers) > 0 {
		return web.Invalid("reference", "This image is used by "+strings.Join(image.Containers, ", ")+". Remove those containers first.")
	}
	if _, err := u15RunCommand(r.Context(), server, "docker image rm "+docker.EscapeShellValue(form.Reference)); err != nil {
		return web.Invalid("reference", err.Error())
	}
	u15Audit(r, server, "ui.server.docker_image_deleted", map[string]any{"image": form.Reference}, "")
	u13FlashToast(r, "success", "Deleted "+form.Reference+".")

	return web.Redirect("/server/" + server.UUID + "/images?load=1")
}
