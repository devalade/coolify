import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U14LogsPanel from '@/components/server/U14LogsPanel';
import U14ServerShell from '@/components/server/U14ServerShell';

interface SentinelLogsProps {
    shell: Shell;
    server: ServerSummary;
    enabled: boolean;
    statusLabel: string;
    statusType: 'success' | 'warning' | 'error';
    container: string;
}

export default function ServerSentinelLogs({
    shell,
    server,
    enabled,
    statusLabel,
    statusType,
    container,
}: SentinelLogsProps) {
    return (
        <U14ServerShell shell={shell} server={server} active="sentinel" activeSub="logs">
            <SettingsSection
                title="Sentinel logs"
                description="Search, filter, follow, copy, or download recent output from the Sentinel container."
            >
                <U14LogsPanel
                    url={`/server/${server.uuid}/sentinel/logs/data`}
                    container={container}
                    displayName="Sentinel"
                    status={statusLabel}
                    statusType={statusType}
                    disabled={!enabled}
                />
            </SettingsSection>
        </U14ServerShell>
    );
}
