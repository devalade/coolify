import { Link, router } from '@inertiajs/react';

import { Section } from '@/components/settings/fields';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Label } from '@/components/ui/label';

import type { U24Settings } from './u24-types';

function save(settings: U24Settings, field: string, value: string) {
    router.patch(
        `/image-scan/settings/${settings.scopeType}/${settings.scopeKey}`,
        { field, value },
        { preserveScroll: true },
    );
}

function RuleSelect({
    id,
    label,
    helper,
    field,
    value,
    settings,
    options,
    inheritLabel,
}: {
    id: string;
    label: string;
    helper?: string;
    field: string;
    value: string;
    settings: U24Settings;
    options: { value: string; label: string }[];
    inheritLabel?: string;
}) {
    return (
        <div className="grid content-start gap-1.5">
            <Label htmlFor={id}>{label}</Label>
            <select
                id={id}
                value={value}
                disabled={!settings.canEdit}
                onChange={(event) => save(settings, field, event.target.value)}
                className="border-input h-9 rounded-md border bg-transparent px-3 text-sm disabled:opacity-50"
            >
                {inheritLabel ? <option value="">{inheritLabel}</option> : null}
                {options.map((option) => (
                    <option key={option.value} value={option.value}>
                        {option.label}
                    </option>
                ))}
            </select>
            {helper ? <p className="text-muted-foreground text-[11px]">{helper}</p> : null}
        </div>
    );
}

const SCOPE_NAMES: Record<string, string> = {
    instance: 'Coolify',
    team: 'team',
    server: 'server',
    application: 'application',
    database: 'database',
    service: 'service',
};

