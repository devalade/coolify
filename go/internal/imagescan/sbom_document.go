package imagescan

import (
	"regexp"
	"strings"
	"time"

	"app/models"
)

// SBOM formats that Coolify exports.
var SBOMFormats = []string{"cyclonedx", "spdx"}

var e21LicenseExpression = regexp.MustCompile(`^[A-Za-z0-9.+-]{1,64}$`)

// CycloneDX is the CycloneDX 1.6 JSON of the stored package list.
func CycloneDX(scan *models.ImageScan, sbom *models.ImageSbom, now time.Time, serial string) map[string]any {
	image := scan.ImageRef
	components := make([]any, 0)
	for _, pkg := range sbomPackages(sbom) {
		component := map[string]any{
			"type":    "library",
			"bom-ref": "package-" + pkg.ID,
			"name":    pkg.Name,
		}
		if pkg.Version != "" {
			component["version"] = pkg.Version
		}
		if pkg.PURL != "" {
			component["purl"] = pkg.PURL
		}
		if len(pkg.Licenses) > 0 {
			licenses := make([]any, 0, len(pkg.Licenses))
			for _, license := range pkg.Licenses {
				licenses = append(licenses, map[string]any{"license": map[string]any{"name": license}})
			}
			component["licenses"] = licenses
		}
		components = append(components, component)
	}

	return map[string]any{
		"bomFormat":    "CycloneDX",
		"specVersion":  "1.6",
		"serialNumber": "urn:uuid:" + serial,
		"version":      1,
		"metadata": map[string]any{
			"timestamp": now.UTC().Format("2006-01-02T15:04:05Z"),
			"tools": map[string]any{
				"components": []any{map[string]any{"type": "application", "name": "Coolify"}},
			},
			"component": map[string]any{
				"type":    "container",
				"bom-ref": "image",
				"name":    image,
			},
		},
		"components": components,
	}
}

// SPDX is the SPDX 2.3 JSON of the stored package list.
func SPDX(scan *models.ImageScan, sbom *models.ImageSbom, now time.Time, namespace string) map[string]any {
	image := scan.ImageRef
	packages := make([]any, 0)
	relationships := make([]any, 0)
	for index, pkg := range sbomPackages(sbom) {
		spdxID := "SPDXRef-Package-" + e21Itoa(index+1)
		entry := map[string]any{
			"name":             pkg.Name,
			"SPDXID":           spdxID,
			"downloadLocation": "NOASSERTION",
			"filesAnalyzed":    false,
			"licenseConcluded": "NOASSERTION",
			"licenseDeclared":  e21LicenseExpressionFor(pkg.Licenses),
			"copyrightText":    "NOASSERTION",
		}
		if pkg.Version != "" {
			entry["versionInfo"] = pkg.Version
		}
		if pkg.PURL != "" {
			entry["externalRefs"] = []any{map[string]any{
				"referenceCategory": "PACKAGE-MANAGER",
				"referenceType":     "purl",
				"referenceLocator":  pkg.PURL,
			}}
		}
		packages = append(packages, entry)
		relationships = append(relationships, map[string]any{
			"spdxElementId":      "SPDXRef-DOCUMENT",
			"relationshipType":   "DESCRIBES",
			"relatedSpdxElement": spdxID,
		})
	}

	return map[string]any{
		"spdxVersion":       "SPDX-2.3",
		"dataLicense":       "CC0-1.0",
		"SPDXID":            "SPDXRef-DOCUMENT",
		"name":              image,
		"documentNamespace": "https://coolify.io/spdx/" + namespace,
		"creationInfo": map[string]any{
			"created":  now.UTC().Format("2006-01-02T15:04:05Z"),
			"creators": []any{"Tool: Coolify"},
		},
		"packages":      packages,
		"relationships": relationships,
	}
}

func sbomPackages(sbom *models.ImageSbom) []Package {
	if sbom == nil || sbom.Packages.V == nil {
		return nil
	}
	packages := make([]Package, 0, len(sbom.Packages.V))
	for _, row := range sbom.Packages.V {
		packages = append(packages, PackageFromArray(row))
	}

	return packages
}

// e21LicenseExpressionFor is an SPDX expression only when every license is a
// plain identifier, else NOASSERTION.
func e21LicenseExpressionFor(licenses []string) string {
	if len(licenses) == 0 {
		return "NOASSERTION"
	}
	for _, license := range licenses {
		if !e21LicenseExpression.MatchString(license) {
			return "NOASSERTION"
		}
	}

	unique := []string{}
	seen := map[string]bool{}
	for _, license := range licenses {
		if !seen[license] {
			seen[license] = true
			unique = append(unique, license)
		}
	}

	return strings.Join(unique, " AND ")
}
