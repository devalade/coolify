import type { Shell } from '@/components/app-shell/types';
import ServiceShell from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';
import U10MaintenancePanel from '@/components/shared/u10-maintenance-panel';
import type { U10Maintenance } from '@/components/shared/u10-types';

interface Props {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    maintenance: U10Maintenance;
}

/** The maintenance screen of a service, shared with U-10. */
export default function ServiceMaintenance({ shell, project, environment, service, maintenance }: Props) {
    const base = `/project/${project.uuid}/environment/${environment.uuid}/service/${service.uuid}`;

    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="maintenance">
            <U10MaintenancePanel maintenance={maintenance} base={base} />
        </ServiceShell>
    );
}
