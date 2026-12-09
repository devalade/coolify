package imagescan_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.laravel.com/db"

	"app/internal/imagescan"
	"app/models"
)

type e21dOwnerSpec struct {
	Kind                   string                  `json:"kind"`
	DatabaseType           string                  `json:"database_type"`
	Attributes             e21dMap                 `json:"attributes"`
	Settings               e21dMap                 `json:"settings"`
	Environment            map[string]string       `json:"environment"`
	ComposeOverrides       map[string]e21dOverride `json:"compose_overrides"`
	RawComposeDeployment   bool                    `json:"raw_compose_deployment"`
	ComposeParsingVersion  int                     `json:"compose_parsing_version"`
	LatestDeploymentCommit *string                 `json:"latest_deployment_commit"`
	ForcedRebuildSurvived  []string                `json:"forced_rebuild_survived_ids"`
	TransferredAway        bool                    `json:"transferred_away"`
}

type e21dOverride struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type e21dScanSpec struct {
	ID              int64            `json:"id"`
	UUID            string           `json:"uuid"`
	ImageRef        string           `json:"image_ref"`
	Status          string           `json:"status"`
	BuildsImage     bool             `json:"builds_image"`
	BaseImageRef    *string          `json:"base_image_ref"`
	Findings        []map[string]any `json:"findings"`
	Summary         e21dMap          `json:"summary"`
	Candidates      any              `json:"candidates"`
	GrypeDBBuiltAt  *string          `json:"grype_db_built_at"`
	ScannedAt       *string          `json:"scanned_at"`
	RepoDigest      *string          `json:"repo_digest"`
	ImageID         string           `json:"image_id"`
	DeploymentQueue e21dMap          `json:"deployment_queue"`
	TransferredAway bool             `json:"transferred_away"`
}

type e21dRulesSpec struct {
	CountMedium bool `json:"count_medium"`
}

// UnmarshalJSON reads PHP's empty array as an empty object.
func (r *e21dRulesSpec) UnmarshalJSON(data []byte) error {
	if strings.TrimSpace(string(data)) == "[]" || strings.TrimSpace(string(data)) == "null" {
		return nil
	}
	type plain e21dRulesSpec
	var value plain
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*r = e21dRulesSpec(value)

	return nil
}

// e21dMap reads a PHP array that may encode as [] when empty.
type e21dMap map[string]any

func (m *e21dMap) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "[]" || trimmed == "null" {
		*m = e21dMap{}

		return nil
	}
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*m = value

	return nil
}

type e21dFixture struct {
	Status        []e21dStatusCase   `json:"status"`
	Sentences     []e21dSentenceCase `json:"sentences"`
	Stored        []e21dStoredCase   `json:"stored"`
	Cards         []e21dCardCase     `json:"cards"`
	ResourceScans []e21dResourceCase `json:"resource_scans"`
	Team          []e21dTeamCase     `json:"team"`
	Exports       []e21dExportCase   `json:"exports"`
}

type e21dStatusCase struct {
	Name  string         `json:"name"`
	Owner e21dOwnerSpec  `json:"owner"`
	Scan  e21dScanSpec   `json:"scan"`
	Rules e21dRulesSpec  `json:"rules"`
	Want  map[string]any `json:"want"`
}

type e21dSentenceCase struct {
	Name    string         `json:"name"`
	Method  string         `json:"method"`
	Owner   *e21dOwnerSpec `json:"owner"`
	Scan    *e21dScanSpec  `json:"scan"`
	Rules   e21dRulesSpec  `json:"rules"`
	Extra   e21dMap        `json:"extra"`
	Code    string         `json:"code"`
	Context e21dMap        `json:"context"`
	Count   int            `json:"count"`
	Total   int            `json:"total"`
	DB      string         `json:"db"`
	From    string         `json:"from"`
	To      string         `json:"to"`
	Ref     string         `json:"ref"`
	Digest  string         `json:"digest"`
	Want    any            `json:"want"`
}

