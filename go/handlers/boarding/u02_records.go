package boarding

import (
	"errors"
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/db"
	"go.laravel.com/inertia"
	"go.laravel.com/model"
	"go.laravel.com/web"

	"app/models"
	"app/policies"
)

// errU02Forbidden is the policy refusal of one of the records the wizard
// works on.
var errU02Forbidden = errors.New("boarding: the user may not change this record")

// u02LocalhostServer returns the server that runs Coolify, which is the row at
// id 0, or nil when the install has none.
func u02LocalhostServer(r *web.Request) (*models.Server, error) {
	server, err := model.Query[models.Server]().
		WhereEq("id", models.LocalhostServerID).
		With("settings", "private_key").
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load the localhost server: %w", err)
	}
	if server.DeletedAt != nil {
		return nil, nil
	}

	return &server, nil
}

// u02TeamServer loads a server of the team, or nil when it does not exist.
func u02TeamServer(r *web.Request, teamID, serverID int64) (*models.Server, error) {
	server, err := model.Query[models.Server]().
		WhereEq("team_id", teamID).
		WhereEq("id", serverID).
		With("settings", "private_key").
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load server %d of team %d: %w", serverID, teamID, err)
	}
	if server.DeletedAt != nil {
		return nil, nil
	}

	return &server, nil
}

// u02TeamPrivateKey loads a key of the team, or nil when it does not exist.
func u02TeamPrivateKey(r *web.Request, teamID, keyID int64) (*models.PrivateKey, error) {
	key, err := model.Query[models.PrivateKey]().
		WhereEq("team_id", teamID).
		WhereEq("id", keyID).
		First(r)
	if db.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load private key %d of team %d: %w", keyID, teamID, err)
	}

	return &key, nil
}

func u02AuthorizeServer(r *web.Request, server *models.Server) error {
	allowed, err := auth.Can(r.Context(), policies.UpdateServer(server))
	if err != nil {
		return fmt.Errorf("check whether user may update server %d: %w", server.ID, err)
	}
	if !allowed {
		return errU02Forbidden
	}

	return nil
}

func u02AuthorizePrivateKey(r *web.Request, key *models.PrivateKey) error {
	allowed, err := auth.Can(r.Context(), policies.UpdatePrivateKey(key))
	if err != nil {
		return fmt.Errorf("check whether user may update private key %d: %w", key.ID, err)
	}
	if !allowed {
		return errU02Forbidden
	}

	return nil
}

func u02AuthorizeCreate(r *web.Request, ability auth.Ability[models.User]) error {
	allowed, err := auth.Can(r.Context(), ability)
	if err != nil {
		return fmt.Errorf("check whether user may create the record: %w", err)
	}
	if !allowed {
		return errU02Forbidden
	}

	return nil
}

// u02ServerOf is the view of a server that the wizard renders.
func u02ServerOf(server *models.Server) *U02Server {
	view := &U02Server{
		ID:   server.ID,
		Name: server.Name,
		IP:   server.IP,
		Port: server.Port,
		User: server.User,
	}
	if server.PrivateKey != nil {
		view.PublicKey = server.PrivateKey.PublicKey()
	}

	return view
}

// u02Refusal answers the redirect of a request whose record the policy refuses.
func u02Refusal(err error) *web.Response {
	if errors.Is(err, errU02Forbidden) {
		return web.Abort(403)
	}

	return web.Fail(err)
}

// u02FlashError tells the user why a step did not finish.
func u02FlashError(r *web.Request, message string) {
	inertia.Flash(r, "toast", map[string]string{"type": "error", "message": message})
}

// u02Redirect sends the browser to a step of the wizard.
func u02Redirect(state u02State) *web.Response {
	return web.Redirect(state.url())
}
