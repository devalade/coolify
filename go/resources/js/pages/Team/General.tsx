import { useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import TeamTabs, { type TeamNav } from '@/components/team/TeamTabs';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface Props {
    shell: Shell;
    nav: TeamNav;
    team: {
        id: number;
        name: string;
        description: string;
        isMcpServerEnabled: boolean;
        isBuildServerFallbackEnabled: boolean;
        isTwoFactorRequired: boolean;
    };
    canUpdate: boolean;
    hasTwoFactor: boolean;
}

interface GeneralForm {
    name: string;
    description: string;
    isMcpServerEnabled: boolean;
    isBuildServerFallbackEnabled: boolean;
    isTwoFactorRequired: boolean;
}

export default function General({ shell, nav, team, canUpdate, hasTwoFactor }: Props) {
    const form = useForm<GeneralForm>({
        name: team.name,
        description: team.description,
        isMcpServerEnabled: team.isMcpServerEnabled,
        isBuildServerFallbackEnabled: team.isBuildServerFallbackEnabled,
        isTwoFactorRequired: team.isTwoFactorRequired,
    });

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.patch('/team', { preserveScroll: true });
    };

    return (
        <AppShell shell={shell} title="Team">
            <div className="flex flex-col gap-5">
                <TeamTabs active="general" nav={nav} />

                <form onSubmit={submit} className="bg-card rounded-xl border">
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">General</h2>
                        <p className="text-muted-foreground text-[11px]">
                            Manage this team&apos;s identity and shared API access.
                        </p>
                    </header>

                    <div className="grid gap-4 p-4 lg:grid-cols-2">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u18-team-name">Name</Label>
                            <Input
                                id="u18-team-name"
                                value={form.data.name}
                                disabled={!canUpdate}
                                onChange={(event) => form.setData('name', event.target.value)}
                            />
                            {form.errors.name ? (
                                <p className="text-destructive-foreground text-[11px]">{form.errors.name}</p>
                            ) : null}
                        </div>
                        <div className="grid gap-1.5">
                            <Label htmlFor="u18-team-description">Description</Label>
                            <Input
                                id="u18-team-description"
                                value={form.data.description}
                                disabled={!canUpdate}
                                onChange={(event) => form.setData('description', event.target.value)}
                            />
                            {form.errors.description ? (
                                <p className="text-destructive-foreground text-[11px]">{form.errors.description}</p>
                            ) : null}
                        </div>

                        <ChoiceField
                            id="u18-team-mcp"
                            label="MCP server"
                            helper="Controls whether this team's API tokens can use the instance MCP endpoint."
                            disabled={!canUpdate}
                            value={form.data.isMcpServerEnabled}
                            onChange={(value) => form.setData('isMcpServerEnabled', value)}
                            options={[
                                { value: false, label: 'Disabled for this team' },
                                { value: true, label: 'Enabled for this team' },
                            ]}
                        />
                        <ChoiceField
                            id="u18-team-fallback"
                            label="Build server fallback"
                            helper="Controls what happens when an application uses a dedicated build server, but no usable build server is available."
                            disabled={!canUpdate}
                            value={form.data.isBuildServerFallbackEnabled}
                            onChange={(value) => form.setData('isBuildServerFallbackEnabled', value)}
                            options={[
                                { value: true, label: 'Build on the deployment server' },
                                { value: false, label: 'Fail the deployment' },
                            ]}
                        />
                        <ChoiceField
                            id="u18-team-2fa"
                            label="Two-factor authentication"
                            helper={
                                hasTwoFactor
                                    ? 'When required, members without two-factor authentication must configure it before they can use this team.'
                                    : 'Enable two-factor authentication on your profile before you require it for the team.'
                            }
                            disabled={!canUpdate}
                            value={form.data.isTwoFactorRequired}
                            onChange={(value) => form.setData('isTwoFactorRequired', value)}
                            options={[
                                { value: false, label: 'Optional for members' },
                                { value: true, label: 'Required for all members' },
                            ]}
                        />
                    </div>

                    {canUpdate ? (
                        <footer className="flex justify-end border-t px-4 py-3">
                            <Button type="submit" size="sm" disabled={form.processing}>
                                Save
                            </Button>
                        </footer>
                    ) : null}
                </form>
            </div>
        </AppShell>
    );
}

function ChoiceField({
    id,
    label,
    helper,
    disabled,
    value,
    options,
    onChange,
}: {
    id: string;
    label: string;
    helper: string;
    disabled: boolean;
    value: boolean;
    options: { value: boolean; label: string }[];
    onChange: (value: boolean) => void;
}) {
    return (
        <div className="grid gap-1.5 lg:col-span-2">
            <Label htmlFor={id}>{label}</Label>
            <select
                id={id}
                value={String(value)}
                disabled={disabled}
                onChange={(event) => onChange(event.target.value === 'true')}
                className="border-input h-9 rounded-md border bg-transparent px-3 text-sm disabled:opacity-50"
            >
                {options.map((option) => (
                    <option key={String(option.value)} value={String(option.value)}>
                        {option.label}
                    </option>
                ))}
            </select>
            <p className="text-muted-foreground text-[11px]">{helper}</p>
        </div>
    );
}
