package services

import (
	"context"

	"go.laravel.com/model"

	"app/middleware"
	"app/models"
)

// A14SerializedService is the array form of a service inside another API
// payload, such as the service of a scheduled task. Eloquent serializes the
// loaded relation with its own hidden columns, its containers, server, and
// status, and with its id. It reuses the payload of A-12, which is the same
// shape as the model.
func A14SerializedService(ctx context.Context, service *models.Service, flags middleware.SensitiveFlags) (map[string]any, error) {
	payload, err := a12ServicePayload(ctx, service, middleware.SensitiveFlags{})
	if err != nil {
		return nil, err
	}
	payload["id"] = service.ID

	// The recursive removal of server proxy secrets runs on the whole response.
	// A token that may read server secrets keeps the validation logs and the
	// saved proxy configuration of the nested server.
	if flags.CanReadServerSensitive && service.ServerID != nil {
		server, err := model.Find[models.Server](ctx, *service.ServerID)
		if err != nil {
			return nil, err
		}
		if serverPayload, ok := payload["server"].(map[string]any); ok {
			a14RestoreServerSecrets(serverPayload, &server)
		}
	}

	return payload, nil
}

// a14RestoreServerSecrets puts back the two values that
// removeServerProxySecrets() removes from a nested server.
func a14RestoreServerSecrets(payload map[string]any, server *models.Server) {
	payload["validation_logs"] = server.ValidationLogs
	if server.Proxy == nil {
		return
	}
	saved, present := server.Proxy.V["last_saved_proxy_configuration"]
	if !present {
		return
	}
	proxy, ok := payload["proxy"].(map[string]any)
	if !ok || proxy == nil {
		proxy = map[string]any{}
	}
	proxy["last_saved_proxy_configuration"] = saved
	payload["proxy"] = proxy
}
