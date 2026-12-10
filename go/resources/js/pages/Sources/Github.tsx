import { Link, router } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import {
    DeleteSource,
    NewSecretNotice,
    ResourcesTable,
    SharedNotice,
    SourceHeader,
} from '@/components/sources/SourceParts';
import type { SourceKey, SourceOption, SourceResource } from '@/components/sources/types';
import { CheckField, SelectField, Section, TextField } from '@/components/settings/fields';
import { postJSON } from '@/components/shared/u11-http';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';
import { cn } from '@/lib/utils';

interface GithubSource {
    uuid: string;
    name: string;
    displayName: string;
    organization: string;
    apiUrl: string;
    htmlUrl: string;
    customUser: string;
    customPort: number;
    appId: number | null;
    installationId: number | null;
    installationAccount: string;
    clientId: string;
    clientSecretSet: boolean;
    webhookSecretSet: boolean;
    isSystemWide: boolean;
    isPublic: boolean;
    isConnected: boolean;
    ownTeam: boolean;
    privateKeyId: number | null;
    contents: string;
    metadata: string;
    pullRequests: string;
    deployments: string;
    organizationSelfHostedRunners: string;
    actions: string;
    webhookEvents: string[];
}

interface Registration {
    endpointOptions: SourceOption[];
    webhookEndpoint: string;
    canChooseEndpoint: boolean;
    hasPublicEndpoint: boolean;
    previews: boolean;
    deploymentStatus: boolean;
    runners: boolean;
}

interface Props {
    shell: Shell;
    source: GithubSource;
    activeTab: 'general' | 'permissions' | 'resources' | 'danger';
    canUpdate: boolean;
    canDelete: boolean;
    canMakeSystemWide: boolean;
    isCloud: boolean;
    privateKeys: SourceKey[];
    resources: SourceResource[];
    missingDeployment: string[] | null;
    missingRunner: string[] | null;
    permissionsUrl: string;
    settingsUrl: string;
    installUrl: string;
    registration?: Registration;
}

const tabs = [
    { id: 'general', label: 'General', suffix: '' },
    { id: 'permissions', label: 'Permissions', suffix: '/permissions' },
    { id: 'resources', label: 'Resources', suffix: '/resources' },
    { id: 'danger', label: 'Danger zone', suffix: '/danger' },
] as const;

export default function Github(props: Props) {
    const { shell, source, activeTab, canUpdate } = props;
    const base = `/source/github/${source.uuid}`;
    const registered = source.appId !== null;

    return (
        <AppShell shell={shell} title={source.name} breadcrumb={[{ label: 'Sources', href: '/sources' }]}>
            <div className="flex flex-col gap-5">
                <SourceHeader
                    title={source.name}
                    subtitle={
                        source.installationAccount
                            ? `GitHub App installed on ${source.installationAccount}`
                            : 'GitHub App source'
                    }
                    badge={
                        <>
                            {source.isSystemWide ? (
                                <Badge variant="outline" className="text-[10px]">
                                    System wide
                                </Badge>
                            ) : null}
                            <Badge variant={source.isConnected ? 'secondary' : 'outline'} className="text-[10px]">
                                {source.isConnected ? 'Connected' : 'Setup incomplete'}
                            </Badge>
                        </>
                    }
                />
                <SharedNotice ownTeam={source.ownTeam} isSystemWide={source.isSystemWide} />
                <NewSecretNotice />

                {registered ? (
                    <nav aria-label="Source sections" className="flex gap-1 overflow-x-auto border-b">
                        {tabs.map((tab) => (
                            <Link
                                key={tab.id}
                                href={base + tab.suffix}
                                aria-current={activeTab === tab.id ? 'page' : undefined}
                                className={cn(
                                    '-mb-px border-b-2 px-3 py-2 text-[13px] whitespace-nowrap',
                                    activeTab === tab.id
                                        ? 'border-foreground font-medium'
                                        : 'text-muted-foreground hover:text-foreground border-transparent',
                                )}
                            >
                                {tab.label}
                            </Link>
                        ))}
                    </nav>
                ) : null}

                {!registered ? (
                    canUpdate && props.registration ? (
                        <Registration {...props} registration={props.registration} />
                    ) : (
                        <Alert>
                            <AlertTitle>Registration not finished</AlertTitle>
                            <AlertDescription>
                                This GitHub App is not registered with GitHub yet. A team admin finishes the setup.
                            </AlertDescription>
                        </Alert>
                    )
                ) : activeTab === 'general' ? (
                    <General {...props} />
                ) : activeTab === 'permissions' ? (
                    <Permissions {...props} />
                ) : activeTab === 'resources' ? (
                    <Section title="Resources" description="Applications that deploy from this GitHub App.">
                        <div className="-m-4">
                            <ResourcesTable resources={props.resources} repository />
                        </div>
                    </Section>
                ) : (
                    <Section title="Danger zone" description="Deleting a source cannot be undone.">
                        <div className="flex flex-wrap items-center justify-between gap-3">
                            <p className="text-muted-foreground text-[12px]">
                                Delete this source from Coolify. The App stays registered on GitHub.
                            </p>
                            <DeleteSource
                                name={source.name}
                                label="GitHub App"
                                path={base}
                                canDelete={props.canDelete}
                            />
                        </div>
                    </Section>
                )}
            </div>
        </AppShell>
    );
}

