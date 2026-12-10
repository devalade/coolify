import type { Shell } from '@/components/app-shell/types';
import U10DatabaseShell from '@/components/database/u10-database-shell';
import type { U10Environment, U10Project, U10Resource } from '@/components/shared/u10-types';
import U11LogsPanel from '@/components/shared/u11-logs-panel';
import type { U11LogsPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    page: { project: U10Project; environment: U10Environment; resource: U10Resource };
    logs: U11LogsPage;
}

/** The runtime logs screen of a standalone database (U-11). */
export default function DatabaseLogs({ shell, page, logs }: Props) {
    return (
        <U10DatabaseShell
            shell={shell}
            project={page.project}
            environment={page.environment}
            database={page.resource}
            active="logs"
        >
            <U11LogsPanel logs={logs} />
        </U10DatabaseShell>
    );
}
