package imagescan

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"app/internal/docker"
	"app/models"
)

// ScannerCommands builds the shell command lists that run Syft, Grype, and
// regctl on a server. It mirrors App\Services\ImageScan\ScannerCommands.

const (
	ScanBaseDir = "/data/coolify/image-scans"
	ScanSBOMDir = ScanBaseDir + "/sboms"
	DBVolume    = "coolify-grype-db"

	OutputLimit         = 10485760
	OutputFileLimit     = 40960
	SBOMFileLimit       = 2097152
	ScanMarker          = "coolify-scan-exit"
	PayloadSeparator    = "coolify-scan-payload"
	OOMMarker           = "coolify-scan-oom"
	TLSMarker           = "coolify-scan-tls"
	HostSBOM            = "host"
	MaxSyftTimeout      = 3600
	MaxGrypeTimeout     = 3600
	defaultMemoryMB     = 1024
	defaultTimeout      = 600
	scannerUser         = "65534:65534"
	timeoutSave         = 600
	timeoutPackages     = 300
	timeoutRegistry     = 30
	timeoutDBUpdate     = 900
	timeoutPull         = 600
	timeoutVolumeSetup  = 120
	caDirectory         = "/etc/coolify-ca"
	e21WrapKillSeconds  = 10
	e21MemoryGarbagePct = 85
)

