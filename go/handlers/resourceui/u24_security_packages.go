package resourceui

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/handlers/imagescanui"
	"app/internal/imagescan"
	"app/models"
)

type u24Package struct {
	Key      string   `json:"key"`
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Type     string   `json:"type"`
	Licenses []string `json:"licenses"`
	PURL     string   `json:"purl"`
	Image    string   `json:"image"`
}

type u24Download struct {
	Image     string `json:"image"`
	CycloneDX string `json:"cyclonedx"`
	SPDX      string `json:"spdx"`
}

// u24PackagesView is the packages list of the images the resource runs, from
// the stored package lists, with the SBOM downloads.
type u24PackagesView struct {
	Items        []u24Package  `json:"items"`
	Total        int           `json:"total"`
	Shown        int           `json:"shown"`
	Page         int           `json:"page"`
	PerPage      int           `json:"perPage"`
	LastPage     int           `json:"lastPage"`
	TypeOptions  []string      `json:"typeOptions"`
	ImageOptions []string      `json:"imageOptions"`
	ShowsImage   bool          `json:"showsImage"`
	Truncated    bool          `json:"truncated"`
	Downloads    []u24Download `json:"downloads"`
}

// u24SbomScans are the current scans that have a package list.
func (c *u24Context) sbomScans() []*models.ImageScan {
	result := []*models.ImageScan{}
	for index := range c.scans {
		if c.scans[index].ImageSbomID != nil {
			result = append(result, &c.scans[index])
		}
	}

	return result
}

func u24BuildPackages(ctx context.Context, c *u24Context, query u24Query, sbomBase string) (*u24PackagesView, error) {
	scans := c.sbomScans()
	ids := make([]any, 0, len(scans))
	for _, scan := range scans {
		ids = append(ids, *scan.ImageSbomID)
	}
	sboms := map[int64]models.ImageSbom{}
	if len(ids) > 0 {
		rows, err := model.Query[models.ImageSbom]().WhereIn("id", ids).Get(ctx)
		if err != nil {
			return nil, fmt.Errorf("load the package lists of %s: %w", c.page.Resource.UUID, err)
		}
		for _, row := range rows {
			sboms[row.ID] = row
		}
	}

	packages := []u24Package{}
	truncated := false
	images := []string{}
	types := []string{}
	for _, scan := range scans {
		if !u24Contains(images, scan.ImageRef) {
			images = append(images, scan.ImageRef)
		}
		sbom, ok := sboms[*scan.ImageSbomID]
		if !ok {
			continue
		}
		truncated = truncated || sbom.PackagesTruncated
		for index, row := range sbom.Packages.V {
			item := u24Package{
				Key: fmt.Sprintf("%s-%d", scan.UUID, index), Name: u24Text(row["name"]), Version: u24Text(row["version"]),
				Type: u24Text(row["type"]), PURL: u24Text(row["purl"]), Image: scan.ImageRef, Licenses: []string{},
			}
			if licenses, ok := row["licenses"].([]any); ok {
				for _, license := range licenses {
					item.Licenses = append(item.Licenses, u24Text(license))
				}
			}
			if item.Type != "" && !u24Contains(types, item.Type) {
				types = append(types, item.Type)
			}
			packages = append(packages, item)
		}
	}
	sort.Strings(types)

	selectedImages := []string{}
	for _, image := range query.PackageImages {
		if u24Contains(images, image) {
			selectedImages = append(selectedImages, image)
		}
	}
	search := strings.ToLower(strings.TrimSpace(query.PackagesSearch))
	filtered := []u24Package{}
	for _, item := range packages {
		if len(query.PackageTypes) > 0 && !u24Contains(query.PackageTypes, item.Type) {
			continue
		}
		if len(selectedImages) > 0 && !u24Contains(selectedImages, item.Image) {
			continue
		}
		if search != "" && !strings.Contains(strings.ToLower(item.Name+" "+item.Version+" "+item.PURL), search) {
			continue
		}
		filtered = append(filtered, item)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		if filtered[i].Name != filtered[j].Name {
			return filtered[i].Name < filtered[j].Name
		}

		return filtered[i].Version < filtered[j].Version
	})

	lastPage := (len(filtered) + query.PackagesPerPage - 1) / query.PackagesPerPage
	if lastPage < 1 {
		lastPage = 1
	}
	page := query.PackagesPage
	if page < 1 {
		page = 1
	}
	if page > lastPage {
		page = lastPage
	}
	from := (page - 1) * query.PackagesPerPage
	to := from + query.PackagesPerPage
	if to > len(filtered) {
		to = len(filtered)
	}

	view := &u24PackagesView{
		Items: filtered[from:to], Total: len(packages), Shown: len(filtered), Page: page, PerPage: query.PackagesPerPage,
		LastPage: lastPage, TypeOptions: types, ImageOptions: []string{}, ShowsImage: len(images) > 1,
		Truncated: truncated, Downloads: []u24Download{},
	}
	if len(images) > 1 {
		view.ImageOptions = images
	}
	for _, scan := range scans {
		view.Downloads = append(view.Downloads, u24Download{
			Image:     scan.ImageRef,
			CycloneDX: sbomBase + "/" + scan.UUID + "/cyclonedx",
			SPDX:      sbomBase + "/" + scan.UUID + "/spdx",
		})
	}

	return view, nil
}

