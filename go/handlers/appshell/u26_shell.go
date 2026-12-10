package appshell

import (
	"fmt"
	"net/http"

	"go.laravel.com/web"

	"app/handlers/starui"
	"app/models"
)

// u26Extend adds the parts of the shell that task U-26 owns: the Admin entry of
// the root user and the star button of a resource page.
func u26Extend(r *web.Request, user *models.User, shell *U00Shell, teamID int64, hasTeam bool) error {
	shell.AdminLink = user.ID == 0 && (shell.Cloud || shell.Dev)

	if !hasTeam || r.Method != http.MethodGet {
		return nil
	}
	kind, uuid, ok := starui.U26TargetOfPath(r.URL.Path)
	if !ok {
		return nil
	}
	target, err := starui.U26Find(r.Context(), user, teamID, kind, uuid)
	if err != nil {
		return fmt.Errorf("find the star target of %s: %w", r.URL.Path, err)
	}
	if target == nil {
		return nil
	}
	starred, err := starui.U26IsStarred(r.Context(), user.ID, target)
	if err != nil {
		return err
	}
	shell.Star = &starui.U26State{U26Target: *target, Starred: starred}

	return nil
}
