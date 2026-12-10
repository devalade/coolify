import { router } from '@inertiajs/react';
import { Check, Circle, Loader2 } from 'lucide-react';
import { useEffect, useState } from 'react';

import U24FindingsTable from '@/components/imagescan/U24FindingsTable';
import U24IgnoreDialog from '@/components/imagescan/U24IgnoreDialog';
import type { U24IgnoreTarget } from '@/components/imagescan/U24IgnoreDialog';
import U24PackagesTable from '@/components/imagescan/U24PackagesTable';
import U24ScanSettings from '@/components/imagescan/U24ScanSettings';
import U24SecurityCard from '@/components/imagescan/U24SecurityCard';
import type { U24Query, U24Security } from '@/components/imagescan/u24-security-types';
import U12Frame from '@/components/shared/u12-frame';
import type { U12PageProps } from '@/components/shared/u12-types';
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';

interface Props extends U12PageProps {
    security: U24Security;
}

/** The URL of the page for a query: only what differs from the defaults. */
function visitQuery(query: U24Query): Record<string, string | number | boolean | string[]> {
    const data: Record<string, string | number | boolean | string[]> = {};
    if (query.fixState !== 'fixed') {
        data.fixState = query.fixState;
    }
    if (query.view !== 'package') {
        data.view = query.view;
    }
    if (query.search !== '') {
        data.search = query.search;
    }
    if (query.showIgnored) {
        data.showIgnored = true;
    }
    if (query.severities.length > 0) {
        data.severities = query.severities;
    }
    if (query.images.length > 0) {
        data.images = query.images;
    }
    if (query.page > 1) {
        data.page = query.page;
    }
    if (query.perPage !== 10) {
        data.perPage = query.perPage;
    }
    if (query.packagesSearch !== '') {
        data.packagesSearch = query.packagesSearch;
    }
    if (query.packageTypes.length > 0) {
        data.packageTypes = query.packageTypes;
    }
    if (query.packageImages.length > 0) {
        data.packageImages = query.packageImages;
    }
    if (query.packagesPage > 1) {
        data.packagesPage = query.packagesPage;
    }
    if (query.packagesPerPage !== 10) {
        data.packagesPerPage = query.packagesPerPage;
    }

    return data;
}

function ago(value: string | null): string {
    if (value === null) {
        return '';
    }
    const seconds = Math.max(0, (Date.now() - new Date(value).getTime()) / 1000);
    if (seconds < 3600) {
        return `${Math.max(1, Math.round(seconds / 60))} min ago`;
    }
    if (seconds < 86400) {
        return `${Math.round(seconds / 3600)} h ago`;
    }

    return `${Math.round(seconds / 86400)} d ago`;
}

