import { ChevronDown, EyeOff, Search } from 'lucide-react';
import { useState } from 'react';

import TablePager from '@/components/team/TablePager';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { cn } from '@/lib/utils';

import { U24SeverityBadge } from './U24Badges';
import U24ExportMenu from './U24ExportMenu';
import type { U24IgnoreTarget } from './U24IgnoreDialog';
import type { U24Finding, U24Findings, U24Group, U24Query } from './u24-security-types';

function toggled(values: string[], value: string): string[] {
    return values.includes(value) ? values.filter((item) => item !== value) : [...values, value];
}

/** The URL query of the findings list, with the page left out. */
export function findingsQuery(query: U24Query): string {
    const params = new URLSearchParams();
    params.set('fixState', query.fixState);
    params.set('view', query.view);
    if (query.search !== '') {
        params.set('search', query.search);
    }
    if (query.showIgnored) {
        params.set('showIgnored', 'true');
    }
    query.severities.forEach((value) => params.append('severities', value));
    query.images.forEach((value) => params.append('images', value));

    return params.toString();
}

function until(value: string | null): string {
    return value === null ? '' : ` until ${new Date(value).toLocaleDateString()}`;
}

function FindingRow({
    finding,
    nested,
    showsImage,
    canUpdate,
    onIgnore,
}: {
    finding: U24Finding;
    nested: boolean;
    showsImage: boolean;
    canUpdate: boolean;
    onIgnore: (target: U24IgnoreTarget) => void;
}) {
    const [open, setOpen] = useState(false);
    const hasDetails =
        finding.summary !== '' ||
        finding.likelihood !== null ||
        finding.aliases.length > 0 ||
        finding.ignore !== null ||
        finding.base !== null;

    return (
        <div className="border-b last:border-b-0">
            <div className={cn('flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2', nested && 'pl-10')}>
                <div className="flex min-w-0 flex-1 items-center gap-1.5">
                    {!nested && hasDetails ? (
                        <button
                            type="button"
                            aria-label={`Show details of ${finding.id}`}
                            aria-expanded={open}
                            onClick={() => setOpen(!open)}
                        >
                            <ChevronDown
                                aria-hidden="true"
                                className={cn('size-3.5 transition-transform', !open && '-rotate-90')}
                            />
                        </button>
                    ) : null}
                    {finding.url !== null ? (
                        <a
                            href={finding.url}
                            target="_blank"
                            rel="noopener noreferrer"
                            className="truncate font-mono text-[12px] font-medium underline-offset-4 hover:underline"
                        >
                            {finding.id}
                        </a>
                    ) : (
                        <span className="truncate font-mono text-[12px] font-medium">{finding.id}</span>
                    )}
                </div>
                {!nested ? (
                    <span className="text-muted-foreground min-w-0 truncate text-[12px]" title={finding.package}>
                        {finding.package}
                    </span>
                ) : null}
                {!nested && showsImage ? (
                    <span className="text-muted-foreground min-w-0 truncate text-[11px]" title={finding.image}>
                        {finding.image}
                    </span>
                ) : null}
                <span className="text-muted-foreground font-mono text-[11px]">
                    {finding.version}
                    {finding.fixedIn !== null ? ` → ${finding.fixedIn}` : ''}
                </span>
                <span className="flex items-center gap-1">
                    <U24SeverityBadge severity={finding.severity} />
                    {finding.kev ? (
                        <Badge
                            variant="outline"
                            className="border-error/40 bg-error/10 text-error"
                            title="Attackers are using this, according to CISA."
                        >
                            Known exploited
                        </Badge>
                    ) : null}
                </span>
                <span className="flex min-w-16 justify-end">
                    {finding.ignore !== null ? (
                        <span className="text-muted-foreground text-[11px]" title={finding.ignore.reason}>
                            Ignored{until(finding.ignore.until)}
                        </span>
                    ) : canUpdate ? (
                        <button
                            type="button"
                            aria-label={`Ignore ${finding.id}`}
                            title="Ignore"
                            onClick={() =>
                                onIgnore({
                                    target: finding.id,
                                    kind: 'vulnerability',
                                    owner: finding.owner,
                                    neverAllowed: finding.neverAllowed,
                                })
                            }
                        >
                            <EyeOff aria-hidden="true" className="size-3.5" />
                        </button>
                    ) : null}
                </span>
            </div>
            {(open || nested) && hasDetails ? (
                <div className="text-muted-foreground flex flex-col gap-1 px-4 pb-3 pl-12 text-[12px]">
                    {finding.summary !== '' ? <p className="max-w-3xl">{finding.summary}</p> : null}
                    {finding.likelihood !== null ? (
                        <p className="text-[11px]">Exploit likelihood: {finding.likelihood}</p>
                    ) : null}
                    {finding.base !== null ? (
                        <p className="text-[11px]">
                            Comes from <span className="font-mono">{finding.base}</span>.
                        </p>
                    ) : null}
                    {finding.aliases.length > 0 ? (
                        <p className="text-[11px]">
                            Also known as{' '}
                            {finding.aliases.map((alias, index) => (
                                <span key={alias.id}>
                                    {alias.url !== null ? (
                                        <a
                                            href={alias.url}
                                            target="_blank"
                                            rel="noopener noreferrer"
                                            className="font-mono underline-offset-4 hover:underline"
                                        >
                                            {alias.id}
                                        </a>
                                    ) : (
                                        <span className="font-mono">{alias.id}</span>
                                    )}
                                    {index < finding.aliases.length - 1 ? ', ' : ''}
                                </span>
                            ))}
                        </p>
                    ) : null}
                    {finding.ignore !== null ? <p className="text-[11px]">Reason: {finding.ignore.reason}</p> : null}
                </div>
            ) : null}
        </div>
    );
}

