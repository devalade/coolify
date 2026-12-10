import type { Shell } from '@/components/app-shell/types';
import ServiceShell from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';
import U11LogsPanel from '@/components/shared/u11-logs-panel';
import type { U11LogsPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    logs: U11LogsPage;
}

/** The runtime logs screen of a service (U-11). */
export default function ServiceLogs({ shell, project, environment, service, logs }: Props) {
    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="logs">
            <U11LogsPanel logs={logs} />
        </ServiceShell>
    );
}
