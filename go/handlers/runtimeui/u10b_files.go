package runtimeui

// U-10b: the file browser of an application, a standalone database and a
// service, ported from App\Livewire\Project\Shared\FileBrowser. The Livewire
// component kept the container, the folder and the helper mode in its state.
// The JSON endpoints here are stateless, so every request carries them, and
// every request loads the resource again, checks the container against the
// running containers of the resource, and validates the folder and the name.

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strings"

	"go.laravel.com/web"

	"app/internal/containerfiles"
	"app/internal/ssh"
	"app/models"
)

// U10bFilesPage are the props of a file browser screen.
type U10bFilesPage struct {
	Base string `json:"base"`
}

// U10bRemoteFor opens the transport of a server. The tests replace it to answer
// without SSH.
var U10bRemoteFor = containerfiles.RemoteForServer

// U10bMaxUploadKilobytes is the largest upload, the 250 MB of the PHP component.
const U10bMaxUploadKilobytes = 256000

const u10bNotRunning = "Container is not running."

// U10bFilesState is the answer of GET /files/state.
type U10bFilesState struct {
	ContainerRunning bool                   `json:"containerRunning"`
	Containers       []string               `json:"containers"`
	Container        string                 `json:"container"`
	Path             string                 `json:"path"`
	Helper           bool                   `json:"helper"`
	ShellUnavailable bool                   `json:"shellUnavailable"`
	HelperError      string                 `json:"helperError"`
	Entries          []containerfiles.Entry `json:"entries"`
	Errors           map[string]string      `json:"errors"`
	Server           string                 `json:"server"`
}

// u10bForm is the body of every action. The fields that an action does not use
// stay empty.
type u10bForm struct {
	Container string `json:"container"`
	Path      string `json:"path"`
	Helper    bool   `json:"helper"`
	Name      string `json:"name"`
	NewName   string `json:"newName"`
	Mode      string `json:"mode"`
	// ContentBase64 carries the text of a file, because the input middleware trims every string value.
	ContentBase64 string `json:"contentBase64"`
}

// u10bFiles is one request on the files of one container.
type u10bFiles struct {
	r       *web.Request
	subject *U11Subject
	server  *models.Server
	remote  containerfiles.Remote
}

// u10bRunning is Model::isRunning().
func (s *U11Subject) u10bRunning() bool {
	return strings.Contains(s.Status, "running")
}

// u10bContainers is FileBrowser::resolveContainers(): the running containers of
// the resource whose names are safe to put into a command.
func (s *U11Subject) u10bContainers(ctx context.Context) ([]string, error) {
	names := []string{}
	switch s.Kind {
	case U11KindService:
		for _, part := range s.Parts {
			if part.Running {
				names = append(names, part.Name+"-"+s.UUID)
			}
		}
	case U11KindApplication:
		listed, err := s.containersOn(ctx, s.PrimaryServer, 0)
		if err != nil {
			return nil, err
		}
		for _, container := range listed {
			if container.State == "running" && container.Deployment == "0" {
				names = append(names, container.Name)
			}
		}
	default:
		names = append(names, s.UUID)
	}

	valid := make([]string, 0, len(names))
	for _, name := range names {
		if U11ValidContainerName(name) {
			valid = append(valid, name)
		}
	}

	return valid, nil
}

// u10bOpen loads the resource and checks that the container is one of its
// running containers, as FileBrowser::guard() does.
func u10bOpen(load U11Loader, r *web.Request, container string) (*u10bFiles, *web.Response) {
	subject, failure := load(r)
	if failure != nil {
		return nil, failure
	}
	files := &u10bFiles{r: r, subject: subject, server: subject.PrimaryServer}
	if !subject.u10bRunning() || files.server == nil || !files.server.IsFunctional() {
		return nil, u11Error(http.StatusConflict, u10bNotRunning)
	}
	containers, err := subject.u10bContainers(r.Context())
	if err != nil {
		return nil, u11Error(http.StatusBadGateway, u11cPublicError(r.Context(), files.server, err))
	}
	if failure := files.connect(container, containers); failure != nil {
		return nil, failure
	}

	return files, nil
}

// connect refuses a container that is not running and opens the transport.
func (f *u10bFiles) connect(container string, containers []string) *web.Response {
	if container == "" || !contains(containers, container) {
		return u11Error(http.StatusConflict, u10bNotRunning)
	}
	remote, err := U10bRemoteFor(f.r.Context(), f.server)
	if err != nil {
		return u11Error(http.StatusBadGateway, u11cPublicError(f.r.Context(), f.server, err))
	}
	f.remote = remote

	return nil
}

