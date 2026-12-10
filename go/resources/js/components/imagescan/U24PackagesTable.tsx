import { Download } from 'lucide-react';
import { useState } from 'react';

import TablePager from '@/components/team/TablePager';
import { buttonVariants } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import type { U24Packages, U24Query } from './u24-security-types';

function toggled(values: string[], value: string): string[] {
    return values.includes(value) ? values.filter((item) => item !== value) : [...values, value];
}

/** The packages of the images the resource runs, from the stored package lists, with the SBOM downloads. */
export default function U24PackagesTable({
    data,
    query,
    onQuery,
}: {
    data: U24Packages;
    query: U24Query;
    onQuery: (changes: Partial<U24Query>) => void;
}) {
    const [search, setSearch] = useState(query.packagesSearch);

    if (data.total === 0 && data.downloads.length === 0) {
        return null;
    }

    return (
        <section className="bg-card rounded-xl border">
            <header className="flex flex-wrap items-center justify-between gap-2 border-b px-4 py-3">
                <h2 className="text-sm font-medium">Packages ({data.total})</h2>
                <div className="flex flex-wrap gap-2">
                    {data.downloads.map((download) => (
                        <span key={download.image} className="flex items-center gap-1">
                            {data.showsImage ? (
                                <span className="text-muted-foreground font-mono text-[11px]">{download.image}</span>
                            ) : null}
                            <a href={download.cyclonedx} className={buttonVariants({ size: 'sm', variant: 'outline' })}>
                                <Download aria-hidden="true" className="size-3.5" />
                                CycloneDX
                            </a>
                            <a href={download.spdx} className={buttonVariants({ size: 'sm', variant: 'outline' })}>
                                <Download aria-hidden="true" className="size-3.5" />
                                SPDX
                            </a>
                        </span>
                    ))}
                </div>
            </header>
            <div className="flex flex-wrap items-center gap-3 border-b px-4 py-3">
                <form
                    onSubmit={(event) => {
                        event.preventDefault();
                        onQuery({ packagesSearch: search, packagesPage: 1 });
                    }}
                >
                    <Input
                        value={search}
                        onChange={(event) => setSearch(event.target.value)}
                        placeholder="Search packages"
                        aria-label="Search packages"
                        className="h-9 w-56"
                    />
                </form>
                {data.typeOptions.map((type) => (
                    <div key={type} className="flex items-center gap-1.5">
                        <Checkbox
                            id={`u24-package-type-${type}`}
                            checked={query.packageTypes.includes(type)}
                            onCheckedChange={() =>
                                onQuery({ packageTypes: toggled(query.packageTypes, type), packagesPage: 1 })
                            }
                        />
                        <Label htmlFor={`u24-package-type-${type}`} className="text-[12px] font-normal">
                            {type}
                        </Label>
                    </div>
                ))}
                {data.imageOptions.map((image) => (
                    <div key={image} className="flex items-center gap-1.5">
                        <Checkbox
                            id={`u24-package-image-${image}`}
                            checked={query.packageImages.includes(image)}
                            onCheckedChange={() =>
                                onQuery({ packageImages: toggled(query.packageImages, image), packagesPage: 1 })
                            }
                        />
                        <Label htmlFor={`u24-package-image-${image}`} className="font-mono text-[11px] font-normal">
                            {image}
                        </Label>
                    </div>
                ))}
            </div>
            {data.truncated ? (
                <p className="text-muted-foreground border-b px-4 py-2 text-[12px]">
                    The package list was too large to store completely.
                </p>
            ) : null}
            {data.items.length === 0 ? (
                <p className="text-muted-foreground px-4 py-6 text-[13px]">No packages match.</p>
            ) : (
                <div className="overflow-x-auto">
                    <table className="w-full text-left text-[13px]">
                        <thead className="text-muted-foreground text-[11px] uppercase">
                            <tr>
                                <th className="px-4 py-2 font-medium">Package</th>
                                <th className="px-4 py-2 font-medium">Version</th>
                                <th className="px-4 py-2 font-medium">Type</th>
                                <th className="px-4 py-2 font-medium">License</th>
                                {data.showsImage ? <th className="px-4 py-2 font-medium">Image</th> : null}
                            </tr>
                        </thead>
                        <tbody>
                            {data.items.map((item) => (
                                <tr key={item.key} className="border-t">
                                    <td className="px-4 py-2 font-medium">{item.name}</td>
                                    <td className="px-4 py-2 font-mono text-[12px]">{item.version}</td>
                                    <td className="text-muted-foreground px-4 py-2">{item.type}</td>
                                    <td className="text-muted-foreground px-4 py-2">{item.licenses.join(', ')}</td>
                                    {data.showsImage ? (
                                        <td className="text-muted-foreground px-4 py-2 font-mono text-[11px]">
                                            {item.image}
                                        </td>
                                    ) : null}
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
            <TablePager
                pagination={{
                    page: data.page,
                    lastPage: data.lastPage,
                    perPage: data.perPage,
                    total: data.shown,
                    from: data.shown === 0 ? 0 : (data.page - 1) * data.perPage + 1,
                    to: Math.min(data.shown, data.page * data.perPage),
                }}
                onPage={(page) => onQuery({ packagesPage: page })}
                onPerPage={(perPage) => onQuery({ packagesPerPage: perPage, packagesPage: 1 })}
            />
        </section>
    );
}
