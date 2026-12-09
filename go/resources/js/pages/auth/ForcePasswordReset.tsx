import { Form } from '@inertiajs/react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface ForcePasswordResetProps {
    status?: string | null;
    error?: string | null;
    email: string;
}

export default function ForcePasswordReset({ status, error, email }: ForcePasswordResetProps) {
    return (
        <AuthShell
            title="Set a new password"
            description="Your password must be updated before you can continue to the dashboard."
            status={status}
            error={error}
            footer={
                <Form action="/logout" method="post">
                    {({ processing }) => (
                        <button type="submit" className="text-primary underline underline-offset-4" disabled={processing}>
                            Log out
                        </button>
                    )}
                </Form>
            }
        >
            <Form action="/force-password-reset" method="post" className="flex flex-col gap-4">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="email">Email</Label>
                            <Input id="email" name="email" type="email" value={email} readOnly />
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="password">New password</Label>
                            <Input
                                id="password"
                                name="password"
                                type="password"
                                autoComplete="new-password"
                                autoFocus
                                required
                            />
                        </div>
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="password_confirmation">Confirm new password</Label>
                            <Input
                                id="password_confirmation"
                                name="password_confirmation"
                                type="password"
                                autoComplete="new-password"
                                required
                            />
                        </div>
                        <p className="text-muted-foreground text-xs">
                            Use at least 8 characters with uppercase, lowercase, number, and symbol.
                        </p>
                        <Button type="submit" className="w-full" disabled={processing}>
                            Reset password
                        </Button>
                    </>
                )}
            </Form>
        </AuthShell>
    );
}
