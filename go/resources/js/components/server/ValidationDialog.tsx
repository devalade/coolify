import { AlertCircle, CheckCircle2, Circle, Loader2, RefreshCw } from 'lucide-react';

import { Button } from '@/components/ui/button';
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';

export interface Checkpoint {
    title: string;
    description: string;
    status: 'pending' | 'running' | 'success' | 'error';
}

export interface ValidationState {
    checkpoints: Checkpoint[];
    running: boolean;
    complete: boolean;
    message: string;
}

const statusLabel: Record<Checkpoint['status'], string> = {
    success: 'Done',
    error: 'Failed',
    running: 'In progress',
    pending: 'Waiting',
};

function CheckpointIcon({ status }: { status: Checkpoint['status'] }) {
    switch (status) {
        case 'success':
            return <CheckCircle2 aria-hidden="true" className="text-success size-4 shrink-0" />;
        case 'running':
            return <Loader2 aria-hidden="true" className="text-info size-4 shrink-0 animate-spin" />;
        case 'error':
            return <AlertCircle aria-hidden="true" className="text-error size-4 shrink-0" />;
        default:
            return <Circle aria-hidden="true" className="text-muted-foreground size-4 shrink-0" />;
    }
}

/** The "Validation checkpoints" list. The icon of each step carries its status as its name. */
export function ValidationCheckpoints({ checkpoints }: { checkpoints: Checkpoint[] }) {
    return (
        <ul role="list" aria-label="Validation checkpoints" className="flex flex-col divide-y">
            {checkpoints.map((checkpoint) => (
                <li key={checkpoint.title} className="flex items-start gap-3 py-3">
                    <span role="img" aria-label={statusLabel[checkpoint.status]} className="mt-0.5">
                        <CheckpointIcon status={checkpoint.status} />
                    </span>
                    <div className="min-w-0">
                        <p className="text-[13px] font-medium">{checkpoint.title}</p>
                        <p className="text-muted-foreground text-[11px]">{checkpoint.description}</p>
                    </div>
                </li>
            ))}
        </ul>
    );
}

interface ValidationDialogProps {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    validation: ValidationState;
    /** A server that is ready asks before it is revalidated, as the PHP dialog does. */
    asking: boolean;
    onStart: () => void;
}

/** The "Validate and configure" dialog of the server page. */
export function ValidationDialog({ open, onOpenChange, validation, asking, onStart }: ValidationDialogProps) {
    const failed = !validation.running && !validation.complete && validation.message !== '';

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-h-[90dvh] overflow-y-auto sm:max-w-xl">
                <DialogHeader>
                    <DialogTitle>Validate and configure</DialogTitle>
                    <DialogDescription>
                        Coolify checks the connection, installs the prerequisites and Docker, then the server can host
                        resources.
                    </DialogDescription>
                </DialogHeader>
                {asking ? (
                    <div className="flex flex-col gap-4">
                        <p className="bg-muted/40 rounded-lg border px-3 py-2 text-[13px] leading-5">
                            This will revalidate the server, install or update Docker Engine, Docker Compose, and
                            related configuration. Docker Engine will restart, so running containers may be briefly
                            unreachable.
                        </p>
                        <Button onClick={onStart}>Continue</Button>
                    </div>
                ) : (
                    <div className="flex flex-col gap-4">
                        <ValidationCheckpoints checkpoints={validation.checkpoints} />
                        {validation.complete ? (
                            <div className="border-success/30 bg-success/5 flex items-center justify-between gap-3 rounded-lg border px-3 py-2">
                                <p className="text-[13px] font-medium">Validation complete</p>
                                <Button variant="outline" size="sm" onClick={() => onOpenChange(false)}>
                                    Close
                                </Button>
                            </div>
                        ) : null}
                        {failed ? (
                            <>
                                <div className="border-error/30 bg-error/5 rounded-lg border px-3 py-2 text-[12px]">
                                    <p className="font-medium">Validation failed</p>
                                    <p className="mt-1 font-mono text-[11px] break-words whitespace-pre-wrap">
                                        {validation.message}
                                    </p>
                                </div>
                                <Button variant="outline" onClick={onStart}>
                                    <RefreshCw aria-hidden="true" className="size-3.5" />
                                    Retry validation
                                </Button>
                            </>
                        ) : null}
                    </div>
                )}
            </DialogContent>
        </Dialog>
    );
}
