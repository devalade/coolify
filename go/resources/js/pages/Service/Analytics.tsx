import type { Shell } from '@/components/app-shell/types';
import ServiceShell from '@/components/service/ServiceShell';
import type { U08Environment, U08Project, U08Service } from '@/components/service/types';
import U11TrafficPanel from '@/components/shared/u11-traffic-panel';
import type { U11TrafficPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    project: U08Project;
    environment: U08Environment;
    service: U08Service;
    traffic: U11TrafficPage;
}

/** The traffic analytics screen of a service (U-11). */
export default function ServiceAnalytics({ shell, project, environment, service, traffic }: Props) {
    return (
        <ServiceShell shell={shell} project={project} environment={environment} service={service} active="analytics">
            <U11TrafficPanel traffic={traffic} />
        </ServiceShell>
    );
}