/** The Security page of an application, a service, or a database. */
export default function Security({ frame, security }: Props) {
    const [ignoring, setIgnoring] = useState<U24IgnoreTarget | null>(null);
    const base = frame.base;
    const query = security.query;

    useEffect(() => {
        if (!security.scanning) {
            return undefined;
        }
        const timer = window.setInterval(() => router.reload({ only: ['security', 'frame'] }), 4000);

        return () => window.clearInterval(timer);
    }, [security.scanning]);

    const visit = (changes: Partial<U24Query>) => {
        router.get(`${base}/vulnerabilities`, visitQuery({ ...query, ...changes }), {
            preserveScroll: true,
            preserveState: true,
            replace: true,
        });
    };

    const showFindings = (image: string | null) => {
        visit({ images: image === null ? [] : [image], showIgnored: false, page: 1 });
        document.getElementById('all-findings-section')?.scrollIntoView({ behavior: 'smooth' });
    };

    const scanNow = () => router.post(`${base}/vulnerabilities/scan`, {}, { preserveScroll: true });

    return (
        <U12Frame frame={frame} section="vulnerabilities">
            <div className="flex flex-col gap-5">
                <div className="flex flex-wrap items-center justify-between gap-3">
                    <div>
                        <h1 className="text-lg font-semibold">Security</h1>
                        {security.checkedAt !== null ? (
                            <p className="text-muted-foreground text-[12px]">Checked {ago(security.checkedAt)}</p>
                        ) : null}
                    </div>
                    {security.canUpdate && security.offState === '' ? (
                        <Button size="sm" variant="outline" disabled={security.scanning} onClick={scanNow}>
                            {security.scanning ? 'Scanning' : 'Scan now'}
                        </Button>
                    ) : null}
                </div>

                {security.offState !== '' ? (
                    <Alert>
                        <AlertTitle>
                            {security.offState === 'application'
                                ? 'Image scanning is off for this application'
                                : 'Image scanning is off'}
                        </AlertTitle>
                        <AlertDescription>
                            {security.offState === 'application'
                                ? 'Turn on the scan for this application in the scan settings below.'
                                : `Image scanning is off on ${security.serverName}.`}{' '}
                            {security.offState === 'server' && security.serverUrl !== null ? (
                                <a href={security.serverUrl} className="underline underline-offset-4">
                                    Turn it on for the server
                                </a>
                            ) : null}
                        </AlertDescription>
                    </Alert>
                ) : null}

                {security.scanning ? (
                    <ol className="bg-card flex flex-col gap-2 rounded-xl border px-4 py-3" aria-label="Scan progress">
                        {security.checkpoints.map((step) => (
                            <li key={step.title} className="flex items-center gap-2 text-[13px]">
                                {step.status === 'success' ? (
                                    <Check aria-hidden="true" className="text-success size-4" />
                                ) : step.status === 'running' ? (
                                    <Loader2 aria-hidden="true" className="size-4 animate-spin" />
                                ) : (
                                    <Circle aria-hidden="true" className="text-muted-foreground size-4" />
                                )}
                                {step.title}
                            </li>
                        ))}
                    </ol>
                ) : null}

                {security.errors.map((error) => (
                    <Alert key={error.message} variant="destructive">
                        <AlertTitle>The last scan did not finish</AlertTitle>
                        <AlertDescription>
                            {error.message}
                            {error.detail !== null ? (
                                <pre className="mt-2 max-h-40 overflow-auto font-mono text-[11px] whitespace-pre-wrap">
                                    {error.detail}
                                </pre>
                            ) : null}
                        </AlertDescription>
                    </Alert>
                ))}

                {security.offState === '' && security.card === null && !security.scanning ? (
                    <p className="text-muted-foreground text-[13px]">
                        {security.isApplication
                            ? 'Nothing is scanned yet. Deploy the app or scan it now.'
                            : 'Nothing is scanned yet. Scan the images now.'}
                    </p>
                ) : null}

                {security.card !== null ? (
                    <U24SecurityCard
                        card={security.card}
                        base={base}
                        canUpdate={security.canUpdate}
                        onShowFindings={showFindings}
                    />
                ) : null}

                {security.truncated ? (
                    <Alert>
                        <AlertDescription>The scan result was too large to read completely.</AlertDescription>
                    </Alert>
                ) : null}

                {security.findings !== null &&
                (security.findings.findingCount > 0 || security.findings.ignoredCount > 0) ? (
                    <U24FindingsTable
                        data={security.findings}
                        query={query}
                        canUpdate={security.canUpdate}
                        exportBase={security.exportBase}
                        onQuery={visit}
                        onIgnore={setIgnoring}
                    />
                ) : null}

                {security.packages !== null ? (
                    <U24PackagesTable data={security.packages} query={query} onQuery={visit} />
                ) : null}

                <U24ScanSettings settings={security.settings} title="Scan settings" />
            </div>
            <U24IgnoreDialog
                base={base}
                target={ignoring}
                canIgnoreForTeam={security.canIgnoreForTeam}
                onClose={() => setIgnoring(null)}
            />
        </U12Frame>
    );
}
