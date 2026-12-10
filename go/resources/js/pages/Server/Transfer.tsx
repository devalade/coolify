import { router, useForm } from '@inertiajs/react';
import { CheckCircle2, RefreshCw } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection, StatusBadge } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import ServerShell from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface FinishDetail {
    label: string;
    value: string;
}

interface FinishItem {
    key: string;
    label: string;
    message: string;
    hint: string;
    status: string;
    error: string;
    details: FinishDetail[] | null;
    manual: boolean;
    fixLabel: string;
    link: string;
    linkLabel: string;
}

interface FinishGroup {
    label: string;
    items: FinishItem[];
}

interface LogEntry {
    at: string;
    level: string;
    message: string;
}

interface Migration {
    status?: string;
    phase?: string;
    error?: string;
    target_url?: string;
    log?: LogEntry[];
    warnings?: string[];
    target_server_url?: string;
}

interface TransferProps {
    shell: Shell;
    server: ServerSummary;
    isLocalhost: boolean;
    transferredAway: boolean;
    exportId: string;
    migration: Migration | null;
    managerUrl: string;
    thisInstanceUrl: string;
    ownerMarkerConflict: { instance_url?: string } | null;
    postTransferChecklist: string[] | null;
    targetServerUrl: string;
    finish: Record<string, unknown> | null;
    finishGroups: FinishGroup[];
    finishDone: FinishItem[];
    finishOpenCount: number;
    finishTotalCount: number;
}

const finishBadge = (status: string) => {
    switch (status) {
        case 'action':
            return { label: 'Needs action', type: 'warning' as const };
        case 'unchecked':
            return { label: 'Cannot check', type: 'warning' as const };
        default:
            return { label: 'Not checked yet', type: 'warning' as const };
    }
};

