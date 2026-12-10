import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14LogsPanel from '@/components/server/U14LogsPanel';
import U14ServerShell from '@/components/server/U14ServerShell';

interface ProxyLogsProps {
    shell: Shell;
    server: ServerSummary;
    status: string;
    container: string;
}

export default function ServerProxyLogs({ shell, server, status, container }: ProxyLogsProps) {
    const running = status === 'running';

    return (
        <U14ServerShell shell={shell} server={server} active="proxy" activeSub="logs">
            <SettingsSection
                title="Proxy logs"
                description="Search, filter, follow, copy, or download recent output from the Coolify proxy container."
            >
                <U14LogsPanel
                    url={`/server/${server.uuid}/proxy/logs/data`}
                    container={container}
                    displayName="Coolify Proxy"
                    status={status === 'running' ? 'Running' : status === 'starting' ? 'Starting' : 'Stopped'}
                    statusType={running ? 'success' : 'warning'}
                />
            </SettingsSection>
        </U14ServerShell>
    );
}
