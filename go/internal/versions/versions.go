package versions

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Settings are the instance settings an update decision depends on.
type Settings struct {
	UpdateChannel         string
	PreviousUpdateChannel string
	HelperVersion         string
}

// Versioned is one released component of a channel.
type Versioned struct {
	Version string `json:"version"`
	Digest  string `json:"digest,omitempty"`
}

// Channel is one block of versions.json: the versions this instance gets when
// it follows that channel.
type Channel struct {
	Coolify      Versioned         `json:"coolify"`
	Helper       *Versioned        `json:"helper,omitempty"`
	Sentinel     *Versioned        `json:"sentinel,omitempty"`
	SentinelHost *Versioned        `json:"sentinel-host,omitempty"`
	Traefik      map[string]string `json:"traefik,omitempty"`
}

// Snapshot is the resolved version data for the channel this instance follows.
// It never lists a helper, Sentinel or Traefik version below the upstream pin.
// Its JSON shape is the versions array the API returns.
type Snapshot struct {
	Channel          string            `json:"-"`
	Coolify          Versioned         `json:"coolify"`
	Helper           *Versioned        `json:"helper,omitempty"`
	Sentinel         *Versioned        `json:"sentinel,omitempty"`
	SentinelHost     *Versioned        `json:"sentinel-host,omitempty"`
	Traefik          map[string]string `json:"traefik,omitempty"`
	UpgradeScriptURL string            `json:"upgrade_script_url,omitempty"`
}

// Config holds the values of the running instance that resolution needs.
type Config struct {
	CurrentVersion         string
	VersionsURL            string
	StableUpgradeScriptURL string
}

// Upstream is upstream.json: a minimum version per component and line.
type Upstream map[string]map[string]Versioned

var channelOrder = []string{"stable", "preview", "nightly"}

// CacheKey and CacheTTL are how long a resolved snapshot stays valid in the
// shared cache, as get_versions_data keeps it for an hour.
const (
	CacheKey = "coolify:versions"
	CacheTTL = time.Hour
)

// NewestChannel returns the channel of the newest Coolify version this instance
// takes: its update channel and every more stable one. After a switch to a more
// stable channel it also keeps the channel it left, below the release of the
// running version, so a nightly of 4.6.0 keeps taking nightlies until 4.6.0.
func NewestChannel(channels map[string]Channel, currentVersion string, settings Settings) string {
	follows := channelRank(settings.UpdateChannel)
	followsUntilRelease := -1
	if settings.PreviousUpdateChannel != "" && settings.PreviousUpdateChannel != "0" {
		followsUntilRelease = channelRank(settings.PreviousUpdateChannel)
	}

	release := ReleaseLine(currentVersion)
	newest := "stable"

	for rank, channel := range channelOrder {
		version := channels[channel].Coolify.Version
		if !Higher(version, channels[newest].Coolify.Version) {
			continue
		}
		if rank <= follows || (rank <= followsUntilRelease && Lower(version, release)) {
			newest = channel
		}
	}

	return newest
}

// ReleaseLine is the major.minor.patch prefix of a version, the part a release
// is named after.
func ReleaseLine(version string) string {
	matches := releasePattern.FindStringSubmatch(version)
	if matches == nil {
		return version
	}

	return matches[1]
}

var releasePattern = regexp.MustCompile(`^(\d+\.\d+\.\d+).*`)

func channelRank(channel string) int {
	for rank, name := range channelOrder {
		if name == channel {
			return rank
		}
	}

	return 0
}

// Resolve builds the snapshot for the channel this instance follows. An empty
// channel map means no versions.json is available yet, so only the running
// version and the upstream pins are known.
func (c Config) Resolve(channels map[string]Channel, settings Settings, upstream Upstream) Snapshot {
	snapshot := Snapshot{Coolify: Versioned{Version: c.CurrentVersion}}

	if len(channels) > 0 {
		channel := NewestChannel(channels, c.CurrentVersion, settings)
		selected := channels[channel]

		snapshot = Snapshot{
			Channel:          channel,
			Coolify:          selected.Coolify,
			Helper:           cloneVersioned(selected.Helper),
			Sentinel:         cloneVersioned(selected.Sentinel),
			SentinelHost:     cloneVersioned(selected.SentinelHost),
			Traefik:          cloneTraefik(selected.Traefik),
			UpgradeScriptURL: UpgradeScriptURL(c.VersionsURL, channel, c.StableUpgradeScriptURL),
		}

		if Higher(c.CurrentVersion, snapshot.Coolify.Version) {
			snapshot.Coolify.Version = c.CurrentVersion
		}
	}

	applyPins(&snapshot, upstream)

	return snapshot
}

