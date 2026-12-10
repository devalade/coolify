import { router } from '@inertiajs/react';
import { Container, Search, Trash2 } from 'lucide-react';
import { useMemo, useState } from 'react';

import type { Shell } from '@/components/app-shell/types';
import { SettingsSection } from '@/components/server/ServerShell';
import type { ServerSummary } from '@/components/server/types';
import U15ServerShell from '@/components/server/U15ServerShell';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';

interface Image {
    id: string;
    shortId: string;
    repository: string;
    tag: string;
    dangling: boolean;
    reference: string;
    size: string;
    sizeBytes: number;
    created: string;
    createdAt: number;
    containers: string[];
}

interface DockerImagesProps {
    shell: Shell;
    server: ServerSummary;
    images: Image[] | null;
    usage: { size?: string; reclaimable?: string } | null;
    loaded: boolean;
    error: string;
    functional: boolean;
    canManage: boolean;
}

type Sort = '' | 'repository_asc' | 'repository_desc' | 'size_asc' | 'size_desc' | 'used_asc' | 'used_desc';

export default function ServerDockerImages({
    shell,
    server,
    images,
    usage,
    loaded,
    error,
    functional,
    canManage,
}: DockerImagesProps) {
    const [search, setSearch] = useState('');
    const [sort, setSort] = useState<Sort>('');
    const rows = images ?? [];
    const base = `/server/${server.uuid}/images`;

    const shown = useMemo(() => {
        const term = search.trim().toLowerCase();
        let filtered = rows;
        if (term !== '') {
            filtered = filtered.filter((image) =>
                `${image.repository}:${image.tag} ${image.shortId}`.toLowerCase().includes(term),
            );
        }
        if (sort === '') {
            return filtered;
        }
        const [column, direction] = sort.split('_');
        const factor = direction === 'desc' ? -1 : 1;

        return [...filtered].sort((left, right) => {
            if (column === 'size') {
                return (left.sizeBytes - right.sizeBytes) * factor;
            }
            if (column === 'used') {
                return left.containers.join(',').localeCompare(right.containers.join(',')) * factor;
            }

            return `${left.repository}:${left.tag}`.localeCompare(`${right.repository}:${right.tag}`) * factor;
        });
    }, [rows, search, sort]);

    const toggleSort = (column: 'repository' | 'size' | 'used') => {
        setSort((current) => {
            if (current === `${column}_asc`) {
                return `${column}_desc` as Sort;
            }

            return `${column}_asc` as Sort;
        });
    };

    return (
        <U15ServerShell shell={shell} server={server} active="images">
            <SettingsSection
                title="Docker images"
                description="Images on this server, with the containers that use them."
                actions={
                    <Button
                        size="sm"
                        variant="outline"
                        onClick={() => router.get(base, { load: '1' }, { preserveScroll: true })}
                    >
                        {loaded ? 'Refresh' : 'Load images'}
                    </Button>
                }
            >
                {error ? <p className="text-error mb-3 text-[12px]">{error}</p> : null}
                {!functional ? (
                    <p className="text-muted-foreground text-[12px]">
                        The server is not reachable. Validate the server to read its images.
                    </p>
                ) : !loaded ? (
                    <p className="text-muted-foreground text-[12px]">
                        Load the images from the server. Reading them runs docker image ls over SSH.
                    </p>
                ) : (
                    <>
                        <div className="mb-3 flex flex-wrap items-center gap-3">
                            <div className="relative min-w-0 flex-1 sm:max-w-xs">
                                <Search
                                    aria-hidden="true"
                                    className="text-muted-foreground absolute top-2.5 left-2.5 size-3.5"
                                />
                                <Input
                                    value={search}
                                    onChange={(event) => setSearch(event.target.value)}
                                    placeholder="Search images"
                                    className="pl-8"
                                />
                            </div>
                            {usage?.size ? (
                                <p className="text-muted-foreground text-[12px]">
                                    {usage.size} used
                                    {usage.reclaimable ? ` · ${usage.reclaimable} reclaimable` : ''}
                                </p>
                            ) : null}
                        </div>

                        {shown.length === 0 ? (
                            <p className="text-muted-foreground text-[12px]">
                                {rows.length === 0 ? 'No images on this server.' : 'No images match the search.'}
                            </p>
                        ) : (
                            <div className="overflow-x-auto">
                                <table className="w-full min-w-[760px] border-separate border-spacing-0 text-left text-[12px]">
                                    <thead className="text-muted-foreground text-[11px]">
                                        <tr>
                                            <th className="border-b px-2 py-2 font-medium">
                                                <button
                                                    type="button"
                                                    className="hover:text-foreground"
                                                    onClick={() => toggleSort('repository')}
                                                >
                                                    Repository
                                                </button>
                                            </th>
                                            <th className="border-b px-2 py-2 font-medium">Image ID</th>
                                            <th className="border-b px-2 py-2 font-medium">Created</th>
                                            <th className="border-b px-2 py-2 font-medium">
                                                <button
                                                    type="button"
                                                    className="hover:text-foreground"
                                                    onClick={() => toggleSort('size')}
                                                >
                                                    Size
                                                </button>
                                            </th>
                                            <th className="border-b px-2 py-2 font-medium">
                                                <button
                                                    type="button"
                                                    className="hover:text-foreground"
                                                    onClick={() => toggleSort('used')}
                                                >
                                                    Used by
                                                </button>
                                            </th>
                                            <th className="border-b px-2 py-2 text-right font-medium">Action</th>
                                        </tr>
                                    </thead>
                                    <tbody>
                                        {shown.map((image) => (
                                            <tr key={image.id || image.reference}>
                                                <td className="border-b px-2 py-2">
                                                    <span className="flex items-center gap-1.5 font-mono">
                                                        <Container
                                                            aria-hidden="true"
                                                            className="text-muted-foreground size-3.5"
                                                        />
                                                        {image.dangling ? (
                                                            <span className="text-muted-foreground italic">
                                                                dangling
                                                            </span>
                                                        ) : (
                                                            <>
                                                                {image.repository}
                                                                <span className="text-muted-foreground">
                                                                    :{image.tag}
                                                                </span>
                                                            </>
                                                        )}
                                                    </span>
                                                </td>
                                                <td className="border-b px-2 py-2 font-mono text-[11px]">
                                                    {image.shortId}
                                                </td>
                                                <td className="text-muted-foreground border-b px-2 py-2">
                                                    {image.created}
                                                </td>
                                                <td className="border-b px-2 py-2">{image.size}</td>
                                                <td className="text-muted-foreground border-b px-2 py-2">
                                                    {image.containers.length > 0 ? image.containers.join(', ') : '-'}
                                                </td>
                                                <td className="border-b px-2 py-2 text-right">
                                                    {canManage && image.containers.length === 0 ? (
                                                        <Button
                                                            size="sm"
                                                            variant="ghost"
                                                            title={`Delete ${image.reference}`}
                                                            onClick={() => {
                                                                if (confirm(`Delete ${image.reference}?`)) {
                                                                    router.post(
                                                                        `${base}/delete`,
                                                                        { reference: image.reference },
                                                                        { preserveScroll: true },
                                                                    );
                                                                }
                                                            }}
                                                        >
                                                            <Trash2 aria-hidden="true" className="size-3.5" />
                                                        </Button>
                                                    ) : null}
                                                </td>
                                            </tr>
                                        ))}
                                    </tbody>
                                </table>
                            </div>
                        )}
                    </>
                )}
            </SettingsSection>
        </U15ServerShell>
    );
}