func contains(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}

	return false
}

func (f *u10bFiles) service(container string, helper bool) *containerfiles.Service {
	return &containerfiles.Service{
		Container:     container,
		UseHelper:     helper,
		Remote:        f.remote,
		HelperImage:   containerfiles.HelperImage(),
		HelperVersion: containerfiles.HelperVersion(f.r.Context()),
	}
}

// u10bInputError is a refusal of the input: its message is safe to show.
type u10bInputError string

func (e u10bInputError) Error() string { return string(e) }

const u10bInvalidName = u10bInputError("Invalid file name.")

// u10bFolder validates a folder that the client names. PHP only takes an
// absolute path in goTo(); a ".." segment is also refused here, so a folder is
// always what the breadcrumb shows.
func u10bFolder(value string) (string, error) {
	if !strings.HasPrefix(value, "/") || strings.ContainsRune(value, 0) {
		return "", u10bInputError("Invalid path.")
	}
	for _, segment := range strings.Split(value, "/") {
		if segment == ".." {
			return "", u10bInputError("Invalid path.")
		}
	}
	folder := path.Clean(value)
	if err := containerfiles.ValidatePath(folder, "path"); err != nil {
		return "", u10bInputError(err.Error())
	}

	return folder, nil
}

// u10bChild is FileBrowser::childPath(): one plain name inside the folder.
func u10bChild(folder, name string) (string, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") {
		return "", u10bInvalidName
	}
	if err := containerfiles.ValidatePath(name, "file name"); err != nil {
		return "", u10bInputError(err.Error())
	}

	return strings.TrimRight(folder, "/") + "/" + name, nil
}

// u10bFail answers an error of an action. A refusal of the input and the
// message of a command that ran in the container are shown; an error of the
// connection is not, as it can name the key file.
func (f *u10bFiles) fail(err error) *web.Response {
	var input u10bInputError
	if errors.As(err, &input) {
		return u11Error(http.StatusUnprocessableEntity, input.Error())
	}
	switch {
	case errors.Is(err, containerfiles.ErrInvalidMode),
		errors.Is(err, containerfiles.ErrNotEditable),
		errors.Is(err, containerfiles.ErrFileNotFound):
		return u11Error(http.StatusUnprocessableEntity, err.Error())
	}
	var command *ssh.CommandError
	if errors.As(err, &command) && command.ExitCode != 255 {
		slog.WarnContext(f.r.Context(), "file browser command failed", "server_id", f.server.ID, "error", err)
		message := strings.TrimSpace(command.Stderr)
		if message == "" || len(message) > 300 {
			message = "The command failed in the container."
		}

		return u11Error(http.StatusUnprocessableEntity, message)
	}
	var shell *containerfiles.ShellUnavailableError
	if errors.As(err, &shell) {
		return u11Error(http.StatusUnprocessableEntity, "This container has no shell. Open it in a folder first so that the file browser can use its helper.")
	}

	return u11Error(http.StatusBadGateway, u11cPublicError(f.r.Context(), f.server, err))
}

var u10bHelperErrorPattern = regexp.MustCompile(`(?i)Unable to find image|failed to resolve reference|pull access denied|manifest unknown`)

// list is FileBrowser::loadEntries(): a container without a shell is listed
// through the helper container.
func (f *u10bFiles) list(container, folder string, helper bool) (state U10bFilesState, err error) {
	state = U10bFilesState{Container: container, Path: folder, Helper: helper, Entries: []containerfiles.Entry{}}
	ctx := f.r.Context()
	entries, err := f.service(container, helper).List(ctx, folder)
	var shell *containerfiles.ShellUnavailableError
	if errors.As(err, &shell) {
		if !helper {
			return f.list(container, folder, true)
		}
		slog.WarnContext(ctx, "File browser helper container failed", "container", container, "error", err)
		state.ShellUnavailable = true
		if u10bHelperErrorPattern.MatchString(err.Error()) {
			state.HelperError = "The server could not pull the Coolify helper image (" + containerfiles.HelperImage() + ":" + containerfiles.HelperVersion(ctx) + "). Check that the server can reach the registry."
		}

		return state, nil
	}
	if err != nil {
		return state, err
	}
	if entries != nil {
		state.Entries = entries
	}

	return state, nil
}