// Load reads the local copy of versions.json and resolves it. A missing file is
// not an error: the snapshot then holds the running version and the pins.
func (c Config) Load(path string, settings Settings, upstream Upstream) (Snapshot, error) {
	channels, err := ReadChannels(path)
	if err != nil {
		return Snapshot{}, err
	}

	return c.Resolve(channels, settings, upstream), nil
}

// ReadChannels decodes a versions.json file. It returns nil without an error
// when the file does not exist.
func ReadChannels(path string) (map[string]Channel, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read versions file %s: %w", path, err)
	}

	return DecodeChannels(content)
}

// DecodeChannels decodes the versions.json document the CDN serves.
func DecodeChannels(content []byte) (map[string]Channel, error) {
	var channels map[string]Channel
	if err := json.Unmarshal(content, &channels); err != nil {
		return nil, fmt.Errorf("decode versions: %w", err)
	}

	return channels, nil
}

// ReadUpstream decodes upstream.json, the minimum versions each component line
// may be released at.
func ReadUpstream(path string) (Upstream, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read upstream file %s: %w", path, err)
	}

	var upstream Upstream
	if err := json.Unmarshal(content, &upstream); err != nil {
		return nil, fmt.Errorf("decode upstream %s: %w", path, err)
	}

	return upstream, nil
}

func applyPins(snapshot *Snapshot, upstream Upstream) {
	names := make([]string, 0, len(upstream))
	for name := range upstream {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		lines := upstream[name]
		if name == "traefik" {
			applyTraefikPins(snapshot, lines)
			continue
		}

		lineNames := make([]string, 0, len(lines))
		for line := range lines {
			lineNames = append(lineNames, line)
		}
		sort.Strings(lineNames)

		for _, line := range lineNames {
			pin := lines[line]
			target := pinTarget(snapshot, name)
			if target == nil {
				continue
			}
			if strings.HasPrefix(target.Version, strings.TrimPrefix(line, "v")+".") && AtLeast(target.Version, pin.Version) {
				continue
			}
			*target = pin
		}
	}
}

func applyTraefikPins(snapshot *Snapshot, lines map[string]Versioned) {
	lineNames := make([]string, 0, len(lines))
	for line := range lines {
		lineNames = append(lineNames, line)
	}
	sort.Strings(lineNames)

	for _, line := range lineNames {
		pin := lines[line]
		latest := snapshot.Traefik[line]
		if strings.HasPrefix(latest, strings.TrimPrefix(line, "v")+".") && AtLeast(latest, pin.Version) {
			continue
		}
		if snapshot.Traefik == nil {
			snapshot.Traefik = map[string]string{}
		}
		snapshot.Traefik[line] = pin.Version
	}
}

func pinTarget(snapshot *Snapshot, name string) *Versioned {
	switch name {
	case "helper":
		if snapshot.Helper == nil {
			snapshot.Helper = &Versioned{}
		}
		return snapshot.Helper
	case "sentinel":
		if snapshot.Sentinel == nil {
			snapshot.Sentinel = &Versioned{}
		}
		return snapshot.Sentinel
	case "sentinel-host":
		if snapshot.SentinelHost == nil {
			snapshot.SentinelHost = &Versioned{}
		}
		return snapshot.SentinelHost
	default:
		return nil
	}
}

// UpgradeScriptURL is the upgrade script of a channel on the CDN. The stable
// channel uses the configured script, every other channel its own path.
func UpgradeScriptURL(versionsURL, channel, stableURL string) string {
	if channel == "stable" {
		return stableURL
	}

	if index := strings.LastIndex(versionsURL, "/"); index >= 0 {
		return versionsURL[:index] + "/" + channel + "/upgrade.sh"
	}

	return channel + "/upgrade.sh"
}

// TraefikVersions returns the Traefik versions of a snapshot, or nil when the
// snapshot has none.
func TraefikVersions(snapshot Snapshot) map[string]string {
	if len(snapshot.Traefik) == 0 {
		return nil
	}

	return snapshot.Traefik
}

// HelperUpgrade returns the newer helper version the snapshot holds, and whether
// it is newer than the stored one.
func HelperUpgrade(snapshot Snapshot, storedVersion string) (string, bool) {
	if snapshot.Helper == nil {
		return "", false
	}

	version := snapshot.Helper.Version
	if version != "" && Higher(version, storedVersion) {
		return version, true
	}

	return "", false
}

func cloneVersioned(version *Versioned) *Versioned {
	if version == nil {
		return nil
	}

	clone := *version
	return &clone
}

func cloneTraefik(traefik map[string]string) map[string]string {
	if traefik == nil {
		return nil
	}

	clone := make(map[string]string, len(traefik))
	for line, version := range traefik {
		clone[line] = version
	}

	return clone
}
