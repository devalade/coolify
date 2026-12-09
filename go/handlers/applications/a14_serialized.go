package applications

import (
	"context"

	"app/middleware"
	"app/models"
)

// A14SerializedApplication is the array form of an application inside another
// API payload, such as the application of a scheduled task. Eloquent serializes
// the loaded relation with its own hidden columns, its destination and server,
// and the computed attributes, without its settings and with its id. It reuses
// the payload of A-07, which is the same shape as the model.
func A14SerializedApplication(ctx context.Context, application *models.Application, flags middleware.SensitiveFlags) (map[string]any, error) {
	payload, err := a07ApplicationPayload(ctx, application, middleware.SensitiveFlags{}, false)
	if err != nil {
		return nil, err
	}
	payload["id"] = application.ID
	if _, present := payload["private_key_id"]; !present {
		payload["private_key_id"] = application.PrivateKeyID
	}

	// The recursive removal of server proxy secrets runs on the whole response.
	// A token that may read server secrets keeps the validation logs and the
	// saved proxy configuration of the nested server.
	if flags.CanReadServerSensitive {
		server, err := application.DestinationServer(ctx)
		if err != nil {
			return nil, err
		}
		if server != nil {
			if destination, ok := payload["destination"].(map[string]any); ok {
				if serverPayload, ok := destination["server"].(map[string]any); ok {
					a14RestoreServerSecrets(serverPayload, server)
				}
			}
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
