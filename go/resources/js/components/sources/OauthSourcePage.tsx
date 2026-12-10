import { router } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { CheckField, Section, SelectField, TextField } from '@/components/settings/fields';
import { Badge } from '@/components/ui/badge';
import { Button, buttonVariants } from '@/components/ui/button';

import {
    ConnectionBadge,
    DeleteSource,
    NewSecretNotice,
    ResourcesTable,
    SharedNotice,
    SourceHeader,
} from './SourceParts';
import type { EndpointChoice, SourceKey, SourceResource } from './types';

export interface OauthSource {
    uuid: string;
    name: string;
    apiUrl: string;
    htmlUrl: string;
    customUser: string;
    customPort: number;
    clientId: string;
    clientSecretSet: boolean;
    webhookTokenSet?: boolean;
    webhookSecretSet?: boolean;
    groupName?: string;
    organization?: string;
    isSystemWide: boolean;
    isPublic: boolean;
    isConnected: boolean;
    ownTeam: boolean;
    privateKeyId: number | null;
}

export interface OauthProps {
    shell: Shell;
    source: OauthSource;
    canUpdate: boolean;
    canDelete: boolean;
    canMakeSystemWide: boolean;
    isCloud: boolean;
    privateKeys: SourceKey[];
    resources: SourceResource[];
    endpoints: EndpointChoice;
    redirectUri: string;
    webhookUrl: string;
    oauthUrl: string;
}

interface Provider {
    kind: 'gitlab' | 'gitea';
    label: string;
    appName: string;
    redirectHelp: string;
    scopes: string;
    secretLabel: string;
}

