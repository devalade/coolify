package u01

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.laravel.com/config"
	"go.laravel.com/inertia"
	"go.laravel.com/web"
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
	canAdd, err := user.IsAdminOfTeam(r.Context(), teamID)
	if err != nil {
		return web.Fail(err)
	}

	return inertia.RenderPage(u01DeployCanvasPage{U01DeployCanvasProps{
		TeamID:           teamID,
		CanAddProjects:   canAdd,
		ServiceTemplates: u01ServiceTemplates(cfg),
		ResourceLogos:    map[string]string{},
		ServiceLogos:     map[string][2]string{},
	}})
}

// u01ServiceTemplates reads the one-click service templates: the keys the
// services API accepts, with their names.
func u01ServiceTemplates(cfg *config.Config) [][2]string {
	paths := []string{
		filepath.Join(cfg.App.BasePath, "templates", "service-templates-latest.json"),
		filepath.Join(cfg.App.BasePath, "..", "templates", "service-templates-latest.json"),
	}
	for _, path := range paths {
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var templates map[string]struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(body, &templates); err != nil {
			continue
		}
		result := make([][2]string, 0, len(templates))
		for key, template := range templates {
			name := template.Name
			if strings.TrimSpace(name) == "" {
				name = key
			}
			result = append(result, [2]string{key, name})
		}
		sort.SliceStable(result, func(i, j int) bool {
			return strings.ToLower(result[i][1]) < strings.ToLower(result[j][1])
		})

		return result
	}

	return [][2]string{}
}
