import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import U11TrafficPanel from '@/components/shared/u11-traffic-panel';
import type { U11TrafficPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    traffic: U11TrafficPage;
}

/** The traffic analytics screen of an application (U-11). */
export default function ApplicationAnalytics({ screen, traffic }: Props) {
    return (
        <ApplicationShell screen={screen} active="analytics">
            <U11TrafficPanel traffic={traffic} />
        </ApplicationShell>
    );
}