/** The page of a GitLab or Gitea source: setup steps until connected, then the settings. */
export default function OauthSourcePage({ provider, ...props }: OauthProps & { provider: Provider }) {
    const { shell, source, canUpdate } = props;
    const base = `/source/${provider.kind}/${source.uuid}`;
    const secretSet = provider.kind === 'gitlab' ? source.webhookTokenSet === true : source.webhookSecretSet === true;
    const grouping = provider.kind === 'gitlab' ? (source.groupName ?? '') : (source.organization ?? '');
    const [data, setData] = useState({
        name: source.name,
        apiUrl: source.apiUrl,
        htmlUrl: source.htmlUrl,
        customUser: source.customUser,
        customPort: String(source.customPort),
        clientId: source.clientId,
        clientSecret: '',
        grouping,
        isSystemWide: source.isSystemWide,
        privateKeyId: source.privateKeyId === null ? '' : String(source.privateKeyId),
        webhookEndpoint: props.endpoints.selected,
        useCustomWebhookEndpoint: props.endpoints.useCustom,
        customWebhookEndpoint: props.endpoints.custom,
    });
    const [errors, setErrors] = useState<Record<string, string>>({});
    const [processing, setProcessing] = useState(false);
    const set = (key: keyof typeof data) => (value: string | boolean) =>
        setData((current) => ({ ...current, [key]: value }));
    const keyOptions = [
        { value: '', label: 'No private key' },
        ...props.privateKeys.map((key) => ({ value: String(key.id), label: key.name })),
    ];

    function save(event: FormEvent) {
        event.preventDefault();
        const { grouping: groupingValue, ...rest } = data;
        router.patch(
            base,
            {
                ...rest,
                customPort: Number(data.customPort) || 0,
                privateKeyId: data.privateKeyId === '' ? null : Number(data.privateKeyId),
                ...(provider.kind === 'gitlab' ? { groupName: groupingValue } : { organization: groupingValue }),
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
        <AppShell shell={shell} title={source.name} breadcrumb={[{ label: 'Sources', href: '/sources' }]}>
            <div className="flex flex-col gap-5">
                <SourceHeader
                    title={source.name}
                    subtitle={`${provider.label} source on ${source.htmlUrl}`}
                    badge={
                        <>
                            {source.isSystemWide ? (
                                <Badge variant="outline" className="text-[10px]">
                                    System wide
                                </Badge>
                            ) : null}
                            <ConnectionBadge connected={source.isConnected} />
                        </>
                    }
                    actions={
                        canUpdate && source.isConnected ? (
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                onClick={() => router.post(`${base}/test-connection`)}
                            >
                                Test connection
                            </Button>
                        ) : null
                    }
                />
                <SharedNotice ownTeam={source.ownTeam} isSystemWide={source.isSystemWide} />
                <NewSecretNotice />

                {canUpdate && !source.isConnected ? (
                    <Section
                        title="Connect Coolify"
                        description={`Create an OAuth application on ${provider.label}, save its credentials, then authorize.`}
                    >
                        <ol className="text-muted-foreground flex list-decimal flex-col gap-3 pl-5 text-[13px]">
                            <li>
                                <span className="text-foreground">
                                    Create an OAuth application named {provider.appName}
                                </span>{' '}
                                with the redirect URI below and these scopes: {provider.scopes}.
                                <code className="bg-muted mt-1.5 block rounded px-2 py-1 font-mono text-[12px] break-all select-all">
                                    {props.redirectUri}
                                </code>
                            </li>
                            <li>
                                <span className="text-foreground">Save the Client ID and Client secret</span> in the
                                settings below.
                            </li>
                            <li>
                                <span className="text-foreground">Authorize Coolify.</span>{' '}
                                {props.oauthUrl ? (
                                    <a href={props.oauthUrl} className={buttonVariants({ size: 'sm' })}>
                                        Connect to {provider.label}
                                    </a>
                                ) : (
                                    'Available after the Client ID is saved.'
                                )}
                            </li>
                        </ol>
                    </Section>
                ) : null}

                <form onSubmit={save}>
                    <Section
                        title="Settings"
                        description={provider.redirectHelp}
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
                                id="o-name"
                                label="Name"
                                value={data.name}
                                error={errors.name}
                                disabled={!canUpdate}
                                onChange={set('name')}
                            />
                            <TextField
                                id="o-group"
                                label={provider.kind === 'gitlab' ? 'Group name' : 'Organization'}
                                value={data.grouping}
                                error={errors.groupName ?? errors.organization}
                                disabled={!canUpdate}
                                onChange={set('grouping')}
                            />
                            <TextField
                                id="o-html"
                                label="HTML URL"
                                value={data.htmlUrl}
                                error={errors.htmlUrl}
                                disabled={!canUpdate}
                                onChange={set('htmlUrl')}
                            />
                            <TextField
                                id="o-api"
                                label="API URL"
                                value={data.apiUrl}
                                error={errors.apiUrl}
                                disabled={!canUpdate}
                                onChange={set('apiUrl')}
                            />
                            <TextField
                                id="o-user"
                                label="Git user"
                                value={data.customUser}
                                error={errors.customUser}
                                disabled={!canUpdate}
                                onChange={set('customUser')}
                            />
                            <TextField
                                id="o-port"
                                label="SSH port"
                                value={data.customPort}
                                error={errors.customPort}
                                disabled={!canUpdate}
                                onChange={set('customPort')}
                            />
                            {canUpdate ? (
                                <>
                                    <TextField
                                        id="o-client"
                                        label="Client ID"
                                        value={data.clientId}
                                        error={errors.clientId}
                                        onChange={set('clientId')}
                                    />
                                    <TextField
                                        id="o-secret"
                                        label="Client secret"
                                        type="password"
                                        autoComplete="off"
                                        value={data.clientSecret}
                                        placeholder={source.clientSecretSet ? 'Set. Leave empty to keep it.' : ''}
                                        error={errors.clientSecret}
                                        onChange={set('clientSecret')}
                                    />
                                    {props.endpoints.canChoose ? (
                                        data.useCustomWebhookEndpoint ? (
                                            <TextField
                                                id="o-custom"
                                                label="Public endpoint"
                                                value={data.customWebhookEndpoint}
                                                error={errors.customWebhookEndpoint}
                                                helper="Where the provider sends the browser and webhooks."
                                                onChange={set('customWebhookEndpoint')}
                                            />
                                        ) : (
                                            <SelectField
                                                id="o-endpoint"
                                                label="Public endpoint"
                                                value={data.webhookEndpoint}
                                                options={props.endpoints.options}
                                                error={errors.webhookEndpoint}
                                                helper="Where the provider sends the browser and webhooks."
                                                onChange={set('webhookEndpoint')}
                                            />
                                        )
                                    ) : null}
                                    <SelectField
                                        id="o-key"
                                        label="Private key"
                                        value={data.privateKeyId}
                                        options={keyOptions}
                                        error={errors.privateKeyId}
                                        onChange={set('privateKeyId')}
                                    />
                                </>
                            ) : null}
                        </div>
                        {canUpdate && props.endpoints.canChoose ? (
                            <div className="mt-4">
                                <CheckField
                                    id="o-use-custom"
                                    label="Use a custom endpoint"
                                    checked={data.useCustomWebhookEndpoint}
                                    onChange={set('useCustomWebhookEndpoint')}
                                />
                            </div>
                        ) : null}
                        {canUpdate && (props.canMakeSystemWide || source.isSystemWide) && !props.isCloud ? (
                            <div className="mt-4">
                                <CheckField
                                    id="o-system"
                                    label="System wide"
                                    helper="Every team on this instance can use this source."
                                    checked={data.isSystemWide}
                                    onChange={set('isSystemWide')}
                                />
                            </div>
                        ) : null}
                    </Section>
                </form>

                {canUpdate ? (
                    <Section
                        title="Webhook"
                        description="Add this URL and the secret to your repositories to receive push events."
                        actions={
                            <Button
                                type="button"
                                variant="outline"
                                size="sm"
                                onClick={() => router.post(`${base}/webhook-secret`)}
                            >
                                {secretSet ? `Regenerate ${provider.secretLabel}` : `Generate ${provider.secretLabel}`}
                            </Button>
                        }
                    >
                        <p className="text-muted-foreground text-[12px]">Webhook URL</p>
                        <code className="bg-muted mt-1 block rounded px-2 py-1 font-mono text-[12px] break-all select-all">
                            {props.webhookUrl}
                        </code>
                        <p className="text-muted-foreground mt-3 text-[12px]">
                            The {provider.secretLabel} is {secretSet ? 'set' : 'not set'}. It is stored encrypted and
                            shown once, right after it is generated.
                        </p>
                    </Section>
                ) : null}

                <Section title="Resources" description={`Applications that deploy from this ${provider.label} source.`}>
                    <div className="-m-4">
                        <ResourcesTable resources={props.resources} repository />
                    </div>
                </Section>

                <Section title="Danger zone" description="Deleting a source cannot be undone.">
                    <div className="flex flex-wrap items-center justify-between gap-3">
                        <p className="text-muted-foreground text-[12px]">
                            Delete this source from Coolify. The OAuth application stays on {provider.label}.
                        </p>
                        <DeleteSource
                            name={source.name}
                            label={`${provider.label} source`}
                            path={base}
                            canDelete={props.canDelete}
                        />
                    </div>
                </Section>
            </div>
        </AppShell>
    );
}
