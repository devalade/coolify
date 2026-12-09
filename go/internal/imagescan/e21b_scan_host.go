package imagescan

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.laravel.com/db"
	"go.laravel.com/model"

	"app/models"
)

const (
	e21bHostTimeoutDefault = e21bTimeoutDefault
	e21bMaxParsedFindings  = 20000
)

// ScanHostPackages scans the OS packages of a server with the image scanner
// tools and saves the result on its ServerHostScan row. It runs under the
// image scan lock of the server. It returns false when another scan holds the
// lock: the caller tries again later.
func ScanHostPackages(ctx context.Context, deps Deps, server *models.Server) (bool, error) {
	if !CanRunScanOn(server) {
		return true, nil
	}

	release, acquired, err := e21bAcquireServerLock(ctx, deps, server, 0)
	if err != nil {
		return false, fmt.Errorf("acquire the scan lock of server %d: %w", server.ID, err)
	}
	if !acquired {
		return false, nil
	}

	scanner, err := NewScannerCommands(server, RunIDLower(deps))
	if err != nil {
		return false, err
	}
	defer func() {
		_, _ = deps.remote().Run(context.WithoutCancel(ctx), server, scanner.Cleanup(), e21bHostTimeoutDefault)
		release(ctx)
	}()

	databaseBuiltAt, err := e21bDatabaseBuiltAt(ctx, deps, scanner)
	if err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}

	packages, err := e21bRunStep(ctx, deps, server, scanner.HostPackagesSize(), "packages-size", e21bHostTimeoutDefault)
	if err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}
	if packages.Code != 0 || packages.Size == nil {
		return true, e21bHostFailure(ctx, deps, server, &ScanFailed{Code: models.ImageScanErrorUnknown, Detail: e21bStringPointer(fmt.Sprintf("step packages-size exited with code %d", packages.Code))})
	}
	if err := CheckDiskSpace(ctx, deps, scanner, int64(*packages.Size)*1024); err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}

	sbom, err := e21bRunStep(ctx, deps, server, scanner.SBOMFromHost(), "sbom", SBOMStepTimeout(server))
	if err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}
	copyCode, ok := sbom.ExitCodes["copy"]
	if !ok {
		copyCode = 2
	}
	if copyCode != 0 {
		code := models.ImageScanErrorUnknown
		if copyCode == 1 {
			code = models.ImageScanErrorNoPackageDatabase
		}

		return true, e21bHostFailure(ctx, deps, server, &ScanFailed{Code: code, Detail: e21bStringPointer(fmt.Sprintf("step copy exited with code %d", copyCode))})
	}
	if err := AssertSucceeded(sbom, "sbom"); err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}

	grypeCommands, err := scanner.Grype(HostSBOM)
	if err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}
	grype, err := e21bRunStep(ctx, deps, server, grypeCommands, "grype", GrypeStepTimeout(server))
	if err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}
	if err := AssertSucceeded(grype, "grype"); err != nil {
		return true, e21bHostFailure(ctx, deps, server, err)
	}

	runningKernel, err := deps.remote().Run(ctx, server, []string{"uname -r"}, e21bHostTimeoutDefault)
	if err != nil {
		runningKernel = ""
	}
	if err := e21bCompleteHostScan(ctx, deps, server, grype, databaseBuiltAt, strings.TrimSpace(runningKernel)); err != nil {
		return true, err
	}

	return true, nil
}

// e21bHostFailure records a failed host scan and keeps the findings of the last
// completed one.
func e21bHostFailure(ctx context.Context, deps Deps, server *models.Server, err error) error {
	var failure *ScanFailed
	if errors.As(err, &failure) {
		failure.Log(deps.logger(), server, "the host packages")

		return RecordHostScanFailure(ctx, server, failure.Code, failure.ErrorContext(nil))
	}
	deps.logger().Warn("the host scan failed", "server", server.ID, "error", err)

	return RecordHostScanFailure(ctx, server, models.ImageScanErrorUnknown, map[string]any{"detail": err.Error()})
}

// RecordHostScanFailure keeps the findings of the last completed scan.
func RecordHostScanFailure(ctx context.Context, server *models.Server, code models.ImageScanErrorCode, context map[string]any) error {
	row, err := e21bFindHostScan(ctx, server.ID)
	if err != nil {
		return err
	}
	if row == nil {
		row = &models.ServerHostScan{ServerID: server.ID}
	}
	row.ErrorCode = &code
	row.ErrorContext = e21bAnyMapJSON(context)
	if row.ID == 0 {
		if err := model.Create(ctx, row); err != nil {
			return fmt.Errorf("create the host scan of server %d: %w", server.ID, err)
		}

		return nil
	}
	if err := model.Save(ctx, row); err != nil {
		return fmt.Errorf("save the host scan of server %d: %w", server.ID, err)
	}

	return nil
}

func e21bFindHostScan(ctx context.Context, serverID int64) (*models.ServerHostScan, error) {
	row, err := model.Query[models.ServerHostScan]().WhereEq("server_id", serverID).First(ctx)
	if err != nil {
		if e21bIsNotFound(err) {
			return nil, nil
		}

		return nil, fmt.Errorf("load the host scan of server %d: %w", serverID, err)
	}

	return &row, nil
}