function GroupRow({
    group,
    showsImage,
    canUpdate,
    onIgnore,
}: {
    group: U24Group;
    showsImage: boolean;
    canUpdate: boolean;
    onIgnore: (target: U24IgnoreTarget) => void;
}) {
    const [open, setOpen] = useState(false);

    return (
        <div className="border-b last:border-b-0">
            <div className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-2">
                <button
                    type="button"
                    className="flex min-w-0 grow basis-full items-center gap-1.5 text-left sm:basis-0"
                    aria-expanded={open}
                    aria-label={`Show findings of ${group.package}`}
                    onClick={() => setOpen(!open)}
                >
                    <ChevronDown
                        aria-hidden="true"
                        className={cn('size-3.5 shrink-0 transition-transform', !open && '-rotate-90')}
                    />
                    <span className="truncate text-[13px] font-medium">{group.package}</span>
                    <span className="text-muted-foreground shrink-0 font-mono text-[11px] whitespace-nowrap">
                        {group.version}
                    </span>
                </button>
                {showsImage ? <span className="text-muted-foreground truncate text-[11px]">{group.image}</span> : null}
                <span className="text-muted-foreground text-[11px]">
                    {group.count} {group.count === 1 ? 'problem' : 'problems'}
                    {group.fixed !== null ? ` · fixed in ${group.fixed}` : ''}
                </span>
                <span className="flex items-center gap-1">
                    <U24SeverityBadge severity={group.severity} />
                    {group.kev ? (
                        <Badge variant="outline" className="border-error/40 bg-error/10 text-error">
                            Known exploited
                        </Badge>
                    ) : null}
                </span>
                <span className="flex min-w-16 justify-end">
                    {canUpdate ? (
                        <button
                            type="button"
                            aria-label={`Ignore package ${group.package}`}
                            title="Ignore package"
                            onClick={() =>
                                onIgnore({
                                    target: group.package,
                                    kind: 'package',
                                    owner: group.owner,
                                    neverAllowed: group.neverAllowed,
                                })
                            }
                        >
                            <EyeOff aria-hidden="true" className="size-3.5" />
                        </button>
                    ) : null}
                </span>
            </div>
            {open
                ? group.rows.map((finding) => (
                      <FindingRow
                          key={finding.key}
                          finding={finding}
                          nested
                          showsImage={false}
                          canUpdate={canUpdate}
                          onIgnore={onIgnore}
                      />
                  ))
                : null}
        </div>
    );
}

