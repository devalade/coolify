import { Deferred, router } from '@inertiajs/react';
import { CreditCard } from 'lucide-react';
import { useState } from 'react';

import AppShell from '@/components/app-shell/AppShell';
import type { Shell } from '@/components/app-shell/types';
import { postJSON } from '@/components/shared/u11-http';
import BillingConfirm from '@/components/subscription/BillingConfirm';
import SubscriptionTabs from '@/components/subscription/SubscriptionTabs';
import { formatMoney, type BillingTeam, type PreviewResponse, type Refund } from '@/components/subscription/types';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Skeleton } from '@/components/ui/skeleton';

interface Props {
    shell: Shell;
    team: BillingTeam;
    configured: boolean;
    plan: { type: string; interval: 'monthly' | 'yearly'; cancelAtPeriodEnd: boolean };
    servers: { active: number; managed: number; paid: number; overflow: boolean; excess: number };
    limits: { min: number; max: number };
    asksPassword: boolean;
    contactUrl: string;
    refund?: Refund;
}

type Dialogs = 'adjust' | 'quantity' | 'cancel' | 'cancel-now' | 'refund' | null;

function planName(type: string): string {
    return type === 'dynamic' ? 'Pay-as-you-go' : type;
}

const sectionClass = 'bg-card rounded-xl border';

