import { Form, Link } from '@inertiajs/react';
import { useState } from 'react';

import { U04Field, U04Section, U04Select, U04Toggle } from '@/components/application/ApplicationShell';
import { Button } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import type { U12Execution, U12Task, U12TasksProps } from './u12-types';

function statusClass(status: string): string {
    switch (status) {
        case 'success':
            return 'bg-success';
        case 'failed':
            return 'bg-error';
        case 'running':
            return 'bg-warning';
        default:
            return 'bg-muted-foreground';
    }
}

function StatusDot({ status }: { status: string }) {
    return <span aria-hidden="true" className={cn('size-1.5 shrink-0 rounded-full', statusClass(status))} />;
}

function formatTime(value: string): string {
    if (value === '') {
        return '-';
    }

    return new Date(value).toLocaleString();
}

function TaskFields({
    task,
    tasks,
    errors,
}: {
    task: U12Task | null;
    tasks: U12TasksProps;
    errors: Record<string, string>;
}) {
    const containerOptions = [
        { value: '', label: 'Default container' },
        ...tasks.containerNames.map((name) => ({ value: name, label: name })),
    ];
    const disabled = !tasks.canUpdate;

    return (
        <div className="flex flex-col gap-4">
            <div className="grid gap-4 md:grid-cols-2">
                <U04Field
                    name="name"
                    label="Name"
                    defaultValue={task?.name ?? ''}
                    placeholder="Database backup"
                    error={errors.name}
                    disabled={disabled}
                />
                <U04Field
                    name="frequency"
                    label="Frequency"
                    defaultValue={task?.frequency ?? ''}
                    placeholder="0 0 * * * or daily"
                    hint={`Cron expression or hourly, daily, weekly, monthly, yearly. Runs in ${tasks.serverTimezone}.`}
                    error={errors.frequency}
                    disabled={disabled}
                />
            </div>
            <U04Field
                name="command"
                label="Command"
                defaultValue={task?.command ?? ''}
                placeholder="php artisan schedule:run"
                error={errors.command}
                disabled={disabled}
            />
            <div className="grid gap-4 md:grid-cols-3">
                <U04Select
                    name="container"
                    label="Container"
                    defaultValue={task?.container ?? ''}
                    options={containerOptions}
                    hint="Leave on default for the first container."
                    error={errors.container}
                    disabled={disabled}
                />
                <U04Field
                    name="timeout"
                    label="Timeout (seconds)"
                    defaultValue={String(task?.timeout ?? 300)}
                    error={errors.timeout}
                    disabled={disabled}
                />
                <U04Toggle
                    name="use_shell"
                    label="Run in a shell"
                    defaultValue={task?.useShell ?? true}
                    on="Shell (sh -c)"
                    off="Direct command"
                    disabled={disabled}
                />
            </div>
        </div>
    );
}

function ExecutionRow({ execution, href, active }: { execution: U12Execution; href: string; active: boolean }) {
    return (
        <li>
            <Link
                href={href}
                preserveScroll
                className={cn(
                    'hover:bg-accent flex items-center justify-between gap-3 rounded-lg px-2 py-1.5 text-[12px]',
                    active && 'bg-accent',
                )}
            >
                <span className="flex min-w-0 items-center gap-2">
                    <StatusDot status={execution.status} />
                    <span className="capitalize">{execution.status}</span>
                    <span className="text-muted-foreground truncate">{formatTime(execution.startedAt)}</span>
                </span>
                {execution.duration !== null ? (
                    <span className="text-muted-foreground shrink-0">{execution.duration.toFixed(1)}s</span>
                ) : null}
            </Link>
        </li>
    );
}

/**
 * The scheduled tasks screen of an application or a service, ported from
 * App\Livewire\Project\Shared\ScheduledTask. The list is the left column, the
 * open task and its runs are the right one.
 */