type e21dStoredCase struct {
	Name    string           `json:"name"`
	Owner   e21dOwnerSpec    `json:"owner"`
	Scans   []e21dStoredScan `json:"scans"`
	Members []e21dStoredScan `json:"members"`
	Want    map[string]any   `json:"want"`
}

type e21dStoredScan struct {
	Owner e21dOwnerSpec `json:"owner"`
	Scan  e21dScanSpec  `json:"scan"`
}

type e21dCardCase struct {
	Name   string         `json:"name"`
	Method string         `json:"method"`
	Owner  *e21dOwnerSpec `json:"owner"`
	Scan   *e21dScanSpec  `json:"scan"`
	Scores []float64      `json:"scores"`
	Want   any            `json:"want"`
}

type e21dResourceCase struct {
	Name      string           `json:"name"`
	Method    string           `json:"method"`
	Input     any              `json:"input"`
	Owner     *e21dOwnerSpec   `json:"owner"`
	Scan      *e21dScanSpec    `json:"scan"`
	Findings  []map[string]any `json:"findings"`
	EOL       e21dMap          `json:"eol"`
	Truncated bool             `json:"truncated"`
	Want      any              `json:"want"`
}

type e21dTeamCase struct {
	Name    string         `json:"name"`
	Method  string         `json:"method"`
	Owner   *e21dOwnerSpec `json:"owner"`
	Scan    *e21dScanSpec  `json:"scan"`
	Images  map[string]int `json:"images"`
	Input   any            `json:"input"`
	Finding e21dMap        `json:"finding"`
	Want    any            `json:"want"`
}

type e21dExportCase struct {
	Method    string           `json:"method"`
	Input     any              `json:"input"`
	Rows      []map[string]any `json:"rows"`
	Title     string           `json:"title"`
	WithImage bool             `json:"with_image"`
	Ignored   bool             `json:"ignored"`
	Resource  e21dMap          `json:"resource"`
	Flavor    string           `json:"flavor"`
	Want      any              `json:"want"`
}

func e21dLoad(t *testing.T) e21dFixture {
	t.Helper()
	path := filepath.Join("testdata", "e21d", "fixture.json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	var fixture e21dFixture
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}

	return fixture
}

func e21dTime(t *testing.T, value *string) *time.Time {
	t.Helper()
	if value == nil || *value == "" {
		return nil
	}
	parsed, err := time.Parse(time.RFC3339, *value)
	if err != nil {
		t.Fatalf("parse time %q: %v", *value, err)
	}

	return &parsed
}

func e21dAttr(spec e21dOwnerSpec, key string) any {
	if spec.Attributes == nil {
		return nil
	}

	return spec.Attributes[key]
}

func e21dAttrString(spec e21dOwnerSpec, key string) string {
	if value, ok := e21dAttr(spec, key).(string); ok {
		return value
	}

	return ""
}

func e21dAttrPtr(spec e21dOwnerSpec, key string) *string {
	if value, ok := e21dAttr(spec, key).(string); ok {
		return &value
	}

	return nil
}

func e21dAttrIntPtr(spec e21dOwnerSpec, key string) *int64 {
	value, ok := e21dAttr(spec, key).(float64)
	if !ok {
		return nil
	}
	number := int64(value)

	return &number
}

