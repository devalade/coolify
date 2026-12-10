import { Form } from '@inertiajs/react';
import { useState } from 'react';

import { U04Field, U04Section, U04Select } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';

import type { U12HealthProps } from './u12-types';

/**
 * The health check screen of an application, ported from
 * App\Livewire\Project\Shared\HealthChecks. The command and the expected text
 * only reach a user who can update the application.
 */
export default function U12HealthPanel({ base, health }: { base: string; health: U12HealthProps }) {
    const [type, setType] = useState(health.healthCheckType);
    const disabled = !health.canUpdate;

    return (
        <div className="flex flex-col gap-5">
            <U04Section
                title="Healthcheck"
                description="Coolify checks the container with this probe before it sends traffic to a new deployment."
                actions={
                    health.canUpdate ? (
                        <Form action={`${base}/healthcheck/toggle`} method="post">
                            {({ processing }) => (
                                <Button
                                    type="submit"
                                    size="sm"
                                    variant={health.healthCheckEnabled ? 'outline' : 'default'}
                                    disabled={processing}
                                >
                                    {health.healthCheckEnabled ? 'Disable healthcheck' : 'Enable healthcheck'}
                                </Button>
                            )}
                        </Form>
                    ) : null
                }
            >
                <p className="text-muted-foreground text-[12px] leading-5">
                    The healthcheck is {health.healthCheckEnabled ? 'enabled' : 'disabled'}.
                    {health.customHealthcheckFound
                        ? ' Your Dockerfile or image defines its own HEALTHCHECK, and Coolify uses it while this one is off.'
                        : ''}
                    {health.healthCheckEnabled && health.isRunning
                        ? ' Restart the application to apply new settings.'
                        : ''}
                </p>
            </U04Section>

            <Form action={`${base}/healthcheck`} method="post" className="flex flex-col gap-5">
                {({ processing, errors }) => (
                    <>
                        <U04Section title="Probe" description="What Coolify runs against the container.">
                            <div className="grid gap-4 md:grid-cols-2">
                                <U04Select
                                    name="health_check_type"
                                    label="Type"
                                    defaultValue={health.healthCheckType}
                                    options={[
                                        { value: 'http', label: 'HTTP request' },
                                        { value: 'cmd', label: 'Command in the container' },
                                    ]}
                                    error={errors.health_check_type}
                                    disabled={disabled}
                                    onChange={setType}
                                />
                                {type === 'cmd' ? (
                                    <U04Field
                                        name="health_check_command"
                                        label="Command"
                                        defaultValue={health.healthCheckCommand}
                                        placeholder="pg_isready -U postgres"
                                        error={errors.health_check_command}
                                        disabled={disabled}
                                    />
                                ) : null}
                            </div>
                            {type === 'http' ? (
                                <div className="mt-4 grid gap-4 md:grid-cols-3">
                                    <U04Select
                                        name="health_check_method"
                                        label="Method"
                                        defaultValue={health.healthCheckMethod}
                                        options={['GET', 'HEAD', 'POST', 'OPTIONS'].map((value) => ({
                                            value,
                                            label: value,
                                        }))}
                                        error={errors.health_check_method}
                                        disabled={disabled}
                                    />
                                    <U04Select
                                        name="health_check_scheme"
                                        label="Scheme"
                                        defaultValue={health.healthCheckScheme}
                                        options={[
                                            { value: 'http', label: 'http' },
                                            { value: 'https', label: 'https' },
                                        ]}
                                        error={errors.health_check_scheme}
                                        disabled={disabled}
                                    />
                                    <U04Field
                                        name="health_check_host"
                                        label="Host"
                                        defaultValue={health.healthCheckHost}
                                        error={errors.health_check_host}
                                        disabled={disabled}
                                    />
                                    <U04Field
                                        name="health_check_port"
                                        label="Port"
                                        defaultValue={health.healthCheckPort}
                                        placeholder="First exposed port"
                                        error={errors.health_check_port}
                                        disabled={disabled}
                                    />
                                    <U04Field
                                        name="health_check_path"
                                        label="Path"
                                        defaultValue={health.healthCheckPath}
                                        error={errors.health_check_path}
                                        disabled={disabled}
                                    />
                                    <U04Field
                                        name="health_check_return_code"
                                        label="Expected status code"
                                        defaultValue={String(health.healthCheckReturnCode)}
                                        error={errors.health_check_return_code}
                                        disabled={disabled}
                                    />
                                    <div className="md:col-span-3">
                                        <U04Field
                                            name="health_check_response_text"
                                            label="Expected response text"
                                            defaultValue={health.healthCheckResponseText}
                                            hint="Optional. The response must contain this text."
                                            error={errors.health_check_response_text}
                                            disabled={disabled}
                                        />
                                    </div>
                                </div>
                            ) : null}
                        </U04Section>

                        <U04Section title="Timing" description="All values are in seconds.">
                            <div className="grid gap-4 md:grid-cols-4">
                                <U04Field
                                    name="health_check_interval"
                                    label="Interval"
                                    defaultValue={String(health.healthCheckInterval)}
                                    error={errors.health_check_interval}
                                    disabled={disabled}
                                />
                                <U04Field
                                    name="health_check_timeout"
                                    label="Timeout"
                                    defaultValue={String(health.healthCheckTimeout)}
                                    error={errors.health_check_timeout}
                                    disabled={disabled}
                                />
                                <U04Field
                                    name="health_check_retries"
                                    label="Retries"
                                    defaultValue={String(health.healthCheckRetries)}
                                    error={errors.health_check_retries}
                                    disabled={disabled}
                                />
                                <U04Field
                                    name="health_check_start_period"
                                    label="Start period"
                                    defaultValue={String(health.healthCheckStartPeriod)}
                                    error={errors.health_check_start_period}
                                    disabled={disabled}
                                />
                            </div>
                        </U04Section>
                        {health.canUpdate ? (
                            <div>
                                <Button type="submit" disabled={processing}>
                                    Save healthcheck
                                </Button>
                            </div>
                        ) : null}
                    </>
                )}
            </Form>
        </div>
    );
}
