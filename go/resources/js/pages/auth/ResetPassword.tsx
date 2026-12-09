import { Form, Link } from '@inertiajs/react';

import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface ResetPasswordProps {
    status?: string | null;
    error?: string | null;
    token: string;
    email: string;
}

export default function ResetPassword({ status, error, token, email }: ResetPasswordProps) {
    return (
        <AuthShell
            title="Reset password"
            description="Choose a strong new password for your Coolify account."
            status={status}
            error={error}
            footer={
                <>
                    Remember your password?{' '}
                    <Link href="/login" className="text-primary underline underline-offset-4">
                        Back to login
                    </Link>
                </>
            }
        >
            <Form action="/reset-password" method="post" className="flex flex-col gap-4">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        <input type="hidden" name="token" value={token} />
                        <input type="hidden" name="email" value={email} />
                        <div className="flex flex-col gap-2">
                            <Label htmlFor="password">Password</Label>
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
                            <Label htmlFor="password_confirmation">Password again</Label>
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
