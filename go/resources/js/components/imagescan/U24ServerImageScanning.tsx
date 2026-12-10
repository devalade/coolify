import { router } from '@inertiajs/react';
import { Check, Circle, Loader2, X } from 'lucide-react';
import { useState } from 'react';

import { SettingsSection } from '@/components/server/ServerShell';
import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';

import U24ScanSettings from './U24ScanSettings';
import type { U24ServerImageScanning as Scanning } from './u24-types';

type Step = 'idle' | 'pending' | 'running' | 'success' | 'error';

function pullState(state: string, failedStep: string): Step {
    switch (state) {
        case 'pulling':
            return 'running';
        case 'updating_database':
        case 'ready':
            return 'success';
        case 'failed':
            return ['pulling', 'setup', 'connection'].includes(failedStep) ? 'error' : 'success';
        default:
            return 'idle';
    }
}

function databaseState(state: string, failedStep: string): Step {
    switch (state) {
        case 'pulling':
            return 'pending';
        case 'updating_database':
            return 'running';
        case 'ready':
            return 'success';
        case 'failed':
            return failedStep === 'updating_database' ? 'error' : 'pending';
        default:
            return 'idle';
    }
}

function StepRow({ title, status, description }: { title: string; status: Step; description: string }) {
    const Icon = status === 'success' ? Check : status === 'error' ? X : status === 'running' ? Loader2 : Circle;

    return (
        <div className="flex items-start gap-3 p-3">
            <Icon
                aria-hidden="true"
                className={`mt-0.5 size-4 shrink-0 ${status === 'error' ? 'text-error' : status === 'success' ? 'text-success' : 'text-muted-foreground'} ${status === 'running' ? 'animate-spin' : ''}`}
            />
            <div>
                <p className="text-[13px] font-medium">{title}</p>
                <p className="text-muted-foreground text-[12px]">{description}</p>
            </div>
        </div>
    );
}

function LimitSelect({
    id,
    label,
    helper,
    field,
    value,
    options,
    base,
    disabled,
}: {
    id: string;
    label: string;
    helper: string;
    field: string;
    value: string;
    options: { value: string; label: string }[];
    base: string;
    disabled: boolean;
}) {
    return (
        <div className="grid content-start gap-1.5">
            <Label htmlFor={id}>{label}</Label>
            <select
                id={id}
                value={value}
                disabled={disabled}
                onChange={(event) =>
                    router.patch(`${base}/limits`, { field, value: event.target.value }, { preserveScroll: true })
                }
                className="border-input h-9 rounded-md border bg-transparent px-3 text-sm disabled:opacity-50"
            >
                {options.map((option) => (
                    <option key={option.value} value={option.value}>
                        {option.label}
                    </option>
                ))}
            </select>
            <p className="text-muted-foreground text-[11px]">{helper}</p>
        </div>
    );
}

