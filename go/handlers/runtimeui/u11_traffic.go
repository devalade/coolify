package runtimeui

import (
	"context"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/web"

	"app/internal/sentinel"
	"app/models"
)

// u11TrafficLimit is the row limit of the paths and the breakdowns.
const u11TrafficLimit = 50

// u11TrafficDimensions are the breakdowns of the traffic page.
var u11TrafficDimensions = []string{
	"country", "city", "referer", "browser", "os", "device", "protocol",
	"cache", "status", "agent", "ip", "useragent",
}

var (
	u11NonKeyChars  = regexp.MustCompile(`[^a-zA-Z0-9-]+`)
	u11DashRuns     = regexp.MustCompile(`-+`)
	u11PreviewSufix = regexp.MustCompile(`\A(?:pr-)?(\d+)(?:-(.+))?\z`)
)

// U11Domains are the hosts that explain a Sentinel key: TrafficResource.
type U11Domains struct {
	// Primary is the first host of the resource.
	Primary *string
	// Compose maps a compose service to its first host.
	Compose map[string]string
	// ServiceApps maps a service application name to its first host.
	ServiceApps map[string]string
	// Previews maps a pull request number to the host of its preview.
	Previews map[int]string
}

// U11FirstHost is TrafficResource::firstHost(): the host of the first domain
// of a comma list.
func U11FirstHost(domains string) string {
	first := strings.TrimSpace(strings.Split(domains, ",")[0])
	if first == "" {
		return ""
	}
	parsed, err := url.Parse(first)
	if err != nil {
		return ""
	}

	return parsed.Hostname()
}

// u11SafeSegment is traefikSafeServiceNameSegment().
func u11SafeSegment(name string) string {
	normalized := strings.NewReplacer(".", "-", "_", "-").Replace(name)
	normalized = u11NonKeyChars.ReplaceAllString(normalized, "-")
	normalized = strings.Trim(u11DashRuns.ReplaceAllString(normalized, "-"), "-")
	if normalized == "" {
		return "service"
	}

	return normalized
}

func u11MatchesName(suffix, name string) bool {
	return name != "" && (suffix == name || suffix == u11SafeSegment(name))
}

func (d U11Domains) composeFor(suffix string) *string {
	for name, host := range d.Compose {
		if u11MatchesName(suffix, name) && host != "" {
			value := host

			return &value
		}
	}

	return nil
}

// ForKey is TrafficResource::domainForKey().
func (d U11Domains) ForKey(uuid, key string) *string {
	if !sentinel.KeyBelongsTo(key, uuid) || key == uuid {
		return d.Primary
	}
	suffix := strings.TrimPrefix(key, uuid+"-")

	for name, host := range d.ServiceApps {
		if u11MatchesName(suffix, name) && host != "" {
			value := host

			return &value
		}
	}
	if len(d.ServiceApps) > 0 {
		return d.Primary
	}
	if match := u11PreviewSufix.FindStringSubmatch(suffix); match != nil {
		number, _ := strconv.Atoi(match[1])
		if host, ok := d.Previews[number]; ok && host != "" && match[2] == "" {
			return &host
		}
	}
	if host := d.composeFor(suffix); host != nil {
		return host
	}

	return d.Primary
}

// U11TrafficState is the answer of GET /analytics/data.
type U11TrafficState struct {
	Enabled            bool                                      `json:"enabled"`
	Range              string                                    `json:"range"`
	IPMode             string                                    `json:"ipMode"`
	ServerUUID         string                                    `json:"serverUuid"`
	Overview           *sentinel.Overview                        `json:"overview"`
	LatencyApproximate bool                                      `json:"latencyApproximate"`
	UniquesApproximate bool                                      `json:"uniquesApproximate"`
	TopPaths           []sentinel.Path                           `json:"topPaths"`
	Breakdowns         map[string][]sentinel.AggregatedBreakdown `json:"breakdowns"`
	Attribution        *string                                   `json:"attribution"`
	Series             []sentinel.SeriesBucket                   `json:"series"`
	Error              string                                    `json:"error"`
}