/** The findings of the images the resource runs, with the filters of spec 6.2. */
export default function U24FindingsTable({
    data,
    query,
    canUpdate,
    exportBase,
    onQuery,
    onIgnore,
}: {
    data: U24Findings;
    query: U24Query;
    canUpdate: boolean;
    exportBase: string;
    onQuery: (changes: Partial<U24Query>) => void;
    onIgnore: (target: U24IgnoreTarget) => void;
}) {
    const [search, setSearch] = useState(query.search);

    return (
        <section id="all-findings-section" className="bg-card rounded-xl border">
            <header className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
                <h2 className="text-sm font-medium">Findings</h2>
                <U24ExportMenu
                    base={exportBase}
                    query={findingsQuery(query)}
                    count={data.shownCount}
                    noun="finding"
                    formats={['csv', 'json']}
                />
            </header>
            <div className="flex flex-col gap-3 border-b px-4 py-3">
                <div className="flex flex-wrap items-center gap-2">
                    {Object.entries(data.fixStates).map(([state, label]) => (
                        <Button
                            key={state}
                            size="sm"
                            variant={!query.showIgnored && query.fixState === state ? 'default' : 'outline'}
                            onClick={() => onQuery({ fixState: state, showIgnored: false, page: 1 })}
                        >
                            {label} ({data.stateCounts[state] ?? 0})
                        </Button>
                    ))}
                    {data.ignoredCount > 0 ? (
                        <Button
                            size="sm"
                            variant={query.showIgnored ? 'default' : 'outline'}
                            onClick={() => onQuery({ showIgnored: !query.showIgnored, page: 1 })}
                        >
                            Ignored ({data.ignoredCount})
                        </Button>
                    ) : null}
                    {!query.showIgnored ? (
                        <div className="ml-auto flex items-center gap-1">
                            {['package', 'cve'].map((view) => (
                                <Button
                                    key={view}
                                    size="sm"
                                    variant={query.view === view ? 'secondary' : 'ghost'}
                                    onClick={() => onQuery({ view, page: 1 })}
                                >
                                    {view === 'package' ? 'By package' : 'By CVE'}
                                </Button>
                            ))}
                        </div>
                    ) : null}
                </div>
                <form
                    className="flex flex-wrap items-center gap-2"
                    onSubmit={(event) => {
                        event.preventDefault();
                        onQuery({ search, page: 1 });
                    }}
                >
                    <div className="relative">
                        <Search
                            aria-hidden="true"
                            className="text-muted-foreground absolute top-2.5 left-2.5 size-3.5"
                        />
                        <Input
                            value={search}
                            onChange={(event) => setSearch(event.target.value)}
                            placeholder="Search ID, package, version"
                            aria-label="Search findings"
                            className="h-9 w-64 pl-8"
                        />
                    </div>
                    <fieldset className="flex flex-wrap items-center gap-3">
                        <legend className="sr-only">Severity</legend>
                        {data.severityOptions.map((severity) => (
                            <div key={severity} className="flex items-center gap-1.5">
                                <Checkbox
                                    id={`u24-severity-${severity}`}
                                    checked={query.severities.includes(severity)}
                                    onCheckedChange={() =>
                                        onQuery({ severities: toggled(query.severities, severity), page: 1 })
                                    }
                                />
                                <Label
                                    htmlFor={`u24-severity-${severity}`}
                                    className="text-[12px] font-normal capitalize"
                                >
                                    {severity}
                                </Label>
                            </div>
                        ))}
                    </fieldset>
                    {data.imageOptions.length > 0 ? (
                        <fieldset className="flex flex-wrap items-center gap-3">
                            <legend className="sr-only">Image</legend>
                            {data.imageOptions.map((image) => (
                                <div key={image} className="flex items-center gap-1.5">
                                    <Checkbox
                                        id={`u24-image-${image}`}
                                        checked={query.images.includes(image)}
                                        onCheckedChange={() =>
                                            onQuery({ images: toggled(query.images, image), page: 1 })
                                        }
                                    />
                                    <Label htmlFor={`u24-image-${image}`} className="font-mono text-[11px] font-normal">
                                        {image}
                                    </Label>
                                </div>
                            ))}
                        </fieldset>
                    ) : null}
                    {data.hasFilters ? (
                        <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            onClick={() => onQuery({ severities: [], images: [], search: '', page: 1 })}
                        >
                            Reset filters
                        </Button>
                    ) : null}
                </form>
            </div>
            {data.total === 0 ? (
                <p className="text-muted-foreground px-4 py-6 text-[13px]">
                    {data.hasFilters ? 'No findings match these filters.' : 'No findings here.'}
                </p>
            ) : data.grouped ? (
                data.groups.map((group) => (
                    <GroupRow
                        key={group.key}
                        group={group}
                        showsImage={data.showsImage}
                        canUpdate={canUpdate}
                        onIgnore={onIgnore}
                    />
                ))
            ) : (
                data.findings.map((finding) => (
                    <FindingRow
                        key={finding.key}
                        finding={finding}
                        nested={false}
                        showsImage={data.showsImage}
                        canUpdate={canUpdate}
                        onIgnore={onIgnore}
                    />
                ))
            )}
            <TablePager
                pagination={{
                    page: data.page,
                    lastPage: data.lastPage,
                    perPage: data.perPage,
                    total: data.total,
                    from: data.total === 0 ? 0 : (data.page - 1) * data.perPage + 1,
                    to: Math.min(data.total, data.page * data.perPage),
                }}
                onPage={(page) => onQuery({ page })}
                onPerPage={(perPage) => onQuery({ perPage, page: 1 })}
            />
        </section>
    );
}