/** ServerImageScanning: turn scanning on or off, the scanner state, its limits, and the rules of the server. */
export default function U24ServerImageScanning({
    scanning,
    serverName,
    uuid,
}: {
    scanning: Scanning;
    serverName: string;
    uuid: string;
}) {
    const [confirm, setConfirm] = useState<'toggle' | 'delete' | null>(null);
    const base = `/server/${uuid}/security/vulnerabilities/image-scanning`;
    const pull = pullState(scanning.prepareState, scanning.failedStep);
    const database = databaseState(scanning.prepareState, scanning.failedStep);
    const run = (action: string) => {
        setConfirm(null);
        router.post(`${base}/${action}`, {}, { preserveScroll: true });
    };

    const helper = [
        'Scan the images on this server for known vulnerabilities before and after deployments. Coolify also scans the operating system packages of the server every day.',
        `Scanner tools: ${scanning.toolVersions}.`,
        `Coolify downloads the latest vulnerability database every day, between 02:00 and 05:00 server time.${scanning.builtAt ? ` Database built ${scanning.builtAt}.` : ''}`,
        scanning.diskUsed ? `Disk used by scanner data: ${scanning.diskUsed}.` : '',
        scanning.costText,
    ]
        .filter((line) => line !== '')
        .join(' ');

    return (
        <SettingsSection
            title="Image scanning"
            description={helper}
            actions={
                scanning.canUpdate ? (
                    <>
                        {scanning.enabled && (scanning.prepareState === '' || scanning.prepareState === 'failed') ? (
                            <Button size="sm" variant="outline" onClick={() => run('prepare')}>
                                {scanning.prepareState === 'failed' ? 'Try again' : 'Get scanner'}
                            </Button>
                        ) : null}
                        {!scanning.enabled || scanning.hasScannerData ? (
                            <Button size="sm" variant="destructive" onClick={() => setConfirm('delete')}>
                                Delete scanner data
                            </Button>
                        ) : null}
                        <Button
                            size="sm"
                            variant={scanning.enabled ? 'outline' : 'default'}
                            onClick={() => setConfirm('toggle')}
                        >
                            {scanning.enabled ? 'Disable' : 'Enable'}
                        </Button>
                    </>
                ) : null
            }
        >
            {!scanning.enabled ? (
                <div className="text-muted-foreground rounded-lg border border-dashed p-4 text-[13px]">
                    <p className="text-foreground font-medium">Image scanning is off for {serverName}.</p>
                    <p>{scanning.costText}</p>
                    {!scanning.canUpdate ? <p className="mt-2">Ask a team admin to turn it on.</p> : null}
                </div>
            ) : scanning.prepareState !== 'ready' ? (
                <div className="divide-y rounded-lg border">
                    <StepRow
                        title="Get scanner"
                        status={pull}
                        description={
                            pull === 'running'
                                ? 'Pulling the scanner images.'
                                : pull === 'success'
                                  ? 'The scanner images are on this server.'
                                  : pull === 'error'
                                    ? scanning.failedStep === 'setup'
                                        ? 'Coolify could not set up the scanner storage on the server. Check that the SSH user can run Docker commands.'
                                        : scanning.failedStep === 'connection'
                                          ? 'Coolify could not connect to the server. Check that the server is reachable, then try again.'
                                          : `Coolify could not pull the scanner images. Check that the server can reach ${scanning.registries}.`
                                    : 'Not done yet.'
                        }
                    />
                    <StepRow
                        title="Update database"
                        status={database}
                        description={
                            database === 'running'
                                ? 'Downloading the vulnerability database.'
                                : database === 'success'
                                  ? scanning.builtAt
                                      ? `Database built ${scanning.builtAt}.`
                                      : 'The vulnerability database is up to date.'
                                  : database === 'error'
                                    ? 'Coolify could not download the vulnerability database.'
                                    : 'Not done yet.'
                        }
                    />
                </div>
            ) : null}

            <div className="mt-5 border-t pt-5">
                <h3 className="text-[13px] font-semibold">Scanner limits</h3>
                <p className="text-muted-foreground mb-3 text-[11px]">
                    Limits of each scanner step on this server. Raise one when a scan stops because it took too long or
                    ran out of memory. A new limit applies to the next scan.
                </p>
                <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
                    <LimitSelect
                        id="u24-syft-timeout"
                        label="Syft time limit"
                        field="syftTimeout"
                        value={scanning.syftTimeout}
                        options={scanning.timeoutOptions}
                        base={base}
                        disabled={!scanning.canUpdate}
                        helper="Time to export one local image from Docker, and time to list its packages. Large images and slow disks need more time."
                    />
                    <LimitSelect
                        id="u24-grype-timeout"
                        label="Grype time limit"
                        field="grypeTimeout"
                        value={scanning.grypeTimeout}
                        options={scanning.timeoutOptions}
                        base={base}
                        disabled={!scanning.canUpdate}
                        helper="Time to check the vulnerability database, and time to match the packages of one image with it. Slow disks need more time."
                    />
                    <LimitSelect
                        id="u24-cpus"
                        label="Scanner CPU limit"
                        field="cpus"
                        value={scanning.cpus}
                        options={scanning.cpuOptions}
                        base={base}
                        disabled={!scanning.canUpdate}
                        helper="CPUs that each scanner step can use. Values above the CPU count of this server are not listed."
                    />
                    <LimitSelect
                        id="u24-memory"
                        label="Scanner memory limit"
                        field="memory"
                        value={scanning.memoryMb}
                        options={scanning.memoryOptions}
                        base={base}
                        disabled={!scanning.canUpdate}
                        helper="Memory that each scanner step can use. Values above the memory of this server are not listed. The server must also have this much free memory when a scan runs."
                    />
                </div>
            </div>

            <div className="mt-5 border-t pt-5">
                <U24ScanSettings settings={scanning.settings} title="Scan rules" />
            </div>

            <Dialog open={confirm === 'toggle'} onOpenChange={(open) => !open && setConfirm(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>
                            {scanning.enabled ? 'Disable image scanning?' : 'Enable image scanning?'}
                        </DialogTitle>
                        <DialogDescription>
                            {scanning.enabled
                                ? 'New deployments and running images on this server are no longer checked for vulnerabilities. Coolify stops scanning the images and the operating system packages of this server. Scan results and scanner data on the server stay.'
                                : `Scans run on this server and use its resources. You can disable it again at any time. ${scanning.costText}`}
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setConfirm(null)}>
                            Cancel
                        </Button>
                        <Button onClick={() => run(scanning.enabled ? 'disable' : 'enable')}>
                            {scanning.enabled ? 'Disable image scanning' : 'Enable image scanning'}
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
            <Dialog open={confirm === 'delete'} onOpenChange={(open) => !open && setConfirm(null)}>
                <DialogContent>
                    <DialogHeader>
                        <DialogTitle>Delete scanner data?</DialogTitle>
                        <DialogDescription>
                            Coolify removes the stored SBOMs, the vulnerability database, and the scanner images from
                            this server. Scan results in Coolify stay. The next scan gets the scanner again.
                        </DialogDescription>
                    </DialogHeader>
                    <DialogFooter>
                        <Button variant="outline" onClick={() => setConfirm(null)}>
                            Cancel
                        </Button>
                        <Button variant="destructive" onClick={() => run('delete-data')}>
                            Delete scanner data
                        </Button>
                    </DialogFooter>
                </DialogContent>
            </Dialog>
        </SettingsSection>
    );
}
