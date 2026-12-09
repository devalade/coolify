import type { ReactNode } from 'react';

import { Alert, AlertDescription } from '@/components/ui/alert';
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card';

interface AuthShellProps {
    title: string;
    description: string;
    status?: string | null;
    error?: string | null;
    children: ReactNode;
    footer?: ReactNode;
}

/** The centered frame of every signed-out page. */
export default function AuthShell({ title, description, status, error, children, footer }: AuthShellProps) {
    return (
        <main className="bg-background flex min-h-screen items-center justify-center px-6 py-12">
            <div className="w-full max-w-sm">
                <Card>
                    <CardHeader>
                        <CardTitle>{title}</CardTitle>
                        <CardDescription>{description}</CardDescription>
                    </CardHeader>
                    <CardContent className="flex flex-col gap-4">
                        {status ? (
                            <Alert>
                                <AlertDescription>{status}</AlertDescription>
                            </Alert>
                        ) : null}
                        {error ? (
                            <Alert variant="destructive">
                                <AlertDescription>{error}</AlertDescription>
                            </Alert>
                        ) : null}
                        {children}
                    </CardContent>
                </Card>
                {footer ? <div className="text-muted-foreground mt-4 text-center text-sm">{footer}</div> : null}
            </div>
        </main>
    );
}

/** The summary of validation messages above a form. */
export function FormErrors({ errors }: { errors: Record<string, string> }) {
    const messages = Object.values(errors);
    if (messages.length === 0) {
        return null;
    }

    return (
        <Alert variant="destructive">
            <AlertDescription>
                <div className="flex flex-col gap-1">
                    {messages.map((message) => (
                        <p key={message}>{message}</p>
                    ))}
                </div>
            </AlertDescription>
        </Alert>
    );
}