export default function U12TasksPanel({ base, tasks }: { base: string; tasks: U12TasksProps }) {
    const [adding, setAdding] = useState(false);
    const selected = tasks.selected;
    const tasksHref = `${base}/scheduled-tasks`;

    return (
        <div className="grid min-w-0 gap-5 lg:grid-cols-[260px_minmax(0,1fr)]">
            <section className="bg-card flex flex-col gap-2 self-start rounded-xl border p-1.5 shadow-sm">
                <div className="flex items-center justify-between px-2 py-1">
                    <h2 className="text-[13px] font-semibold">Scheduled tasks</h2>
                    {tasks.canUpdate ? (
                        <Button type="button" size="sm" variant="outline" onClick={() => setAdding((value) => !value)}>
                            {adding ? 'Close' : 'Add'}
                        </Button>
                    ) : null}
                </div>
                {tasks.tasks.length === 0 ? (
                    <p className="text-muted-foreground px-2 pb-2 text-[12px]">No scheduled tasks yet.</p>
                ) : (
                    <ul className="flex flex-col gap-0.5">
                        {tasks.tasks.map((task) => (
                            <li key={task.uuid}>
                                <Link
                                    href={`${tasksHref}?task_uuid=${task.uuid}`}
                                    className={cn(
                                        'hover:bg-accent flex items-center gap-2 rounded-lg px-2 py-1.5 text-[13px]',
                                        selected?.uuid === task.uuid && 'bg-accent font-medium',
                                    )}
                                >
                                    <StatusDot status={task.enabled ? task.lastStatus : ''} />
                                    <span className="min-w-0 flex-1 truncate">{task.name}</span>
                                    {!task.enabled ? (
                                        <span className="text-muted-foreground text-[11px]">Off</span>
                                    ) : null}
                                </Link>
                            </li>
                        ))}
                    </ul>
                )}
            </section>

            <div className="flex min-w-0 flex-col gap-5">
                {adding && tasks.canUpdate ? (
                    <U04Section title="New scheduled task" description="Run a command in a container on a schedule.">
                        <Form action={tasksHref} method="post" className="flex flex-col gap-4">
                            {({ processing, errors }) => (
                                <>
                                    <TaskFields task={null} tasks={tasks} errors={errors} />
                                    <div>
                                        <Button type="submit" disabled={processing}>
                                            Add task
                                        </Button>
                                    </div>
                                </>
                            )}
                        </Form>
                    </U04Section>
                ) : null}

                {selected ? (
                    <>
                        <U04Section
                            title={selected.name}
                            description={
                                selected.enabled
                                    ? `Runs ${selected.frequency} (${tasks.serverTimezone}).`
                                    : selected.disabledReason !== ''
                                      ? `Disabled: ${selected.disabledReason}`
                                      : 'Disabled.'
                            }
                            actions={
                                tasks.canUpdate ? (
                                    <>
                                        <Form action={`${tasksHref}/${selected.uuid}/execute`} method="post">
                                            {({ processing }) => (
                                                <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                                    Run now
                                                </Button>
                                            )}
                                        </Form>
                                        <Form action={`${tasksHref}/${selected.uuid}/toggle`} method="post">
                                            {({ processing }) => (
                                                <Button type="submit" size="sm" variant="outline" disabled={processing}>
                                                    {selected.enabled ? 'Disable' : 'Enable'}
                                                </Button>
                                            )}
                                        </Form>
                                    </>
                                ) : null
                            }
                        >
                            <Form
                                key={selected.uuid}
                                action={`${tasksHref}/${selected.uuid}/update`}
                                method="post"
                                className="flex flex-col gap-4"
                            >
                                {({ processing, errors }) => (
                                    <>
                                        <input type="hidden" name="enabled" value={selected.enabled ? '1' : '0'} />
                                        <TaskFields task={selected} tasks={tasks} errors={errors} />
                                        {tasks.canUpdate ? (
                                            <div className="flex flex-wrap items-center gap-2">
                                                <Button type="submit" disabled={processing}>
                                                    Save task
                                                </Button>
                                            </div>
                                        ) : null}
                                    </>
                                )}
                            </Form>
                            {tasks.canDelete ? (
                                <Form
                                    action={`${tasksHref}/${selected.uuid}/delete`}
                                    method="post"
                                    className="mt-4 border-t pt-4"
                                >
                                    {({ processing }) => (
                                        <Button type="submit" variant="destructive" size="sm" disabled={processing}>
                                            Delete task
                                        </Button>
                                    )}
                                </Form>
                            ) : null}
                        </U04Section>

                        <U04Section title="Recent runs" description="The last 20 runs of this task.">
                            {tasks.executions.length === 0 ? (
                                <p className="text-muted-foreground text-[12px]">This task has not run yet.</p>
                            ) : (
                                <ul className="flex flex-col gap-0.5">
                                    {tasks.executions.map((execution) => (
                                        <ExecutionRow
                                            key={execution.uuid}
                                            execution={execution}
                                            active={tasks.log?.uuid === execution.uuid}
                                            href={`${tasksHref}?task_uuid=${selected.uuid}&execution=${execution.uuid}`}
                                        />
                                    ))}
                                </ul>
                            )}
                            {tasks.log ? (
                                <div className="mt-4 flex flex-col gap-2 border-t pt-4">
                                    <pre className="bg-muted/40 max-h-96 overflow-auto rounded-lg border p-3 font-mono text-[12px] leading-5 whitespace-pre-wrap">
                                        {tasks.log.lines.join('\n')}
                                    </pre>
                                    {tasks.log.hasMore ? (
                                        <div>
                                            <Link
                                                href={`${tasksHref}?task_uuid=${selected.uuid}&execution=${tasks.log.uuid}&log_page=${tasks.log.page + 1}`}
                                                preserveScroll
                                                className="text-[12px] underline"
                                            >
                                                Load more lines
                                            </Link>
                                        </div>
                                    ) : null}
                                </div>
                            ) : null}
                        </U04Section>
                    </>
                ) : tasks.tasks.length > 0 ? (
                    <section className="bg-card rounded-xl border p-4 shadow-sm">
                        <p className="text-muted-foreground text-[12px]">Pick a task to see its settings and runs.</p>
                    </section>
                ) : null}
            </div>
        </div>
    );
}