var (
	e21RunIDPattern   = regexp.MustCompile(`^[a-z0-9]{8,32}$`)
	e21ImageIDPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)
	e21Platform       = regexp.MustCompile(`^[a-z0-9]+/[a-z0-9_]+(/[a-z0-9]+)?$`)
	e21SBOMName       = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,99}$`)
	e21AuthBase64     = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
	e21MarkerLine     = regexp.MustCompile(`^` + ScanMarker + ` ([a-z-]+) ([0-9]+)(?: +([0-9]+))?$`)
	e21OOMMarkerLine  = regexp.MustCompile(`^` + OOMMarker + ` ([a-z-]+)$`)
	e21TLSMarkerLine  = regexp.MustCompile(`^` + TLSMarker + ` ([a-z-]+)$`)
)

var (
	e21HostCAPaths = []string{
		"/etc/ssl/certs/ca-certificates.crt",
		"/etc/pki/tls/certs/ca-bundle.crt",
		"/etc/ssl/ca-bundle.pem",
		"/etc/pki/tls/cacert.pem",
		"/etc/pki/ca-trust/extracted/pem/tls-ca-bundle.pem",
		"/etc/ssl/cert.pem",
	}
	e21HostPackagePaths = []string{
		"/etc/os-release",
		"/usr/lib/os-release",
		"/var/lib/dpkg/status",
		"/var/lib/dpkg/status.d",
		"/lib/apk/db/installed",
		"/var/lib/rpm",
		"/usr/lib/sysimage/rpm",
		"/var/lib/pacman/local",
	}
	e21HostPackageDatabases = []string{
		"/var/lib/dpkg/status",
		"/var/lib/dpkg/status.d",
		"/lib/apk/db/installed",
		"/var/lib/rpm",
		"/usr/lib/sysimage/rpm",
		"/var/lib/pacman/local",
	}
)

const e21HostCatalogers = "dpkg-db-cataloger,rpm-db-cataloger,apk-db-cataloger,alpm-db-cataloger"

// ScannerImage pins one scanner tool image.
type ScannerImage struct {
	Repo   string
	Digest string
}

// DefaultScannerImages are the digests of config/constants.php image_scan.images.
var DefaultScannerImages = map[string]ScannerImage{
	"syft":   {Repo: "anchore/syft", Digest: "sha256:4cc92b64ca74ffca4c94d4c8fcc01f217731375300be14d0b6eeb2e82eaa110a"},
	"grype":  {Repo: "anchore/grype", Digest: "sha256:621d56d1d68106b787022c81546f7e0a36202a25d1239f0c20195fab8c16f7ea"},
	"regctl": {Repo: "regclient/regctl", Digest: "sha256:45b57933c2b67bb1e280b4baaa220ef1ab212c81268ab19589fa1e83719c7c82"},
	"init":   {Repo: "alpine", Digest: "sha256:2e0b81d60597f449baa56dc25d355367869d2dca4cd57e866f1e2b52af3eb55f"},
}

//go:embed templates/grype.tmpl
var e21GrypeTemplate string

//go:embed templates/syft.tmpl
var e21SyftTemplate string

// ScannerCommands owns one run ID on one server.
type ScannerCommands struct {
	Server *models.Server
	RunID  string
	Images map[string]ScannerImage

	resolved map[string]string
}

// NewScannerCommands validates the run ID and the pinned scanner images.
func NewScannerCommands(server *models.Server, runID string) (*ScannerCommands, error) {
	if !e21RunIDPattern.MatchString(runID) {
		return nil, errors.New("Invalid scan run ID.")
	}
	resolved := make(map[string]string, len(DefaultScannerImages))
	for tool, image := range DefaultScannerImages {
		if image.Repo == "" || !e21IsValidDockerImageName(image.Repo) || !IsValidImageDigest(image.Digest) {
			return nil, errors.New("The " + tool + " scanner image is not pinned to a sha256 digest.")
		}
		resolved[tool] = image.Repo + "@" + image.Digest
	}

	return &ScannerCommands{Server: server, RunID: runID, Images: DefaultScannerImages, resolved: resolved}, nil
}

// SyftTimeout is the seconds one Syft run may take.
func (c *ScannerCommands) SyftTimeout() int {
	if c.Server.Settings == nil {
		return defaultTimeout
	}

	return e21ClampTimeout(c.Server.Settings.ImageScanSyftTimeout)
}

// GrypeTimeout is the seconds one Grype run may take.
func (c *ScannerCommands) GrypeTimeout() int {
	if c.Server.Settings == nil {
		return defaultTimeout
	}

	return e21ClampTimeout(c.Server.Settings.ImageScanGrypeTimeout)
}

// SaveTimeout is the time limit of docker save of a local image.
func (c *ScannerCommands) SaveTimeout() int {
	return e21Max(timeoutSave, c.SyftTimeout())
}

// CPUs is the docker run --cpus value.
func (c *ScannerCommands) CPUs() string {
	option := 1.0
	if c.Server.Settings != nil {
		option = c.Server.Settings.ImageScanCPUs.Float64()
	}
	cpus := e21ClampFloat(option, 0.5, 4)
	if options := CPUOptions(c.Server); len(options) > 0 {
		cpus = math.Min(cpus, options[len(options)-1])
	}

	text := strconv.FormatFloat(cpus, 'f', 2, 64)

	return strings.TrimSuffix(strings.TrimRight(text, "0"), ".")
}

// MemoryOptionsMB are the memory options that fit the server memory.
func MemoryOptionsMB(server *models.Server) []int {
	return e21OptionsUpToInt([]int{1024, 2048, 4096, 8192}, e21ServerMetadataInt(server, "memory_bytes")/(1024*1024))
}

// CPUOptions are the CPU options that fit the server CPUs.
func CPUOptions(server *models.Server) []float64 {
	return e21OptionsUpToFloat([]float64{0.5, 1, 2, 4}, e21ServerMetadataInt(server, "cpus"))
}

// Prepare creates the SBOM directory, pulls the scanner images, and sets up the
// Grype database volume.
func (c *ScannerCommands) Prepare() []string {
	commands := []string{c.removeContainer()}
	commands = append(commands, c.sbomDirectory()...)
	for _, tool := range []string{"syft", "grype", "regctl", "init"} {
		commands = append(commands, c.step("pull-"+tool, fmt.Sprintf(
			"timeout -k %d %d docker pull %s >/dev/null 2>&1",
			e21WrapKillSeconds, timeoutPull, docker.EscapeShellValue(c.image(tool)),
		)))
	}
	commands = append(commands, c.databaseVolume())

	return commands
}

// ScannerImages checks that all scanner images are on the server.
func (c *ScannerCommands) ScannerImages() []string {
	images := make([]string, 0, 4)
	for _, tool := range []string{"syft", "grype", "regctl", "init"} {
		images = append(images, docker.EscapeShellValue(c.image(tool)))
	}

	return []string{c.removeContainer(), c.step("scanner-images", "docker image inspect "+strings.Join(images, " ")+" >/dev/null 2>&1")}
}

// DBUpdate updates the Grype database.
func (c *ScannerCommands) DBUpdate() []string {
	commands := c.start([]string{"scratch"})
	commands = append(commands, c.ownWorkDir(false)...)
	commands = append(commands, c.databaseVolume())
	commands = append(commands, c.step("db-update", c.dockerRun("grype", timeoutDBUpdate, true,
		[][2]string{{"GRYPE_DB_CACHE_DIR", "/db"}, {"TMPDIR", "/db/tmp"}},
		[]string{"type=volume,src=" + DBVolume + ",dst=/db"}, []string{"db", "update"})+" >/dev/null 2>&1"))
	commands = append(commands, c.finish(nil)...)

	return commands
}

// DBStatus prints grype db status -o json as payload.
func (c *ScannerCommands) DBStatus() []string {
	return c.capture("db-status", c.dockerRun("grype", c.GrypeTimeout(), false,
		[][2]string{{"GRYPE_DB_CACHE_DIR", "/db"}, {"GRYPE_DB_AUTO_UPDATE", "false"}},
		[]string{c.databaseMount()}, []string{"db", "status", "-o", "json"}), "", nil, false)
}

// Pull pulls an image that is not on the server yet.
func (c *ScannerCommands) Pull(imageRef string) ([]string, error) {
	parsed, err := ParseImageRef(imageRef)
	if err != nil {
		return nil, err
	}
	ref := docker.EscapeShellValue(parsed.String())
	prefix := ""
	if c.Server.IsNonRoot() {
		prefix = docker.DockerConfigPrefix(true)
	}

	return []string{
		c.removeContainer(),
		c.step("pull", fmt.Sprintf("%stimeout -k %d %d docker pull %s >/dev/null 2>&1", prefix, e21WrapKillSeconds, timeoutPull, ref)),
	}, nil
}

// Inspect prints one image line as payload.
func (c *ScannerCommands) Inspect(imageRef string) ([]string, error) {
	parsed, err := ParseImageRef(imageRef)
	if err != nil {
		return nil, err
	}
	ref := docker.EscapeShellValue(parsed.String())
	format := docker.EscapeShellValue("{{.Id}}|{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}|{{.Os}}/{{.Architecture}}|{{.Size}}")

	return []string{
		c.removeContainer(),
		c.step("inspect", "docker image inspect --format '{{.Id}}' "+ref+" >/dev/null 2>&1"),
		"echo " + PayloadSeparator,
		"docker image inspect --format " + format + " " + ref + " 2>/dev/null || true",
	}, nil
}

// DiskFree prints the free bytes of the Docker root and of the scan directory.
func (c *ScannerCommands) DiskFree() []string {
	base := docker.EscapeShellValue(ScanBaseDir)

	return []string{
		c.removeContainer(),
		"mkdir -p -m 0755 " + base,
		"df -P -B1 \"$(docker info -f '{{.DockerRootDir}}')\" | awk 'NR==2 {printf \"%s \", $4}'",
		"df -P -B1 " + base + " | awk 'NR==2 {print $4}'",
	}
}

// DiskUsage prints the bytes of the Grype database volume and the SBOM directory.
func (c *ScannerCommands) DiskUsage() []string {
	mountpoint := "\"$(docker volume inspect -f '{{.Mountpoint}}' " + DBVolume + " 2>/dev/null)\""

	return []string{
		c.removeContainer(),
		c.shell(c.usageMarker("disk-db", mountpoint)),
		c.shell(c.usageMarker("disk-sboms", docker.EscapeShellValue(ScanBaseDir))),
	}
}

// SBOMFromLocal saves a local image and writes its SBOM.
func (c *ScannerCommands) SBOMFromLocal(imageRef, imageIDHex string) ([]string, error) {
	if _, err := ParseImageRef(imageRef); err != nil {
		return nil, err
	}
	if !e21ImageIDPattern.MatchString(imageIDHex) {
		return nil, errors.New("Invalid image ID.")
	}
	archive := c.workDir() + "/in/image.tar"

	commands := []string{
		c.removeContainer(),
		"rm -rf " + docker.EscapeShellValue(c.workDir()) + " || true",
	}
	commands = append(commands, c.sbomDirectory()...)
	commands = append(commands,
		"rm -f "+docker.EscapeShellValue(c.sbomTmpPath(imageIDHex))+" || true",
		"mkdir -p -m 0700 "+docker.EscapeShellValue(c.workDir()+"/in")+" "+docker.EscapeShellValue(c.workDir()+"/scratch"),
		c.step("save", fmt.Sprintf("timeout -k %d %d docker save -o %s %s >/dev/null 2>&1",
			e21WrapKillSeconds, c.SaveTimeout(), docker.EscapeShellValue(archive), docker.EscapeShellValue("sha256:"+imageIDHex))),
	)
	commands = append(commands, c.ownWorkDir(false)...)
	commands = append(commands, c.writeSBOM(imageIDHex, c.dockerRun("syft", c.SyftTimeout(), false, nil,
		[]string{"type=bind,src=" + c.workDir() + "/in,dst=/in,readonly"},
		[]string{"scan", "docker-archive:/in/image.tar", "-o", "syft-json", "-q"})))
	commands = append(commands, c.finish([]string{"rm -f " + docker.EscapeShellValue(c.sbomTmpPath(imageIDHex)) + " || true"})...)

	return commands, nil
}

// HostPackagesSize prints the size of the host package databases.
func (c *ScannerCommands) HostPackagesSize() []string {
	paths := make([]string, 0, len(e21HostPackagePaths))
	for _, path := range e21HostPackagePaths {
		paths = append(paths, docker.EscapeShellValue(path))
	}
	script := "total=0; failed=0; for p in " + strings.Join(paths, " ") +
		"; do if [ -e \"$p\" ]; then if out=$(du -skL \"$p\" 2>/dev/null); then total=$((total + ${out%%[[:space:]]*})); else failed=1; fi; fi; done; echo \"" +
		ScanMarker + " packages-size $failed $total\""

	return []string{c.shell(script)}
}

// SBOMFromHost writes the SBOM of the OS packages of the server.
func (c *ScannerCommands) SBOMFromHost() []string {
	host := c.workDir() + "/in/host"
	copies := make([]string, 0, len(e21HostPackagePaths))
	for _, path := range e21HostPackagePaths {
		source := docker.EscapeShellValue(path)
		target := docker.EscapeShellValue(host + path)
		skipLink := ""
		if path == "/var/lib/rpm" {
			skipLink = " && [ ! -L " + source + " ]"
		}
		copies = append(copies, "if [ -e "+source+" ]"+skipLink+"; then mkdir -p \"$(dirname "+target+")\" && cp -RL "+source+" "+target+" 2>/dev/null || failed=1; fi")
	}
	foundPaths := make([]string, 0, len(e21HostPackageDatabases))
	for _, path := range e21HostPackageDatabases {
		foundPaths = append(foundPaths, docker.EscapeShellValue(host+path))
	}
	copied := "found=0; for p in " + strings.Join(foundPaths, " ") + "; do if [ -e \"$p\" ]; then found=1; fi; done; if [ $failed -eq 1 ]; then echo '" +
		ScanMarker + " copy 2'; elif [ $found -eq 1 ]; then echo '" + ScanMarker + " copy 0'; else echo '" + ScanMarker + " copy 1'; fi"

	commands := []string{
		c.removeContainer(),
		"rm -rf " + docker.EscapeShellValue(c.workDir()) + " || true",
	}
	commands = append(commands, c.sbomDirectory()...)
	commands = append(commands,
		"rm -f "+docker.EscapeShellValue(c.sbomTmpPath(HostSBOM))+" || true",
		"mkdir -p -m 0700 "+docker.EscapeShellValue(host)+" "+docker.EscapeShellValue(c.workDir()+"/scratch"),
	)
	commands = append(commands, c.shell(strings.Join(append([]string{"failed=0"}, append(copies, copied)...), "; ")))
	commands = append(commands, c.ownWorkDir(false)...)
	commands = append(commands, c.writeSBOM(HostSBOM, c.dockerRun("syft", c.SyftTimeout(), false, nil,
		[]string{"type=bind,src=" + c.workDir() + "/in,dst=/in,readonly"},
		[]string{"scan", "dir:/in/host", "--override-default-catalogers", e21HostCatalogers, "-o", "syft-json", "-q"})))
	commands = append(commands, c.finish([]string{"rm -f " + docker.EscapeShellValue(c.sbomTmpPath(HostSBOM)) + " || true"})...)

	return commands
}

// SBOMFromRegistry writes the SBOM of a registry image.
func (c *ScannerCommands) SBOMFromRegistry(imageRef, platform, outName string, authConfigB64 *string) ([]string, error) {
	parsed, err := ParseImageRef(imageRef)
	if err != nil {
		return nil, err
	}
	platform, err = e21ValidPlatform(platform)
	if err != nil {
		return nil, err
	}
	if err := e21ValidSBOMName(outName); err != nil {
		return nil, err
	}
	auth, err := c.authConfig(authConfigB64, parsed)
	if err != nil {
		return nil, err
	}

	commands := []string{
		c.removeContainer(),
		"rm -rf " + docker.EscapeShellValue(c.workDir()) + " || true",
	}
	commands = append(commands, c.sbomDirectory()...)
	commands = append(commands, "rm -f "+docker.EscapeShellValue(c.sbomTmpPath(outName))+" || true")
	commands = append(commands, c.workDirSetup(auth)...)
	commands = append(commands, c.writeSBOM(outName, c.dockerRun("syft", c.SyftTimeout(), true, c.authEnv(auth),
		c.authMounts(auth), []string{"scan", "--platform", platform, "registry:" + parsed.String(), "-o", "syft-json", "-q"})))
	commands = append(commands, c.finish([]string{"rm -f " + docker.EscapeShellValue(c.sbomTmpPath(outName)) + " || true"})...)

	return commands, nil
}

// Grype matches a stored SBOM against the cached database.
func (c *ScannerCommands) Grype(sbomName string) ([]string, error) {
	if err := e21ValidSBOMName(sbomName); err != nil {
		return nil, err
	}

	return c.capture("grype", c.dockerRun("grype", c.GrypeTimeout(), false,
		[][2]string{{"GRYPE_DB_CACHE_DIR", "/db"}, {"GRYPE_DB_AUTO_UPDATE", "false"}},
		[]string{
			c.databaseMount(),
			c.sbomMount(sbomName),
			"type=bind,src=" + c.workDir() + "/tpl,dst=/tpl,readonly",
		},
		[]string{"sbom:/sbom/sbom.json", "-o", "template", "-t", "/tpl/grype.tmpl", "-q"},
	), "grype.tmpl", nil, sbomName == HostSBOM), nil
}

// Packages lists the packages of a stored SBOM.
func (c *ScannerCommands) Packages(sbomName string) ([]string, error) {
	if err := e21ValidSBOMName(sbomName); err != nil {
		return nil, err
	}

	return c.capture("packages", c.dockerRun("syft", timeoutPackages, false, nil,
		[]string{
			c.sbomMount(sbomName),
			"type=bind,src=" + c.workDir() + "/tpl,dst=/tpl,readonly",
		},
		[]string{"convert", "/sbom/sbom.json", "-o", "template", "-t", "/tpl/syft.tmpl", "-q"},
	), "syft.tmpl", nil, false), nil
}

// Tags lists the tags of a repository, one per line.
func (c *ScannerCommands) Tags(repository string, authConfigB64 *string) ([]string, error) {
	parsed, err := ParseImageRef(repository)
	if err != nil {
		return nil, err
	}
	auth, err := c.authConfig(authConfigB64, parsed)
	if err != nil {
		return nil, err
	}

	return c.capture("tags", c.dockerRun("regctl", timeoutRegistry, true, c.authEnv(auth), c.authMounts(auth),
		[]string{"tag", "ls", parsed.QualifiedName()}), "", auth, false), nil
}

// Digest prints the registry digest of an image.
func (c *ScannerCommands) Digest(imageRef string, platform, authConfigB64 *string) ([]string, error) {
	parsed, err := ParseImageRef(imageRef)
	if err != nil {
		return nil, err
	}
	args := []string{"image", "digest"}
	if platform != nil {
		valid, err := e21ValidPlatform(*platform)
		if err != nil {
			return nil, err
		}
		args = append(args, "--platform", valid)
	}
	auth, err := c.authConfig(authConfigB64, parsed)
	if err != nil {
		return nil, err
	}
	args = append(args, parsed.String())

	return c.capture("digest", c.dockerRun("regctl", timeoutRegistry, true, c.authEnv(auth), c.authMounts(auth), args), "", auth, false), nil
}

// Cleanup removes this run's container and work directory.
func (c *ScannerCommands) Cleanup() []string {
	return []string{
		c.removeContainer(),
		"rm -rf " + docker.EscapeShellValue(c.workDir()) + " || true",
		"find " + docker.EscapeShellValue(ScanBaseDir) + " -maxdepth 1 -name 'tmp-*' -mmin +60 -exec rm -rf {} + 2>/dev/null || true",
		"find " + docker.EscapeShellValue(ScanSBOMDir) + " -maxdepth 1 -name '*.json.tmp-*' -mmin +60 -delete 2>/dev/null || true",
	}
}

// DeleteScannerData removes all SBOMs, the database volume, and the scanner images.
func (c *ScannerCommands) DeleteScannerData() []string {
	images := make([]string, 0, 3)
	for _, tool := range []string{"syft", "grype", "regctl"} {
		images = append(images, docker.EscapeShellValue(c.image(tool)))
	}

	return []string{
		c.removeContainer(),
		"rm -rf " + docker.EscapeShellValue(ScanBaseDir) + " || true",
		"docker volume rm -f " + DBVolume + " >/dev/null 2>&1 || true",
		"docker image rm " + strings.Join(images, " ") + " >/dev/null 2>&1 || true",
	}
}

// RunningContainers prints one JSON line per running container as payload.
func (c *ScannerCommands) RunningContainers() []string {
	format := docker.EscapeShellValue(`{"id":{{json .Image}},"ref":{{json .Config.Image}},"labels":{{json .Config.Labels}}}`)
	script := `ids=$(docker ps -q --no-trunc 2>/dev/null); rc=$?; echo "` + ScanMarker + ` containers $rc"; echo ` +
		PayloadSeparator + `; if [ -n "$ids" ]; then docker inspect --format ` + format + ` $ids 2>/dev/null | head -c ` +
		strconv.Itoa(OutputLimit+1) + `; fi`

	return []string{c.removeContainer(), c.shell(script)}
}

// DeleteSBOMs removes the SBOM files of the given image IDs.
func (c *ScannerCommands) DeleteSBOMs(imageIDs []string) ([]string, error) {
	if len(imageIDs) == 0 {
		return nil, errors.New("No SBOM to delete.")
	}

	paths := make([]string, 0, len(imageIDs))
	for _, imageID := range imageIDs {
		if len(imageID) != len("sha256:")+64 || !strings.HasPrefix(imageID, "sha256:") ||
			!e21ImageIDPattern.MatchString(imageID[len("sha256:"):]) {
			return nil, errors.New("Invalid image ID.")
		}
		paths = append(paths, docker.EscapeShellValue(c.sbomPath(imageID[len("sha256:"):])))
	}

	return []string{
		c.removeContainer(),
		c.shell("rm -f " + strings.Join(paths, " ") + "; echo \"" + ScanMarker + " sbom-delete $?\""),
	}, nil
}

// ScannerOutput is the marker and payload split of one batch output.
type ScannerOutput struct {
	ExitCodes map[string]int `json:"exit_codes"`
	Sizes     map[string]int `json:"sizes"`
	OOM       []string       `json:"oom"`
	TLS       []string       `json:"tls"`
	Payload   string         `json:"payload"`
}

// ParseScannerOutput splits batch output into marker lines and the payload.
func ParseScannerOutput(output *string) ScannerOutput {
	text := ""
	if output != nil {
		text = *output
	}
	rawLines := strings.Split(text, "\n")
	lines := make([]string, len(rawLines))
	for index, line := range rawLines {
		lines[index] = strings.TrimRight(line, "\r")
	}

	separator := -1
	for index, line := range lines {
		if line == PayloadSeparator {
			separator = index
			break
		}
	}
	markerLines := lines
	if separator >= 0 {
		markerLines = lines[:separator]
	}

	result := ScannerOutput{ExitCodes: map[string]int{}, Sizes: map[string]int{}, OOM: []string{}, TLS: []string{}}
	for _, line := range markerLines {
		if match := e21OOMMarkerLine.FindStringSubmatch(line); match != nil {
			result.OOM = e21AppendUnique(result.OOM, match[1])
			continue
		}
		if match := e21TLSMarkerLine.FindStringSubmatch(line); match != nil {
			result.TLS = e21AppendUnique(result.TLS, match[1])
			continue
		}
		match := e21MarkerLine.FindStringSubmatch(line)
		if match == nil {
			continue
		}
		code, _ := strconv.Atoi(match[2])
		result.ExitCodes[match[1]] = code
		if match[3] != "" {
			size, _ := strconv.Atoi(match[3])
			result.Sizes[match[1]] = size
		}
	}
	if separator >= 0 {
		result.Payload = strings.Join(lines[separator+1:], "\n")
	}

	return result
}

func e21AppendUnique(values []string, value string) []string {
	for _, existing := range values {
		if existing == value {
			return values
		}
	}

	return append(values, value)
}

func (c *ScannerCommands) containerName() string {
	return "coolify-scan-" + c.RunID
}

func (c *ScannerCommands) workDir() string {
	return ScanBaseDir + "/tmp-" + c.RunID
}

func (c *ScannerCommands) sbomPath(name string) string {
	return ScanSBOMDir + "/" + name + ".json"
}

func (c *ScannerCommands) sbomTmpPath(name string) string {
	return c.sbomPath(name) + ".tmp-" + c.RunID
}

func (c *ScannerCommands) removeContainer() string {
	return "docker rm -f " + c.containerName() + " >/dev/null 2>&1 || true"
}

func (c *ScannerCommands) oomCheck(step string) string {
	name := c.containerName()

	return "if [ \"$(docker inspect -f '{{.State.OOMKilled}}' " + name + " 2>/dev/null)\" = true ]; then echo '" +
		OOMMarker + " " + step + "'; fi; docker rm -f " + name + " >/dev/null 2>&1"
}

func (c *ScannerCommands) image(tool string) string {
	return c.resolved[tool]
}

func (c *ScannerCommands) step(step, command string) string {
	return "if " + command + "; then echo '" + ScanMarker + " " + step + " 0'; else echo \"" + ScanMarker + " " + step + " $?\"; fi"
}

func (c *ScannerCommands) dockerRun(tool string, timeout int, network bool, env [][2]string, mounts, args []string) string {
	merged := e21MergeEnv([][2]string{
		{"SYFT_CHECK_FOR_APP_UPDATE", "false"},
		{"SYFT_PARALLELISM", "1"},
		{"SYFT_FILE_METADATA_SELECTION", "none"},
		{"GRYPE_CHECK_FOR_APP_UPDATE", "false"},
		{"GOMEMLIMIT", strconv.Itoa(c.memoryMB()*e21MemoryGarbagePct/100) + "MiB"},
		{"TMPDIR", "/scratch"},
		{"XDG_CACHE_HOME", "/scratch/cache"},
	}, env)
	mounts = append([]string{"type=bind,src=" + c.workDir() + "/scratch,dst=/scratch"}, mounts...)
	if network {
		merged = e21SetEnv(merged, "SSL_CERT_DIR", caDirectory)
		mounts = append(mounts, "type=bind,src="+c.workDir()+"/ca,dst="+caDirectory+",readonly")
	}

	parts := []string{
		fmt.Sprintf("timeout -k %d %d docker run", e21WrapKillSeconds, timeout),
		"--name " + c.containerName(),
		"--cap-drop ALL --security-opt no-new-privileges --read-only --pids-limit 256",
		"--user " + scannerUser + " --cpus " + c.CPUs() + " --memory " + strconv.Itoa(c.memoryMB()) + "m --memory-swap " + strconv.Itoa(c.memoryMB()) + "m --log-driver none",
	}
	if !network {
		parts = append(parts, "--network none")
	}
	for _, pair := range merged {
		parts = append(parts, "-e "+docker.EscapeShellValue(pair[0]+"="+pair[1]))
	}
	for _, mount := range mounts {
		parts = append(parts, "--mount "+docker.EscapeShellValue(mount))
	}
	parts = append(parts, docker.EscapeShellValue(c.image(tool)))
	for _, arg := range args {
		parts = append(parts, docker.EscapeShellValue(arg))
	}

	return strings.Join(parts, " ")
}

func (c *ScannerCommands) capture(step, dockerRun, template string, auth map[string]any, hostFilter bool) []string {
	out := docker.EscapeShellValue(c.workDir() + "/out")
	errFile := docker.EscapeShellValue(c.workDir() + "/out.err")
	dedupe := `{ if (!match($0, /"id":"[^"]*"/)) { line[++n] = $0; next } k = substr($0, RSTART, RLENGTH); image = 0;` +
		` if (match($0, /"pkg":"[^"]*"/)) { p = substr($0, RSTART, RLENGTH);` +
		` if (p ~ /^"pkg":"(linux|kernel)[-"]/) { image = (p ~ /^"pkg":"(linux-(image|modules)-[^"]*|kernel(-core)?)"$/); p = "kernel" } k = k p }` +
		` if (match($0, /"ver":"[^"]*"/)) k = k substr($0, RSTART, RLENGTH);` +
		` if (match($0, /"fix":"[^"]*"/)) k = k substr($0, RSTART, RLENGTH);` +
		` if (match($0, /"fixv":\[[^]]*\]/)) k = k substr($0, RSTART, RLENGTH);` +
		` if (k in at) { if (image && !isImage[k]) { line[at[k]] = $0; isImage[k] = 1 } next }` +
		` at[k] = ++n; isImage[k] = image; line[n] = $0 }` +
		` END { for (i = 1; i <= n; i++) print line[i] }`
	run := dockerRun + " > " + out + " 2> " + errFile + "; rc=$?"
	if hostFilter {
		run = "( " + dockerRun + " 2>/dev/null; echo $? > " + out + ".rc ) | grep -v -F '\"fix\":\"wont-fix\"' | awk '" + dedupe +
			"' > " + out + "; frc=$?; rc=$(cat " + out + ".rc 2>/dev/null || echo 1); if [ \"$rc\" -eq 0 ]; then rc=$frc; fi"
	}
	tls := "if grep -q -e 'x509: ' -e 'tls: ' " + errFile + " 2>/dev/null; then echo '" + TLSMarker + " " + step + "'; fi"

	var commands []string
	if template == "" {
		commands = c.start([]string{"scratch"})
	} else {
		commands = c.start([]string{"scratch", "tpl"})
		content := e21SyftTemplate
		if template == "grype.tmpl" {
			content = e21GrypeTemplate
		}
		commands = append(commands, c.writeFile(content, c.workDir()+"/tpl/"+template))
	}
	if auth != nil {
		commands = append(commands, c.authSetup(auth)...)
	}

	commands = append(commands, c.ownWorkDir(auth != nil)...)
	script := "ulimit -f " + strconv.Itoa(OutputFileLimit) + "; " + run + "; " + c.oomCheck(step) + "; " + tls +
		"; size=$(wc -c < " + out + " 2>/dev/null | tr -cd 0-9); size=${size:-0}; if [ \"$size\" -ge " +
		strconv.Itoa(OutputFileLimit*512) + " ]; then rc=0; fi; echo \"" + ScanMarker + " " + step + " $rc $size\""
	commands = append(commands, c.shell(script))
	commands = append(commands, c.finish([]string{"echo " + PayloadSeparator, "head -c " + strconv.Itoa(OutputLimit+1) + " " + out + " 2>/dev/null || true"})...)

	return commands
}

func (c *ScannerCommands) writeSBOM(name, dockerRun string) string {
	tmp := docker.EscapeShellValue(c.sbomTmpPath(name))
	final := docker.EscapeShellValue(c.sbomPath(name))

	return c.shell("ulimit -f " + strconv.Itoa(SBOMFileLimit) + "; " + dockerRun + " > " + tmp +
		" 2>/dev/null; rc=$?; " + c.oomCheck("sbom") + "; if [ $rc -eq 0 ]; then chown " + scannerUser + " " + tmp +
		" && chmod 600 " + tmp + " && mv -f " + tmp + " " + final + "; rc=$?; fi; echo \"" + ScanMarker + " sbom $rc\"")
}

func (c *ScannerCommands) usageMarker(step, path string) string {
	return "echo \"" + ScanMarker + " " + step + " 0 $(du -sb " + path + " 2>/dev/null | cut -f1 | grep -E '^[0-9]+$' || echo 0)\""
}

func (c *ScannerCommands) shell(script string) string {
	return "sh -c " + docker.EscapeShellValue(script)
}

func (c *ScannerCommands) start(subdirectories []string) []string {
	parts := make([]string, 0, len(subdirectories))
	for _, directory := range subdirectories {
		parts = append(parts, docker.EscapeShellValue(c.workDir()+"/"+directory))
	}

	return []string{
		c.removeContainer(),
		"rm -rf " + docker.EscapeShellValue(c.workDir()) + " || true",
		"mkdir -p -m 0700 " + strings.Join(parts, " "),
	}
}

func (c *ScannerCommands) finish(before []string) []string {
	commands := []string{c.removeContainer()}
	commands = append(commands, before...)
	commands = append(commands, "rm -rf "+docker.EscapeShellValue(c.workDir())+" || true")

	return commands
}

func (c *ScannerCommands) ownWorkDir(hasAuth bool) []string {
	ca := docker.EscapeShellValue(c.workDir() + "/ca")
	copyPath := docker.EscapeShellValue(c.workDir() + "/ca/host.pem")
	bundles := strings.Join(e21HostCAPaths, " ")
	commands := []string{
		c.shell("mkdir -p -m 0700 " + ca + " && for f in " + bundles + "; do if [ -f \"$f\" ]; then cp \"$f\" " + copyPath + " || true; break; fi; done"),
		"chown -R " + scannerUser + " " + docker.EscapeShellValue(c.workDir()),
		"chmod 700 " + docker.EscapeShellValue(c.workDir()),
	}
	if hasAuth {
		commands = append(commands, "chmod 600 "+docker.EscapeShellValue(c.workDir()+"/auth/config.json"))
	}

	return commands
}

func (c *ScannerCommands) workDirSetup(auth map[string]any) []string {
	commands := []string{"mkdir -p -m 0700 " + docker.EscapeShellValue(c.workDir()+"/scratch")}
	if auth != nil {
		commands = append(commands, c.authSetup(auth)...)
	}

	return append(commands, c.ownWorkDir(auth != nil)...)
}

func (c *ScannerCommands) sbomDirectory() []string {
	dir := docker.EscapeShellValue(ScanSBOMDir)

	return []string{
		"mkdir -p -m 0700 " + dir,
		"chown " + scannerUser + " " + dir,
		"chmod 700 " + dir,
	}
}

func (c *ScannerCommands) databaseVolume() string {
	script := "mkdir -p /db/tmp && chown 65534:65534 /db && chown -h 65534:65534 /db/tmp && chmod 700 /db/tmp"
	run := strings.Join([]string{
		"timeout -k " + strconv.Itoa(e21WrapKillSeconds) + " " + strconv.Itoa(timeoutVolumeSetup) + " docker run",
		"--rm --name " + c.containerName(),
		"--network none --cap-drop ALL --cap-add CHOWN --cap-add DAC_OVERRIDE --cap-add FOWNER",
		"--security-opt no-new-privileges --read-only --pids-limit 64",
		"--user 0:0 --cpus 0.5 --memory 64m --memory-swap 64m --log-driver none",
		"--mount type=volume,src=" + DBVolume + ",dst=/db",
		docker.EscapeShellValue(c.image("init")),
		"sh -c " + docker.EscapeShellValue(script),
	}, " ")

	return c.shell(c.step("db-volume", "docker volume create "+DBVolume+" >/dev/null && "+run+" >/dev/null 2>&1"))
}

func (c *ScannerCommands) memoryMB() int {
	if c.Server.Settings == nil {
		return defaultMemoryMB
	}

	return int(c.Server.Settings.ImageScanMemoryMb)
}

func (c *ScannerCommands) databaseMount() string {
	return "type=volume,src=" + DBVolume + ",dst=/db,readonly"
}

func (c *ScannerCommands) sbomMount(name string) string {
	return "type=bind,src=" + c.sbomPath(name) + ",dst=/sbom/sbom.json,readonly"
}

func (c *ScannerCommands) writeFile(content, path string) string {
	return "echo " + docker.EscapeShellValue(base64.StdEncoding.EncodeToString([]byte(content))) +
		" | base64 -d | tee " + docker.EscapeShellValue(path) + " >/dev/null"
}

// e21AuthConfig accepts a Docker config with one registry in auths and nothing else.
func (c *ScannerCommands) authConfig(authConfigB64 *string, image ImageRef) (map[string]any, error) {
	if authConfigB64 == nil {
		return nil, nil
	}

	var config map[string]any
	if e21AuthBase64.MatchString(*authConfigB64) {
		decoded, err := base64.StdEncoding.DecodeString(*authConfigB64)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(*authConfigB64)
		}
		if err == nil {
			_ = json.Unmarshal(decoded, &config)
		}
	}
	if config == nil {
		return nil, errors.New("The registry credentials must be a Docker config for one registry.")
	}

	keys := make([]string, 0, len(config))
	for key := range config {
		keys = append(keys, key)
	}
	auths, ok := config["auths"].(map[string]any)
	if len(config) != 1 || keys[0] != "auths" || !ok || len(auths) != 1 {
		return nil, errors.New("The registry credentials must be a Docker config for one registry.")
	}

	var key string
	for registryKey := range auths {
		key = registryKey
	}
	if _, ok := auths[key].(map[string]any); !ok {
		return nil, errors.New("The registry credentials must be a Docker config for one registry.")
	}
	if !e21CredentialsMatchRegistry(key, image.Registry) {
		return nil, errors.New("The registry credentials are not for the registry of the image.")
	}

	return config, nil
}

