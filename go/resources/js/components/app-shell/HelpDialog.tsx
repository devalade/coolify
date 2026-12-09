import { useForm } from '@inertiajs/react';
import type { FormEvent } from 'react';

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

interface HelpDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
}

/** The feedback form of App\Livewire\Help. */
export function HelpDialog({ open, onOpenChange }: HelpDialogProps) {
    const form = useForm({ subject: '', description: '' });

    const submit = (event: FormEvent) => {
        event.preventDefault();
        form.post('/help', {
            preserveScroll: true,
            onSuccess: () => {
                form.reset();
                onOpenChange(false);
            },
        });
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent>
                <DialogHeader>
                    <DialogTitle>How can we help?</DialogTitle>
                    <DialogDescription>Tell us what went wrong and we will get back to you.</DialogDescription>
                </DialogHeader>
                <form onSubmit={submit} className="flex flex-col gap-3">
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="u00-help-subject">Subject</Label>
                        <Input
                            id="u00-help-subject"
                            value={form.data.subject}
                            onChange={(event) => form.setData('subject', event.target.value)}
                            required
                        />
                        {form.errors.subject ? <p className="text-destructive text-xs">{form.errors.subject}</p> : null}
                    </div>
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="u00-help-description">Description</Label>
                        <textarea
                            id="u00-help-description"
                            value={form.data.description}
                            onChange={(event) => form.setData('description', event.target.value)}
                            rows={5}
                            required
                            className="border-input bg-background focus-visible:ring-ring min-h-24 rounded-md border px-3 py-2 text-sm outline-none focus-visible:ring-2"
                        />
                        {form.errors.description ? (
                            <p className="text-destructive text-xs">{form.errors.description}</p>
                        ) : null}
                    </div>
                    <DialogFooter>
                        <Button type="submit" disabled={form.processing}>
                            Send feedback
                        </Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
}
