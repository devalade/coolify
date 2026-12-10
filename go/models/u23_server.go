package models

import "go.laravel.com/model"

// U23UsableServers is Server::isUsable(): the usable servers that host
// resources, which are the servers with the deployment or both role. A build
// server is no place for a destination.
func U23UsableServers(q *model.Builder[Server]) *model.Builder[Server] {
	return whereServerRole(UsableServers(q), ServerRoleDeployment, ServerRoleBoth)
}
