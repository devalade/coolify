import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import U11MetricsPanel from '@/components/shared/u11-metrics-panel';
import type { U11MetricsPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    metrics: U11MetricsPage;
}

/** The container metrics screen of an application (U-11). */
export default function ApplicationMetrics({ screen, metrics }: Props) {
    return (
        <ApplicationShell screen={screen} active="metrics">
            <U11MetricsPanel metrics={metrics} />
        </ApplicationShell>
    );
}
