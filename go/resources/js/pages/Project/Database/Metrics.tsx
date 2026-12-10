import type { Shell } from '@/components/app-shell/types';
import U10DatabaseShell from '@/components/database/u10-database-shell';
import type { U10Environment, U10Project, U10Resource } from '@/components/shared/u10-types';
import U11MetricsPanel from '@/components/shared/u11-metrics-panel';
import type { U11MetricsPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    page: { project: U10Project; environment: U10Environment; resource: U10Resource };
    metrics: U11MetricsPage;
}

/** The container metrics screen of a standalone database (U-11). */
export default function DatabaseMetrics({ shell, page, metrics }: Props) {
    return (
        <U10DatabaseShell
            shell={shell}
            project={page.project}
            environment={page.environment}
            database={page.resource}
            active="metrics"
        >
            <U11MetricsPanel metrics={metrics} />
        </U10DatabaseShell>
    );
}