// U11TrafficRange is SetRange(): an unknown range is 24h.
func U11TrafficRange(value string) string {
	switch value {
	case "7d", "30d":
		return value
	}

	return "24h"
}

// U11TrafficEnabled is the traffic analytics flag of the subject's server.
func U11TrafficEnabled(s *U11Subject) bool {
	return s.PrimaryServer != nil && s.PrimaryServer.IsTrafficAnalyticsEnabled()
}

// U11TrafficData answers GET /analytics/data: ResourceTrafficAnalytics::loadData().
func U11TrafficData(load U11Loader) func(*web.Request) *web.Response {
	return func(r *web.Request) *web.Response {
		subject, failure := load(r)
		if failure != nil {
			return failure
		}
		state := subject.trafficState(r.Context(), U11TrafficRange(r.URL.Query().Get("range")))

		return web.JSON(state)
	}
}

// TrafficState reads the traffic of the subject over one range.
func (s *U11Subject) TrafficState(ctx context.Context, rangeKey string) U11TrafficState {
	return s.trafficState(ctx, rangeKey)
}

func (s *U11Subject) trafficState(ctx context.Context, rangeKey string) U11TrafficState {
	state := U11TrafficState{
		Range:      rangeKey,
		IPMode:     string(models.TrafficIPModeFull),
		TopPaths:   []sentinel.Path{},
		Breakdowns: map[string][]sentinel.AggregatedBreakdown{},
		Series:     []sentinel.SeriesBucket{},
	}
	server := s.PrimaryServer
	if server == nil {
		return state
	}
	state.ServerUUID = server.UUID
	state.Enabled = server.IsTrafficAnalyticsEnabled()
	if !state.Enabled {
		return state
	}
	if server.Settings != nil && server.Settings.TrafficIPMode != "" {
		state.IPMode = string(server.Settings.TrafficIPMode)
	}

	dimensions := u11TrafficDimensions
	if state.IPMode == string(models.TrafficIPModeOff) {
		dimensions = []string{}
		for _, dimension := range u11TrafficDimensions {
			if dimension != "ip" && dimension != "city" {
				dimensions = append(dimensions, dimension)
			}
		}
	}

	client := s.trafficClient(ctx, server)
	from, to := sentinel.RangeWindowAt(time.Now(), rangeKey)
	aggregator := sentinel.NewTrafficAggregator(dimensions)
	err := aggregator.CollectResource(ctx, client, s.UUID, from, to, rangeKey, func(key string) *string {
		return s.Domains.ForKey(s.UUID, key)
	}, u11TrafficLimit)
	if err != nil {
		state.Error = "Traffic analytics are not available right now."

		return state
	}
	if !aggregator.HasOverview() {
		return state
	}

	merged := aggregator.Overview()
	state.Overview = &merged.Overview
	state.LatencyApproximate = merged.LatencyApproximate
	state.UniquesApproximate = merged.UniquesApproximate
	state.TopPaths = aggregator.TopPaths(u11TrafficLimit)
	state.Breakdowns = aggregator.Breakdowns(u11TrafficLimit)
	state.Attribution = aggregator.Attribution()
	state.Series = aggregator.Series()

	return state
}

// trafficClient builds the Sentinel traffic client of the server. A server that
// cannot be reached gets an unreachable target, so the page shows an empty view
// instead of failing.
func (s *U11Subject) trafficClient(ctx context.Context, server *models.Server) *sentinel.TrafficClient {
	target := sentinel.Target{ID: server.ID, UUID: server.UUID, Unreachable: !server.IsFunctional()}
	if server.Settings != nil && server.Settings.SentinelToken != nil {
		target.Token = server.Settings.SentinelToken.Value
	}
	if !server.IsFunctional() {
		return &sentinel.TrafficClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}
	remote, err := U11RemoteFor(ctx, server)
	if err != nil {
		target.Unreachable = true

		return &sentinel.TrafficClient{Target: target, Cache: sentinel.DefaultStore, Now: time.Now}
	}

	return sentinel.NewTrafficClient(target, remote)
}