function Registration({ source, registration }: Props & { registration: Registration }) {
    const base = `/source/github/${source.uuid}`;
    const [endpoint, setEndpoint] = useState(registration.webhookEndpoint);
    const [custom, setCustom] = useState(false);
    const [customEndpoint, setCustomEndpoint] = useState('');
    const [previews, setPreviews] = useState(registration.previews);
    const [deployments, setDeployments] = useState(registration.deploymentStatus);
    const [runners, setRunners] = useState(registration.runners);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    async function register(event: FormEvent) {
        event.preventDefault();
        setBusy(true);
        setError('');
        const result = await postJSON<{ action?: string; manifest?: string; message?: string }>(`${base}/manifest`, {
            webhookEndpoint: endpoint,
            useCustomWebhookEndpoint: custom,
            customWebhookEndpoint: customEndpoint,
            previewDeploymentPermissions: previews,
            deploymentStatusPermissions: deployments,
            githubRunners: runners,
        });
        if (!result.ok || !result.data?.action || !result.data.manifest) {
            setBusy(false);
            setError(result.data?.message ?? 'Could not prepare the GitHub App manifest.');

            return;
        }
        // GitHub reads the manifest from a form post made by the browser.
        const form = document.createElement('form');
        form.method = 'post';
        form.action = result.data.action;
        const field = document.createElement('input');
        field.type = 'hidden';
        field.name = 'manifest';
        field.value = result.data.manifest;
        form.appendChild(field);
        document.body.appendChild(form);
        form.submit();
    }

    return (
        <div className="grid gap-5 lg:grid-cols-2">
            <Section
                title="Register automatically"
                description="Coolify sends a manifest to GitHub and stores the credentials GitHub returns."
            >
                <form onSubmit={register} className="flex flex-col gap-4">
                    {registration.canChooseEndpoint ? (
                        <div className="grid gap-3">
                            {custom ? (
                                <TextField
                                    id="u22-custom-endpoint"
                                    label="Webhook endpoint"
                                    value={customEndpoint}
                                    placeholder="https://coolify.example.com"
                                    helper="GitHub must be able to reach this address."
                                    onChange={setCustomEndpoint}
                                />
                            ) : (
                                <SelectField
                                    id="u22-endpoint"
                                    label="Webhook endpoint"
                                    value={endpoint}
                                    options={registration.endpointOptions}
                                    helper="The address GitHub sends push events to."
                                    onChange={setEndpoint}
                                />
                            )}
                            <CheckField
                                id="u22-custom"
                                label="Use a custom endpoint"
                                checked={custom}
                                onChange={setCustom}
                            />
                        </div>
                    ) : null}
                    {registration.canChooseEndpoint && !registration.hasPublicEndpoint ? (
                        <Alert>
                            <AlertTitle>No public address</AlertTitle>
                            <AlertDescription>
                                Set an instance domain or a public IP in Settings so GitHub can reach this instance.
                            </AlertDescription>
                        </Alert>
                    ) : null}
                    <CheckField
                        id="u22-prev"
                        label="Pull request previews"
                        helper="Pull requests: write"
                        checked={previews}
                        onChange={setPreviews}
                    />
                    <CheckField
                        id="u22-deploy"
                        label="Deployment status"
                        helper="Deployments: write"
                        checked={deployments}
                        onChange={setDeployments}
                    />
                    {source.organization ? (
                        <CheckField
                            id="u22-run"
                            label="GitHub Actions runners"
                            helper="Organization self-hosted runners and Actions: write"
                            checked={runners}
                            onChange={setRunners}
                        />
                    ) : null}
                    {error ? <p className="text-destructive-foreground text-[12px]">{error}</p> : null}
                    <div>
                        <Button type="submit" disabled={busy}>
                            Register with GitHub
                        </Button>
                    </div>
                </form>
            </Section>
            <Section
                title="Enter the details by hand"
                description="Register the App on GitHub yourself, then paste its App ID, keys and secrets here."
            >
                <Button type="button" variant="outline" onClick={() => router.post(`${base}/manual`)}>
                    Continue manually
                </Button>
            </Section>
        </div>
    );
}

