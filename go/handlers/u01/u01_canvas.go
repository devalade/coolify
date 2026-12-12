package u01

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"go.laravel.com/auth"
	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/web"

	"app/handlers/services"
	"app/policies"
)

// U01DashboardCanvasProps are the props of the dashboard canvas shell.
type U01DashboardCanvasProps struct {
	TeamID int64 `json:"teamId"`
}

func (u01DashboardCanvasPage) Component() string { return "DashboardCanvas" }

type u01DashboardCanvasPage struct{ U01DashboardCanvasProps }

// U01DashboardCanvas answers GET /dashboard/canvas. The page is a shell: the
// React canvas renders it from GET /canvas/api/dashboard/canvas.
func U01DashboardCanvas(r *web.Request) *web.Response {
	_, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.Abort(403)
	}

	return inertia.RenderPage(u01DashboardCanvasPage{U01DashboardCanvasProps{TeamID: teamID}})
}

// U01DeployCanvasProps are the props of the deploy canvas shell.
type U01DeployCanvasProps struct {
	TeamID           int64                `json:"teamId"`
	CanAddProjects   bool                 `json:"canAddProjects"`
	ServiceTemplates [][2]string          `json:"serviceTemplates"`
	ResourceLogos    map[string]string    `json:"resourceLogos"`
	ServiceLogos     map[string][2]string `json:"serviceLogos"`
}

func (u01DeployCanvasPage) Component() string { return "DeployCanvas" }

type u01DeployCanvasPage struct{ U01DeployCanvasProps }

// U01DeployCanvas answers GET /canvas, the full-screen deploy canvas. The page
// is a shell: the canvas engine reads the canvas API with the browser session.
func U01DeployCanvas(r *web.Request) *web.Response {
	user, response := u01CurrentUser(r)
	if response != nil {
		return response
	}
	teamID, ok := u01TeamID(r)
	if !ok {
		return web.Abort(403)
	}
	cfg := config.From(r)
	// Only shows the "New project / environment" rows; the API checks again.
	canAdd, err := auth.Allows(r.Context(), user, policies.CreateProject(teamID))
	if err != nil {
		return web.Fail(err)
	}
	templates, err := services.U08ServiceTemplates(r.Context())
	if err != nil {
		return web.Fail(err)
	}

	return inertia.RenderPage(u01DeployCanvasPage{U01DeployCanvasProps{
		TeamID:           teamID,
		CanAddProjects:   canAdd,
		ServiceTemplates: u01ServiceTemplates(templates),
		ResourceLogos:    u01ResourceLogos(cfg),
		ServiceLogos:     u01ServiceLogos(templates),
	}})
}

// u01ServiceTemplates lists the keys the services API accepts with the names
// of the New resource page, sorted by name.
func u01ServiceTemplates(templates []services.U08ServiceTemplate) [][2]string {
	result := make([][2]string, 0, len(templates))
	for _, template := range templates {
		result = append(result, [2]string{template.Key, template.Name})
	}

	return result
}

// u01ServiceLogos is serviceLogos() of the PHP page: the logo URL and the CDN
// fallback of each template that has a logo of its own.
func u01ServiceLogos(templates []services.U08ServiceTemplate) map[string][2]string {
	logos := map[string][2]string{}
	for _, template := range templates {
		logo := template.Logo
		if logo == "" || filepath.Base(logo) == "default.webp" {
			continue
		}
		if rest, ok := strings.CutPrefix(logo, "svg/"); ok {
			logo = "svgs/" + rest
		}
		logo = strings.TrimLeft(logo, "/")
		logos[template.Key] = [2]string{"/" + logo, "https://raw.githubusercontent.com/coollabsio/coolify/refs/heads/main/public/" + logo}
	}

	return logos
}

// u01ResourceLogos is resourceLogos() of the PHP page: the versioned URL of
// each svg in public/svgs/resources, by name.
func u01ResourceLogos(cfg *config.Config) map[string]string {
	logos := map[string]string{}
	for _, root := range []string{cfg.App.BasePath, filepath.Join(cfg.App.BasePath, "..")} {
		matches, err := filepath.Glob(filepath.Join(root, "public", "svgs", "resources", "*.svg"))
		if err != nil || len(matches) == 0 {
			continue
		}
		for _, path := range matches {
			name := strings.TrimSuffix(filepath.Base(path), ".svg")
			url := "/svgs/resources/" + name + ".svg"
			if info, err := os.Stat(path); err == nil {
				url += "?v=" + strconv.FormatInt(info.ModTime().Unix(), 10)
			}
			logos[name] = url
		}

		return logos
	}

	return logos
}
