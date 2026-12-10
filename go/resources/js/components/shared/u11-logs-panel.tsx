import { Check, Copy, Download, Pause, Play } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';

import { U04Select } from '@/components/application/ApplicationShell';
import { Button, buttonVariants } from '@/components/ui/button';
import { cn } from '@/lib/utils';

import { getJSON, postJSON } from './u11-http';
import type { U11LogsPage, U11LogsState, U11Option, U11Source } from './u11-types';

const lineOptions = [
    { value: '100', label: '100 lines' },
    { value: '500', label: '500 lines' },
    { value: '1000', label: '1,000 lines' },
    { value: '5000', label: '5,000 lines' },
    { value: '-1', label: 'All lines' },
];

const timestampPattern = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,9})?Z /;

/**
 * The runtime logs of an application, a database or a service, ported from
 * App\Livewire\Project\Shared\Logs and GetLogs: the containers of the resource
 * on its servers, one stream per service, the line count, the live refresh, the
 * timestamps flag, copy and download.
 */
export default function U11LogsPanel({ logs }: { logs: U11LogsPage }) {
    const [state, setState] = useState<U11LogsState | null>(null);
    const [deployment, setDeployment] = useState(logs.pullRequestId || '0');
    const [service, setService] = useState(logs.service);
    const [lines, setLines] = useState('100');
    const [text, setText] = useState('');
    const [loading, setLoading] = useState(false);
    const [error, setError] = useState('');
    const [stream, setStream] = useState(false);
    const [search, setSearch] = useState('');
    const [timestamps, setTimestamps] = useState(true);
    const [copied, setCopied] = useState(false);
    const viewport = useRef<HTMLPreElement>(null);

    useEffect(() => {
        const controller = new AbortController();
        const query = new URLSearchParams({ pull_request_id: deployment, service });
        void getJSON<U11LogsState>(`${logs.base}/logs/containers?${query.toString()}`, controller.signal).then(
            (result) => {
                if (controller.signal.aborted) {
                    return;
                }
                if (result.data) {
                    setState(result.data);
                    setTimestamps(result.data.showTimestamps);
                } else {
                    setError('The containers could not be loaded.');
                }
            },
        );

        return () => controller.abort();
    }, [logs.base, deployment, service]);

    const sources: U11Source[] = useMemo(() => state?.selection.sources ?? [], [state]);
    const sourcesParam = useMemo(() => JSON.stringify(sources), [sources]);

    const dataURL = useCallback(
        (mode: 'view' | 'copy' | 'download') => {
            const query = new URLSearchParams({
                sources: sourcesParam,
                lines,
                mode,
                timestamps: timestamps ? '1' : '0',
                pull_request_id: state?.selection.deployment ?? '0',
            });

            return `${logs.base}/logs/data?${query.toString()}`;
        },
        [logs.base, sourcesParam, lines, timestamps, state?.selection.deployment],
    );

    const refresh = useCallback(
        async (quiet: boolean) => {
            if (sources.length === 0 || !state?.canReadLogs) {
                return;
            }
            if (!quiet) {
                setLoading(true);
            }
            const result = await getJSON<{ logs?: string; error?: string }>(dataURL('view'));
            setLoading(false);
            if (result.data?.logs !== undefined) {
                setText(result.data.logs);
                setError('');
            } else {
                setError(result.data?.error ?? 'The logs could not be read.');
            }
        },
        [sources.length, state?.canReadLogs, dataURL],
    );

    useEffect(() => {
        void refresh(false);
    }, [refresh]);

    useEffect(() => {
        if (!stream) {
            return;
        }
        const timer = window.setInterval(() => void refresh(true), 3000);

        return () => window.clearInterval(timer);
    }, [stream, refresh]);

    useEffect(() => {
        if (stream && viewport.current) {
            viewport.current.scrollTop = viewport.current.scrollHeight;
        }
    }, [text, stream]);

    const visible = useMemo(() => {
        const needle = search.trim().toLowerCase();

        return text
            .split('\n')
            .map((line) => (timestamps ? line : line.replace(timestampPattern, '')))
            .filter((line) => needle === '' || line.toLowerCase().includes(needle))
            .join('\n');
    }, [text, search, timestamps]);

    const toggleTimestamps = async () => {
        const next = !timestamps;
        setTimestamps(next);
        if (state?.canUpdate && sources[0]) {
            const result = await postJSON(`${logs.base}/logs/timestamps`, {
                container: sources[0].container,
                value: next,
            });
            if (!result.ok) {
                setTimestamps(!next);
            }
        }
    };

    const copy = async () => {
        const result = await getJSON<{ logs?: string }>(dataURL('copy'));
        if (result.data?.logs !== undefined) {
            await navigator.clipboard.writeText(result.data.logs);
            setCopied(true);
            window.setTimeout(() => setCopied(false), 1500);
        }
    };

    if (state === null) {
        return <Notice>{error || 'Loading containers…'}</Notice>;
    }
    if (!state.canReadLogs) {
        return (
            <Notice>
                Only members who can edit this resource can read its logs, because container output can contain secrets.
            </Notice>
        );
    }
    if (!state.hasServers) {
        return <Notice>The server of this resource is not reachable, so there are no logs to show.</Notice>;
    }

    const serverErrors = Object.values(state.serverErrors);
    if (sources.length === 0) {
        return (
            <div className="flex flex-col gap-3">
                {serverErrors.map((message) => (
                    <p key={message} className="text-destructive text-[12px]">
                        {message}
                    </p>
                ))}
                <Notice>No containers were found. Start the resource to see its logs.</Notice>
            </div>
        );
    }

    return (
        <section className="bg-card flex flex-col gap-3 rounded-xl border p-3 shadow-sm">
            <div className="flex flex-wrap items-end gap-3">
                {state.selection.deployments.length > 1 ? (
                    <div className="w-full sm:w-48">
                        <U04Select
                            key={`deployment-${state.selection.deployment}`}
                            name="deployment"
                            label="Deployment"
                            defaultValue={state.selection.deployment}
                            options={optionsOf(state.selection.deployments)}
                            onChange={(value) => {
                                setDeployment(value);
                                setService('');
                            }}
                        />
                    </div>
                ) : null}
                {state.selection.services.length > 1 ? (
                    <div className="w-full sm:w-56">
                        <U04Select
                            key={`service-${state.selection.service}`}
                            name="service"
                            label="Service"
                            defaultValue={state.selection.service}
                            options={optionsOf(state.selection.services)}
                            onChange={setService}
                        />
                    </div>
                ) : null}
                <div className="w-full sm:w-40">
                    <U04Select
                        name="lines"
                        label="Lines"
                        defaultValue={lines}
                        options={lineOptions}
                        onChange={setLines}
                    />
                </div>
                <div className="flex min-w-40 flex-1 flex-col gap-1.5">
                    <label htmlFor="u11-log-search" className="text-[12px] font-medium">
                        Filter
                    </label>
                    <input
                        id="u11-log-search"
                        value={search}
                        onChange={(event) => setSearch(event.target.value)}
                        placeholder="Search the loaded lines"
                        className="border-input bg-background h-8 w-full rounded-lg border px-3 text-[13px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                    />
                </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
                <Button
                    type="button"
                    variant={stream ? 'default' : 'outline'}
                    onClick={() => setStream((current) => !current)}
                >
                    {stream ? (
                        <Pause aria-hidden="true" className="size-3.5" />
                    ) : (
                        <Play aria-hidden="true" className="size-3.5" />
                    )}
                    {stream ? 'Streaming' : 'Stream'}
                </Button>
                <Button type="button" variant="outline" onClick={() => void toggleTimestamps()}>
                    {timestamps ? 'Hide timestamps' : 'Show timestamps'}
                </Button>
                <Button type="button" variant="outline" onClick={() => void copy()}>
                    {copied ? (
                        <Check aria-hidden="true" className="size-3.5" />
                    ) : (
                        <Copy aria-hidden="true" className="size-3.5" />
                    )}
                    {copied ? 'Copied' : 'Copy'}
                </Button>
                <a href={dataURL('download')} download className={buttonVariants({ variant: 'outline' })}>
                    <Download aria-hidden="true" className="size-3.5" />
                    Download all
                </a>
                {loading ? <span className="text-muted-foreground text-[11px]">Loading…</span> : null}
                {sources.length > 1 ? (
                    <span className="text-muted-foreground text-[11px]">
                        {sources.length} containers, merged by time
                    </span>
                ) : (
                    <span className="text-muted-foreground font-mono text-[11px]">{sources[0]?.container}</span>
                )}
            </div>

            {error ? <p className="text-destructive text-[12px]">{error}</p> : null}
            {serverErrors.map((message) => (
                <p key={message} className="text-destructive text-[12px]">
                    {message}
                </p>
            ))}

            <pre
                ref={viewport}
                aria-label="Container logs"
                tabIndex={0}
                className={cn(
                    'bg-background max-h-[32rem] min-h-48 overflow-auto rounded-lg border p-3 font-mono text-[11px] leading-5 whitespace-pre-wrap break-all',
                    visible === '' && 'text-muted-foreground',
                )}
            >
                {visible === '' ? 'No log lines in this range.' : visible}
            </pre>
        </section>
    );
}

function optionsOf(options: U11Option[]): { value: string; label: string }[] {
    return options.map((option) => ({
        value: option.value,
        label: `${option.label}${option.state ? ` · ${option.state}` : ''}${option.description ? ` · ${option.description}` : ''}`,
    }));
}

function Notice({ children }: { children: React.ReactNode }) {
    return (
        <section className="bg-card rounded-xl border p-4 shadow-sm">
            <p className="text-muted-foreground text-[12px] leading-5">{children}</p>
        </section>
    );
}
