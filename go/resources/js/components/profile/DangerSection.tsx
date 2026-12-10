import { router } from '@inertiajs/react';
import { useState } from 'react';

import { Button } from '@/components/ui/button';

import ConfirmDialog from './ConfirmDialog';
import { sectionClass, type ProfileDanger } from './types';

/** The danger zone card: delete the account. */
export default function DangerSection({
    danger,
    email,
    asksPassword,
}: {
    danger: ProfileDanger;
    email: string;
    asksPassword: boolean;
}) {
    const [open, setOpen] = useState(false);
    const [processing, setProcessing] = useState(false);
    const [error, setError] = useState('');
    const blocked = danger.blockers.length > 0;

    const destroy = (password: string) => {
        setProcessing(true);
        setError('');
        router.delete('/profile', {
            data: { password },
            onError: (errors) => setError(errors.password ?? 'The account could not be deleted.'),
            onFinish: () => setProcessing(false),
        });
    };

    return (
        <section className={sectionClass}>
            <header className="border-b px-4 py-3">
                <h2 className="text-[13px] font-semibold">Danger zone</h2>
                <p className="text-muted-foreground text-[11px]">
                    Destructive actions for your account cannot be undone.
                </p>
            </header>

            <div className="border-destructive-foreground/30 m-4 flex flex-col gap-3 rounded-lg border p-4">
                <h3 className="text-[13px] font-semibold">Delete account</h3>
                <div className="text-muted-foreground flex flex-col gap-2 text-[12px]">
                    {blocked ? (
                        <>
                            <p>Before you can delete your account:</p>
                            <ul className="space-y-1">
                                {danger.blockers.map((blocker) => (
                                    <li key={blocker}>• {blocker}</li>
                                ))}
                            </ul>
                        </>
                    ) : (
                        <>
                            <p>Permanently delete your account from Coolify. This action cannot be undone.</p>
                            <ul className="space-y-1 text-[11px]">
                                <li>• Teams where you are the only member are deleted.</li>
                                <li>• You are removed from all other teams.</li>
                                <li>• Your API tokens and sessions are revoked.</li>
                            </ul>
                        </>
                    )}
                </div>
                <div>
                    <Button
                        type="button"
                        variant="destructive"
                        size="sm"
                        disabled={blocked}
                        title={blocked ? 'Resolve the requirements shown before deleting your account.' : undefined}
                        onClick={() => {
                            setError('');
                            setOpen(true);
                        }}
                    >
                        Delete account
                    </Button>
                </div>
            </div>

            <ConfirmDialog
                open={open}
                onOpenChange={setOpen}
                title="Confirm account deletion?"
                actions={danger.actions}
                asksPassword={asksPassword}
                confirmText={email}
                confirmLabel="Enter your email address to confirm permanent deletion"
                submitLabel="Permanently delete"
                destructive
                processing={processing}
                error={error}
                onSubmit={destroy}
            />
        </section>
    );
}