function General({ source, canUpdate, canMakeSystemWide, isCloud, privateKeys, installUrl, settingsUrl }: Props) {
    const base = `/source/github/${source.uuid}`;
    const [data, setData] = useState({
        name: source.name,
        organization: source.organization,
        apiUrl: source.apiUrl,
        htmlUrl: source.htmlUrl,
        customUser: source.customUser,
        customPort: String(source.customPort),
        appId: source.appId === null ? '' : String(source.appId),
        installationId: source.installationId === null ? '' : String(source.installationId),
        clientId: source.clientId,
        clientSecret: '',
        webhookSecret: '',
        isSystemWide: source.isSystemWide,
        privateKeyId: source.privateKeyId === null ? '' : String(source.privateKeyId),
    });
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [processing, setProcessing] = useState(false);
    const set = (key: keyof typeof data) => (value: string | boolean) =>
        setData((current) => ({ ...current, [key]: value }));
    const keyOptions = [
        { value: '', label: 'Select a private key' },
        ...privateKeys.map((key) => ({ value: String(key.id), label: key.name })),
    ];

    function save(event: FormEvent) {
        event.preventDefault();
        router.patch(
            base,
            {
                ...data,
                customPort: Number(data.customPort) || 0,
                appId: data.appId === '' ? null : Number(data.appId),
                installationId: data.installationId === '' ? null : Number(data.installationId),
                privateKeyId: data.privateKeyId === '' ? null : Number(data.privateKeyId),
            },
            {
                preserveScroll: true,
                onStart: () => setProcessing(true),
                onFinish: () => setProcessing(false),
                onError: (next) => setErrors(next),
                onSuccess: () => setErrors({}),
            },
        );
    }

    return (
        <div className="flex flex-col gap-5">
            {!source.isConnected && canUpdate ? (
                <Alert>
                    <AlertTitle>Install the App on your repositories</AlertTitle>
                    <AlertDescription>
                        <p>
                            The App is registered. Choose the account and repositories it can read, then GitHub brings
                            you back here.
                        </p>
                        {installUrl ? (
                            <a href={installUrl} className={buttonVariants({ size: 'sm' })}>
                                Install repositories on GitHub
                            </a>
                        ) : null}
                    </AlertDescription>
                </Alert>
            ) : null}

            <form onSubmit={save}>
                <Section
                    title="General"
                    description="Where this GitHub App lives and the credentials Coolify uses with it."
                    actions={
                        canUpdate ? (
                            <>
                                <Button
                                    type="button"
                                    variant="outline"
                                    size="sm"
                                    onClick={() => router.post(`${base}/test-connection`)}
                                >
                                    Test connection
                                </Button>
                                <a
                                    href={settingsUrl}
                                    target="_blank"
                                    rel="noreferrer"
                                    className={buttonVariants({ variant: 'outline', size: 'sm' })}
                                >
                                    GitHub settings
                                </a>
                            </>
                        ) : null
                    }
                    footer={
                        canUpdate ? (
                            <Button type="submit" size="sm" disabled={processing}>
                                Save
                            </Button>
                        ) : null
                    }
                >
                    <div className="grid gap-4 sm:grid-cols-2">
                        <TextField
                            id="g-name"
                            label="Name"
                            value={data.name}
                            error={errors.name}
                            disabled={!canUpdate}
                            onChange={set('name')}
                        />
                        <TextField
                            id="g-org"
                            label="Organization"
                            value={data.organization}
                            error={errors.organization}
                            disabled={!canUpdate}
                            onChange={set('organization')}
                        />
                        <TextField
                            id="g-html"
                            label="HTML URL"
                            value={data.htmlUrl}
                            error={errors.htmlUrl}
                            disabled={!canUpdate}
                            onChange={set('htmlUrl')}
                        />
                        <TextField
                            id="g-api"
                            label="API URL"
                            value={data.apiUrl}
                            error={errors.apiUrl}
                            disabled={!canUpdate}
                            onChange={set('apiUrl')}
                        />
                        <TextField
                            id="g-user"
                            label="Git user"
                            value={data.customUser}
                            error={errors.customUser}
                            disabled={!canUpdate}
                            onChange={set('customUser')}
                        />
                        <TextField
                            id="g-port"
                            label="SSH port"
                            value={data.customPort}
                            error={errors.customPort}
                            disabled={!canUpdate}
                            onChange={set('customPort')}
                        />
                        {canUpdate ? (
                            <>
                                <TextField
                                    id="g-appid"
                                    label="App ID"
                                    value={data.appId}
                                    error={errors.appId}
                                    onChange={set('appId')}
                                />
                                <TextField
                                    id="g-installation"
                                    label="Installation ID"
                                    value={data.installationId}
                                    error={errors.installationId}
                                    onChange={set('installationId')}
                                />
                                <TextField
                                    id="g-client"
                                    label="Client ID"
                                    value={data.clientId}
                                    error={errors.clientId}
                                    onChange={set('clientId')}
                                />
                                <TextField
                                    id="g-secret"
                                    label="Client secret"
                                    type="password"
                                    autoComplete="off"
                                    value={data.clientSecret}
                                    placeholder={source.clientSecretSet ? 'Set. Leave empty to keep it.' : ''}
                                    error={errors.clientSecret}
                                    onChange={set('clientSecret')}
                                />
                                <TextField
                                    id="g-webhook"
                                    label="Webhook secret"
                                    type="password"
                                    autoComplete="off"
                                    value={data.webhookSecret}
                                    placeholder={source.webhookSecretSet ? 'Set. Leave empty to keep it.' : ''}
                                    error={errors.webhookSecret}
                                    onChange={set('webhookSecret')}
                                />
                                <SelectField
                                    id="g-key"
                                    label="Private key"
                                    value={data.privateKeyId}
                                    options={keyOptions}
                                    error={errors.privateKeyId}
                                    helper="An RSA key in PEM format, as GitHub gives it."
                                    onChange={set('privateKeyId')}
                                />
                            </>
                        ) : null}
                    </div>
                    {canUpdate && (canMakeSystemWide || source.isSystemWide) && !isCloud ? (
                        <div className="mt-4">
                            <CheckField
                                id="g-system"
                                label="System wide"
                                helper="Every team on this instance can use this source."
                                checked={data.isSystemWide}
                                onChange={set('isSystemWide')}
                            />
                        </div>
                    ) : null}
                </Section>
            </form>
        </div>
    );
}

