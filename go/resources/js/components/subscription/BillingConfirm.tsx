import { useState, type FormEvent, type ReactNode } from 'react';

import { Button } from '@/components/ui/button';
import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogFooter,
    DialogHeader,
    DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

interface BillingConfirmProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    title: string;
    /** What the action does, one line each. */
    actions: string[];
    warning?: string;
    /** Ask for the account password, as modal-confirmation.blade.php does. */
    asksPassword: boolean;
    /** The text to type before the action unlocks, such as the team name. */
    confirmText?: string;
    confirmLabel?: string;
    submitLabel: string;
    destructive?: boolean;
    processing: boolean;
    /** The refusal of the server, shown under the password field. */
    error: string;
    /** Extra options of the dialog, such as a checkbox. */
    children?: ReactNode;
    onSubmit: (password: string) => void;
}

/** A confirmation of a billing action, with the typed-text and password steps. */
export default function BillingConfirm({
    open,
    onOpenChange,
    title,
    actions,
    warning,
    asksPassword,
    confirmText,
    confirmLabel,
    submitLabel,
    destructive,
    processing,
    error,
    children,
    onSubmit,
}: BillingConfirmProps) {
    const [password, setPassword] = useState('');
    const [typed, setTyped] = useState('');

    const unlocked = (confirmText === undefined || typed === confirmText) && (!asksPassword || password !== '');

    const submit = (event: FormEvent) => {
        event.preventDefault();
        if (unlocked && !processing) {
            onSubmit(password);
        }
    };

    return (
        <Dialog
            open={open}
            onOpenChange={(next) => {
                if (!next) {
                    setPassword('');
                    setTyped('');
                }
                onOpenChange(next);
            }}
        >
            <DialogContent>
                <form onSubmit={submit} className="grid gap-4">
                    <DialogHeader>
                        <DialogTitle>{title}</DialogTitle>
                        {warning ? <DialogDescription>{warning}</DialogDescription> : null}
                    </DialogHeader>

                    <ul className="text-muted-foreground list-disc space-y-1 pl-4 text-[12px]">
                        {actions.map((action) => (
                            <li key={action}>{action}</li>
                        ))}
                    </ul>

                    {children}

                    {confirmText !== undefined ? (
                        <div className="grid gap-1.5">
                            <Label htmlFor="u25-confirm-text">{confirmLabel ?? 'Type to confirm'}</Label>
                            <Input
                                id="u25-confirm-text"
                                value={typed}
                                placeholder={confirmText}
                                autoComplete="off"
                                onChange={(event) => setTyped(event.target.value)}
                            />
                        </div>
                    ) : null}

                    {asksPassword ? (
                        <div className="grid gap-1.5">
                            <Label htmlFor="u25-confirm-password">Your password</Label>
                            <Input
                                id="u25-confirm-password"
                                type="password"
                                autoComplete="current-password"
                                value={password}
                                onChange={(event) => setPassword(event.target.value)}
                            />
                            {error ? <p className="text-destructive-foreground text-[11px]">{error}</p> : null}
                        </div>
                    ) : error ? (
                        <p className="text-destructive-foreground text-[11px]">{error}</p>
                    ) : null}

                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
                            Cancel
                        </Button>
                        <Button
                            type="submit"
                            variant={destructive ? 'destructive' : 'default'}
                            disabled={!unlocked || processing}
                        >
                            {submitLabel}
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
