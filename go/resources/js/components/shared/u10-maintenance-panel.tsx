import { Form } from '@inertiajs/react';
import { AlertTriangle } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import type { U10Maintenance } from './u10-types';

/**
 * The maintenance screen of an application or a service, ported from
 * App\Livewire\Project\Shared\Maintenance: maintenance mode makes the proxy
 * answer 503 with a maintenance page while the containers keep running.
 */
export default function U10MaintenancePanel({ maintenance, base }: { maintenance: U10Maintenance; base: string }) {
    if (!maintenance.isSupported) {
        return (
            <section className="bg-card rounded-xl border p-4 shadow-sm">
                <p className="text-muted-foreground text-[12px] leading-5">{maintenance.unsupportedHint}</p>
            </section>
        );
    }

    return (
        <div className="flex flex-col gap-5">
            <section className="bg-card flex flex-col gap-3 rounded-xl border p-4 shadow-sm">
                <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0">
                        <h2 className="text-[13px] font-semibold">Maintenance mode</h2>
                        <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">
                            Show a maintenance page with a 503 status on all domains of this resource. The containers keep
                            running, and the change applies without a redeploy.
                        </p>
                    </div>
                    <span className="bg-card text-muted-foreground inline-flex items-center gap-1.5 rounded-full border px-2 py-0.5 text-[11px] font-medium">
                        <span
                            aria-hidden="true"
                            className={cn(
                                'size-1.5 shrink-0 rounded-full',
                                maintenance.isEnabled ? 'bg-success' : 'bg-muted-foreground',
                            )}
                        />
                        {maintenance.isEnabled ? 'On' : 'Off'}
                    </span>
                </div>
                {maintenance.canUpdate ? (
                    <Form action={`${base}/maintenance/toggle`} method="post">
                        {({ processing }) => (
                            <Button
                                type="submit"
                                variant={maintenance.isEnabled ? 'outline' : 'default'}
                                disabled={processing}
                            >
                                {maintenance.isEnabled ? 'Disable maintenance' : 'Enable maintenance'}
                            </Button>
                        )}
                    </Form>
                ) : null}
            </section>

            <section className="bg-card flex flex-col gap-3 rounded-xl border p-4 shadow-sm">
                <div className="min-w-0">
                    <h2 className="text-[13px] font-semibold">Custom maintenance page</h2>
                    <p className="text-muted-foreground mt-0.5 text-[11px] leading-4">
                        One self-contained HTML file with inline CSS and images, at most {Math.round(maintenance.maxBytes / 1024)}{' '}
                        KB. Leave it empty for the Coolify default page.
                    </p>
                </div>
                <Form action={`${base}/maintenance/page`} method="post" className="flex flex-col gap-3">
                    {({ processing, errors }) => (
                        <>
                            <textarea
                                aria-label="Custom maintenance page (HTML)"
                                name="maintenance_page"
                                defaultValue={maintenance.page}
                                rows={10}
                                disabled={!maintenance.canUpdate}
                                placeholder="<!doctype html>…"
                                className={cn(
                                    'border-input bg-background w-full rounded-lg border px-3 py-2 font-mono text-[12px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px] disabled:cursor-not-allowed disabled:opacity-60',
                                )}
                            />
                            {errors.maintenance_page ? (
                                <p className="text-destructive text-[11px]">{errors.maintenance_page}</p>
                            ) : null}
                            {maintenance.canUpdate ? (
                                <div className="flex flex-wrap items-center gap-2">
                                    <Button type="submit" disabled={processing}>
                                        Save page
                                    </Button>
                                </div>
                            ) : null}
                        </>
                    )}
                </Form>
                {maintenance.canUpdate && maintenance.page !== '' ? (
                    <Form action={`${base}/maintenance/page/reset`} method="post">
                        {({ processing }) => (
                            <div>
                                <Button type="submit" variant="ghost" disabled={processing}>
                                    Reset to default
                                </Button>
                            </div>
                        )}
                    </Form>
                ) : null}
            </section>

            {!maintenance.canUpdate ? (
                <div className="border-warning/30 bg-warning/10 text-warning flex items-start gap-2 rounded-lg border px-4 py-3 text-[12px] leading-5">
                    <AlertTriangle aria-hidden="true" className="mt-0.5 size-4 shrink-0" />
                    <p>You can see the maintenance state of this resource, but not change it.</p>
                </div>
            ) : null}
        </div>
    );
}
