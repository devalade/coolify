import { Form } from '@inertiajs/react';
import { useState } from 'react';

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

const textareaClass =
    'border-input dark:bg-input/30 flex min-h-32 w-full rounded-md border bg-transparent px-3 py-2 font-mono text-xs shadow-xs outline-none focus-visible:border-ring focus-visible:ring-ring/50 focus-visible:ring-[3px]';

export function AddPrivateKeyDialog({
    open,
    onOpenChange,
}: {
    open: boolean;
    onOpenChange: (open: boolean) => void;
}) {
    const [errors, setErrors] = useState<Record<string, string>>({});

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>Add Private Key Manually</DialogTitle>
                    <DialogDescription>
                        Paste an unencrypted private key. Coolify uses it to connect to the server over SSH.
                    </DialogDescription>
                </DialogHeader>
                <Form
                    action="/servers/keys"
                    method="post"
                    className="flex flex-col gap-4"
                    onError={setErrors}
                    onSuccess={() => {
                        setErrors({});
                        onOpenChange(false);
                    }}
                >
                    {({ processing }) => (
                        <>
                            <div className="grid gap-3 sm:grid-cols-2">
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="new-private-key-name">Name</Label>
                                    <Input id="new-private-key-name" name="name" required autoFocus />
                                    {errors.name ? <p className="text-destructive text-xs">{errors.name}</p> : null}
                                </div>
                                <div className="flex flex-col gap-2">
                                    <Label htmlFor="new-private-key-description">Description</Label>
                                    <Input id="new-private-key-description" name="description" />
                                    {errors.description ? (
                                        <p className="text-destructive text-xs">{errors.description}</p>
                                    ) : null}
                                </div>
                            </div>
                            <div className="flex flex-col gap-2">
                                <Label htmlFor="new-private-key-value">Private key</Label>
                                <textarea
                                    id="new-private-key-value"
                                    name="value"
                                    required
                                    rows={10}
                                    spellCheck={false}
                                    placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
                                    className={textareaClass}
                                />
                                {errors.value ? <p className="text-destructive text-xs">{errors.value}</p> : null}
                            </div>
                            <DialogFooter>
                                <Button type="submit" disabled={processing}>
                                    Continue
                                </Button>
                            </DialogFooter>
                        </>
                    )}
                </Form>
            </DialogContent>
        </Dialog>
    );
}
