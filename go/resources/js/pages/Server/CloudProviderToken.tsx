import { router } from '@inertiajs/react';
import { KeyRound, RefreshCw } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';

interface Token {
    id: number;
    name: string;
    description: string;
    createdAt: string;
    active: boolean;
}

interface CloudTokenProps {
    shell: Shell;
    server: ServerSummary;
    provider: string;
    providerName: string;
    hasCloud: boolean;
    tokens: Token[] | null;
    canManage: boolean;
}

export default function ServerCloudProviderToken({
    shell,
    server,
    providerName,
    hasCloud,
    tokens,
    canManage,
}: CloudTokenProps) {
    const rows = tokens ?? [];

    if (!hasCloud) {
        return (
            <U15ServerShell shell={shell} server={server} active="cloud-provider-token">
                <SettingsSection
                    title="Cloud token"
                    description="Cloud credentials are available for servers created through a supported provider."
                >
                    <p className="text-muted-foreground text-[12px]">
                        This server was not created through a supported cloud provider, so it does not require a managed
                        cloud token.
                    </p>
                </SettingsSection>
            </U15ServerShell>
        );
    }

    return (
        <U15ServerShell shell={shell} server={server} active="cloud-provider-token">
            <SettingsSection
                title={`${providerName} token`}
                description="Choose the cloud credential used to manage this server."
                actions={
                    canManage ? (
                        <Button
                            size="sm"
                            variant="outline"
                            onClick={() =>
                                router.post(
                                    `/server/${server.uuid}/cloud-provider-token/validate`,
                                    {},
                                    { preserveScroll: true },
                                )
                            }
                        >
                            <RefreshCw aria-hidden="true" className="size-3.5" /> Validate token
                        </Button>
                    ) : null
                }
            >
                {rows.length === 0 ? (
                    <p className="text-muted-foreground text-[12px]">
                        No {providerName} tokens. Add a token on the Cloud Tokens page to manage this server through{' '}
                        {providerName}.
                    </p>
                ) : (
                    <div className="flex flex-col">
                        {rows.map((token) => (
                            <div key={token.id} className="flex items-center gap-3 border-b py-3 last:border-b-0">
                                <span className="bg-muted text-muted-foreground flex size-9 shrink-0 items-center justify-center rounded-lg border">
                                    <KeyRound aria-hidden="true" className="size-4" />
                                </span>
                                <div className="min-w-0 flex-1">
                                    <div className="flex flex-wrap items-center gap-2">
                                        <p className="truncate text-[13px] font-medium">{token.name}</p>
                                        {token.active ? (
                                            <span className="border-success/30 bg-success/10 text-success rounded-full border px-2 py-0.5 text-[10px] font-medium">
                                                Active
                                            </span>
                                        ) : null}
                                    </div>
                                    <p className="text-muted-foreground mt-0.5 text-[11px]">
                                        {token.description || (token.createdAt ? `Created ${token.createdAt}` : '')}
                                    </p>
                                </div>
                                {!token.active && canManage ? (
                                    <Button
                                        size="sm"
                                        variant="outline"
                                        onClick={() =>
                                            router.post(
                                                `/server/${server.uuid}/cloud-provider-token/assign`,
                                                { tokenId: token.id },
                                                { preserveScroll: true },
                                            )
                                        }
                                    >
                                        Use this token
                                    </Button>
                                ) : null}
                            </div>
                        ))}
                    </div>
                )}
            </SettingsSection>
        </U15ServerShell>
    );
}
