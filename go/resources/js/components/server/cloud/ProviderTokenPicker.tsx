import { Link } from '@inertiajs/react';
import { KeyRound, Plus } from 'lucide-react';

import { SettingsSection } from '@/components/server/ServerShell';
import { buttonVariants } from '@/components/ui/button';

import { orderUrl, type CloudProviderInfo, type CloudToken } from './types';

/** Step 1 of the PHP page: choose the cloud credential for the new server. */
export function ProviderTokenPicker({
    provider,
    tokens,
    canAddToken,
    fromOnboarding,
}: {
    provider: CloudProviderInfo;
    tokens: CloudToken[];
    canAddToken: boolean;
    fromOnboarding: boolean;
}) {
    return (
        <div className="flex flex-col gap-4">
            <SettingsSection
                title={`${provider.label} account`}
                description="Choose the cloud credential Coolify should use for this server."
            >
                {tokens.length === 0 ? (
                    <div className="flex flex-col items-center gap-3 py-6 text-center">
                        <span className="bg-muted text-muted-foreground flex size-9 items-center justify-center rounded-lg border">
                            <KeyRound aria-hidden="true" className="size-4" />
                        </span>
                        <div>
                            <h3 className="text-[13px] font-semibold">No {provider.label} tokens</h3>
                            <p className="text-muted-foreground mt-0.5 text-[11px]">
                                Add an API token to continue provisioning.
                            </p>
                        </div>
                        {canAddToken ? (
                            <Link href="/security/cloud-tokens" className={buttonVariants()}>
                                <Plus aria-hidden="true" className="size-3.5" />
                                Add token
                            </Link>
                        ) : null}
                    </div>
                ) : (
                    <div className="-m-1 grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                        {tokens.map((token) => (
                            <Link
                                key={token.uuid}
                                href={orderUrl(provider, token, fromOnboarding)}
                                className="bg-card hover:border-foreground/20 group flex min-h-24 min-w-0 flex-col rounded-xl border p-3 shadow-sm transition-all hover:-translate-y-px hover:shadow-md"
                            >
                                <div className="flex items-start gap-3">
                                    <span className="bg-muted text-muted-foreground flex size-8 shrink-0 items-center justify-center rounded-lg border">
                                        <KeyRound aria-hidden="true" className="size-4" />
                                    </span>
                                    <div className="min-w-0 flex-1">
                                        <h3 className="truncate text-[13px] font-semibold">{token.name}</h3>
                                        <p className="text-muted-foreground mt-1 line-clamp-2 text-[11px] leading-4 break-words">
                                            {token.description}
                                        </p>
                                    </div>
                                </div>
                            </Link>
                        ))}
                    </div>
                )}
            </SettingsSection>
            <p className="text-muted-foreground text-[11px]">
                New to {provider.label}?{' '}
                <a
                    href={provider.accountUrl}
                    target="_blank"
                    rel="noreferrer"
                    className="text-foreground font-medium hover:underline"
                >
                    Create an account
                </a>{' '}
                through Coolify&apos;s {provider.accountText}.
            </p>
        </div>
    );
}
