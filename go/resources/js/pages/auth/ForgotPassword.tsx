import { Form, Link } from '@inertiajs/react';

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';

import AuthShell, { FormErrors } from './AuthShell';

interface ForgotPasswordProps {
    status?: string | null;
    error?: string | null;
    enabled: boolean;
}

export default function ForgotPassword({ status, error, enabled }: ForgotPasswordProps) {
    return (
        <AuthShell
            title="Coolify"
            description="Enter your account email and we will send you a secure reset link."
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
            {enabled ? (
                <Form action="/forgot-password" method="post" className="flex flex-col gap-4">
                    {({ errors, processing }) => (
                        <>
                            <FormErrors errors={errors} />
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="email">Email</Label>
                                <Input id="email" name="email" type="email" autoComplete="email" autoFocus required />
                            </div>
                            <Button type="submit" className="w-full" disabled={processing}>
                                Email password reset link
                            </Button>
                        </>
                    )}
                </Form>
            ) : (
                <Alert>
                    <AlertTitle>Transactional email is not configured</AlertTitle>
                    <AlertDescription>
                        Configure email delivery in the instance settings to reset a password by email.
                    </AlertDescription>
                </Alert>
            )}
        </AuthShell>
    );
}
