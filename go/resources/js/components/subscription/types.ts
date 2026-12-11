export interface BillingTeam {
    id: number;
    name: string;
}

export interface Refund {
    eligible: boolean;
    daysRemaining: number;
    alreadyUsed: boolean;
    nextBillingDate: string | null;
}

export interface Preview {
    dueNow: number;
    recurringSubtotal: number;
    recurringTax: number;
    recurringTotal: number;
    unitPrice: number;
    taxDescription: string | null;
    quantity: number;
    currency: string;
    billingInterval: string;
}

export interface PreviewResponse {
    preview: Preview | null;
    error?: string;
}

/** The amount in cents as the currency of the plan writes it. */
export function formatMoney(cents: number, currency: string): string {
    const amount = (cents / 100).toFixed(2);

    return currency === 'USD' ? `$${amount}` : `${amount} ${currency}`;
}
