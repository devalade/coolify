import { Copy, Download, Pause, Play, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { toast } from '@ui-sdk/react/toast';

import { Button } from '@/components/ui/button';

interface LogsPanelProps {
    url: string;
    container: string;
    displayName: string;
    status: string;
    statusType: 'success' | 'warning' | 'error';
    disabled?: boolean;
}

const selectClass = 'border-input bg-background h-8 rounded-md border px-2 text-[12px] shadow-xs';

export default function U14LogsPanel({ url, container, displayName, status, statusType, disabled }: LogsPanelProps) {
    const [logs, setLogs] = useState('');
    const [error, setError] = useState('');
    const [loading, setLoading] = useState(false);
    const [lines, setLines] = useState('100');
    const [timestamps, setTimestamps] = useState(true);
    const [follow, setFollow] = useState(false);
    const panel = useRef<HTMLPreElement | null>(null);

    const load = useCallback(() => {
        if (disabled) {
            return;
        }
        setLoading(true);
        const query = new URLSearchParams({ lines, timestamps: timestamps ? '1' : '0' });
        void fetch(`${url}?${query.toString()}`, { headers: { Accept: 'application/json' } })
            .then(async (response) => {
                const body = (await response.json()) as { logs?: string; error?: string; message?: string };
                if (!response.ok) {
                    throw new Error(body.message ?? 'The logs could not be loaded.');
                }
                setLogs(body.logs ?? '');
                setError(body.error ?? '');
            })
            .catch((reason: unknown) => {
                setError(reason instanceof Error ? reason.message : 'The logs could not be loaded.');
            })
            .finally(() => setLoading(false));
    }, [url, lines, timestamps, disabled]);

    useEffect(() => {
        load();
    }, [load]);

    useEffect(() => {
        if (!follow) {
            return;
        }
        const timer = window.setInterval(load, 5000);

        return () => window.clearInterval(timer);
    }, [follow, load]);

    useEffect(() => {
        if (follow && panel.current) {
            panel.current.scrollTop = panel.current.scrollHeight;
        }
    }, [logs, follow]);

    const copy = async () => {
        try {
            await navigator.clipboard.writeText(logs);
            toast.success('Logs copied to clipboard.');
        } catch {
            toast.error('The logs could not be copied.');
        }
    };

    const download = () => {
        const blob = new Blob([logs], { type: 'text/plain' });
        const href = URL.createObjectURL(blob);
        const link = document.createElement('a');
        link.href = href;
        link.download = `${container}.log`;
        link.click();
        URL.revokeObjectURL(href);
    };

    return (
        <div className="flex min-w-0 flex-col gap-3">
            <div className="flex flex-wrap items-center gap-2">
                <span className="bg-card inline-flex h-8 items-center gap-1.5 rounded-full border px-2 text-[11px] font-medium">
                    <span
                        aria-hidden="true"
                        className={
                            statusType === 'success'
                                ? 'bg-success size-1.5 rounded-full'
                                : statusType === 'warning'
                                  ? 'bg-warning size-1.5 rounded-full'
                                  : 'bg-error size-1.5 rounded-full'
                        }
                    />
                    {status}
                </span>
                <select
                    aria-label="Lines"
                    className={selectClass}
                    value={lines}
                    onChange={(event) => setLines(event.target.value)}
                >
                    <option value="100">100 lines</option>
                    <option value="500">500 lines</option>
                    <option value="1000">1000 lines</option>
                    <option value="all">All lines</option>
                </select>
                <label className="text-muted-foreground flex h-8 items-center gap-1.5 text-[12px]">
                    <input
                        type="checkbox"
                        checked={timestamps}
                        onChange={(event) => setTimestamps(event.target.checked)}
                    />
                    Timestamps
                </label>
                <div className="flex flex-wrap items-center gap-2 sm:ml-auto">
                    <Button type="button" variant="outline" size="sm" onClick={load} disabled={loading || disabled}>
                        <RefreshCw aria-hidden="true" className="size-3.5" />
                        Refresh
                    </Button>
                    <Button
                        type="button"
                        variant={follow ? 'default' : 'outline'}
                        size="sm"
                        onClick={() => setFollow((value) => !value)}
                        disabled={disabled}
                    >
                        {follow ? (
                            <>
                                <Pause aria-hidden="true" className="size-3.5" />
                                Stop following
                            </>
                        ) : (
                            <>
                                <Play aria-hidden="true" className="size-3.5" />
                                Follow
                            </>
                        )}
                    </Button>
                    <Button type="button" variant="outline" size="sm" onClick={() => void copy()} disabled={!logs}>
                        <Copy aria-hidden="true" className="size-3.5" />
                        Copy
                    </Button>
                    <Button type="button" variant="outline" size="sm" onClick={download} disabled={!logs}>
                        <Download aria-hidden="true" className="size-3.5" />
                        Download
                    </Button>
                </div>
            </div>

            {disabled ? (
                <div className="flex min-h-28 items-center justify-center rounded-lg border border-dashed px-6 text-center">
                    <p className="text-muted-foreground text-[12px]">{displayName} is unavailable on this server.</p>
                </div>
            ) : error ? (
                <p className="text-destructive text-[12px]">{error}</p>
            ) : null}

            {!disabled ? (
                <pre
                    ref={panel}
                    aria-label={`${displayName} logs`}
                    className="bg-muted/40 h-[60vh] min-h-72 overflow-auto rounded-lg border p-3 font-mono text-[11px] whitespace-pre-wrap"
                >
                    {logs || (loading ? 'Loading logs…' : 'No log output.')}
                </pre>
            ) : null}
        </div>
    );
}
