import { Button } from '@/components/ui/button';

import type { Pagination } from './TeamTabs';

const PAGE_SIZES = [10, 25, 50, 100];

/** The footer of a server-paged table: the shown range, a page size, and the page buttons. */
export default function TablePager({
    pagination,
    onPage,
    onPerPage,
}: {
    pagination: Pagination;
    onPage: (page: number) => void;
    onPerPage: (perPage: number) => void;
}) {
    return (
        <footer className="text-muted-foreground flex flex-wrap items-center justify-between gap-3 border-t px-4 py-2 text-[11px]">
            <span>
                {pagination.from}-{pagination.to} of {pagination.total}
            </span>
            <div className="flex items-center gap-3">
                <label className="flex items-center gap-1.5">
                    Per page
                    <select
                        aria-label="Rows per page"
                        value={pagination.perPage}
                        onChange={(event) => onPerPage(Number(event.target.value))}
                        className="border-input h-7 rounded-md border bg-transparent px-1.5 text-[11px]"
                    >
                        {PAGE_SIZES.map((size) => (
                            <option key={size} value={size}>
                                {size}
                            </option>
                        ))}
                    </select>
                </label>
                <div className="flex items-center gap-1">
                    <Button
                        variant="outline"
                        size="sm"
                        disabled={pagination.page <= 1}
                        onClick={() => onPage(pagination.page - 1)}
                    >
                        Previous
                    </Button>
                    <Button
                        variant="outline"
                        size="sm"
                        disabled={pagination.page >= pagination.lastPage}
                        onClick={() => onPage(pagination.page + 1)}
                    >
                        Next
                    </Button>
                </div>
            </div>
        </footer>
    );
}
