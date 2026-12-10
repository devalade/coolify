package routes

import (
	laravelauth "go.laravel.com/auth"
	"go.laravel.com/routing"

	"app/handlers/serviceui"
)

// U08Services registers the U-08 service screens: the stack configuration, the
// settings of each container, the domains, the compose editor, the read-only
// volume list, and the backups.
func U08Services(route *routing.Router) {
	route.Middleware(laravelauth.Authenticate{}).Group(func(route *routing.Router) {
		base := "/project/{project_uuid}/environment/{environment_uuid}/service/{service_uuid}"

		route.Get(base, serviceui.U08Configuration).Name("project.service.configuration")
		route.Post(base, serviceui.U08StackUpdate).Name("project.service.configuration.update")
		route.Post(base+"/start", serviceui.U08Start).Name("project.service.start")
		route.Post(base+"/stop", serviceui.U08Stop).Name("project.service.stop")
		route.Post(base+"/restart", serviceui.U08Restart).Name("project.service.restart")
		route.Post(base+"/force-deploy", serviceui.U08ForceDeploy).Name("project.service.force-deploy")
		route.Post(base+"/delete", serviceui.U08DeleteService).Name("project.service.delete")

		route.Get(base+"/domains", serviceui.U08Domains).Name("project.service.domains")
		route.Post(base+"/domains", serviceui.U08DomainAdd).Name("project.service.domains.store")
		route.Post(base+"/domains/remove", serviceui.U08DomainRemove).Name("project.service.domains.remove")
		route.Post(base+"/domains/toggle", serviceui.U08DomainToggle).Name("project.service.domains.toggle")

		route.Get(base+"/compose", serviceui.U08Compose).Name("project.service.compose")
		route.Post(base+"/compose", serviceui.U08ComposeUpdate).Name("project.service.compose.update")
		route.Post(base+"/compose/escape", serviceui.U08ComposeEscape).Name("project.service.compose.escape")

		route.Get(base+"/storages", serviceui.U08Storages).Name("project.service.storages")

		route.Get(base+"/backups", serviceui.U08Backups).Name("project.service.backups")
		route.Post(base+"/backups", serviceui.U08VolumeBackupSchedule).Name("project.service.backups.store")
		route.Post(base+"/backups/run", serviceui.U08VolumeBackupRun).Name("project.service.backups.run")
		route.Post(base+"/backups/delete", serviceui.U08VolumeBackupDelete).Name("project.service.backups.delete")
		route.Post(base+"/backups/toggle", serviceui.U08VolumeBackupToggle).Name("project.service.backups.toggle")
		route.Post(base+"/backups/database-run", serviceui.U08DatabaseBackupRun).Name("project.service.backups.database-run")

		route.Get(base+"/{stack_service_uuid}", serviceui.U08Resource).Name("project.service.resource")
		route.Post(base+"/{stack_service_uuid}", serviceui.U08ResourceUpdate).Name("project.service.resource.update")
		route.Post(base+"/{stack_service_uuid}/delete", serviceui.U08ResourceDelete).Name("project.service.resource.delete")
		route.Post(base+"/{stack_service_uuid}/convert", serviceui.U08ResourceConvert).Name("project.service.resource.convert")
	})
}
