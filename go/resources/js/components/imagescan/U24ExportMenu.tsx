import { toast } from '@ui-sdk/react/toast';
import { ChevronDown, Download } from 'lucide-react';

import { buttonVariants } from '@/components/ui/button';
import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuItem,
    DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';

/**
 * Copy the list as Markdown or download it as CSV or JSON. `base` is the export
 * URL; the current filters travel in `query`.
 */
export default function U24ExportMenu({
    base,
    query,
    count,
    noun,
    formats = ['csv', 'json'],
}: {
    base: string;
    query: string;
    count: number;
    noun: string;
    formats?: string[];
}) {
    const url = (format: string) => `${base}/${format}${query === '' ? '' : `?${query}`}`;

    const copy = async () => {
        try {
            const response = await fetch(url('markdown'), { credentials: 'same-origin' });
            if (!response.ok) {
                throw new Error(String(response.status));
            }
            await navigator.clipboard.writeText(await response.text());
            toast.success('Copied as Markdown.');
        } catch {
            toast.error('Could not copy the list.');
        }
    };

    return (
        <DropdownMenu>
            <DropdownMenuTrigger className={buttonVariants({ size: 'sm', variant: 'outline' })} disabled={count === 0}>
                <Download aria-hidden="true" className="size-3.5" />
                Export {count} {count === 1 ? noun : `${noun}s`}
                <ChevronDown aria-hidden="true" className="size-3 opacity-60" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end">
                <DropdownMenuItem onClick={() => void copy()}>Copy as Markdown</DropdownMenuItem>
                {formats.map((format) => (
                    <DropdownMenuItem key={format} onClick={() => window.location.assign(url(format))}>
                        Download {format.toUpperCase()}
                    </DropdownMenuItem>
                ))}
            </DropdownMenuContent>
        </DropdownMenu>
    );
}
