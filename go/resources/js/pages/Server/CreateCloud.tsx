import { Deferred, Link } from '@inertiajs/react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { CatalogError, CatalogLoading } from '@/components/server/cloud/CloudFormShared';
import { DigitalOceanForm, type DigitalOceanCatalog } from '@/components/server/cloud/DigitalOceanForm';
import { HetznerForm, type HetznerCatalog } from '@/components/server/cloud/HetznerForm';
import { ProviderTokenPicker } from '@/components/server/cloud/ProviderTokenPicker';
import type { CloudFormProps, CloudProviderInfo, CloudToken } from '@/components/server/cloud/types';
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
    catalog?: HetznerCatalog | DigitalOceanCatalog;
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
                                href={`/servers/new/${provider.type}`}
                                className={buttonVariants({
                                    variant: 'outline',
                                })}
                            >
                                Change token
                            </Link>
                        ) : null}
                        <Link href="/servers/new" className={buttonVariants({ variant: 'outline' })}>
                            Change method
                        </Link>
                    </div>
                </div>

                {formProps === null ? (
                    <ProviderTokenPicker provider={provider} tokens={tokens} canAddToken />
                ) : (
                    <Deferred
                        data="catalog"
                        fallback={
                            <CatalogLoading
                                provider={provider}
                                what="locations, server types, images, and account resources"
                            />
                        }
                    >
                        {catalog === undefined ? null : catalog.error !== '' ? (
                            <CatalogError provider={provider} message={catalog.error} />
                        ) : provider.type === 'hetzner' ? (
                            <HetznerForm {...formProps} catalog={catalog as HetznerCatalog} />
                        ) : (
                            <DigitalOceanForm {...formProps} catalog={catalog as DigitalOceanCatalog} />
                        )}
                    </Deferred>
                )}
            </div>
        </AppShell>
    );
}
