interface SparklineProps {
    values: number[];
    color?: string;
    height?: number;
    label?: string;
}

/** A small SVG line for a KPI tile. Missing values are skipped. */
export function Sparkline({ values, color = 'var(--color-chart-1, #3b82f6)', height = 32, label }: SparklineProps) {
    const points = values.filter((value) => Number.isFinite(value));
    if (points.length < 2) {
        return <div aria-hidden="true" style={{ height }} />;
    }
    const max = Math.max(...points);
    const min = Math.min(...points);
    const span = max - min || 1;
    const step = 100 / (points.length - 1);
    const path = points
        .map((value, index) => `${index === 0 ? 'M' : 'L'} ${index * step} ${28 - ((value - min) / span) * 26}`)
        .join(' ');

    return (
        <svg
            role="img"
            aria-label={label ?? 'Sparkline'}
            viewBox="0 0 100 30"
            preserveAspectRatio="none"
            className="w-full"
            style={{ height }}
        >
            <path d={path} fill="none" stroke={color} strokeWidth={1.5} vectorEffect="non-scaling-stroke" />
        </svg>
    );
}