func e21CredentialsMatchRegistry(key, registry string) bool {
	host := strings.TrimRight(regexp.MustCompile(`(?i)^https?://`).ReplaceAllString(key, ""), "/")

	if registry == "docker.io" {
		switch host {
		case "index.docker.io/v1", "index.docker.io", "docker.io", "registry-1.docker.io":

			return true
		default:

			return false
		}
	}

	return host == registry
}

func (c *ScannerCommands) authSetup(auth map[string]any) []string {
	content, _ := json.Marshal(auth)

	return []string{
		"mkdir -p -m 0700 " + docker.EscapeShellValue(c.workDir()+"/auth"),
		c.writeFile(string(content), c.workDir()+"/auth/config.json"),
	}
}

func (c *ScannerCommands) authEnv(auth map[string]any) [][2]string {
	if auth == nil {
		return nil
	}

	return [][2]string{{"DOCKER_CONFIG", "/auth"}}
}

func (c *ScannerCommands) authMounts(auth map[string]any) []string {
	if auth == nil {
		return nil
	}

	return []string{"type=bind,src=" + c.workDir() + "/auth,dst=/auth,readonly"}
}

func e21ValidPlatform(platform string) (string, error) {
	if !e21Platform.MatchString(platform) {
		return "", errors.New("Invalid platform.")
	}

	return platform, nil
}

