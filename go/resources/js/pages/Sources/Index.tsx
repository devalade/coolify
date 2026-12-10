import { Link, useForm } from '@inertiajs/react';
import { GitBranch, Plus } from 'lucide-react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { CheckField, SelectField, TextField } from '@/components/settings/fields';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';

type Provider = 'github' | 'gitlab' | 'gitea';

interface Source {
    type: Provider;
    uuid: string;
    name: string;
    provider: string;
    account: string;
    connected: boolean;
    isSystemWide: boolean;
    ownTeam: boolean;
    href: string;
}

interface Props {
    shell: Shell;
    sources: Source[];
    canCreate: boolean;
    canMakeSystemWide: boolean;
    defaults: { githubName: string; gitlabName: string; giteaName: string };
}

interface Preset {
    value: string;
    label: string;
    htmlUrl: string;
    apiUrl: string;
}

const giteaPresets: Preset[] = [
    { value: 'gitea', label: 'Gitea (gitea.com)', htmlUrl: 'https://gitea.com', apiUrl: 'https://gitea.com/api/v1' },
    { value: 'codeberg', label: 'Codeberg', htmlUrl: 'https://codeberg.org', apiUrl: 'https://codeberg.org/api/v1' },
    { value: 'custom', label: 'Self-hosted Gitea or Forgejo', htmlUrl: '', apiUrl: '' },
];

const providerLabels: Record<Provider, string> = { github: 'GitHub App', gitlab: 'GitLab', gitea: 'Gitea / Forgejo' };

interface CreateForm {
    name: string;
    organization: string;
    groupName: string;
    htmlUrl: string;
    apiUrl: string;
    customUser: string;
    customPort: string;
    isSystemWide: boolean;
    useForPullRequestPreviews: boolean;
    useForGithubRunners: boolean;
}

