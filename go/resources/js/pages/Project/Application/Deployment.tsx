import { Form, Link, usePoll } from '@inertiajs/react';
import { ArrowDown, Clock, Copy, Download, Search, Square, X } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';

import U05Shell, { StatusDot, U05Section } from '@/components/application/U05Shell';
import type { ApplicationScreen, DeploymentLogLine, DeploymentView } from '@/components/application/u05-types';
import type { Shell } from '@/components/app-shell/types';
import { Button, buttonVariants } from '@/components/ui/button';
import { cn } from '@/lib/utils';
import { toast } from '@ui-sdk/react/toast';

interface DeploymentProps {
    shell: Shell;
    screen: ApplicationScreen;
    deployment: DeploymentView;
}

export default function ApplicationDeployment({ screen, deployment }: DeploymentProps) {
    const base = `/project/${screen.project.uuid}/environment/${screen.environment.uuid}/application/${screen.application.uuid}`;
    const href = `${base}/deployment/${deployment.uuid}`;
    const viewport = useRef<HTMLDivElement>(null);
    const [showTimestamps, setShowTimestamps] = useState(true);
    const [query, setQuery] = useState('');
    const [follow, setFollow] = useState(!deployment.isDone);

    usePoll(2000, { only: ['deployment'] }, { autoStart: !deployment.isDone });

    useEffect(() => {
        if (!follow || !viewport.current) {
            return;
        }
        viewport.current.scrollTop = viewport.current.scrollHeight;
    }, [deployment.lines, follow]);

    const visible = useMemo(() => {
        const needle = query.trim().toLowerCase();
        if (needle === '') {
            return deployment.lines;
        }

        return deployment.lines.filter((line) => `${line.timestamp} ${lineText(line)}`.toLowerCase().includes(needle));
    }, [deployment.lines, query]);

    const exportText = (withTimestamps: boolean) =>
        visible.map((line) => (withTimestamps ? `${line.timestamp} ${lineText(line)}` : lineText(line))).join('\n');

    return (
        <U05Shell screen={screen} active="deployment">
            <U05Section
                title={`Deployment ${deployment.commitShort || deployment.uuid}`}
                description={`${deployment.sourceLabel}${deployment.serverName ? ` on ${deployment.serverName}` : ''} · ${deployment.duration}`}
                actions={
                    <div className="flex flex-wrap items-center gap-2">
                        <StatusDot status={deployment.statusLabel} type={deployment.statusType} />
                        {deployment.canForceStart ? (
                            <Form action={`${href}/force-start`} method="post">
                                {({ processing }) => (
                                    <Button type="submit" variant="outline" size="sm" disabled={processing}>
                                        Force start
                                    </Button>
                                )}
                            </Form>
                        ) : null}
                        {deployment.canCancel ? (
                            <Form action={`${href}/cancel`} method="post">
                                {({ processing }) => (
                                    <Button type="submit" variant="destructive" size="sm" disabled={processing}>
                                        <Square aria-hidden="true" />
                                        Cancel deployment
                                    </Button>
                                )}
                            </Form>
                        ) : null}
                    </div>
                }
            >
                <div className="flex flex-col gap-3">
                    <div className="flex flex-wrap items-center gap-2">
                        <div className="relative min-w-56 flex-1">
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2"
                            />
                            <input
                                type="search"
                                aria-label="Find in logs"
                                placeholder="Find in logs"
                                value={query}
                                onChange={(event) => setQuery(event.target.value)}
                                className="border-input bg-background h-8 w-full rounded-lg border pr-3 pl-8 text-[12px] shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]"
                            />
                        </div>
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            aria-pressed={showTimestamps}
                            onClick={() => setShowTimestamps((current) => !current)}
                        >
                            <Clock aria-hidden="true" />
                            Timestamps
                        </Button>
                        {!deployment.isDone ? (
                            <Button type="button" variant="outline" size="sm" aria-pressed={follow} onClick={() => setFollow((current) => !current)}>
                                <ArrowDown aria-hidden="true" />
                                Follow
                            </Button>
                        ) : null}
                        {deployment.canToggleDebug ? (
                            <Form action={`${href}/debug`} method="post">
                                {({ processing }) => (
                                    <Button type="submit" variant="outline" size="sm" disabled={processing} aria-pressed={deployment.debugEnabled}>
                                        Debug logs
                                    </Button>
                                )}
                            </Form>
                        ) : null}
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => {
                                void navigator.clipboard
                                    .writeText(exportText(showTimestamps))
                                    .then(() => toast.success('Logs copied to clipboard.'))
                                    .catch(() => toast.error('Failed to copy logs to clipboard.'));
                            }}
                        >
                            <Copy aria-hidden="true" />
                            Copy
                        </Button>
                        <Button
                            type="button"
                            variant="outline"
                            size="sm"
                            onClick={() => {
                                const blob = new Blob([`${exportText(showTimestamps)}\n`], { type: 'text/plain' });
                                const url = URL.createObjectURL(blob);
                                const anchor = document.createElement('a');
                                anchor.href = url;
                                anchor.download = `deployment-${deployment.uuid}.txt`;
                                anchor.click();
                                URL.revokeObjectURL(url);
                            }}
                        >
                            <Download aria-hidden="true" />
                            Download
                        </Button>
                        {deployment.canDownloadAllLogs ? (
                            <a href={`${href}/logs`} className={buttonVariants({ variant: 'outline', size: 'sm' })}>
                                <Download aria-hidden="true" />
                                Download full log
                            </a>
                        ) : null}
                    </div>

                    {deployment.imageScanGate ? (
                        <div className="border-warning/40 bg-warning/10 flex flex-col gap-1 rounded-lg border px-3 py-2 text-[12px]">
                            <span className="font-medium">
                                {deployment.imageScanGate.blocked
                                    ? 'The image scan blocked this deployment.'
                                    : 'The image scan could not run for this deployment.'}
                            </span>
                            {deployment.imageScanGate.blocked ? (
                                <span className="text-muted-foreground">
                                    Review the vulnerabilities, or deploy anyway to run this commit with the gate bypassed.
                                </span>
                            ) : null}
                            {deployment.canDeployAnyway ? (
                                <Form action={`${href}/deploy-anyway`} method="post">
                                    {({ processing }) => (
                                        <Button type="submit" size="sm" className="self-start" disabled={processing}>
                                            Deploy anyway
                                        </Button>
                                    )}
                                </Form>
                            ) : null}
                        </div>
                    ) : null}

                    <div
                        ref={viewport}
                        tabIndex={0}
                        aria-label="Deployment logs"
                        className="bg-background max-h-[70vh] min-h-40 overflow-y-auto rounded-lg border font-mono text-[11px] leading-relaxed"
                    >
                        {visible.length === 0 ? (
                            <p className="text-muted-foreground p-3">{query.trim() === '' ? 'No logs yet.' : 'No matches found.'}</p>
                        ) : (
                            <div className="flex flex-col p-2">
                                {visible.map((line, index) => (
                                    <div key={`${line.timestamp}-${index}`} className={cn('flex gap-2', line.command && 'mt-2')}>
                                        {showTimestamps ? (
                                            <span className="text-muted-foreground w-40 shrink-0 whitespace-nowrap">{line.timestamp}</span>
                                        ) : null}
                                        <span
                                            className={cn(
                                                'break-all whitespace-pre-wrap',
                                                line.stderr && 'text-destructive',
                                                line.hidden && 'text-warning',
                                                line.command && 'font-bold',
                                            )}
                                        >
                                            {lineText(line)}
                                        </span>
                                    </div>
                                ))}
                            </div>
                        )}
                    </div>
                    <div className="text-muted-foreground flex flex-wrap items-center justify-between gap-2 text-[11px]">
                        <span>
                            {deployment.commit ? (
                                <>
                                    {deployment.commitUrl ? (
                                        <a href={deployment.commitUrl} target="_blank" rel="noopener noreferrer" className="underline underline-offset-2">
                                            {deployment.commitShort}
                                        </a>
                                    ) : (
                                        <span className="font-mono">{deployment.commitShort}</span>
                                    )}
                                    {deployment.commitMessage ? ` · ${deployment.commitMessage}` : null}
                                </>
                            ) : (
                                'No commit'
                            )}
                        </span>
                        <Link href={`${base}/deployment`} className="underline underline-offset-2">
                            All deployments
                        </Link>
                    </div>
                </div>
            </U05Section>
        </U05Shell>
    );
}

function lineText(line: DeploymentLogLine): string {
    const text = line.line.trim();

    return line.command ? `[CMD]: ${text}` : text;
}
