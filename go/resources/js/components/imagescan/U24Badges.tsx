import { Badge } from '@/components/ui/badge';
import { cn } from '@/lib/utils';

const SEVERITY: Record<string, string> = {
    critical: 'border-error/40 bg-error/10 text-error',
    high: 'border-warning/40 bg-warning/10 text-warning',
    medium: 'border-warning/30 bg-warning/5 text-warning',
    low: 'border-border bg-muted text-muted-foreground',
    unknown: 'border-border bg-muted text-muted-foreground',
};

export function U24SeverityBadge({ severity }: { severity: string }) {
    return (
        <Badge variant="outline" className={cn('capitalize', SEVERITY[severity] ?? SEVERITY.unknown)}>
            {severity}
        </Badge>
    );
}

const STATUS: Record<string, string> = {
    update_now: 'border-error/40 bg-error/10 text-error',
    update_available: 'border-warning/40 bg-warning/10 text-warning',
    no_fix: 'border-border bg-muted text-foreground',
    check_needed: 'border-border bg-muted text-foreground',
};

/** The status of a resource. Resources with nothing to do show plain text, as the PHP page does. */
export function U24StatusBadge({ status, label }: { status: string; label: string }) {
    if (STATUS[status] === undefined) {
        return <span className="text-muted-foreground text-[11px]">{label}</span>;
    }

    return (
        <Badge variant="outline" className={STATUS[status]}>
            {label}
        </Badge>
    );
}
