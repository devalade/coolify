import { Upload } from 'lucide-react';
import { useRef, useState } from 'react';

import { Button } from '@/components/ui/button';
import { Label } from '@/components/ui/label';
import { uploadInChunks } from '@/lib/u27-chunk-upload';

interface BackupUploadProps {
    /** The chunked upload route of the database. */
    url: string;
    /** Called with the file name once the whole file is on the server. */
    onUploaded: (name: string) => void;
    /** Called when the upload starts or fails, so the form falls back to another source. */
    onReset: () => void;
}

function sizeLabel(bytes: number): string {
    return `${(bytes / 1024 / 1024).toFixed(2)} MB`;
}

/** Sends a backup file to the server in chunks, as the Dropzone of the PHP restore form does. */
export function BackupUpload({ url, onUploaded, onReset }: BackupUploadProps) {
    const input = useRef<HTMLInputElement>(null);
    const [progress, setProgress] = useState<number | null>(null);
    const [uploaded, setUploaded] = useState<string>('');
    const [error, setError] = useState('');

    const choose = async (file: File | undefined) => {
        if (file === undefined) {
            return;
        }
        setError('');
        setUploaded('');
        setProgress(0);
        onReset();

        const result = await uploadInChunks(url, file, setProgress);
        setProgress(null);
        if (result.ok) {
            setUploaded(`${file.name} (${sizeLabel(file.size)})`);
            onUploaded(file.name);
        } else {
            setError(result.message);
        }
        if (input.current !== null) {
            input.current.value = '';
        }
    };

    return (
        <div className="flex flex-col gap-1.5">
            <Label htmlFor="backup-file">Upload a backup file</Label>
            <input
                ref={input}
                id="backup-file"
                type="file"
                className="hidden"
                onChange={(event) => {
                    void choose(event.target.files?.[0]);
                }}
            />
            <div className="flex flex-wrap items-center gap-2">
                <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    disabled={progress !== null}
                    onClick={() => input.current?.click()}
                >
                    <Upload aria-hidden="true" className="size-3.5" />
                    {progress === null ? 'Select a file' : `Uploading ${progress}%`}
                </Button>
                {uploaded ? <span className="text-muted-foreground text-[12px]">{uploaded}</span> : null}
            </div>
            {progress !== null ? (
                <div
                    role="progressbar"
                    aria-valuemin={0}
                    aria-valuemax={100}
                    aria-valuenow={progress}
                    className="bg-muted h-1.5 w-full overflow-hidden rounded-full"
                >
                    <div className="bg-primary h-full transition-[width]" style={{ width: `${progress}%` }} />
                </div>
            ) : null}
            {error ? <p className="text-destructive text-[11px]">{error}</p> : null}
        </div>
    );
}