func u24Text(value any) string {
	text, _ := value.(string)

	return text
}

// u24NewUUID is a random version 4 uuid for an SBOM document.
func u24NewUUID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", fmt.Errorf("generate a uuid: %w", err)
	}
	bytes[6] = (bytes[6] & 0x0f) | 0x40
	bytes[8] = (bytes[8] & 0x3f) | 0x80

	return fmt.Sprintf("%x-%x-%x-%x-%x", bytes[0:4], bytes[4:6], bytes[6:8], bytes[8:10], bytes[10:16]), nil
}

// U24SecuritySBOM answers GET .../vulnerabilities/sbom/{scan_uuid}/{format}: the
// SBOM of a current scan of the resource, made from the stored package list.
func U24SecuritySBOM(r *web.Request) *web.Response {
	format := r.PathValue("format")
	if format != "cyclonedx" && format != "spdx" {
		return web.Abort(http.StatusNotFound)
	}
	page, failure := u12LoadScoped(r, true)
	if failure != nil {
		return failure
	}
	if failure := u12Authorize(r, page, page.Resource.canView); failure != nil {
		return failure
	}
	loaded, err := u24Load(r.Context(), page)
	if err != nil {
		return web.Fail(err)
	}
	var scan *models.ImageScan
	for _, candidate := range loaded.sbomScans() {
		if candidate.UUID == r.PathValue("scan_uuid") {
			scan = candidate
		}
	}
	if scan == nil {
		return web.Abort(http.StatusNotFound)
	}
	sbom, err := model.Find[models.ImageSbom](r.Context(), *scan.ImageSbomID)
	if err != nil || sbom.ServerID != scan.ServerID {
		return web.Abort(http.StatusNotFound)
	}
	serial, err := u24NewUUID()
	if err != nil {
		return web.Fail(err)
	}
	now := time.Now().UTC()
	var document map[string]any
	extension := "spdx.json"
	if format == "cyclonedx" {
		document = imagescan.CycloneDX(scan, &sbom, now, serial)
		extension = "cdx.json"
	} else {
		document = imagescan.SPDX(scan, &sbom, now, "https://coolify.io/spdx/"+serial)
	}
	name := imagescanui.SlugOf(page.Resource.Name + "-" + scan.ImageRef)
	if name == "" {
		name = "image"
	}

	return web.JSON(document).
		WithHeader("Content-Disposition", `attachment; filename="`+name+`-sbom.`+extension+`"`)
}