// e21bCompleteHostScan stores the relevant findings, problems with an exploit
// signal first, then the ones an update fixes. Findings in installed kernels
// that the server does not run are no risk now.
func e21bCompleteHostScan(ctx context.Context, deps Deps, server *models.Server, grype ScanStepResult, databaseBuiltAt time.Time, runningKernel string) error {
	payload, cut := ReadPayload(grype)
	report := ParseGrype(payload, e21bMaxParsedFindings)
	rules := RelevanceRules{Ignores: NewIgnoreMatcher(nil, deps.now())}
	relevant := make([]Finding, 0, len(report.Findings))
	for _, finding := range report.Findings {
		if IsRelevant(finding, rules) {
			relevant = append(relevant, finding)
		}
	}
	sort.SliceStable(relevant, func(i, j int) bool {
		return e21bKernelRank(relevant[i], runningKernel) < e21bKernelRank(relevant[j], runningKernel)
	})

	summary := map[string]any{
		"critical": 0, "high": 0, "medium": 0, "low": 0, "unknown": 0,
		"fixable": 0, "exploited": 0, "likely": 0, "other_kernels": 0,
		"total": len(report.Findings),
	}
	if runningKernel != "" {
		summary["running_kernel"] = runningKernel
	} else {
		summary["running_kernel"] = nil
	}
	for _, finding := range relevant {
		if IsOtherKernelPackage(finding.Package, finding.Version, runningKernel) {
			summary["other_kernels"] = e21bAnyInt64(summary["other_kernels"]) + 1

			continue
		}
		severity := strings.ToLower(finding.Severity)
		if _, ok := summary[severity]; ok {
			summary[severity] = e21bAnyInt64(summary[severity]) + 1
		}
		if finding.FixedIn != nil {
			summary["fixable"] = e21bAnyInt64(summary["fixable"]) + 1
		}
		switch signal := ExploitSignal(finding); {
		case signal != nil && *signal == Exploited:
			summary["exploited"] = e21bAnyInt64(summary["exploited"]) + 1
		case signal != nil && *signal == Likely:
			summary["likely"] = e21bAnyInt64(summary["likely"]) + 1
		}
	}

	stored := relevant
	if len(stored) > models.MaxStoredFindings {
		stored = stored[:models.MaxStoredFindings]
	}
	rows := make([]map[string]any, 0, len(stored))
	for _, finding := range stored {
		rows = append(rows, finding.ToArray())
	}

	row, err := e21bFindHostScan(ctx, server.ID)
	if err != nil {
		return err
	}
	if row == nil {
		row = &models.ServerHostScan{ServerID: server.ID}
	}
	row.ErrorCode = nil
	row.ErrorContext = nil
	row.Eol = e21bEOLJSON(report.EOL)
	row.Summary = e21bJSONMap(summary)
	row.Findings = e21bJSONFindings(stored)
	row.FindingsTruncated = cut || report.Truncated || len(relevant) > models.MaxStoredFindings
	row.GrypeDBBuiltAt = e21bTimePointer(databaseBuiltAt)
	row.ScannedAt = e21bTimePointer(deps.now())
	if row.ID == 0 {
		if err := model.Create(ctx, row); err != nil {
			return fmt.Errorf("create the host scan of server %d: %w", server.ID, err)
		}

		return nil
	}
	if err := model.Save(ctx, row); err != nil {
		return fmt.Errorf("save the host scan of server %d: %w", server.ID, err)
	}

	return nil
}

func e21bKernelRank(finding Finding, runningKernel string) string {
	otherKernel := "0"
	if IsOtherKernelPackage(finding.Package, finding.Version, runningKernel) {
		otherKernel = "1"
	}
	signal := "2"
	switch value := ExploitSignal(finding); {
	case value != nil && *value == Exploited:
		signal = "0"
	case value != nil && *value == Likely:
		signal = "1"
	}
	fixed := "1"
	if finding.FixedIn != nil {
		fixed = "0"
	}

	return otherKernel + signal + fixed + fmt.Sprintf("%020.10f", -e21bRiskOf(finding))
}

var (
	e21bDebianKernelPattern = regexp.MustCompile(`^linux-.*?-(\d+\.\d+(?:\.\d+)?-\d+)(?:-|$)`)
	e21bKernelStart         = regexp.MustCompile(`^(\d+\.\d+(?:\.\d+)?-\d+)`)
	e21bSUSEKernel          = regexp.MustCompile(`^(.+)-[a-z][a-z0-9_]*$`)
	e21bKernel6             = regexp.MustCompile(`^kernel6\.[0-9]{1,2}$`)
)

// IsOtherKernelPackage reports whether a package belongs to an installed
// kernel that the server does not run (uname -r).
func IsOtherKernelPackage(pkg, version, runningRelease string) bool {
	if strings.TrimSpace(runningRelease) == "" {
		return false
	}
	if match := e21bDebianKernelPattern.FindStringSubmatch(pkg); match != nil {
		running := e21bKernelStart.FindStringSubmatch(runningRelease)

		return running != nil && match[1] != running[1]
	}
	if !e21bIsRPMKernelPackage(pkg) {
		return false
	}
	version = e21bWithoutEpoch(version)
	if match := e21bSUSEKernel.FindStringSubmatch(runningRelease); match != nil {
		return regexp.MustCompile(`\.\d+$`).ReplaceAllString(version, "") != match[1]
	}

	return version != regexp.MustCompile(`\.[^.]*$`).ReplaceAllString(runningRelease, "")
}

func e21bIsRPMKernelPackage(pkg string) bool {
	switch pkg {
	case "kernel", "kernel-core", "kernel-modules", "kernel-modules-core", "kernel-modules-extra",
		"kernel-uek", "kernel-uek-core", "kernel-uek-modules", "kernel-default", "kernel-default-base",
		"kernel-azure", "kernel-kvmsmall":
		return true
	}

	return e21bKernel6.MatchString(pkg)
}

func e21bWithoutEpoch(version string) string {
	return regexp.MustCompile(`^\d+:`).ReplaceAllString(version, "")
}

func e21bEOLJSON(eol *EOL) *db.JSON[map[string]any] {
	if eol == nil {
		return nil
	}

	return e21bJSONMap(map[string]any{"name": eol.Name, "version": eol.Version})
}
