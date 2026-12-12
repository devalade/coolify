import { Deferred, Link } from '@inertiajs/react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { CatalogError, CatalogLoading } from '@/components/server/cloud/CloudFormShared';
import { DigitalOceanForm, type DigitalOceanCatalog } from '@/components/server/cloud/DigitalOceanForm';
import { HetznerForm, type HetznerCatalog } from '@/components/server/cloud/HetznerForm';
import { HostingerForm, type HostingerCatalog } from '@/components/server/cloud/HostingerForm';
import { ProviderTokenPicker } from '@/components/server/cloud/ProviderTokenPicker';
import { orderUrl, type CloudFormProps, type CloudProviderInfo, type CloudToken } from '@/components/server/cloud/types';
import { VultrForm, type VultrCatalog } from '@/components/server/cloud/VultrForm';
import type { PrivateKeyOption } from '@/components/server/types';
import { buttonVariants } from '@/components/ui/button';

interface CreateCloudProps {
    shell: Shell;
    provider: CloudProviderInfo;
    tokens: CloudToken[];
    token: CloudToken | null;
    limitReached: boolean;
    privateKeys: PrivateKeyOption[];
    selectedKeyId: number;
    canCreateKey: boolean;
    scripts: CloudFormProps['scripts'];
    defaultName: string;
    scanImages: boolean;
    fromOnboarding: boolean;
    catalog?: HetznerCatalog | DigitalOceanCatalog | VultrCatalog | HostingerCatalog;
}

/** What each provider account lends to the order form, for the loading text. */
const catalogWhat: Record<string, string> = {
    hetzner: 'locations, server types, images, and account resources',
    'digital-ocean': 'regions, sizes, images, and account resources',
    vultr: 'regions, plans, operating systems, and account resources',
    hostinger: 'data centers, plans, billing periods, and operating systems',
};

function ProviderForm({
    provider,
    catalog,
    formProps,
}: {
    provider: CloudProviderInfo;
    catalog: NonNullable<CreateCloudProps['catalog']>;
    formProps: CloudFormProps;
}) {
    switch (provider.type) {
        case 'hetzner':
            return <HetznerForm {...formProps} catalog={catalog as HetznerCatalog} />;
        case 'digital-ocean':
            return <DigitalOceanForm {...formProps} catalog={catalog as DigitalOceanCatalog} />;
        case 'vultr':
            return <VultrForm {...formProps} catalog={catalog as VultrCatalog} />;
        case 'hostinger':
            return <HostingerForm {...formProps} catalog={catalog as HostingerCatalog} />;
        default:
            return null;
    }
}

/** The cloud provisioning pages of App\Livewire\Server\New: the token picker, then the order form. */
export default function ServerCreateCloud({ shell, token, tokens, catalog, ...rest }: CreateCloudProps) {
    const { provider } = rest;
    const formProps = token ? { ...rest, token } : null;

    return (
        <AppShell shell={shell} title={provider.label}>
            <div className="flex flex-col gap-5">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <h1 className="text-[24px] leading-7 font-semibold tracking-tight">New server</h1>
                    <div className="flex flex-wrap items-center gap-2">
                        {token ? (
                            <Link
                                href={orderUrl(provider, null, rest.fromOnboarding)}
                                className={buttonVariants({
                                    variant: 'outline',
                                })}
                            >
                                Change token
                            </Link>
                        ) : null}
                        <Link
                            href={rest.fromOnboarding ? '/onboarding?step=select-server-type' : '/servers/new'}
                            className={buttonVariants({ variant: 'outline' })}
                        >
                            Change method
                        </Link>
                    </div>
                </div>

                {formProps === null ? (
                    <ProviderTokenPicker
                        provider={provider}
                        tokens={tokens}
                        canAddToken
                        fromOnboarding={rest.fromOnboarding}
                    />
                ) : (
                    <Deferred
                        data="catalog"
                        fallback={
                            <CatalogLoading provider={provider} what={catalogWhat[provider.type] ?? 'account resources'} />
                        }
                    >
                        {catalog === undefined ? null : catalog.error !== '' ? (
                            <CatalogError provider={provider} message={catalog.error} />
                        ) : (
                            <ProviderForm provider={provider} catalog={catalog} formProps={formProps} />
                        )}
                    </Deferred>
                )}
            </div>
        </AppShell>
    );
}
