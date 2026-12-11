import { router, usePage } from '@inertiajs/react';
import { CircleCheck } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { postJSON } from '@/components/shared/u11-http';
import SubscriptionTabs from '@/components/subscription/SubscriptionTabs';
import type { BillingTeam } from '@/components/subscription/types';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';

interface Props {
    shell: Shell;
    team: BillingTeam;
    canManage: boolean;
    checking: boolean;
    contactUrl: string;
}

interface StatusResponse {
    state: 'none' | 'unpaid' | 'cancelled' | 'active' | 'error';
    redirect?: string;
    error?: string;
}

type Interval = 'monthly' | 'yearly';

const features = [
    'Connect unlimited servers',
    'Deploy unlimited resources per server',
    'Transactional email notifications',
    'Support by email',
    'All upcoming platform features',
];

const prices: Record<Interval, { base: string; extra: string; type: string; label: string }> = {
    monthly: {
        base: '$5',
        extra: '$3 per additional server, billed monthly.',
        type: 'dynamic-monthly',
        label: 'Subscribe monthly',
    },
    yearly: {
        base: '$4',
        extra: '$2.70 per additional server, billed annually.',
        type: 'dynamic-yearly',
        label: 'Subscribe yearly',
    },
};

const sectionClass = 'bg-card rounded-xl border';