func e21dMorphType(spec e21dOwnerSpec) string {
	switch spec.Kind {
	case "application":
		return `App\Models\Application`
	case "service":
		return `App\Models\Service`
	case "service_application":
		return `App\Models\ServiceApplication`
	case "service_database":
		return `App\Models\ServiceDatabase`
	default:
		class := map[string]string{
			"postgresql": "StandalonePostgresql",
			"redis":      "StandaloneRedis",
			"mysql":      "StandaloneMysql",
			"mariadb":    "StandaloneMariadb",
			"mongodb":    "StandaloneMongodb",
			"keydb":      "StandaloneKeydb",
			"dragonfly":  "StandaloneDragonfly",
			"clickhouse": "StandaloneClickhouse",
			"sqlite":     "StandaloneSqlite",
		}[spec.DatabaseType]
		if class == "" {
			class = "StandalonePostgresql"
		}

		return `App\Models\` + class
	}
}

func e21dOwner(t *testing.T, spec e21dOwnerSpec) imagescan.E21dOwner {
	t.Helper()
	compose := ""
	if value := e21dAttrString(spec, "docker_compose"); value != "" {
		compose = value
	} else {
		compose = e21dAttrString(spec, "docker_compose_raw")
	}
	overrides := map[string]imagescan.E21dComposeOverride{}
	for name, override := range spec.ComposeOverrides {
		overrides[name] = imagescan.E21dComposeOverride{From: override.From, To: override.To}
	}
	rawCompose := spec.RawComposeDeployment
	if enabled, ok := spec.Settings["is_raw_compose_deployment_enabled"].(bool); ok {
		rawCompose = enabled
	}
	var id any
	if value, ok := e21dAttr(spec, "id").(float64); ok {
		id = int64(value)
	}

	return imagescan.E21dOwner{
		Kind:                     spec.Kind,
		DatabaseType:             spec.DatabaseType,
		Name:                     e21dAttrString(spec, "name"),
		HumanName:                e21dAttrString(spec, "human_name"),
		MorphType:                e21dMorphType(spec),
		ID:                       id,
		UUID:                     e21dAttrString(spec, "uuid"),
		Image:                    e21dAttrString(spec, "image"),
		BuildPack:                e21dAttrString(spec, "build_pack"),
		ExcludedFromStatus:       e21dBoolAttr(spec, "exclude_from_status"),
		ServiceID:                e21dAttrIntPtr(spec, "service_id"),
		Environment:              spec.Environment,
		ComposeYAML:              compose,
		ComposeOverrides:         overrides,
		RawComposeDeployment:     rawCompose,
		ComposeParsingVersion:    spec.ComposeParsingVersion,
		CustomBuildCommand:       e21dAttrPtr(spec, "docker_compose_custom_build_command"),
		CustomStartCommand:       e21dAttrPtr(spec, "docker_compose_custom_start_command"),
		DockerRegistryImageName:  e21dAttrPtr(spec, "docker_registry_image_name"),
		DockerRegistryImageTag:   e21dAttrPtr(spec, "docker_registry_image_tag"),
		Dockerfile:               e21dAttrPtr(spec, "dockerfile"),
		LatestDeploymentCommit:   spec.LatestDeploymentCommit,
		TransferredAway:          spec.TransferredAway,
		ForcedRebuildSurvivedIDs: e21dIDSet(spec.ForcedRebuildSurvived),
	}
}

func e21dBoolAttr(spec e21dOwnerSpec, key string) bool {
	value, ok := e21dAttr(spec, key).(bool)

	return ok && value
}

func e21dIDSet(values []string) map[string]bool {
	set := map[string]bool{}
	for _, value := range values {
		set[strings.ToLower(value)] = true
	}

	return set
}

func e21dScan(t *testing.T, spec e21dScanSpec) *models.ImageScan {
	t.Helper()
	status := models.ImageScanCompleted
	switch spec.Status {
	case "running":
		status = models.ImageScanRunning
	case "queued":
		status = models.ImageScanQueued
	case "failed":
		status = models.ImageScanFailed
	}
	imageID := spec.ImageID
	if imageID == "" {
		imageID = "sha256:" + strings.Repeat("a", 64)
	}
	scan := &models.ImageScan{
		ID:             spec.ID,
		UUID:           spec.UUID,
		ImageRef:       spec.ImageRef,
		Status:         status,
		BuildsImage:    spec.BuildsImage,
		BaseImageRef:   spec.BaseImageRef,
		ScannedAt:      e21dTime(t, spec.ScannedAt),
		RepoDigest:     spec.RepoDigest,
		ImageID:        imageID,
		Findings:       &db.JSON[[]map[string]any]{V: spec.Findings},
		Summary:        &db.JSON[map[string]any]{V: spec.Summary},
		GrypeDBBuiltAt: e21dTime(t, spec.GrypeDBBuiltAt),
		Server:         &models.Server{Name: "golden", UUID: "srv-1"},
	}
	if scan.Summary.V == nil {
		scan.Summary.V = map[string]any{}
	}
	if spec.Candidates != nil {
		scan.Candidates = &db.JSON[any]{V: spec.Candidates}
	}
	if spec.DeploymentQueue != nil {
		queue := &models.ApplicationDeploymentQueue{
			ID:            spec.ID,
			PullRequestID: int32(e21dNumber(spec.DeploymentQueue["pull_request_id"])),
			Commit:        e21dStringValueTest(spec.DeploymentQueue["commit"]),
		}
		scan.DeploymentQueue = queue
		queueID := spec.ID
		scan.DeploymentQueueID = &queueID
	}
	if spec.TransferredAway {
		scan.Server.ServerMetadata = &db.JSON[map[string]any]{V: map[string]any{"transfer": map[string]any{"status": "transferred"}}}
	}

	return scan
}

func e21dNumber(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	case string:
		parsed, _ := strconv.Atoi(typed)

		return parsed
	default:
		return 0
	}
}

func e21dStringValueTest(value any) string {
	text, _ := value.(string)

	return text
}

func e21dRules(spec e21dRulesSpec, now time.Time) imagescan.RelevanceRules {
	return imagescan.RelevanceRules{
		Ignores:     imagescan.NewIgnoreMatcher(nil, now),
		CountMedium: spec.CountMedium,
	}
}

// TestE21dReplaysThePHPSecurityStatusGate replays the statuses, sentences,
// cards, and exports that PHP recorded in testdata/e21d/fixture.json.
func TestE21dReplaysThePHPSecurityStatusGate(t *testing.T) {
	fixture := e21dLoad(t)
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

	t.Run("statuses", func(t *testing.T) {
		for _, testCase := range fixture.Status {
			testCase := testCase
			t.Run(testCase.Name, func(t *testing.T) {
				owner := e21dOwner(t, testCase.Owner)
				scan := e21dScan(t, testCase.Scan)
				got := imagescan.E21dSecurityStatusForScan(scan, owner, e21dRules(testCase.Rules, now), now)
				e21AssertJSON(t, testCase.Name, testCase.Want, got.ToArray())
			})
		}
	})

	t.Run("sentences", func(t *testing.T) {
		for _, testCase := range fixture.Sentences {
			testCase := testCase
			t.Run(testCase.Name+"/"+testCase.Method, func(t *testing.T) {
				var got any
				if testCase.Owner != nil && testCase.Scan != nil {
					owner := e21dOwner(t, *testCase.Owner)
					scan := e21dScan(t, *testCase.Scan)
					security := imagescan.E21dSecurityStatusForScan(scan, owner, e21dRules(testCase.Rules, now), now)
					switch testCase.Method {
					case "headline":
						got = imagescan.E21dHeadline(security, now)
					case "lines":
						got = imagescan.E21dLines(security)
					case "imageSentence":
						got = imagescan.E21dImageSentence(security, scan.ImageRef, scan, owner, now)
					case "versionCheckRunning":
						got = imagescan.E21dVersionCheckRunning(scan.ImageRef, scan, owner)
					case "noFixAction":
						got = imagescan.E21dNoFixAction(security)
					case "attackNote":
						got = imagescan.E21dAttackNote(security)
					case "noFixAdvice":
						noun := "this app"
						if value, ok := testCase.Extra["noun"].(string); ok {
							noun = value
						}
						got = imagescan.E21dNoFixAdvice(security, noun)
					case "provenance":
						counts := map[string]any{"fixed_in": testCase.Extra["fixed_in"]}
						got = imagescan.E21dProvenance(scan, security.Primary(), security, counts, now)
					case "whyMore":
						got = imagescan.E21dWhyMore(security.MoreFixed)
					case "knownIssues":
						known := security.ExploitedCount
						if value, ok := testCase.Extra["known"].(float64); ok {
							known = int(value)
						}
						got = imagescan.E21dKnownIssues(known)
					case "badge":
						got = imagescan.E21dBadge(security.Status)
					default:
						t.Fatalf("unknown sentence method %s", testCase.Method)
					}
				} else {
					switch testCase.Method {
					case "checkReason":
						got = imagescan.E21dCheckReason(testCase.Code, testCase.Context, now)
					case "imagesNeedingUpdate":
						got = imagescan.E21dImagesNeedingUpdate(testCase.Count, testCase.Total)
					case "databaseUpdateConfirmation":
						got = imagescan.E21dDatabaseUpdateConfirmation(testCase.DB, testCase.From, testCase.To)
					case "registryName":
						got = imagescan.E21dRegistryName(testCase.Ref)
					case "shortDigest":
						got = imagescan.E21dShortDigest(&testCase.Digest)
					default:
						t.Fatalf("unknown standalone sentence method %s", testCase.Method)
					}
				}
				e21AssertJSON(t, testCase.Name+"/"+testCase.Method, testCase.Want, got)
			})
		}
	})

	t.Run("stored statuses", func(t *testing.T) {
		for _, testCase := range fixture.Stored {
			testCase := testCase
			t.Run(testCase.Name, func(t *testing.T) {
				resource := e21dOwner(t, testCase.Owner)
				entries := testCase.Scans
				if len(testCase.Members) > 0 {
					entries = testCase.Members
				}
				scans := make([]*models.ImageScan, 0, len(entries))
				parts := []imagescan.ResourceSecurity{}
				groups := []imagescan.E21dImageGroup{}
				for _, entry := range entries {
					owner := e21dOwner(t, entry.Owner)
					scan := e21dScan(t, entry.Scan)
					imagescan.E21dStoreSecurityStatus(scan, owner, e21dRules(e21dRulesSpec{}, now), now)
					stored, ok := imagescan.E21dSecurityStatusFromStored(scan)
					if !ok {
						t.Fatalf("scan %s stored no security status", scan.UUID)
					}
					scans = append(scans, scan)
					parts = append(parts, stored)
					if resource.IsService() {
						groups = append(groups, imagescan.E21dImageGroup{Parts: []imagescan.ResourceSecurity{stored}})
					}
				}
				if !resource.IsService() {
					groups = []imagescan.E21dImageGroup{{
						Parts:     parts,
						Unchecked: imagescan.E21dUncheckedComposeImages(resource, scans, nil),
					}}
				}
				got := imagescan.E21dCombineGroups(groups, resource.IsService(), now)
				e21AssertJSON(t, testCase.Name, testCase.Want, got.ToArray())
			})
		}
	})

	t.Run("cards", func(t *testing.T) {
		for _, testCase := range fixture.Cards {
			testCase := testCase
			t.Run(testCase.Name, func(t *testing.T) {
				if testCase.Method == "cvssSeverity" {
					got := make([]string, 0, len(testCase.Scores))
					for _, score := range testCase.Scores {
						got = append(got, imagescan.E21dCvssSeverity(score))
					}
					e21AssertJSON(t, testCase.Name, testCase.Want, got)

					return
				}
				owner := e21dOwner(t, *testCase.Owner)
				scan := e21dScan(t, *testCase.Scan)
				security := imagescan.E21dSecurityStatusForScan(scan, owner, e21dRules(e21dRulesSpec{}, now), now)
				options := imagescan.E21dCardOptions{
					ImageStatuses: map[string]imagescan.ResourceSecurity{},
					IsQueued:      func(*models.ImageScan) bool { return false },
					CanUpdate:     func(imagescan.E21dOwner) bool { return true },
					CanDeploy:     func(imagescan.E21dOwner) bool { return true },
					RunningDeployment: func(imagescan.E21dOwner) *imagescan.E21dDeploymentView {
						return &imagescan.E21dDeploymentView{Commit: "abc1234"}
					},
					ServerRegistriesURL: func(string) *string { return nil },
					CanUpdateServer:     func(string) bool { return true },
				}
				got := imagescan.E21dCard(owner, security, []imagescan.E21dOwner{owner}, []imagescan.E21dCardScan{{Scan: scan, Owner: owner}}, options, now)
				e21AssertJSON(t, testCase.Name, testCase.Want, got)
			})
		}
	})

	t.Run("resource scans", func(t *testing.T) {
		for _, testCase := range fixture.ResourceScans {
			testCase := testCase
			t.Run(testCase.Name, func(t *testing.T) {
				var got any
				switch testCase.Method {
				case "advisoryUrl":
					text, _ := testCase.Input.(string)
					got = imagescan.E21dAdvisoryURL(text)
				case "exploitLikelihood":
					var score *float64
					if value, ok := testCase.Input.(float64); ok {
						score = &value
					}
					got = imagescan.E21dExploitLikelihood(score)
				case "imageName":
					text, _ := testCase.Input.(string)
					got = imagescan.E21dImageName(text)
				case "summaryFor":
					findings := make([]imagescan.Finding, 0, len(testCase.Findings))
					for _, row := range testCase.Findings {
						findings = append(findings, imagescan.FindingFromArray(row))
					}
					var eol *imagescan.E21dEOL
					if testCase.EOL != nil {
						eol = &imagescan.E21dEOL{Name: e21dStringValueTest(testCase.EOL["name"]), Version: e21dStringValueTest(testCase.EOL["version"])}
					}
					got = imagescan.E21dSummaryFor(findings, nil, eol, testCase.Truncated)
				case "composeServiceNames":
					got = imagescan.E21dComposeServiceNames(e21dOwner(t, *testCase.Owner))
				case "uncheckedComposeRefs":
					owner := e21dOwner(t, *testCase.Owner)
					scan := e21dScan(t, *testCase.Scan)
					got = imagescan.E21dUncheckedComposeRefs(owner, []*models.ImageScan{scan}, nil)
				case "value":
					owner := e21dOwner(t, *testCase.Owner)
					switch testCase.Name {
					case "configured image":
						got = imagescan.E21dConfiguredImage(owner)
					case "runs other image":
						scan := e21dScan(t, *testCase.Scan)
						got = imagescan.E21dRunsOtherImage(scan, owner)
					default:
						got = imagescan.E21dCurrentImageRef(owner)
					}
				default:
					t.Fatalf("unknown resource scans method %s", testCase.Method)
				}
				e21AssertJSON(t, testCase.Name, testCase.Want, got)
			})
		}
	})

	t.Run("team", func(t *testing.T) {
		for _, testCase := range fixture.Team {
			testCase := testCase
			t.Run(testCase.Name+"/"+testCase.Method, func(t *testing.T) {
				var got any
				switch testCase.Method {
				case "searchTerm":
					text, _ := testCase.Input.(string)
					got = imagescan.E21dSearchTerm(text)
				case "severityOf":
					got = imagescan.E21dSeverityOf(imagescan.FindingFromArray(testCase.Finding))
				default:
					owner := e21dOwner(t, *testCase.Owner)
					scan := e21dScan(t, *testCase.Scan)
					security := imagescan.E21dSecurityStatusForScan(scan, owner, e21dRules(e21dRulesSpec{}, now), now)
					got = map[string]any{
						"label":      imagescan.E21dStatusLabel(security.Status),
						"imagesLine": imagescan.E21dImagesLine(security, imagescan.E21dImageCounts{Update: testCase.Images["update"], Total: testCase.Images["total"]}),
						"action":     imagescan.E21dTeamAction(security, now),
					}
				}
				e21AssertJSON(t, testCase.Name+"/"+testCase.Method, testCase.Want, got)
			})
		}
	})

	t.Run("exports", func(t *testing.T) {
		for _, testCase := range fixture.Exports {
			testCase := testCase
			t.Run(testCase.Method, func(t *testing.T) {
				var got any
				cells := imagescan.E21dExportCells{}
				switch testCase.Method {
				case "markdownCell":
					got = cells.Markdown(testCase.Input.(string))
				case "csvCell":
					got = cells.CSV(testCase.Input)
				case "markdownLink":
					values := testCase.Input.([]any)
					text, _ := values[0].(string)
					var url *string
					if raw, ok := values[1].(string); ok {
						url = &raw
					}
					got = cells.MarkdownLink(text, url)
				case "csvDocument":
					values := testCase.Input.([]any)
					header := e21dStringsFromAny(values[0])
					rows := [][]any{}
					for _, row := range values[1].([]any) {
						rows = append(rows, e21dCellsFromAny(row.([]any)))
					}
					got = cells.CSVDocument(header, rows)
				case "markdownTable":
					values := testCase.Input.([]any)
					title, _ := values[0].(string)
					header := e21dStringsFromAny(values[1])
					rows := [][]string{}
					for _, row := range values[2].([]any) {
						rows = append(rows, e21dStringsFromAny(row))
					}
					got = cells.MarkdownTable(title, header, rows)
				case "findingsMarkdown", "findingsIds", "findingsCsv", "findingsJson":
					rows := e21dExportRows(testCase.Rows)
					switch testCase.Method {
					case "findingsMarkdown":
						got = imagescan.FindingsExportMarkdown(testCase.Title, rows, testCase.WithImage, testCase.Ignored)
					case "findingsIds":
						got = imagescan.FindingsExportIDs(rows)
					case "findingsCsv":
						got = imagescan.FindingsExportCSV(rows, imagescan.E21dStateLabels)
					default:
						output, err := imagescan.FindingsExportJSON(testCase.Resource, rows, imagescan.E21dStateLabels, now)
						if err != nil {
							t.Fatalf("findings json: %v", err)
						}
						e21AssertJSON(t, "findings json", e21dParseJSON(t, testCase.Want.(string)), e21dParseJSON(t, output))

						return
					}
				case "fleetEntries", "fleetMarkdown", "fleetCsv", "fleetJson":
					entries := e21dFleetRows(t, testCase.Flavor, now)
					exported := imagescan.FleetExportEntries(entries, testCase.Flavor == "search", imagescan.E21dStateLabels, now)
					switch testCase.Method {
					case "fleetEntries":
						got = exported
					case "fleetMarkdown":
						got = imagescan.FleetExportMarkdown("Fleet", exported, testCase.Flavor == "search")
					case "fleetCsv":
						got = imagescan.FleetExportCSV(exported, testCase.Flavor == "search")
					default:
						output, err := imagescan.FleetExportJSON(map[string]any{"title": "Fleet"}, exported, now)
						if err != nil {
							t.Fatalf("fleet json: %v", err)
						}
						e21AssertJSON(t, "fleet json", e21dParseJSON(t, testCase.Want.(string)), e21dParseJSON(t, output))

						return
					}
				default:
					t.Fatalf("unknown export method %s", testCase.Method)
				}
				e21AssertJSON(t, testCase.Method, testCase.Want, got)
			})
		}
	})
}

func e21dStringsFromAny(value any) []string {
	items, _ := value.([]any)
	result := make([]string, 0, len(items))
	for _, item := range items {
		result = append(result, e21dStringValueTest(item))
	}

	return result
}

func e21dCellsFromAny(value []any) []any {
	cells := make([]any, 0, len(value))
	for _, item := range value {
		if number, ok := item.(float64); ok {
			cells = append(cells, int(number))

			continue
		}
		cells = append(cells, item)
	}

	return cells
}

func e21dExportRows(rows []map[string]any) []imagescan.E21dExportRow {
	result := make([]imagescan.E21dExportRow, 0, len(rows))
	for _, row := range rows {
		finding, _ := row["finding"].(map[string]any)
		var ignore *imagescan.E21dIgnoreView
		if raw, ok := row["ignore"].(map[string]any); ok {
			ignore = &imagescan.E21dIgnoreView{Reason: e21dStringValueTest(raw["reason"])}
		}
		state, _ := row["state"].(string)
		image, _ := row["image"].(string)
		result = append(result, imagescan.E21dExportRow{
			Finding: imagescan.FindingFromArray(finding),
			State:   state,
			Ignore:  ignore,
			Image:   image,
		})
	}

	return result
}

func e21dFleetRows(t *testing.T, flavor string, now time.Time) []imagescan.E21dFleetEntry {
	t.Helper()
	if flavor == "search" {
		return []imagescan.E21dFleetEntry{{
			ResourceName: "Shop",
			ResourceType: "application",
			Security:     imagescan.ResourceSecurity{Status: imagescan.SecurityStatusUpdateAvailable, CheckedAt: e21dMustTime(t, "2026-12-08T11:00:00+00:00"), Facts: imagescan.ResourceFacts{Counts: imagescan.E21dEmptyCounts()}},
			Match: &imagescan.E21dFleetMatch{
				ID: "CVE-2025-0010", Severity: "critical", Package: "express", Version: "4.18.0",
				State: "fixed", FixedIn: e21dStringPtr("4.19.2"), More: 2,
			},
		}}
	}

	owner := e21dOwner(t, e21dOwnerSpec{
		Kind:       "application",
		Attributes: map[string]any{"id": float64(3), "uuid": "app-3", "name": "Shop", "build_pack": "dockerimage", "docker_registry_image_name": "ghcr.io/acme/shop", "docker_registry_image_tag": "1.2.0"},
	})
	scan := e21dScan(t, e21dScanSpec{
		ID: 22, UUID: "scan-22", ImageRef: "ghcr.io/acme/shop:1.2.0",
		Findings: []map[string]any{
			{"id": "CVE-2025-0010", "severity": "critical", "package": "express", "version": "4.18.0", "type": "npm", "fixedIn": "4.19.2", "fixState": "fixed", "epss": 0.02, "cvssScore": 9.1},
		},
		Candidates: map[string]any{"status": "ok", "checked_at": "2026-12-08T11:00:00+00:00", "entries": []any{
			map[string]any{"kind": "line", "ref": "ghcr.io/acme/shop:1.2.3", "better": true, "fixed_ids": []any{"CVE-2025-0010"}, "scanned_at": "2026-12-08T11:00:00+00:00"},
		}},
		ScannedAt: e21dStringPtr("2026-12-08T11:00:00+00:00"),
	})
	security := imagescan.E21dSecurityStatusForScan(scan, owner, e21dRules(e21dRulesSpec{}, now), now)

	return []imagescan.E21dFleetEntry{{
		ResourceName: "Shop",
		ResourceType: "application",
		Project:      e21dStringPtr("Commerce"),
		Environment:  e21dStringPtr("production"),
		Server:       e21dStringPtr("golden"),
		Security:     security,
		Link:         e21dStringPtr("https://example.test/project/app"),
		Images:       imagescan.E21dImageCounts{Update: 1, Total: 2},
	}}
}

func e21dMustTime(t *testing.T, value string) *time.Time {
	t.Helper()
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		t.Fatalf("parse %s: %v", value, err)
	}

	return &parsed
}

func e21dStringPtr(value string) *string {
	return &value
}

func e21dParseJSON(t *testing.T, value string) any {
	t.Helper()
	var decoded any
	if err := json.Unmarshal([]byte(value), &decoded); err != nil {
		t.Fatalf("decode json: %v", err)
	}

	return decoded
}