// isHelperSymlink is FileBrowser::isHelperSymlink(): the helper resolves an
// absolute symlink in its own file system, so it must not open one.
func (f *u10bFiles) isHelperSymlink(container, folder, name string, helper bool) (bool, error) {
	if !helper {
		return false, nil
	}
	state, err := f.list(container, folder, true)
	if err != nil {
		return false, err
	}
	for _, entry := range state.Entries {
		if entry.Name == name && entry.Type == "symlink" {
			return true, nil
		}
	}

	return false, nil
}

const u10bHelperSymlinkMessage = "Symlinks cannot be opened in a container without a shell. Open the target path instead."

// U10bFilesStateOf answers GET /files/state: the containers, and the folder of
// one of them. `open` names a folder inside `path` to enter.
func U10bFilesStateOf(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		query := r.URL.Query()
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		state := U10bFilesState{Containers: []string{}, Entries: []containerfiles.Entry{}, Errors: map[string]string{}}
		server := subject.PrimaryServer
		if !subject.u10bRunning() || server == nil || !server.IsFunctional() {
			return web.JSON(state)
		}
		state.Server = server.Name

		containers, err := subject.u10bContainers(r.Context())
		if err != nil {
			state.Errors[server.UUID] = u11cPublicError(r.Context(), server, err)

			return web.JSON(state)
		}
		if len(containers) == 0 {
			return web.JSON(state)
		}
		state.ContainerRunning = true
		state.Containers = containers

		container := query.Get("container")
		if container == "" {
			container = containers[0]
		}
		files := &u10bFiles{r: r, subject: subject, server: server}
		if failure := files.connect(container, containers); failure != nil {
			return failure
		}

		folder := query.Get("path")
		helper := query.Get("helper") == "1"
		if folder == "" {
			root, err := files.service(container, false).DefaultRoot(r.Context())
			if err != nil {
				return files.fail(err)
			}
			folder = root
			helper = false
		}
		folder, err = u10bFolder(folder)
		if err != nil {
			return files.fail(err)
		}
		if name := query.Get("open"); name != "" {
			child, err := u10bChild(folder, name)
			if err != nil {
				return files.fail(err)
			}
			symlink, err := files.isHelperSymlink(container, folder, name, helper)
			if err != nil {
				return files.fail(err)
			}
			if symlink {
				return u11Error(http.StatusUnprocessableEntity, u10bHelperSymlinkMessage)
			}
			folder = child
		}

		listed, err := files.list(container, folder, helper)
		if err != nil {
			return files.fail(err)
		}
		listed.ContainerRunning = true
		listed.Containers = containers
		listed.Errors = state.Errors
		listed.Server = server.Name

		return web.JSON(listed)
	}
}

// u10bAction runs one change of the files and answers its message. The change
// gets the service of the container and the folder; run returns the message.
func u10bAction(load U11Loader, run func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error)) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		var form u10bForm
		if err := r.BindInto(&form); err != nil {
			return web.Fail(err)
		}
		files, failure := u10bOpen(load, r, form.Container)
		if failure != nil {
			return failure
		}
		folder, err := u10bFolder(form.Path)
		if err != nil {
			return files.fail(err)
		}
		message, err := run(files, files.service(form.Container, form.Helper), folder, form)
		if err != nil {
			return files.fail(err)
		}

		return web.JSON(map[string]any{"message": message})
	}
}

// U10bMakeDirectory answers POST /files/mkdir.
func U10bMakeDirectory(load U11Loader) func(*web.Request) *web.Response {
	return u10bAction(load, func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error) {
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return "", err
		}

		return "Folder created.", service.MakeDirectory(files.r.Context(), target)
	})
}

// U10bCreateFile answers POST /files/create.
func U10bCreateFile(load U11Loader) func(*web.Request) *web.Response {
	return u10bAction(load, func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error) {
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return "", err
		}

		return "File created.", service.CreateFile(files.r.Context(), target)
	})
}

// U10bChmod answers POST /files/chmod.
func U10bChmod(load U11Loader) func(*web.Request) *web.Response {
	return u10bAction(load, func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error) {
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return "", err
		}

		return "Permissions updated.", service.Chmod(files.r.Context(), target, form.Mode)
	})
}

// U10bRename answers POST /files/rename.
func U10bRename(load U11Loader) func(*web.Request) *web.Response {
	return u10bAction(load, func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error) {
		from, err := u10bChild(folder, form.Name)
		if err != nil {
			return "", err
		}
		to, err := u10bChild(folder, form.NewName)
		if err != nil {
			return "", err
		}

		return "Renamed.", service.Rename(files.r.Context(), from, to)
	})
}

