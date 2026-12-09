import { Form } from '@inertiajs/react';

import { Button } from '@/components/ui/button';

import AuthShell, { FormErrors } from './AuthShell';

interface VerifyEmailProps {
    status?: string | null;
    error?: string | null;
    email: string;
}

export default function VerifyEmail({ status, error, email }: VerifyEmailProps) {
    return (
        <AuthShell
            title="Coolify"
            description="Verify your email address to activate your account."
            status={status}
            error={error}
            footer="Check your spam folder if the email does not arrive."
        >
            <p className="text-muted-foreground text-sm">
                We sent a verification link to {email}. Open it to continue to Coolify.
            </p>
            <Form action="/email/verification-notification" method="post">
                {({ errors, processing }) => (
                    <>
                        <FormErrors errors={errors} />
                        <Button type="submit" className="w-full" disabled={processing}>
                            Resend verification email
                        </Button>
                    </>
                )}
            </Form>
        </AuthShell>
    );
}
