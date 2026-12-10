import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import U10MaintenancePanel from '@/components/shared/u10-maintenance-panel';
import type { U10Maintenance } from '@/components/shared/u10-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    maintenance: U10Maintenance;
}

/** The maintenance screen of an application, shared with U-10. */
export default function ApplicationMaintenance({ screen, maintenance }: Props) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;

    return (
        <ApplicationShell screen={screen} active="maintenance">
            <U10MaintenancePanel maintenance={maintenance} base={base} />
        </ApplicationShell>
    );
}
