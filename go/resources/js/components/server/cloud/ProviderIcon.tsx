/** The logo of a cloud provider, by the type of its order page. */
export function ProviderIcon({ type, label, className = 'size-8 shrink-0' }: { type: string; label: string; className?: string }) {
    if (type === 'digital-ocean') {
        return (
            <svg role="img" aria-label={label} viewBox="0 0 24 24" fill="#0080FF" className={className}>
                <path d="M12.04 0C5.408-.02.005 5.37.005 11.992h4.638c0-4.923 4.882-8.731 10.064-6.855a6.95 6.95 0 014.147 4.148c1.889 5.177-1.924 10.055-6.84 10.064v-4.61H7.391v4.623h4.61V24c7.86 0 13.967-7.588 11.397-15.83-1.115-3.59-3.985-6.446-7.575-7.575A12.8 12.8 0 0012.039 0zM7.39 19.362H3.828v3.564H7.39zm-3.563 0v-2.978H.85v2.978z" />
            </svg>
        );
    }

    if (type === 'vultr') {
        return (
            <svg role="img" aria-label={label} viewBox="0 0 32 32" className={className}>
                <rect width="32" height="32" rx="7" fill="#007BFC" />
                <path d="M7 9h5.2l3.8 8.4L19.8 9H25l-7.6 15h-2.8z" fill="white" />
            </svg>
        );
    }

    if (type === 'hostinger') {
        return (
            <svg role="img" aria-label={label} viewBox="0 0 26 30" fill="#673DE6" className={className}>
                <path
                    fillRule="evenodd"
                    clipRule="evenodd"
                    d="M0.000249566 14.046V0.000497794L6.99464 3.78046V10.1086L16.2538 10.1132L23.3617 14.046H0.000249566ZM18.1472 8.95059V0L25.3302 3.68591V13.1797L18.1472 8.95059ZM18.1472 26.1177V19.8441L8.81663 19.8376C8.82534 19.8793 1.59081 15.8418 1.59081 15.8418L25.3302 15.9547V30L18.1472 26.1177ZM0 26.1177L0.000248849 16.9393L6.99464 21.0683V29.8033L0 26.1177Z"
                />
            </svg>
        );
    }

    return (
        <svg role="img" aria-label={label} viewBox="0 0 200 200" className={className}>
            <rect width="200" height="200" fill="#D50C2D" rx="8" />
            <path d="M40 40 H60 V90 H140 V40 H160 V160 H140 V110 H60 V160 H40 Z" fill="white" />
        </svg>
    );
}
