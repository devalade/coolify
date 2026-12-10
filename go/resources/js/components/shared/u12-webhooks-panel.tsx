import { Form } from '@inertiajs/react';

import { U04Field, U04Section } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import type { U12WebhooksProps } from './u12-types';

function CopyBlock({ label, value }: { label: string; value: string }) {
    return (
        <div className="flex flex-col gap-1.5">
            <span className="text-[12px] font-medium">{label}</span>
            <input
                readOnly
                aria-label={label}
                value={value}
                onFocus={(event) => event.currentTarget.select()}
                className="border-input bg-muted/40 h-8 w-full rounded-lg border px-3 font-mono text-[12px] outline-none"
            />
        </div>
    );
}

/** The webhooks screen, ported from App\Livewire\Project\Shared\Webhooks. */
export default function U12WebhooksPanel({ base, webhooks }: { base: string; webhooks: U12WebhooksProps }) {
    return (
        <div className="flex flex-col gap-5">
            <U04Section
                title="Deploy webhook"
                description="Call this URL with an API token to deploy the resource from a CI job or another tool."
            >
                <div className="flex flex-col gap-3">
                    <CopyBlock label="Deploy webhook (auth required)" value={webhooks.deployUrl} />
                    {webhooks.apiEnabled ? (
                        <p className="text-muted-foreground text-[11px] leading-4">
                            Send a token with the deploy ability as a Bearer header.
                        </p>
                    ) : (
                        <p className="text-warning text-[11px] leading-4">
                            The API is disabled. Enable it in the instance settings before you call this URL.
                        </p>
                    )}
                </div>
            </U04Section>

            {webhooks.mode === 'manual' ? (
                <U04Section
                    title="Git webhooks"
                    description="Point your Git host at one of these URLs and set the same secret on both sides."
                >
                    <div className="flex flex-col gap-5">
                        {webhooks.providers.map((provider) => (
                            <div
                                key={provider.key}
                                className="flex flex-col gap-3 border-t pt-5 first:border-t-0 first:pt-0"
                            >
                                <h3 className="text-[12px] font-semibold">{provider.name}</h3>
                                <CopyBlock label={`${provider.name} webhook URL`} value={provider.url} />
                                <p className="text-muted-foreground text-[11px]">{provider.description}</p>
                                {webhooks.canUpdate ? (
                                    <div className="flex flex-wrap items-end gap-2">
                                        <Form
                                            action={`${base}/webhooks`}
                                            method="post"
                                            className="flex min-w-[260px] flex-1 items-end gap-2"
                                        >
                                            {({ processing, errors }) => (
                                                <>
                                                    <div className="flex-1">
                                                        <U04Field
                                                            name={provider.key}
                                                            label={`${provider.name} secret`}
                                                            defaultValue={provider.secret}
                                                            error={errors[provider.key]}
                                                            hint="At least 16 characters."
                                                        />
                                                    </div>
                                                    <Button type="submit" variant="outline" disabled={processing}>
                                                        Save
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                        <Form action={`${base}/webhooks/generate`} method="post">
                                            {({ processing }) => (
                                                <>
                                                    <input type="hidden" name="provider" value={provider.key} />
                                                    <Button type="submit" variant="outline" disabled={processing}>
                                                        Generate
                                                    </Button>
                                                </>
                                            )}
                                        </Form>
                                    </div>
                                ) : null}
                            </div>
                        ))}
                    </div>
                </U04Section>
            ) : null}

            {webhooks.mode === 'gitlab-app' ? (
                <U04Section title="GitLab webhook" description="This application uses a GitLab app source.">
                    <CopyBlock label="GitLab webhook URL" value={webhooks.gitlabAppUrl} />
                </U04Section>
            ) : null}

            {webhooks.mode === 'managed' ? (
                <section className="bg-card rounded-xl border p-4 shadow-sm">
                    <p className="text-muted-foreground text-[12px] leading-5">
                        The Git source of this application sends its own webhooks. Set them up in the source settings.
                    </p>
                </section>
            ) : null}
        </div>
    );
}
