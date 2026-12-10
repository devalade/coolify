import type { Shell } from '@/components/app-shell/types';
import ApplicationShell from '@/components/application/ApplicationShell';
import type { ApplicationScreen } from '@/components/application/types';
import U11LogsPanel from '@/components/shared/u11-logs-panel';
import type { U11LogsPage } from '@/components/shared/u11-types';

interface Props {
    shell: Shell;
    screen: ApplicationScreen;
    logs: U11LogsPage;
}

/** The runtime logs screen of an application (U-11). */
export default function ApplicationLogs({ screen, logs }: Props) {
    return (
        <ApplicationShell screen={screen} active="logs">
            <U11LogsPanel logs={logs} />
        </ApplicationShell>
    );
}
