import { router, useForm } from '@inertiajs/react';
import { useState, type FormEvent } from 'react';

import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import ConfirmDialog from './ConfirmDialog';
import { sectionClass, type ProfileTwoFactor } from './types';

type Action = 'enable' | 'disable' | 'recovery';

const dialogs: Record<Action, { title: string; submit: string; actions: string[]; destructive: boolean }> = {
    enable: {
        title: 'Configure two-factor authentication?',
        submit: 'Configure 2FA',
        actions: [
            'Create a secret for your authenticator app. Two-factor authentication starts after you validate a code.',
        ],
        destructive: false,
    },
    disable: {
        title: 'Disable two-factor authentication?',
        submit: 'Disable 2FA',
        actions: [
            'Remove the authenticator secret and the recovery codes. Sign-in no longer asks for a one-time code.',
        ],
        destructive: true,
    },
    recovery: {
        title: 'Regenerate recovery codes?',
        submit: 'Regenerate recovery codes',
        actions: ['Replace your recovery codes. The old codes stop working.'],
        destructive: false,
    },
};

function SetupPanel({ twoFactor, onCancel }: { twoFactor: ProfileTwoFactor; onCancel: () => void }) {
    const form = useForm({ code: '' });
    const [manual, setManual] = useState(false);

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/profile/two-factor/confirm', { preserveScroll: true, onSuccess: () => form.reset() });
    };

    return (
        <div className="grid gap-6 lg:grid-cols-[240px_minmax(0,1fr)]">
            <div
                className="flex aspect-square items-center justify-center rounded-lg border bg-white p-4"
                // The SVG is drawn by the server from the account's own secret.
                dangerouslySetInnerHTML={{ __html: twoFactor.qrCodeSvg }}
            />
            <div className="grid content-start gap-4">
                <div>
                    <h3 className="text-[13px] font-semibold">Finish setup</h3>
                    <p className="text-muted-foreground text-[12px]">
                        Scan the QR code, then enter the current code from your authenticator.
                    </p>
                </div>
                <form onSubmit={submit} className="flex items-end gap-2">
                    <div className="grid gap-1.5">
                        <Label htmlFor="u19-2fa-code">One-time code</Label>
                        <Input
                            id="u19-2fa-code"
                            inputMode="numeric"
                            autoComplete="one-time-code"
                            value={form.data.code}
                            onChange={(event) => form.setData('code', event.target.value)}
                        />
                    </div>
                    <Button type="submit" size="sm" disabled={form.processing || form.data.code === ''}>
                        Validate 2FA
                    </Button>
                </form>
                {form.errors.code ? (
                    <p className="text-destructive-foreground text-[11px]">{form.errors.code}</p>
                ) : null}
                <div className="grid gap-2">
                    {manual ? (
                        <dl className="grid gap-2 text-[12px]">
                            <div>
                                <dt className="text-muted-foreground">Setup key</dt>
                                <dd className="font-mono break-all">{twoFactor.setupKey}</dd>
                            </div>
                            <div>
                                <dt className="text-muted-foreground">Setup URL</dt>
                                <dd className="font-mono break-all">{twoFactor.setupUrl}</dd>
                            </div>
                        </dl>
                    ) : null}
                    <div className="flex gap-2">
                        <Button type="button" variant="outline" size="sm" onClick={() => setManual((value) => !value)}>
                            {manual ? 'Hide manual setup' : 'Show manual setup'}
                        </Button>
                        <Button type="button" variant="ghost" size="sm" onClick={onCancel}>
                            Cancel setup
                        </Button>
                    </div>
                </div>
            </div>
        </div>
    );
}

/** The two-factor card: the secret, its confirmation, and the recovery codes. */
export default function TwoFactorSection({
    twoFactor,
    asksPassword,
}: {
    twoFactor: ProfileTwoFactor;
    asksPassword: boolean;
}) {
    const [action, setAction] = useState<Action | null>(null);
    const [processing, setProcessing] = useState(false);
    const [error, setError] = useState('');

    const run = (password: string) => {
        if (action === null) {
            return;
        }
        setProcessing(true);
        setError('');
        const options = {
            preserveScroll: true,
            onSuccess: () => setAction(null),
            onError: (errors: Record<string, string>) => setError(errors.password ?? 'The action failed.'),
            onFinish: () => setProcessing(false),
        };
        if (action === 'disable') {
            router.delete('/profile/two-factor', { ...options, data: { password } });
        } else {
            const path = action === 'enable' ? '/profile/two-factor' : '/profile/two-factor/recovery-codes';
            router.post(path, { password }, options);
        }
    };

    const open = (next: Action) => {
        setError('');
        setAction(next);
    };
    const dialog = action === null ? null : dialogs[action];

    return (
        <section className={sectionClass}>
            <header className="flex items-start justify-between gap-3 border-b px-4 py-3">
                <div>
                    <h2 className="text-[13px] font-semibold">Two-factor authentication</h2>
                    <p className="text-muted-foreground text-[11px]">
                        Add a time-based one-time password to protect your account.
                    </p>
                </div>
                {twoFactor.enabled ? (
                    <Badge variant="secondary">Enabled</Badge>
                ) : twoFactor.pending ? null : (
                    <Button type="button" size="sm" onClick={() => open('enable')}>
                        Configure 2FA
                    </Button>
                )}
            </header>

            <div className="p-4">
                {twoFactor.enabled ? (
                    <div className="grid gap-4">
                        <div className="flex flex-wrap items-center justify-end gap-2">
                            <Button type="button" variant="outline" size="sm" onClick={() => open('recovery')}>
                                Regenerate recovery codes
                            </Button>
                            <Button type="button" variant="destructive" size="sm" onClick={() => open('disable')}>
                                Disable 2FA
                            </Button>
                        </div>
                        {twoFactor.recoveryCodes.length > 0 ? (
                            <div className="grid gap-2">
                                <p className="text-muted-foreground text-[12px]">
                                    Store these recovery codes somewhere safe. Each one signs you in once if you lose
                                    your authenticator.
                                </p>
                                <ul
                                    aria-label="Recovery codes"
                                    className="bg-muted/40 grid gap-2 rounded-lg border p-4 font-mono text-xs sm:grid-cols-2"
                                >
                                    {twoFactor.recoveryCodes.map((code) => (
                                        <li key={code}>{code}</li>
                                    ))}
                                </ul>
                            </div>
                        ) : null}
                    </div>
                ) : twoFactor.pending ? (
                    <SetupPanel twoFactor={twoFactor} onCancel={() => open('disable')} />
                ) : (
                    <div className="text-muted-foreground text-[12px]">
                        <p className="text-foreground font-medium">Two-factor authentication is off</p>
                        <p>Configure an authenticator app to add another sign-in check.</p>
                    </div>
                )}
            </div>

            {dialog ? (
                <ConfirmDialog
                    open
                    onOpenChange={(next) => {
                        if (!next) {
                            setAction(null);
                        }
                    }}
                    title={dialog.title}
                    actions={dialog.actions}
                    asksPassword={asksPassword}
                    submitLabel={dialog.submit}
                    destructive={dialog.destructive}
                    processing={processing}
                    error={error}
                    onSubmit={run}
                />
            ) : null}
        </section>
    );
}
