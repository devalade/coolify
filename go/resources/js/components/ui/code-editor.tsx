import * as React from 'react';

import { cn } from '@/lib/utils';

interface CodeEditorProps {
    id: string;
    value: string;
    onChange?: (value: string) => void;
    label?: string;
    helper?: string;
    error?: string;
    /** The language of the content, such as yaml, dockerfile, json or nginx. */
    language?: string;
    placeholder?: string;
    readOnly?: boolean;
    disabled?: boolean;
    required?: boolean;
    rows?: number;
    className?: string;
}

const INDENT = '  ';

/**
 * The code field of App\Livewire\MonacoEditor: monospaced text with a line
 * number gutter, Tab inserting two spaces, and no spell check. Monaco itself
 * is not bundled: the app has no editor dependency, and a plain textarea keeps
 * the content as typed. The language is kept on the element for a later swap.
 */
function CodeEditor({
    id,
    value,
    onChange,
    label,
    helper,
    error,
    language,
    placeholder = 'Start typing here',
    readOnly,
    disabled,
    required,
    rows = 12,
    className,
}: CodeEditorProps) {
    const gutter = React.useRef<HTMLDivElement>(null);
    const lines = Math.max(rows, value.split('\n').length);

    const onKeyDown = (event: React.KeyboardEvent<HTMLTextAreaElement>) => {
        if (event.key !== 'Tab' || event.shiftKey || readOnly || disabled || onChange === undefined) {
            return;
        }
        event.preventDefault();
        const field = event.currentTarget;
        const { selectionStart, selectionEnd } = field;
        onChange(value.slice(0, selectionStart) + INDENT + value.slice(selectionEnd));
        requestAnimationFrame(() =>
            field.setSelectionRange(selectionStart + INDENT.length, selectionStart + INDENT.length),
        );
    };

    return (
        <div className={cn('grid gap-1.5', className)}>
            {label ? (
                <label htmlFor={id} className="text-sm leading-none font-medium">
                    {label}
                    {required ? <span className="text-destructive-foreground ml-0.5">*</span> : null}
                </label>
            ) : null}
            <div
                className={cn(
                    'border-input bg-background focus-within:border-ring focus-within:ring-ring/50 flex overflow-hidden rounded-md border focus-within:ring-[3px]',
                    error && 'border-destructive',
                    disabled && 'opacity-50',
                )}
            >
                <div
                    ref={gutter}
                    aria-hidden="true"
                    className="text-muted-foreground bg-muted/40 overflow-hidden border-r px-2 py-3 text-right font-mono text-[13px] leading-5 select-none"
                >
                    {Array.from({ length: lines }, (_, index) => (
                        <div key={index}>{index + 1}</div>
                    ))}
                </div>
                <textarea
                    id={id}
                    data-language={language}
                    value={value}
                    rows={rows}
                    placeholder={placeholder}
                    readOnly={readOnly}
                    disabled={disabled}
                    required={required}
                    spellCheck={false}
                    wrap="off"
                    aria-invalid={error ? true : undefined}
                    onChange={(event) => onChange?.(event.target.value)}
                    onKeyDown={onKeyDown}
                    onScroll={(event) => {
                        if (gutter.current) {
                            gutter.current.scrollTop = event.currentTarget.scrollTop;
                        }
                    }}
                    className="min-w-0 flex-1 resize-y bg-transparent px-3 py-3 font-mono text-[13px] leading-5 outline-none"
                />
            </div>
            {error ? (
                <p role="alert" className="text-destructive-foreground text-[12px]">
                    {error}
                </p>
            ) : helper ? (
                <p className="text-muted-foreground text-[12px]">{helper}</p>
            ) : null}
        </div>
    );
}

export { CodeEditor };
export type { CodeEditorProps };