function CreateDialog({
    provider,
    name,
    canMakeSystemWide,
    onClose,
}: {
    provider: Provider;
    name: string;
    canMakeSystemWide: boolean;
    onClose: () => void;
}) {
    const initial = {
        github: { htmlUrl: 'https://github.com', apiUrl: 'https://api.github.com' },
        gitlab: { htmlUrl: 'https://gitlab.com', apiUrl: 'https://gitlab.com/api/v4' },
        gitea: { htmlUrl: giteaPresets[0].htmlUrl, apiUrl: giteaPresets[0].apiUrl },
    }[provider];
    const form = useForm<CreateForm>({
        name,
        organization: '',
        groupName: '',
        htmlUrl: initial.htmlUrl,
        apiUrl: initial.apiUrl,
        customUser: 'git',
        customPort: '22',
        isSystemWide: false,
        useForPullRequestPreviews: true,
        useForGithubRunners: false,
    });
    const [preset, setPreset] = useState('gitea');
    const errors = form.errors as Record<string, string | undefined>;

    function submit(event: FormEvent) {
        event.preventDefault();
        form.transform((data) => ({ ...data, customPort: Number(data.customPort) || 0 }));
        form.post(`/sources/${provider}`, { onSuccess: onClose });
    }

    function choosePreset(value: string) {
        setPreset(value);
        const selected = giteaPresets.find((item) => item.value === value);
        if (selected && selected.value !== 'custom') {
            form.setData((data) => ({ ...data, htmlUrl: selected.htmlUrl, apiUrl: selected.apiUrl }));
        }
    }

    return (
        <Dialog open onOpenChange={(open) => (open ? undefined : onClose())}>
            <DialogContent className="max-h-[85vh] overflow-y-auto sm:max-w-2xl">
                <DialogHeader>
                    <DialogTitle>New {providerLabels[provider]} source</DialogTitle>
                    <DialogDescription>
                        {provider === 'github'
                            ? 'Register a GitHub App that Coolify uses to clone private repositories and receive webhooks.'
                            : 'Add the server, then connect it with an OAuth application on the next page.'}
                    </DialogDescription>
                </DialogHeader>
                <form onSubmit={submit} className="flex flex-col gap-4">
                    <div className="grid gap-4 sm:grid-cols-2">
                        <TextField
                            id="u22-name"
                            label="Name"
                            value={form.data.name}
                            error={errors.name}
                            onChange={(value) => form.setData('name', value)}
                        />
                        {provider === 'gitea' ? (
                            <SelectField
                                id="u22-preset"
                                label="Provider"
                                value={preset}
                                options={giteaPresets}
                                onChange={choosePreset}
                            />
                        ) : null}
                        {provider === 'github' ? (
                            <TextField
                                id="u22-organization"
                                label="Organization (optional)"
                                value={form.data.organization}
                                error={errors.organization}
                                placeholder="Acme Inc"
                                helper="Leave empty to register the App on your personal account."
                                onChange={(value) => form.setData('organization', value)}
                            />
                        ) : null}
                        {provider === 'gitlab' ? (
                            <TextField
                                id="u22-group"
                                label="Group name (optional)"
                                value={form.data.groupName}
                                error={errors.groupName}
                                onChange={(value) => form.setData('groupName', value)}
                            />
                        ) : null}
                        {provider === 'gitea' ? (
                            <TextField
                                id="u22-organization"
                                label="Organization (optional)"
                                value={form.data.organization}
                                error={errors.organization}
                                onChange={(value) => form.setData('organization', value)}
                            />
                        ) : null}
                        <TextField
                            id="u22-html"
                            label="HTML URL"
                            value={form.data.htmlUrl}
                            error={errors.htmlUrl}
                            onChange={(value) => form.setData('htmlUrl', value)}
                        />
                        <TextField
                            id="u22-api"
                            label="API URL"
                            value={form.data.apiUrl}
                            error={errors.apiUrl}
                            onChange={(value) => form.setData('apiUrl', value)}
                        />
                        <TextField
                            id="u22-user"
                            label="Git user"
                            value={form.data.customUser}
                            error={errors.customUser}
                            onChange={(value) => form.setData('customUser', value)}
                        />
                        <TextField
                            id="u22-port"
                            label="SSH port"
                            value={form.data.customPort}
                            error={errors.customPort}
                            onChange={(value) => form.setData('customPort', value)}
                        />
                    </div>
                    {provider === 'github' ? (
                        <div className="grid gap-3">
                            <CheckField
                                id="u22-previews"
                                label="Pull request previews"
                                helper="Ask GitHub for the permission to comment on pull requests."
                                checked={form.data.useForPullRequestPreviews}
                                onChange={(value) => form.setData('useForPullRequestPreviews', value)}
                            />
                            <CheckField
                                id="u22-runners"
                                label="GitHub Actions runners"
                                helper="Needs an organization. Asks GitHub for the self-hosted runner permissions."
                                checked={form.data.useForGithubRunners}
                                onChange={(value) => form.setData('useForGithubRunners', value)}
                            />
                            {errors.useForGithubRunners ? (
                                <p className="text-destructive-foreground text-[11px]">{errors.useForGithubRunners}</p>
                            ) : null}
                        </div>
                    ) : null}
                    {canMakeSystemWide ? (
                        <div>
                            <CheckField
                                id="u22-system-wide"
                                label="System wide"
                                helper="Every team on this instance can use this source. Anyone on those teams can read it."
                                checked={form.data.isSystemWide}
                                onChange={(value) => form.setData('isSystemWide', value)}
                            />
                        </div>
                    ) : null}
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={onClose}>
                            Cancel
                        </Button>
                        <Button type="submit" disabled={form.processing}>
                            Continue
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}

export default function SourcesIndex({ shell, sources, canCreate, canMakeSystemWide, defaults }: Props) {
    const [creating, setCreating] = useState<Provider | null>(null);
    const [search, setSearch] = useState('');
    const query = search.trim().toLowerCase();
    const visible = sources.filter((source) =>
        `${source.name} ${source.provider} ${source.account}`.toLowerCase().includes(query),
    );
    const defaultName = { github: defaults.githubName, gitlab: defaults.gitlabName, gitea: defaults.giteaName };

    return (
        <AppShell shell={shell} title="Sources">
            <div className="flex flex-col gap-5">
                <header className="flex flex-wrap items-start justify-between gap-3">
                    <div>
                        <h1 className="text-xl font-semibold tracking-tight">Sources</h1>
                        <p className="text-muted-foreground text-[13px]">
                            Git providers Coolify uses to clone private repositories and get push events.
                        </p>
                    </div>
                    {canCreate ? (
                        <DropdownMenu>
                            <DropdownMenuTrigger className={buttonVariants({ size: 'sm' })}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                New source
                            </DropdownMenuTrigger>
                            <DropdownMenuContent align="end">
                                <DropdownMenuItem onClick={() => setCreating('github')}>GitHub App</DropdownMenuItem>
                                <DropdownMenuItem onClick={() => setCreating('gitlab')}>GitLab</DropdownMenuItem>
                                <DropdownMenuItem onClick={() => setCreating('gitea')}>
                                    Gitea / Forgejo
                                </DropdownMenuItem>
                            </DropdownMenuContent>
                        </DropdownMenu>
                    ) : null}
                </header>

                <section className="bg-card rounded-xl border">
                    {sources.length > 0 ? (
                        <div className="border-b p-3">
                            <Input
                                type="search"
                                value={search}
                                placeholder="Search sources"
                                aria-label="Search sources"
                                className="max-w-sm"
                                onChange={(event) => setSearch(event.target.value)}
                            />
                        </div>
                    ) : null}
                    {visible.length === 0 ? (
                        <div className="flex min-h-40 flex-col items-center justify-center p-6 text-center">
                            <GitBranch aria-hidden="true" className="text-muted-foreground/60 size-6" />
                            <h2 className="mt-3 text-[13px] font-semibold">
                                {sources.length === 0 ? 'No sources yet' : 'No source matches the search'}
                            </h2>
                            <p className="text-muted-foreground mt-1 max-w-sm text-[12px]">
                                {sources.length === 0
                                    ? 'Add a GitHub App, GitLab or Gitea source to deploy from private repositories.'
                                    : 'Try another name or provider.'}
                            </p>
                        </div>
                    ) : (
                        <ul className="divide-y">
                            {visible.map((source) => (
                                <li key={`${source.type}-${source.uuid}`}>
                                    <Link
                                        href={source.href}
                                        className="hover:bg-accent/40 flex min-h-14 flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5"
                                    >
                                        <div className="min-w-0 flex-1">
                                            <h3 className="truncate text-[13px] font-semibold">{source.name}</h3>
                                            <p className="text-muted-foreground truncate text-[12px]">
                                                {source.provider}
                                                {source.account ? ` · ${source.account}` : ''}
                                            </p>
                                        </div>
                                        <div className="flex flex-wrap items-center gap-1.5">
                                            {source.isSystemWide ? (
                                                <Badge variant="outline" className="text-[10px]">
                                                    System wide
                                                </Badge>
                                            ) : null}
                                            {source.ownTeam ? null : (
                                                <Badge variant="outline" className="text-[10px]">
                                                    Read only
                                                </Badge>
                                            )}
                                            <Badge
                                                variant={source.connected ? 'secondary' : 'outline'}
                                                className="text-[10px]"
                                            >
                                                {source.connected ? 'Connected' : 'Setup incomplete'}
                                            </Badge>
                                        </div>
                                    </Link>
                                </li>
                            ))}
                        </ul>
                    )}
                </section>
            </div>

            {creating ? (
                <CreateDialog
                    key={creating}
                    provider={creating}
                    name={defaultName[creating]}
                    canMakeSystemWide={canMakeSystemWide}
                    onClose={() => setCreating(null)}
                />
            ) : null}
        </AppShell>
    );
}