/** The plan page of App\Livewire\Subscription\Actions: plan, server limit, cancel and refund. */
export default function Show({
    shell,
    team,
    configured,
    plan,
    servers,
    limits,
    asksPassword,
    contactUrl,
    refund,
}: Props) {
    const [dialog, setDialog] = useState<Dialogs>(null);
    const [processing, setProcessing] = useState(false);
    const [error, setError] = useState('');
    const [quantityInput, setQuantityInput] = useState(String(servers.paid));
    const [preview, setPreview] = useState<PreviewResponse | null>(null);
    const [loadingPreview, setLoadingPreview] = useState(false);
    const [refundLatest, setRefundLatest] = useState(false);

    const refundLoaded = refund !== undefined;
    const clamped = Math.min(limits.max, Math.max(limits.min, Number(quantityInput) || limits.min));
    const changed = clamped !== servers.paid;

    const close = () => {
        setDialog(null);
        setError('');
        setProcessing(false);
        setPreview(null);
        setQuantityInput(String(servers.paid));
        setRefundLatest(false);
    };

    const post = (url: string, data: Record<string, unknown>) => {
        setProcessing(true);
        setError('');
        router.post(
            url,
            { teamId: team.id, ...data },
            {
                preserveScroll: true,
                onError: (errors) => setError(errors.password ?? errors.deleteAccount ?? 'The request failed.'),
                onSuccess: () => close(),
                onFinish: () => setProcessing(false),
            },
        );
    };

    const calculate = async () => {
        setLoadingPreview(true);
        setPreview(null);
        const response = await postJSON<PreviewResponse>('/subscription/preview', {
            teamId: team.id,
            quantity: clamped,
        });
        setPreview(response.data ?? { preview: null, error: 'Could not load price preview.' });
        setLoadingPreview(false);
    };

    const reduction = clamped < servers.managed;
    const preflight = preview?.preview ?? null;

    if (!configured) {
        return (
            <AppShell shell={shell} title="Subscription">
                <div className="flex flex-col gap-5">
                    <SubscriptionTabs active="plan" hasPlan />
                    <Alert>
                        <AlertTitle>Billing is not configured</AlertTitle>
                        <AlertDescription>This instance has no subscription provider.</AlertDescription>
                    </Alert>
                </div>
            </AppShell>
        );
    }

    return (
        <AppShell shell={shell} title="Subscription">
            <div className="flex flex-col gap-5">
                <SubscriptionTabs active="plan" hasPlan />

                <section className={sectionClass}>
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Plan and billing</h2>
                        <p className="text-muted-foreground text-[11px]">Plan and billing for Coolify Cloud.</p>
                    </header>

                    <div className="flex flex-col gap-4 p-4">
                        <div className="flex flex-wrap items-center gap-3">
                            <h3 className="text-lg font-semibold">{planName(plan.type)}</h3>
                            <span className="text-muted-foreground text-[13px]">
                                {plan.interval === 'yearly' ? 'Yearly' : 'Monthly'} billing
                            </span>
                            {plan.cancelAtPeriodEnd ? (
                                <Badge variant="outline">Cancelling at end of period</Badge>
                            ) : (
                                <Badge variant="secondary">Active</Badge>
                            )}
                        </div>

                        <div className="flex flex-wrap items-center gap-2 text-[13px]">
                            <span>
                                <span className="text-muted-foreground">Active servers: </span>
                                <span
                                    className={
                                        servers.overflow ? 'text-destructive-foreground font-medium' : 'font-medium'
                                    }
                                >
                                    {servers.active}
                                </span>
                                <span className="text-muted-foreground"> / </span>
                                <span className="font-medium">{servers.paid}</span>
                                <span className="text-muted-foreground"> paid</span>
                            </span>
                            <Deferred data="refund" fallback={<Skeleton className="h-4 w-32" />}>
                                {refund?.nextBillingDate ? (
                                    <span className="text-muted-foreground">
                                        &middot; {plan.cancelAtPeriodEnd ? 'Cancels on' : 'Next billing'}{' '}
                                        <span className="text-foreground font-medium">{refund.nextBillingDate}</span>
                                    </span>
                                ) : null}
                            </Deferred>
                        </div>

                        {servers.overflow ? (
                            <Alert variant="destructive">
                                <AlertTitle>Server limit exceeded</AlertTitle>
                                <AlertDescription>
                                    You must delete {servers.excess} servers or upgrade your subscription. Excess
                                    servers will be deactivated.
                                </AlertDescription>
                            </Alert>
                        ) : null}

                        <div className="flex flex-wrap items-center gap-2">
                            <Button type="button" size="sm" onClick={() => setDialog('adjust')}>
                                Adjust server limit
                            </Button>
                            <Button
                                type="button"
                                size="sm"
                                variant="outline"
                                onClick={() => router.post('/subscription/portal', {})}
                            >
                                <CreditCard aria-hidden="true" className="size-3.5" />
                                Open billing portal
                            </Button>
                        </div>
                    </div>
                </section>

                <section className={sectionClass}>
                    <header className="border-b px-4 py-3">
                        <h2 className="text-[13px] font-semibold">Manage subscription</h2>
                    </header>

                    <div className="flex flex-col gap-3 p-4">
                        <div className="space-y-1">
                            <h3 className="text-[13px] font-medium">Cancel subscription</h3>
                            <p className="text-muted-foreground text-[12px]">
                                Keep access until the end of your billing period, or cancel immediately.
                            </p>
                        </div>
                        <div className="flex flex-wrap items-center gap-2">
                            {plan.cancelAtPeriodEnd ? (
                                <Button
                                    type="button"
                                    size="sm"
                                    variant="outline"
                                    onClick={() => router.post('/subscription/resume', { teamId: team.id })}
                                >
                                    Resume Subscription
                                </Button>
                            ) : (
                                <>
                                    <Button
                                        type="button"
                                        size="sm"
                                        variant="outline"
                                        onClick={() => setDialog('cancel')}
                                    >
                                        Cancel at Period End
                                    </Button>
                                    <Button
                                        type="button"
                                        size="sm"
                                        variant="destructive"
                                        onClick={() => setDialog('cancel-now')}
                                    >
                                        Cancel Immediately
                                    </Button>
                                </>
                            )}
                        </div>
                        {plan.cancelAtPeriodEnd ? (
                            <p className="text-muted-foreground text-[12px]">
                                Your subscription is set to cancel at the end of the billing period.
                            </p>
                        ) : null}
                    </div>

                    <div className="flex flex-col gap-3 border-t p-4">
                        <h3 className="text-[13px] font-medium">Refund</h3>
                        <Deferred data="refund" fallback={<Skeleton className="h-4 w-48" />}>
                            <>
                                {refund?.eligible ? (
                                    <div>
                                        <Button
                                            type="button"
                                            size="sm"
                                            variant="destructive"
                                            onClick={() => setDialog('refund')}
                                        >
                                            Request Full Refund
                                        </Button>
                                    </div>
                                ) : null}
                                <p className="text-muted-foreground text-[12px]">
                                    {refund?.eligible ? (
                                        <>
                                            Eligible for a full refund &mdash;{' '}
                                            <strong className="text-foreground">{refund.daysRemaining}</strong> days
                                            remaining.
                                        </>
                                    ) : refund?.alreadyUsed ? (
                                        'Refund already processed. Each team is eligible for one refund only.'
                                    ) : (
                                        'Not eligible for a refund.'
                                    )}
                                </p>
                            </>
                        </Deferred>
                    </div>
                </section>

                <p className="text-muted-foreground text-[12px]">
                    Need help?{' '}
                    <a className="text-foreground underline" href={contactUrl} target="_blank" rel="noreferrer">
                        Contact us.
                    </a>
                </p>
            </div>

            <Dialog open={dialog === 'adjust'} onOpenChange={(open) => (open ? undefined : close())}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Adjust server limit</DialogTitle>
                        <DialogDescription>
                            Between {limits.min} and {limits.max} paid servers.
                        </DialogDescription>
                    </DialogHeader>

                    <div className="grid gap-4">
                        <div className="grid gap-1.5">
                            <Label htmlFor="u25-paid-servers">Paid servers</Label>
                            <div className="flex items-center gap-3">
                                <Input
                                    id="u25-paid-servers"
                                    type="number"
                                    min={String(limits.min)}
                                    max={String(limits.max)}
                                    step="1"
                                    className="w-24 text-center"
                                    value={quantityInput}
                                    onChange={(event) => {
                                        setQuantityInput(event.target.value);
                                        setPreview(null);
                                    }}
                                    onBlur={() => setQuantityInput(String(clamped))}
                                />
                                <Button
                                    type="button"
                                    size="sm"
                                    disabled={!changed || loadingPreview}
                                    onClick={() => void calculate()}
                                >
                                    Calculate Price
                                </Button>
                            </div>
                        </div>

                        {loadingPreview ? <Skeleton className="h-16 w-full" /> : null}

                        {preview && !preflight ? (
                            <p className="text-destructive-foreground text-[12px]">
                                {preview.error ?? 'Could not load price preview.'}
                            </p>
                        ) : null}

                        {preflight ? (
                            <div className="grid gap-4 text-[13px]">
                                <div>
                                    <div className="text-muted-foreground pb-1.5 text-[11px] font-bold uppercase">
                                        Due now
                                    </div>
                                    <div className="flex justify-between gap-6 font-bold">
                                        <span>Prorated charge</span>
                                        <span>{formatMoney(preflight.dueNow, preflight.currency)}</span>
                                    </div>
                                    <p className="text-muted-foreground pt-1 text-[11px]">
                                        Charged immediately to your payment method.
                                    </p>
                                </div>
                                <div>
                                    <div className="text-muted-foreground pb-1.5 text-[11px] font-bold uppercase">
                                        Next billing cycle
                                        {refund?.nextBillingDate ? (
                                            <span className="font-normal normal-case">
                                                {' '}
                                                &middot; {refund.nextBillingDate}
                                            </span>
                                        ) : null}
                                    </div>
                                    <div className="space-y-1.5">
                                        <div className="flex justify-between gap-6">
                                            <span className="text-muted-foreground">
                                                {preflight.quantity} servers &times;{' '}
                                                {formatMoney(preflight.unitPrice, preflight.currency)}
                                            </span>
                                            <span>{formatMoney(preflight.recurringSubtotal, preflight.currency)}</span>
                                        </div>
                                        {preflight.taxDescription ? (
                                            <div className="flex justify-between gap-6">
                                                <span className="text-muted-foreground">
                                                    {preflight.taxDescription}
                                                </span>
                                                <span>{formatMoney(preflight.recurringTax, preflight.currency)}</span>
                                            </div>
                                        ) : null}
                                        <div className="flex justify-between gap-6 border-t pt-1.5 font-bold">
                                            <span>
                                                Total / {preflight.billingInterval === 'year' ? 'year' : 'month'}
                                            </span>
                                            <span>{formatMoney(preflight.recurringTotal, preflight.currency)}</span>
                                        </div>
                                    </div>
                                </div>
                                <Button type="button" variant="outline" onClick={() => setDialog('quantity')}>
                                    Update Server Limit
                                </Button>
                            </div>
                        ) : null}

                        {reduction ? (
                            <Alert variant="destructive">
                                <AlertTitle>Warning</AlertTitle>
                                <AlertDescription>
                                    Reducing below your active server count will deactivate excess servers.
                                </AlertDescription>
                            </Alert>
                        ) : null}
                    </div>
                </DialogContent>
            </Dialog>

            <BillingConfirm
                open={dialog === 'quantity'}
                onOpenChange={(open) => (open ? undefined : close())}
                title="Confirm Server Limit Update"
                warning="This will update your subscription and charge the prorated amount to your payment method."
                actions={[
                    'Your server limit will be updated immediately.',
                    'The prorated amount will be invoiced and charged now.',
                ]}
                asksPassword={false}
                submitLabel="Confirm & Pay"
                processing={processing}
                error={error}
                onSubmit={() => post('/subscription/quantity', { quantity: clamped })}
            />

            <BillingConfirm
                open={dialog === 'cancel'}
                onOpenChange={(open) => (open ? undefined : close())}
                title="Cancel at End of Billing Period?"
                actions={[
                    'Your subscription will remain active until the end of the current billing period.',
                    'No further charges will be made after the current period.',
                    'You can resubscribe at any time.',
                ]}
                asksPassword={asksPassword}
                confirmText={team.name}
                confirmLabel="Enter your team name to confirm"
                submitLabel="Confirm Cancellation"
                processing={processing}
                error={error}
                onSubmit={(password) => post('/subscription/cancel', { password })}
            />

            <BillingConfirm
                open={dialog === 'cancel-now'}
                onOpenChange={(open) => (open ? undefined : close())}
                title="Cancel Immediately?"
                actions={[
                    'Your subscription will be cancelled immediately.',
                    'All servers will be deactivated.',
                    ...(refundLoaded && refund.eligible ? [] : ['No refund will be issued for the remaining period.']),
                ]}
                asksPassword={asksPassword}
                confirmText={team.name}
                confirmLabel="Enter your team name to confirm"
                submitLabel="Permanently Cancel"
                destructive
                processing={processing}
                error={error}
                onSubmit={(password) =>
                    post('/subscription/cancel-now', { password, refundLatestPayment: refundLatest })
                }
            >
                {refundLoaded && refund.eligible ? (
                    <div className="flex items-start gap-2">
                        <Checkbox
                            id="u25-refund-latest"
                            checked={refundLatest}
                            onCheckedChange={(checked) => setRefundLatest(checked === true)}
                        />
                        <Label htmlFor="u25-refund-latest" className="text-[12px] leading-5">
                            Refund my latest payment (eligible for {refund.daysRemaining} more days).
                            {refundLatest ? null : (
                                <span className="text-muted-foreground block">
                                    No refund will be issued for the remaining period.
                                </span>
                            )}
                        </Label>
                    </div>
                ) : null}
            </BillingConfirm>

            <BillingConfirm
                open={dialog === 'refund'}
                onOpenChange={(open) => (open ? undefined : close())}
                title="Request Full Refund?"
                actions={[
                    'Your latest payment will be fully refunded.',
                    'Your subscription will be cancelled immediately.',
                    'All servers will be deactivated.',
                ]}
                asksPassword={asksPassword}
                confirmText={team.name}
                confirmLabel="Enter your team name to confirm"
                submitLabel="Confirm Refund & Cancel"
                destructive
                processing={processing}
                error={error}
                onSubmit={(password) => post('/subscription/refund', { password })}
            />
        </AppShell>
    );
}