export default function ServerTransfer({
    shell,
    server,
    isLocalhost,
    transferredAway,
    exportId,
    migration,
    managerUrl,
    thisInstanceUrl,
    ownerMarkerConflict,
    postTransferChecklist,
    targetServerUrl,
    finishGroups,
    finishDone,
    finishOpenCount,
    finishTotalCount,
}: TransferProps) {
    const migrate = useForm({ targetUrl: '', targetToken: '' });
    const back = useForm({
        managerUrl,
        managerToken: '',
        thisInstanceUrl,
    });
    const status = migration?.status ?? '';
    const doneCount = finishTotalCount - finishOpenCount;

    const finishAction = (action: string, key?: string) => {
        router.post(`/server/${server.uuid}/transfer/finish/${action}`, key === undefined ? {} : { key }, {
            preserveScroll: true,
        });
    };

    return (
        <ServerShell shell={shell} server={server} active="transfer">
            {isLocalhost ? (
                <SettingsSection
                    title="Transfer server"
                    description="Move this server's control-plane config to another Coolify instance (same physical host)."
                >
                    <p className="border-warning/30 bg-warning/5 rounded-lg border px-3 py-2 text-[12px]">
                        The Coolify host (localhost) cannot be transferred between instances.
                    </p>
                </SettingsSection>
            ) : (
                <SettingsSection
                    title="Transfer server"
                    description="Move this server's control-plane config to another Coolify instance (same physical host)."
                    actions={
                        status === 'running' ? (
                            <StatusBadge status="Transferring" type="warning" />
                        ) : transferredAway ? (
                            <StatusBadge status="Transferred away" type="warning" />
                        ) : (
                            <StatusBadge status="Managed here" type="success" />
                        )
                    }
                >
                    {exportId ? <p className="text-muted-foreground mb-3 text-[11px]">Export ID: {exportId}</p> : null}
                    {!transferredAway && ownerMarkerConflict ? (
                        <p className="border-warning/30 bg-warning/5 mb-3 rounded-lg border px-3 py-2 text-[12px]">
                            The owner file on the server names a claim of{' '}
                            {ownerMarkerConflict.instance_url ?? 'an unknown instance'}, but it is older than the claim
                            of this instance or its URL is not valid, so this instance keeps managing the server.
                        </p>
                    ) : null}

                    {transferredAway ? (
                        <form
                            className="flex max-w-xl flex-col gap-3"
                            onSubmit={(event) => {
                                event.preventDefault();
                                back.post(`/server/${server.uuid}/transfer/back`, { preserveScroll: true });
                            }}
                        >
                            <div>
                                <h3 className="text-[13px] font-semibold">Transfer back</h3>
                                <p className="text-muted-foreground mt-1 text-[12px]">
                                    Undo the transfer. The instance that manages the server now transfers it back here,
                                    with all changes made there.
                                </p>
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="managerUrl">Instance that manages the server now</Label>
                                <Input
                                    id="managerUrl"
                                    value={back.data.managerUrl}
                                    onChange={(event) => back.setData('managerUrl', event.target.value)}
                                    placeholder="https://coolify.example.com"
                                />
                                {back.errors.managerUrl ? (
                                    <p className="text-error text-[11px]">{back.errors.managerUrl}</p>
                                ) : null}
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="managerToken">API token of that instance</Label>
                                <Input
                                    id="managerToken"
                                    type="password"
                                    value={back.data.managerToken}
                                    onChange={(event) => back.setData('managerToken', event.target.value)}
                                    autoComplete="off"
                                />
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="thisInstanceUrl">URL of this instance</Label>
                                <Input
                                    id="thisInstanceUrl"
                                    value={back.data.thisInstanceUrl}
                                    onChange={(event) => back.setData('thisInstanceUrl', event.target.value)}
                                />
                            </div>
                            <p className="text-muted-foreground text-[11px]">
                                This instance sends a new API token of your team to {managerUrl || 'the other instance'}
                                . Continue only if you trust that instance.
                            </p>
                            {back.errors.managerToken ? (
                                <p className="text-error text-[11px]">{back.errors.managerToken}</p>
                            ) : null}
                            <div>
                                <Button type="submit" disabled={back.processing}>
                                    Transfer back
                                </Button>
                            </div>
                        </form>
                    ) : (
                        <form
                            className="flex max-w-xl flex-col gap-3"
                            onSubmit={(event) => {
                                event.preventDefault();
                                migrate.post(`/server/${server.uuid}/transfer/migrate`, { preserveScroll: true });
                            }}
                        >
                            <p className="text-muted-foreground text-[12px]">
                                Enter the target Coolify URL and an API token from that instance (root recommended).
                                This exports the server and imports it on the target, which then manages it.
                            </p>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="targetUrl">Target instance URL</Label>
                                <Input
                                    id="targetUrl"
                                    value={migrate.data.targetUrl}
                                    onChange={(event) => migrate.setData('targetUrl', event.target.value)}
                                    placeholder="https://coolify.example.com"
                                />
                                {migrate.errors.targetUrl ? (
                                    <p className="text-error text-[11px]">{migrate.errors.targetUrl}</p>
                                ) : null}
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="targetToken">Target API token</Label>
                                <Input
                                    id="targetToken"
                                    type="password"
                                    value={migrate.data.targetToken}
                                    onChange={(event) => migrate.setData('targetToken', event.target.value)}
                                    autoComplete="off"
                                />
                            </div>
                            <p className="border-warning/30 bg-warning/5 rounded-lg border px-3 py-2 text-[12px]">
                                All secrets of this server and its resources are sent to the target instance: private
                                keys, credentials, and every environment variable value, also locked ones. Continue only
                                if you trust that instance.
                            </p>
                            <div>
                                <Button type="submit" disabled={migrate.processing}>
                                    Transfer server
                                </Button>
                            </div>
                        </form>
                    )}

                    {status === 'running' ? (
                        <div className="border-info/30 bg-info/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                            The server is being transferred to {migration?.target_url}. You can leave this page; the
                            transfer continues in the background.
                        </div>
                    ) : status === 'failed' ? (
                        <div className="border-error/30 bg-error/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                            <p className="font-medium">
                                {migration?.phase === 'checks'
                                    ? 'A check failed. The transfer did not start.'
                                    : 'Transfer failed'}
                            </p>
                            {migration?.log && migration.log.length === 0 ? (
                                <p className="text-muted-foreground mt-1">{migration?.error}</p>
                            ) : null}
                        </div>
                    ) : status === 'unknown' ? (
                        <div className="border-warning/30 bg-warning/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                            <p className="font-medium">Transfer result unknown</p>
                            <p className="text-muted-foreground mt-1">
                                The transfer stopped before this instance could confirm the result. Check whether{' '}
                                {migration?.target_url} manages this server.
                            </p>
                        </div>
                    ) : status === 'succeeded' ? (
                        <div className="border-success/30 bg-success/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                            <p className="font-medium">Transfer finished</p>
                            <p className="text-muted-foreground mt-1">
                                {migration?.target_url} now manages this server. Automations are disabled on this
                                instance.
                            </p>
                            {(postTransferChecklist?.length ?? 0) > 0 || targetServerUrl ? (
                                <div className="mt-2">
                                    <p className="text-muted-foreground">
                                        The target shows these steps on the server page, checks them where it can, and
                                        keeps their state.
                                    </p>
                                    {targetServerUrl ? (
                                        <a
                                            className="underline"
                                            href={targetServerUrl}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                        >
                                            Open the server on the target
                                        </a>
                                    ) : null}
                                    {postTransferChecklist?.length ? (
                                        <ul className="mt-1 list-disc pl-5">
                                            {postTransferChecklist.map((step) => (
                                                <li key={step}>{step}</li>
                                            ))}
                                        </ul>
                                    ) : null}
                                </div>
                            ) : null}
                        </div>
                    ) : null}

                    {migration?.log && migration.log.length > 0 ? (
                        <div className="mt-4">
                            <h3 className="text-[13px] font-semibold">Transfer log</h3>
                            <ol className="bg-muted/40 mt-2 flex flex-col gap-1 rounded-lg p-3 font-mono text-[11px]">
                                {migration.log.map((entry, index) => (
                                    <li
                                        key={`${entry.at}-${index}`}
                                        className={
                                            entry.level === 'success'
                                                ? 'text-success flex gap-3'
                                                : entry.level === 'error'
                                                  ? 'text-error flex gap-3'
                                                  : entry.level === 'warning'
                                                    ? 'text-warning flex gap-3'
                                                    : 'text-muted-foreground flex gap-3'
                                        }
                                    >
                                        <span className="shrink-0 opacity-70">{entry.at}</span>
                                        <span className="break-words">{entry.message}</span>
                                    </li>
                                ))}
                            </ol>
                        </div>
                    ) : null}

                    {migration?.warnings && migration.warnings.length > 0 ? (
                        <div className="border-warning/30 bg-warning/5 mt-4 rounded-lg border px-3 py-2 text-[12px]">
                            <p className="font-medium">Warnings</p>
                            <ul className="mt-1 list-disc pl-5">
                                {migration.warnings.map((warning) => (
                                    <li key={warning}>{warning}</li>
                                ))}
                            </ul>
                        </div>
                    ) : null}
                </SettingsSection>
            )}

            {finishTotalCount > 0 ? (
                <SettingsSection
                    title="Finish the transfer"
                    description={`${doneCount} of ${finishTotalCount} done.`}
                    actions={
                        <div className="flex items-center gap-2">
                            {finishOpenCount > 0 ? (
                                <Button
                                    size="sm"
                                    variant="outline"
                                    onClick={() => finishAction('refresh')}
                                    title="Check now"
                                >
                                    <RefreshCw aria-hidden="true" className="size-3.5" /> Check now
                                </Button>
                            ) : (
                                <Button size="sm" onClick={() => finishAction('complete')}>
                                    Finish the transfer
                                </Button>
                            )}
                        </div>
                    }
                >
                    <div className="bg-muted mb-4 h-1 overflow-hidden rounded-full">
                        <div
                            className="bg-success h-full rounded-full"
                            style={{
                                width: `${finishTotalCount > 0 ? Math.round((doneCount / finishTotalCount) * 100) : 0}%`,
                            }}
                        />
                    </div>
                    {finishGroups.map((group) => (
                        <div key={group.label} className="mt-4">
                            <p className="text-muted-foreground text-[11px] font-medium">{group.label}</p>
                            <ul className="mt-1 flex flex-col divide-y">
                                {group.items.map((item) => {
                                    const badge = finishBadge(item.status);

                                    return (
                                        <li key={item.key} className="py-2.5">
                                            <div className="flex flex-wrap items-center gap-3">
                                                <span
                                                    aria-hidden="true"
                                                    className={`size-2 shrink-0 rounded-full ${badge.type === 'warning' ? 'bg-warning' : 'bg-muted-foreground'}`}
                                                    title={badge.label}
                                                />
                                                <div className="min-w-0 flex-1">
                                                    <p className="truncate text-[13px]">{item.label}</p>
                                                    <p className="text-muted-foreground truncate text-[11px]">
                                                        {item.message || item.hint}
                                                    </p>
                                                </div>
                                                <div className="flex shrink-0 items-center gap-1">
                                                    {!item.manual ? (
                                                        <Button
                                                            size="sm"
                                                            variant="ghost"
                                                            onClick={() => finishAction('check', item.key)}
                                                        >
                                                            Check now
                                                        </Button>
                                                    ) : null}
                                                    {item.fixLabel ? (
                                                        <Button size="sm" onClick={() => finishAction('fix', item.key)}>
                                                            {item.fixLabel}
                                                        </Button>
                                                    ) : item.link ? (
                                                        <a
                                                            className="text-[12px] underline"
                                                            href={item.link}
                                                            target={item.link.startsWith('http') ? '_blank' : undefined}
                                                            rel={
                                                                item.link.startsWith('http')
                                                                    ? 'noopener noreferrer'
                                                                    : undefined
                                                            }
                                                        >
                                                            {item.linkLabel || 'Open'}
                                                        </a>
                                                    ) : (
                                                        <Button
                                                            size="sm"
                                                            variant="outline"
                                                            onClick={() => finishAction('done', item.key)}
                                                        >
                                                            Mark as done
                                                        </Button>
                                                    )}
                                                </div>
                                            </div>
                                            {item.details && item.details.length > 0 ? (
                                                <div className="text-muted-foreground mt-1 flex flex-col gap-1 text-[11px]">
                                                    {item.details.map((detail) => (
                                                        <div
                                                            key={detail.label}
                                                            className="flex min-w-0 items-center gap-2"
                                                        >
                                                            <span className="shrink-0">{detail.label}</span>
                                                            <code className="bg-muted min-w-0 truncate rounded px-1.5 py-0.5">
                                                                {detail.value}
                                                            </code>
                                                        </div>
                                                    ))}
                                                </div>
                                            ) : null}
                                        </li>
                                    );
                                })}
                            </ul>
                        </div>
                    ))}
                    {finishDone.length > 0 ? (
                        <details className="mt-4">
                            <summary className="text-muted-foreground cursor-pointer text-[11px]">
                                {finishDone.length} steps are OK or done
                            </summary>
                            <ul className="mt-1 flex flex-col gap-1">
                                {finishDone.map((item) => (
                                    <li
                                        key={item.key}
                                        className="text-muted-foreground flex items-center gap-2 text-[11px]"
                                    >
                                        <CheckCircle2 aria-hidden="true" className="text-success size-3.5" />
                                        <span className="text-foreground">{item.label}</span>
                                        <span className="truncate">{item.message}</span>
                                    </li>
                                ))}
                            </ul>
                        </details>
                    ) : null}
                    {finishOpenCount > 0 ? (
                        <div className="mt-4 flex justify-end">
                            <button
                                type="button"
                                className="text-muted-foreground text-[11px] underline"
                                onClick={() => finishAction('complete')}
                            >
                                Finish with {finishOpenCount} open steps…
                            </button>
                        </div>
                    ) : null}
                </SettingsSection>
            ) : null}
        </ServerShell>
    );
}