function Permissions({ source, canUpdate, missingDeployment, missingRunner, permissionsUrl }: Props) {
    const base = `/source/github/${source.uuid}`;
    const rows: [string, string][] = [
        ['Contents', source.contents],
        ['Metadata', source.metadata],
        ['Pull requests', source.pullRequests],
        ['Deployments', source.deployments],
        ['Self-hosted runners', source.organizationSelfHostedRunners],
        ['Actions', source.actions],
    ];

    return (
        <div className="flex flex-col gap-5">
            {missingDeployment && missingDeployment.length > 0 ? (
                <Alert>
                    <AlertTitle>Deployment status is unavailable</AlertTitle>
                    <AlertDescription>Missing: {missingDeployment.join(', ')}</AlertDescription>
                </Alert>
            ) : null}
            {missingRunner && missingRunner.length > 0 ? (
                <Alert>
                    <AlertTitle>GitHub Actions runners are unavailable</AlertTitle>
                    <AlertDescription>Missing: {missingRunner.join(', ')}</AlertDescription>
                </Alert>
            ) : null}
            <Section
                title="Permissions"
                description="What GitHub granted this App, as of the last check."
                actions={
                    canUpdate ? (
                        <>
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                onClick={() => router.post(`${base}/check-permissions`)}
                            >
                                Refetch permissions
                            </Button>
                            <a
                                href={permissionsUrl}
                                target="_blank"
                                rel="noreferrer"
                                className={buttonVariants({ variant: 'outline', size: 'sm' })}
                            >
                                Update on GitHub
                            </a>
                        </>
                    ) : null
                }
            >
                <dl className="grid gap-3 sm:grid-cols-2">
                    {rows.map(([label, value]) => (
                        <div key={label} className="flex items-center justify-between gap-3 border-b pb-2">
                            <dt className="text-[13px]">{label}</dt>
                            <dd className="text-muted-foreground text-[12px]">{value || 'Not granted'}</dd>
                        </div>
                    ))}
                </dl>
                <div className="mt-4">
                    <p className="text-muted-foreground text-[11px]">Webhook events</p>
                    <div className="mt-1.5 flex flex-wrap gap-1.5">
                        {source.webhookEvents.length === 0 ? (
                            <span className="text-muted-foreground text-[12px]">None recorded</span>
                        ) : (
                            source.webhookEvents.map((event) => (
                                <Badge key={event} variant="outline" className="text-[10px]">
                                    {event}
                                </Badge>
                            ))
                        )}
                    </div>
                </div>
            </Section>
        </div>
    );
}