/** The pricing page of App\Livewire\Subscription\Index and PricingPlans. */
export default function Index({ shell, team, canManage, checking, contactUrl }: Props) {
    const flash = usePage().flash as { billingPortal?: boolean } | undefined;
    const [interval, setBillingInterval] = useState<Interval>('monthly');
    const [status, setStatus] = useState<StatusResponse | null>(checking && canManage ? null : { state: 'none' });
    const [processing, setProcessing] = useState(false);
    const asked = useRef(false);

    useEffect(() => {
        if (!checking || !canManage || asked.current) {
            return;
        }
        asked.current = true;
        void postJSON<StatusResponse>('/subscription/status', {}).then((response) => {
            const data = response.data;
            if (data?.state === 'active' && data.redirect) {
                router.visit(data.redirect);

                return;
            }
            setStatus(
                data ?? {
                    state: 'error',
                    error: 'Could not retrieve subscription information. Please try again later.',
                },
            );
        });
    }, [checking, canManage]);

    const openPortal = () => router.post('/subscription/portal', {});
    const price = prices[interval];

    const subscribe = () => {
        setProcessing(true);
        router.post('/subscription/checkout', { type: price.type }, { onFinish: () => setProcessing(false) });
    };

    let body;
    if (!canManage) {
        body = (
            <section className={sectionClass}>
                <header className="border-b px-4 py-3">
                    <h2 className="text-[13px] font-semibold">Subscription</h2>
                    <p className="text-muted-foreground text-[11px]">
                        Only team administrators can manage billing and plan limits.
                    </p>
                </header>
                <div className="p-4">
                    <Alert variant="destructive">
                        <AlertTitle>Insufficient Permissions</AlertTitle>
                        <AlertDescription>
                            You are not an admin so you cannot manage your Team&apos;s subscription. If this does not
                            make sense, please{' '}
                            <a className="underline" href={contactUrl} target="_blank" rel="noreferrer">
                                contact us
                            </a>
                            .
                        </AlertDescription>
                    </Alert>
                </div>
            </section>
        );
    } else if (status === null) {
        body = (
            <div className="grid gap-3" role="status" aria-label="Loading your subscription status">
                <Skeleton className="h-24 w-full" />
                <Skeleton className="h-24 w-full" />
            </div>
        );
    } else if (status.state === 'unpaid') {
        body = (
            <section className={sectionClass}>
                <header className="border-b px-4 py-3">
                    <h2 className="text-[13px] font-semibold">Payment failed</h2>
                    <p className="text-muted-foreground text-[11px]">
                        Your latest Coolify Cloud payment could not be processed.
                    </p>
                </header>
                <div className="flex flex-col gap-4 p-4">
                    <Alert variant="destructive">
                        <AlertTitle>Subscription payment is past due</AlertTitle>
                        <AlertDescription>
                            Update the payment method or settle the outstanding invoice in the billing portal.
                        </AlertDescription>
                    </Alert>
                    <div>
                        <Button type="button" size="sm" onClick={openPortal}>
                            Open billing portal
                        </Button>
                    </div>
                </div>
            </section>
        );
    } else {
        body = (
            <div className="flex flex-col gap-5">
                {status.state === 'error' ? (
                    <Alert variant="destructive">
                        <AlertTitle>Stripe could not be reached</AlertTitle>
                        <AlertDescription>
                            {status.error ?? 'Could not retrieve subscription information. Please try again later.'}
                        </AlertDescription>
                    </Alert>
                ) : (
                    <Alert>
                        <AlertTitle>No active subscription</AlertTitle>
                        <AlertDescription>Choose a plan to continue using Coolify Cloud.</AlertDescription>
                    </Alert>
                )}

                {flash?.billingPortal ? (
                    <div>
                        <Button type="button" size="sm" variant="outline" onClick={openPortal}>
                            Open billing portal
                        </Button>
                    </div>
                ) : null}

                <section className={sectionClass}>
                    <header className="flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3">
                        <div>
                            <h2 className="text-[13px] font-semibold">Pay as you go</h2>
                            <p className="text-muted-foreground text-[11px]">
                                Dynamic pricing based on the number of servers connected to your team.
                            </p>
                        </div>
                        <div role="group" aria-label="Billing interval" className="flex gap-1">
                            {(['monthly', 'yearly'] as const).map((option) => (
                                <Button
                                    key={option}
                                    type="button"
                                    size="sm"
                                    variant={interval === option ? 'default' : 'outline'}
                                    aria-pressed={interval === option}
                                    onClick={() => setBillingInterval(option)}
                                >
                                    {option === 'monthly' ? 'Monthly' : 'Yearly'}
                                </Button>
                            ))}
                        </div>
                    </header>

                    <div className="grid gap-6 p-4 lg:grid-cols-[minmax(0,0.8fr)_minmax(0,1.2fr)]">
                        <div className="bg-muted/40 rounded-lg border p-4">
                            <p className="text-muted-foreground text-[11px] font-medium">Base price</p>
                            <div className="mt-2 flex items-end gap-1.5">
                                <span className="text-2xl font-semibold tracking-tight">{price.base}</span>
                                <span className="text-muted-foreground pb-0.5 text-[12px]">per month</span>
                            </div>
                            <p className="text-muted-foreground mt-2 text-[12px]">{price.extra}</p>
                            <Button type="button" className="mt-4 w-full" disabled={processing} onClick={subscribe}>
                                {price.label}
                            </Button>
                        </div>

                        <ul className="divide-y">
                            {features.map((feature) => (
                                <li key={feature} className="flex min-h-10 items-center gap-2.5 py-2 text-[13px]">
                                    <CircleCheck aria-hidden="true" className="text-primary size-4 shrink-0" />
                                    {feature}
                                </li>
                            ))}
                        </ul>
                    </div>

                    <p className="text-muted-foreground border-t px-4 py-3 text-[11px]">
                        Bring your own servers from any cloud provider or supported Linux machine. Prices exclude
                        applicable taxes.
                    </p>
                </section>
            </div>
        );
    }

    return (
        <AppShell shell={shell} title="Subscribe">
            <div className="flex flex-col gap-5">
                <header>
                    <h1 className="text-2xl font-semibold tracking-tight">Subscription</h1>
                    <p className="text-muted-foreground mt-1 text-[13px]">
                        Choose a plan for Coolify Cloud ({team.name}).
                    </p>
                </header>
                <SubscriptionTabs active="pricing" hasPlan={shell.billingLink === '/subscription'} />
                {body}
            </div>
        </AppShell>
    );
}