/** ScanSettings: the rules and the ignored findings of one level. Every change saves on its own. */
export default function U24ScanSettings({ settings, title }: { settings: U24Settings; title?: string }) {
    const labels = settings.inheritLabels ?? {};
    const gate = settings.gateModeOptions.find((option) => option.value === (settings.gateMode || ''));
    const isApplication = settings.scopeType === 'application';

    return (
        <div className="flex flex-col gap-5">
            {!settings.ignoreOnly ? (
                <Section
                    title={title ?? 'Scan rules'}
                    description={
                        settings.scopeType === 'instance'
                            ? 'Default rules for every team. A team, server, or application can use its own.'
                            : `Rules for this ${SCOPE_NAMES[settings.scopeType] ?? 'level'}. Leave a rule on the default to follow the level above.`
                    }
                    actions={!settings.canEdit ? <Badge variant="secondary">Read only</Badge> : null}
                >
                    <div className="grid gap-4 lg:grid-cols-3">
                        {isApplication ? (
                            <div className="flex items-start gap-2 lg:col-span-3">
                                <Checkbox
                                    id="u24-app-scan"
                                    checked={settings.appScanEnabled}
                                    disabled={!settings.canEdit}
                                    onCheckedChange={(checked) =>
                                        save(settings, 'app_scan_enabled', checked === true ? '1' : '0')
                                    }
                                />
                                <div className="grid gap-0.5">
                                    <Label htmlFor="u24-app-scan">Scan this application&apos;s images</Label>
                                    <p className="text-muted-foreground text-[11px]">
                                        Coolify scans the image after each deploy and shows what to fix on the Security
                                        page.
                                    </p>
                                </div>
                            </div>
                        ) : null}
                        {settings.scopeType === 'team' ? (
                            <div className="flex items-start gap-2 lg:col-span-3">
                                <Checkbox
                                    id="u24-scan-new-servers"
                                    checked={settings.scanNewServers}
                                    disabled={!settings.canEdit}
                                    onCheckedChange={(checked) =>
                                        save(settings, 'scan_new_servers', checked === true ? '1' : '0')
                                    }
                                />
                                <div className="grid gap-0.5">
                                    <Label htmlFor="u24-scan-new-servers">Scan images on new servers</Label>
                                    <p className="text-muted-foreground text-[11px]">
                                        Turn image scanning on for every server that is added to this team.
                                    </p>
                                </div>
                            </div>
                        ) : null}

                        <RuleSelect
                            id="u24-gate-mode"
                            label="Deploy gate"
                            field="gate_mode"
                            value={settings.gateMode}
                            settings={settings}
                            options={settings.gateModeOptions}
                            inheritLabel={settings.scopeType === 'instance' ? undefined : labels.gate_mode}
                            helper={gate?.description}
                        />
                        <RuleSelect
                            id="u24-on-scan-error"
                            label="When a scan fails"
                            field="on_scan_error"
                            value={settings.onScanError}
                            settings={settings}
                            options={settings.onScanErrorOptions}
                            inheritLabel={settings.scopeType === 'instance' ? undefined : labels.on_scan_error}
                        />
                        <RuleSelect
                            id="u24-count-medium"
                            label="Count medium problems"
                            field="count_medium"
                            value={settings.countMedium}
                            settings={settings}
                            options={settings.countMediumOptions}
                            inheritLabel={settings.scopeType === 'instance' ? undefined : labels.count_medium}
                            helper="Medium problems with a fix make the status Update available."
                        />
                        {isApplication && settings.isDockerImage ? (
                            <RuleSelect
                                id="u24-builds-by-team"
                                label="Image built by this team"
                                field="builds_by_team"
                                value={settings.buildsByTeam}
                                settings={settings}
                                options={[
                                    { value: '1', label: 'Yes, scan for the team' },
                                    { value: '0', label: 'No, public image' },
                                ]}
                                inheritLabel="Not set"
                            />
                        ) : null}
                    </div>
                </Section>
            ) : null}

            {settings.showsIgnores ? (
                <Section
                    title="Ignored findings"
                    description="Findings you chose to hide. They stay out of the status until they expire."
                    actions={
                        settings.showsTeamSettingsLink ? (
                            <Link
                                href="/team/image-scanning"
                                className={buttonVariants({ size: 'sm', variant: 'outline' })}
                            >
                                Team settings
                            </Link>
                        ) : null
                    }
                >
                    {settings.ignores.length === 0 ? (
                        <p className="text-muted-foreground text-[13px]">Nothing is ignored.</p>
                    ) : (
                        <div className="overflow-x-auto">
                            <table className="w-full text-left text-[13px]">
                                <thead className="text-muted-foreground text-[11px] uppercase">
                                    <tr>
                                        <th className="py-2 pr-3 font-medium">Finding</th>
                                        <th className="py-2 pr-3 font-medium">Set for</th>
                                        <th className="py-2 pr-3 font-medium">Reason</th>
                                        <th className="py-2 pr-3 font-medium">Expires</th>
                                        <th className="py-2 font-medium" />
                                    </tr>
                                </thead>
                                <tbody>
                                    {settings.ignores.map((ignore) => (
                                        <tr key={ignore.uuid} className="border-t">
                                            <td className="py-2 pr-3 font-mono text-[12px]">
                                                {ignore.vulnerabilityId ?? ignore.package}
                                            </td>
                                            <td className="py-2 pr-3">{ignore.setFor}</td>
                                            <td className="max-w-xs py-2 pr-3 break-words">{ignore.reason}</td>
                                            <td className="py-2 pr-3 whitespace-nowrap">
                                                {ignore.expiresAt || 'Never'}
                                            </td>
                                            <td className="py-2 text-right">
                                                {ignore.action === 'remove' ? (
                                                    <Button
                                                        size="sm"
                                                        variant="outline"
                                                        onClick={() =>
                                                            router.delete(
                                                                `/image-scan/settings/${settings.scopeType}/${settings.scopeKey}/ignores/${ignore.uuid}`,
                                                                { preserveScroll: true },
                                                            )
                                                        }
                                                    >
                                                        Remove
                                                    </Button>
                                                ) : null}
                                                {ignore.action === 'team-link' ? (
                                                    <Link
                                                        href="/team/image-scanning"
                                                        className="text-primary text-[12px]"
                                                    >
                                                        Manage in team settings
                                                    </Link>
                                                ) : null}
                                            </td>
                                        </tr>
                                    ))}
                                </tbody>
                            </table>
                        </div>
                    )}
                </Section>
            ) : null}
        </div>
    );
}
