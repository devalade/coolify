import { router, useForm } from '@inertiajs/react';
import { Download, RefreshCw, Search } from 'lucide-react';
import { useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import U24ServerImageScanning from '@/components/imagescan/U24ServerImageScanning';
import type { U24ServerImageScanning as U24Scanning } from '@/components/imagescan/u24-types';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';

interface Finding {
    id: string;
    displayId: string;
    aliases: string[];
    severity: string;
    package: string;
    version: string;
    fixedIn: string;
    title: string;
    risk: number | null;
    kev: boolean;
    kernelStatus: string;
    otherKernel: boolean;
}

interface ScanState {
    scannedAt: string;
    running: boolean;
    error: string;
    truncated: boolean;
}

interface VulnerabilitiesProps {
    shell: Shell;
    server: ServerSummary;
    rows: Finding[];
    total: number;
    active: number;
    otherKernels: number;
    page: number;
    lastPage: number;
    perPage: number;
    search: string;
    sort: string;
    showOther: boolean;
    runningKernel: string;
    bootKernel: string;
    scan: ScanState;
    scanAvailable: boolean;
    canManage: boolean;
    imageScanning: U24Scanning;
}

const severityClass: Record<string, string> = {
    critical: 'border-error/40 bg-error/10 text-error',
    high: 'border-warning/40 bg-warning/10 text-warning',
    medium: 'border-warning/30 bg-warning/5 text-warning',
    low: 'border-border bg-muted text-muted-foreground',
    unknown: 'border-border bg-muted text-muted-foreground',
};

export default function ServerHostVulnerabilities({
    shell,
    server,
    rows,
    total,
    active,
    otherKernels,
    page,
    lastPage,
    perPage,
    search,
    sort,
    showOther,
    runningKernel,
    bootKernel,
    scan,
    scanAvailable,
    canManage,
    imageScanning,
}: VulnerabilitiesProps) {
    const [term, setTerm] = useState(search);
    const updateForm = useForm({ package: '' });
    const base = `/server/${server.uuid}/security/vulnerabilities`;
    const navigate = (next: Record<string, string | number | boolean>) => {
        const data = {
            search,
            sort,
            page,
            perPage,
            showOther: showOther ? '1' : '',
            ...next,
        };
        router.get(base, data, { preserveState: true, preserveScroll: true, replace: true });
    };
    const sortLink = (column: string) => {
        const direction = sort === `${column}_asc` ? 'desc' : 'asc';

        return () => navigate({ sort: `${column}_${direction}`, page: 1 });
    };

    return (
        <U15ServerShell shell={shell} server={server} active="vulnerabilities">
            <U24ServerImageScanning scanning={imageScanning} serverName={server.name} uuid={server.uuid} />
            <SettingsSection
                title="Operating system packages"
                description="Vulnerabilities in the packages of the running kernel, from the last host scan."
                actions={
                    canManage ? (
                        <Button
                            size="sm"
                            variant="outline"
                            disabled={!scanAvailable || scan.running}
                            onClick={() => router.post(`${base}/scan`, {}, { preserveScroll: true })}
                        >
                            <RefreshCw aria-hidden="true" className="size-3.5" />
                            {scan.running ? 'Scanning…' : 'Scan packages'}
                        </Button>
                    ) : null
                }
            >
                <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-[12px]">
                    <span>
                        <span className="font-semibold">{active}</span> active findings
                    </span>
                    {otherKernels > 0 ? (
                        <span className="text-muted-foreground">{otherKernels} in other kernels</span>
                    ) : null}
                    {runningKernel ? (
                        <span className="text-muted-foreground">
                            Running kernel <span className="text-foreground font-mono">{runningKernel}</span>
                        </span>
                    ) : null}
                    {bootKernel ? (
                        <span className="text-muted-foreground">
                            Boot kernel <span className="text-foreground font-mono">{bootKernel}</span>
                        </span>
                    ) : null}
                    {scan.scannedAt ? <span className="text-muted-foreground">Scanned {scan.scannedAt}</span> : null}
                </div>
                {scan.error ? <p className="text-error mt-2 text-[12px]">{scan.error}</p> : null}
                {!scanAvailable ? (
                    <p className="text-muted-foreground mt-2 text-[12px]">
                        Turn on image scanning for this server to scan its packages.
                    </p>
                ) : null}

                <div className="mt-4 flex flex-wrap items-center gap-3">
                    <form
                        className="flex min-w-0 flex-1 items-center gap-2"
                        onSubmit={(event) => {
                            event.preventDefault();
                            navigate({ search: term, page: 1 });
                        }}
                    >
                        <div className="relative min-w-0 flex-1 sm:max-w-xs">
                            <Search
                                aria-hidden="true"
                                className="text-muted-foreground absolute top-2.5 left-2.5 size-3.5"
                            />
                            <Input
                                value={term}
                                onChange={(event) => setTerm(event.target.value)}
                                placeholder="Search CVE, package, or title"
                                className="pl-8"
                            />
                        </div>
                        <Button type="submit" size="sm" variant="outline">
                            Search
                        </Button>
                    </form>
                    <label className="flex items-center gap-2 text-[12px]">
                        <Checkbox
                            checked={showOther}
                            onCheckedChange={(checked) => navigate({ showOther: checked ? '1' : '', page: 1 })}
                        />
                        Show other kernels
                    </label>
                    <div className="flex items-center gap-1">
                        <a
                            href={`${base}/export?format=csv&search=${encodeURIComponent(search)}&sort=${sort}&showOther=${showOther ? '1' : ''}`}
                            className="text-foreground inline-flex items-center gap-1 text-[12px] underline underline-offset-4"
                        >
                            <Download aria-hidden="true" className="size-3.5" /> CSV
                        </a>
                        <a
                            href={`${base}/export?format=json&search=${encodeURIComponent(search)}&sort=${sort}&showOther=${showOther ? '1' : ''}`}
                            className="text-foreground ml-2 inline-flex items-center gap-1 text-[12px] underline underline-offset-4"
                        >
                            <Download aria-hidden="true" className="size-3.5" /> JSON
                        </a>
                    </div>
                </div>

                {rows.length === 0 ? (
                    <p className="text-muted-foreground mt-4 text-[12px]">
                        {total === 0 ? 'No findings from the last scan.' : 'No findings match the search.'}
                    </p>
                ) : (
                    <div className="mt-4 overflow-x-auto">
                        <table className="w-full min-w-[720px] border-separate border-spacing-0 text-left text-[12px]">
                            <thead className="text-muted-foreground text-[11px]">
                                <tr>
                                    <th className="border-b px-2 py-2 font-medium">
                                        <button
                                            type="button"
                                            onClick={sortLink('vulnerability')}
                                            className="hover:text-foreground"
                                        >
                                            Vulnerability
                                        </button>
                                    </th>
                                    <th className="border-b px-2 py-2 font-medium">
                                        <button
                                            type="button"
                                            onClick={sortLink('severity')}
                                            className="hover:text-foreground"
                                        >
                                            Severity
                                        </button>
                                    </th>
                                    <th className="border-b px-2 py-2 font-medium">
                                        <button
                                            type="button"
                                            onClick={sortLink('package')}
                                            className="hover:text-foreground"
                                        >
                                            Package
                                        </button>
                                    </th>
                                    <th className="border-b px-2 py-2 font-medium">Version</th>
                                    <th className="border-b px-2 py-2 font-medium">
                                        <button
                                            type="button"
                                            onClick={sortLink('fixed')}
                                            className="hover:text-foreground"
                                        >
                                            Fixed in
                                        </button>
                                    </th>
                                    <th className="border-b px-2 py-2 text-right font-medium">Action</th>
                                </tr>
                            </thead>
                            <tbody>
                                {rows.map((row) => (
                                    <tr key={`${row.id}-${row.package}-${row.version}`} className="align-top">
                                        <td className="border-b px-2 py-2">
                                            <span className="block font-mono font-medium">{row.displayId}</span>
                                            <span className="text-muted-foreground block max-w-[22rem] truncate text-[11px]">
                                                {row.title}
                                            </span>
                                            <span className="mt-1 flex flex-wrap gap-1">
                                                {row.kev ? (
                                                    <span className="border-error/40 bg-error/10 text-error rounded-full border px-1.5 py-0.5 text-[10px] font-medium">
                                                        Exploited
                                                    </span>
                                                ) : null}
                                                {row.otherKernel ? (
                                                    <span className="border-border bg-muted text-muted-foreground rounded-full border px-1.5 py-0.5 text-[10px]">
                                                        Other kernel
                                                    </span>
                                                ) : null}
                                                {row.kernelStatus ? (
                                                    <span className="border-border bg-muted text-muted-foreground rounded-full border px-1.5 py-0.5 text-[10px]">
                                                        {row.kernelStatus}
                                                    </span>
                                                ) : null}
                                            </span>
                                        </td>
                                        <td className="border-b px-2 py-2">
                                            <span
                                                className={`inline-flex rounded-full border px-1.5 py-0.5 text-[10px] font-medium capitalize ${severityClass[row.severity] ?? severityClass.unknown}`}
                                            >
                                                {row.severity}
                                            </span>
                                        </td>
                                        <td className="border-b px-2 py-2 font-mono">{row.package}</td>
                                        <td className="border-b px-2 py-2 font-mono text-[11px]">{row.version}</td>
                                        <td className="border-b px-2 py-2 font-mono text-[11px]">
                                            {row.fixedIn || '-'}
                                        </td>
                                        <td className="border-b px-2 py-2 text-right">
                                            {canManage && row.fixedIn ? (
                                                <Button
                                                    size="sm"
                                                    variant="outline"
                                                    disabled={updateForm.processing}
                                                    onClick={() => {
                                                        updateForm.transform(() => ({ package: row.package }));
                                                        updateForm.post(`${base}/update`, { preserveScroll: true });
                                                    }}
                                                >
                                                    Update
                                                </Button>
                                            ) : null}
                                        </td>
                                    </tr>
                                ))}
                            </tbody>
                        </table>
                    </div>
                )}

                {lastPage > 1 ? (
                    <div className="mt-3 flex items-center justify-between text-[12px]">
                        <span className="text-muted-foreground">
                            Page {page} of {lastPage} · {total} findings
                        </span>
                        <div className="flex items-center gap-2">
                            <Button
                                size="sm"
                                variant="outline"
                                disabled={page <= 1}
                                onClick={() => navigate({ page: page - 1 })}
                            >
                                Previous
                            </Button>
                            <Button
                                size="sm"
                                variant="outline"
                                disabled={page >= lastPage}
                                onClick={() => navigate({ page: page + 1 })}
                            >
                                Next
                            </Button>
                        </div>
                    </div>
                ) : null}
            </SettingsSection>
        </U15ServerShell>
    );
}
