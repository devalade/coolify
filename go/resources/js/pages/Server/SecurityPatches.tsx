import { router, useForm } from '@inertiajs/react';
import { RefreshCw, ShieldCheck } from 'lucide-react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

type PatchResult = Record<string, unknown> | null;

interface PatchesProps {
    shell: Shell;
    server: ServerSummary;
    result: PatchResult;
    error: string;
    checking: boolean;
    settings: { frequency: string; autoEnabled: boolean; autoTime: string };
    canManage: boolean;
}

interface PatchUpdate {
    package?: string;
    current_version?: string;
    new_version?: string;
    security?: boolean;
    risk?: string;
    held_reason?: string;
}

function updates(result: PatchResult): PatchUpdate[] {
    const raw = result?.updates;
    if (!Array.isArray(raw)) {
        return [];
    }

    return raw.filter((item): item is PatchUpdate => typeof item === 'object' && item !== null);
}

export default function ServerSecurityPatches({
    shell,
    server,
    result,
    error,
    checking,
    settings,
    canManage,
}: PatchesProps) {
    const settingsForm = useForm({ frequency: settings.frequency, autoTime: settings.autoTime });
    const updateForm = useForm({ all: false, packages: [] as string[] });
    const autoForm = useForm({ enabled: !settings.autoEnabled, autoTime: settings.autoTime });
    const rows = updates(result);
    const packageManager = typeof result?.package_manager === 'string' ? result.package_manager : '';
    const total = result?.total_updates ?? rows.length;
    const security = result?.security_updates ?? 0;

    const updatePackage = (name: string) => {
        updateForm.transform(() => ({ all: false, packages: [name] }));
        updateForm.post(`/server/${server.uuid}/security/patches/update`, { preserveScroll: true });
    };

    return (
        <U15ServerShell shell={shell} server={server} active="patches">
            <SettingsSection
                title="Patching"
                description="Check the configured package manager for updates, and update packages from the saved result."
                actions={
                    canManage ? (
                        <div className="flex flex-wrap items-center gap-2">
                            <Button
                                size="sm"
                                variant="outline"
                                disabled={checking}
                                onClick={() =>
                                    router.post(
                                        `/server/${server.uuid}/security/patches/check`,
                                        {},
                                        { preserveScroll: true },
                                    )
                                }
                            >
                                <RefreshCw aria-hidden="true" className="size-3.5" />
                                {checking ? 'Checking…' : 'Check for updates'}
                            </Button>
                            {rows.length > 0 ? (
                                <Button
                                    size="sm"
                                    onClick={() => {
                                        updateForm.transform(() => ({ all: true, packages: [] }));
                                        updateForm.post(`/server/${server.uuid}/security/patches/update`, {
                                            preserveScroll: true,
                                        });
                                    }}
                                >
                                    Update all packages
                                </Button>
                            ) : null}
                        </div>
                    ) : null
                }
            >
                <div className="flex flex-wrap items-center gap-4 text-[13px]">
                    <span>
                        <span className="font-semibold">{Number(total)}</span> updates
                    </span>
                    <span className="text-muted-foreground">
                        <span className="text-foreground font-semibold">{Number(security)}</span> security
                    </span>
                    {packageManager ? (
                        <span className="text-muted-foreground font-mono text-[11px]">{packageManager}</span>
                    ) : null}
                    {result?.reboot_required ? (
                        <span className="text-warning text-[11px] font-medium">Reboot required</span>
                    ) : null}
                </div>
                {error ? <p className="text-error mt-3 text-[12px]">{error}</p> : null}
                {rows.length === 0 ? (
                    <p className="text-muted-foreground mt-3 text-[12px]">
                        {checking
                            ? 'The check is running. The result appears when it finishes.'
                            : 'No packages to update from the last check.'}
                    </p>
                ) : (
                    <div className="mt-4 overflow-hidden rounded-lg border">
                        <div className="bg-muted/50 text-muted-foreground grid grid-cols-[minmax(0,1fr)_10rem_8rem_auto] gap-3 px-3 py-2 text-[11px] font-medium">
                            <span>Package</span>
                            <span>Version</span>
                            <span>Risk</span>
                            <span className="text-right">Action</span>
                        </div>
                        {rows.map((row) => (
                            <div
                                key={`${row.package}-${row.new_version}`}
                                className="grid grid-cols-[minmax(0,1fr)_10rem_8rem_auto] items-center gap-3 border-t px-3 py-2 text-[12px]"
                            >
                                <span className="min-w-0">
                                    <span className="block truncate font-mono">{row.package}</span>
                                    {row.held_reason ? (
                                        <span className="text-muted-foreground block text-[11px]">
                                            {row.held_reason}
                                        </span>
                                    ) : null}
                                </span>
                                <span className="text-muted-foreground truncate font-mono text-[11px]">
                                    {row.current_version} {'->'} {row.new_version}
                                </span>
                                <span className="flex flex-wrap items-center gap-1">
                                    {row.security ? (
                                        <span className="rounded-full border border-success/30 bg-success/10 px-1.5 py-0.5 text-[10px] font-medium text-success">
                                            Security
                                        </span>
                                    ) : null}
                                    {row.risk ? (
                                        <span className="border-warning/30 bg-warning/10 text-warning rounded-full border px-1.5 py-0.5 text-[10px] font-medium">
                                            {row.risk}
                                        </span>
                                    ) : null}
                                </span>
                                <span className="text-right">
                                    {canManage && row.package ? (
                                        <Button
                                            size="sm"
                                            variant="outline"
                                            disabled={updateForm.processing}
                                            onClick={() => updatePackage(String(row.package))}
                                        >
                                            Update
                                        </Button>
                                    ) : null}
                                </span>
                            </div>
                        ))}
                    </div>
                )}
            </SettingsSection>

            <SettingsSection
                title="Check schedule"
                description="How often Coolify checks for updates. A check runs the package manager, so it runs at most once per hour."
            >
                <form
                    className="flex flex-col gap-4"
                    onSubmit={(event) => {
                        event.preventDefault();
                        settingsForm.post(`/server/${server.uuid}/security/patches/settings`, { preserveScroll: true });
                    }}
                >
                    <div className="grid gap-4 sm:grid-cols-2">
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="frequency">Check frequency</Label>
                            <Input
                                id="frequency"
                                value={settingsForm.data.frequency}
                                onChange={(event) => settingsForm.setData('frequency', event.target.value)}
                                placeholder="daily"
                                disabled={!canManage}
                            />
                            {settingsForm.errors.frequency ? (
                                <p className="text-error text-[11px]">{settingsForm.errors.frequency}</p>
                            ) : null}
                            <p className="text-muted-foreground text-[11px]">
                                Cron expression or preset such as hourly, daily, weekly, monthly, or yearly.
                            </p>
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="autoTime">Automatic updates time</Label>
                            <Input
                                id="autoTime"
                                value={settingsForm.data.autoTime}
                                onChange={(event) => settingsForm.setData('autoTime', event.target.value)}
                                placeholder="03:00"
                                disabled={!canManage}
                            />
                            {settingsForm.errors.autoTime ? (
                                <p className="text-error text-[11px]">{settingsForm.errors.autoTime}</p>
                            ) : null}
                        </div>
                    </div>
                    {canManage ? (
                        <div>
                            <Button type="submit" size="sm" disabled={settingsForm.processing}>
                                Save
                            </Button>
                        </div>
                    ) : null}
                </form>
            </SettingsSection>

            <SettingsSection
                title="Automatic security updates"
                description="Install security updates on the server through the package manager of Debian, Ubuntu, or the RHEL family."
                actions={
                    canManage ? (
                        <Button
                            size="sm"
                            variant={settings.autoEnabled ? 'destructive' : 'default'}
                            disabled={autoForm.processing}
                            onClick={() => {
                                autoForm.transform(() => ({
                                    enabled: !settings.autoEnabled,
                                    autoTime: settings.autoTime,
                                }));
                                autoForm.post(`/server/${server.uuid}/security/patches/auto`, { preserveScroll: true });
                            }}
                        >
                            <ShieldCheck aria-hidden="true" className="size-3.5" />
                            {settings.autoEnabled ? 'Turn off' : 'Turn on'}
                        </Button>
                    ) : null
                }
            >
                <p className="text-muted-foreground text-[12px]">
                    {settings.autoEnabled
                        ? `On. Security updates install every day around ${settings.autoTime}.`
                        : 'Off. Coolify installs no updates automatically.'}
                </p>
            </SettingsSection>
        </U15ServerShell>
    );
}