// U10bDelete answers POST /files/delete.
func U10bDelete(load U11Loader) func(*web.Request) *web.Response {
	return u10bAction(load, func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error) {
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return "", err
		}

		return "Deleted.", service.Delete(files.r.Context(), target)
	})
}

// U10bRead answers POST /files/read: the text of a file for the editor.
func U10bRead(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		var form u10bForm
		if err := r.BindInto(&form); err != nil {
			return web.Fail(err)
		}
		files, failure := u10bOpen(load, r, form.Container)
		if failure != nil {
			return failure
		}
		folder, err := u10bFolder(form.Path)
		if err != nil {
			return files.fail(err)
		}
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return files.fail(err)
		}
		symlink, err := files.isHelperSymlink(form.Container, folder, form.Name, form.Helper)
		if err != nil {
			return files.fail(err)
		}
		if symlink {
			return u11Error(http.StatusUnprocessableEntity, u10bHelperSymlinkMessage)
		}
		content, err := files.service(form.Container, form.Helper).Read(r.Context(), target)
		if errors.Is(err, containerfiles.ErrNotEditable) {
			return u11Error(http.StatusUnprocessableEntity, "Can't edit this file - it's binary or larger than 5 MB. Download it instead.")
		}
		if err != nil {
			return files.fail(err)
		}

		return web.JSON(map[string]any{
			"path":     target,
			"content":  content,
			"language": U10bGuessLanguage(form.Name),
		})
	}
}

// U10bSaveLimits is the body limit of the save route: the editor opens files of
// up to 5 MB, and base64 makes them a third larger.
var U10bSaveLimits = web.Limits{Body: 8 << 20}

// U10bSave answers POST /files/save.
func U10bSave(load U11Loader) func(*web.Request) *web.Response {
	return u10bAction(load, func(files *u10bFiles, service *containerfiles.Service, folder string, form u10bForm) (string, error) {
		target, err := u10bChild(folder, form.Name)
		if err != nil {
			return "", err
		}
		content, err := base64.StdEncoding.DecodeString(form.ContentBase64)
		if err != nil {
			return "", u10bInputError("The file content is not valid.")
		}
		if len(content) > containerfiles.MaxContentSize {
			return "", u10bInputError("This file is larger than 5 MB and cannot be saved here.")
		}

		return "Saved.", service.Write(files.r.Context(), target, string(content))
	})
}

var (
	u10bExtensionLanguages = map[string]string{
		"js": "javascript", "mjs": "javascript", "cjs": "javascript", "ts": "typescript",
		"json": "json", "php": "php", "py": "python", "rb": "ruby", "go": "go",
		"rs": "rust", "java": "java", "sh": "shell", "bash": "shell", "zsh": "shell",
		"yml": "yaml", "yaml": "yaml", "toml": "ini", "ini": "ini", "env": "ini",
		"conf": "ini", "cnf": "ini", "md": "markdown", "markdown": "markdown", "html": "html",
		"htm": "html", "xml": "xml", "svg": "xml", "css": "css", "scss": "scss",
		"sql": "sql", "dockerfile": "dockerfile",
	}
	u10bNameLanguages = map[string]string{
		"dockerfile": "dockerfile", "containerfile": "dockerfile",
		".gitignore": "ini", ".dockerignore": "ini", ".editorconfig": "ini",
		".npmrc": "ini", ".gitconfig": "ini",
		".bashrc": "shell", ".bash_profile": "shell", ".bash_aliases": "shell",
		".profile": "shell", ".zshrc": "shell", ".zprofile": "shell",
	}
)

// U10bGuessLanguage is FileBrowser::guessLanguage(): the Monaco language of a
// file name, with the well-known whole names first.
func U10bGuessLanguage(name string) string {
	base := strings.ToLower(path.Base(name))
	if language, found := u10bNameLanguages[base]; found {
		return language
	}
	if base == ".env" || strings.HasPrefix(base, ".env.") {
		return "ini"
	}
	extension := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))

	return u10bExtensionLanguages[extension]
}

// u10bUploadName is FileBrowser::sanitizeUploadName(): one plain base name.
func u10bUploadName(name string) (string, error) {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || strings.Trim(name, ".") == "" || name == "/" {
		return "", u10bInputError("Invalid file name.")
	}

	return name, nil
}