func e21ValidSBOMName(name string) error {
	if !e21SBOMName.MatchString(name) {
		return errors.New("Invalid SBOM name.")
	}

	return nil
}

func e21ClampTimeout(seconds int32) int {
	return e21Min(3600, e21Max(300, int(seconds)))
}

func e21ClampFloat(value, minimum, maximum float64) float64 {
	return math.Min(maximum, math.Max(minimum, value))
}

func e21Min(a, b int) int {
	if a < b {
		return a
	}

	return b
}

func e21Max(a, b int) int {
	if a > b {
		return a
	}

	return b
}

func e21OptionsUpToInt(options []int, capacity int) []int {
	if capacity <= 0 {
		return options
	}
	fitting := []int{}
	for _, option := range options {
		if option <= capacity {
			fitting = append(fitting, option)
		}
	}
	if len(fitting) == 0 {
		return []int{options[0]}
	}

	return fitting
}

func e21OptionsUpToFloat(options []float64, capacity int) []float64 {
	if capacity <= 0 {
		return options
	}
	fitting := []float64{}
	for _, option := range options {
		if option <= float64(capacity) {
			fitting = append(fitting, option)
		}
	}
	if len(fitting) == 0 {
		return []float64{options[0]}
	}

	return fitting
}

func e21ServerMetadataInt(server *models.Server, key string) int {
	if server == nil || server.ServerMetadata == nil || server.ServerMetadata.V == nil {
		return 0
	}
	value, _ := e21FloatValue(server.ServerMetadata.V[key])

	return int(value)
}

// e21MergeEnv merges PHP-style: an existing key keeps its position, a new key
// is appended.
func e21MergeEnv(base, overrides [][2]string) [][2]string {
	result := append([][2]string{}, base...)
	for _, pair := range overrides {
		replaced := false
		for index := range result {
			if result[index][0] == pair[0] {
				result[index][1] = pair[1]
				replaced = true
				break
			}
		}
		if !replaced {
			result = append(result, pair)
		}
	}

	return result
}

func e21SetEnv(env [][2]string, key, value string) [][2]string {
	for index := range env {
		if env[index][0] == key {
			env[index][1] = value

			return env
		}
	}

	return append(env, [2]string{key, value})
}
