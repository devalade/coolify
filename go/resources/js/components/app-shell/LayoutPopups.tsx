import { TriangleAlert, X } from 'lucide-react';
import { useEffect, useState } from 'react';

interface LayoutPopupsProps {
    notificationsEnabled: boolean;
    sponsorship: boolean;
}

/** The reminders of App\Livewire\LayoutPopups, shown once a month. */
export function LayoutPopups({ notificationsEnabled, sponsorship }: LayoutPopupsProps) {
    const [showNotifications, setShowNotifications] = useState(false);
    const [showSponsorship, setShowSponsorship] = useState(false);

    useEffect(() => {
        setShowNotifications(!notificationsEnabled && u00ShowThisMonth('popupNotification'));
        setShowSponsorship(sponsorship && u00ShowThisMonth('popupSponsorship'));
    }, [notificationsEnabled, sponsorship]);

    const dismiss = (key: string, hide: () => void) => {
        window.localStorage.setItem(key, Date.now().toString());
        hide();
    };

    // The close buttons use the capture phase so that a click event sent straight to the button, which does not
    // bubble (the e2e suite closes the reminders that way), closes them as a pointer click does.
    return (
        <div className="fixed right-4 bottom-4 z-50 flex w-full max-w-sm flex-col gap-3">
            {showSponsorship ? (
                <section className="bg-card relative rounded-xl border p-4 shadow-dropdown">
                    <button
                        type="button"
                        aria-label="Dismiss sponsorship reminder"
                        onClickCapture={() => dismiss('popupSponsorship', () => setShowSponsorship(false))}
                        className="text-muted-foreground absolute top-3 right-3 flex size-7 items-center justify-center rounded-full hover:bg-accent hover:text-foreground"
                    >
                        <X aria-hidden="true" className="size-3.5" />
                    </button>
                    <h2 className="pr-8 text-[15px] font-semibold">Love Coolify? Support our work.</h2>
                    <p className="text-muted-foreground mt-1 text-xs leading-5">
                        Coolify is profitable thanks to you. Your support helps us build more features and keep
                        improving the project.
                    </p>
                    <div className="mt-3 flex items-center gap-2">
                        <a
                            href="https://github.com/sponsors/coollabsio"
                            target="_blank"
                            rel="noopener noreferrer"
                            className="bg-primary text-primary-foreground inline-flex h-8 items-center rounded-md px-3 text-xs font-medium"
                        >
                            GitHub Sponsors
                        </a>
                        <button
                            type="button"
                            onClick={() => dismiss('popupSponsorship', () => setShowSponsorship(false))}
                            className="text-muted-foreground h-8 px-2 text-xs font-medium hover:text-foreground"
                        >
                            Maybe next time
                        </button>
                    </div>
                </section>
            ) : null}

            {showNotifications ? (
                <section className="bg-card relative rounded-xl border p-4 shadow-dropdown">
                    <button
                        type="button"
                        aria-label="Dismiss notifications reminder"
                        onClickCapture={() => dismiss('popupNotification', () => setShowNotifications(false))}
                        className="text-muted-foreground absolute top-3 right-3 flex size-7 items-center justify-center rounded-full hover:bg-accent hover:text-foreground"
                    >
                        <X aria-hidden="true" className="size-3.5" />
                    </button>
                    <div className="flex items-start gap-3 pr-8">
                        <span className="text-warning bg-warning/10 hidden size-9 shrink-0 items-center justify-center rounded-lg sm:flex">
                            <TriangleAlert aria-hidden="true" className="size-4" />
                        </span>
                        <div className="min-w-0">
                            <h2 className="text-[15px] font-semibold">No notifications enabled</h2>
                            <p className="text-muted-foreground mt-1 text-xs leading-5">
                                Enable at least one notification channel so you receive important alerts.
                            </p>
                        </div>
                    </div>
                    <div className="mt-3 flex items-center justify-end gap-2">
                        <a
                            href="/notifications/email"
                            className="inline-flex h-8 items-center rounded-md border px-3 text-xs font-medium hover:bg-accent"
                        >
                            Open notifications
                        </a>
                        <button
                            type="button"
                            onClick={() => dismiss('popupNotification', () => setShowNotifications(false))}
                            className="inline-flex h-8 items-center rounded-md border px-3 text-xs font-medium hover:bg-accent"
                        >
                            Accept and close
                        </button>
                    </div>
                </section>
            ) : null}
        </div>
    );
}

/** Whether a monthly reminder is due, as shouldShowMonthlyPopup decides. */
function u00ShowThisMonth(key: string): boolean {
    const stored = window.localStorage.getItem(key);
    if (!stored || stored === 'false') {
        return true;
    }
    const time = Number.parseInt(stored, 10);
    if (Number.isNaN(time)) {
        return true;
    }
    const dismissed = new Date(time);
    const now = new Date();

    return dismissed.getMonth() !== now.getMonth() || dismissed.getFullYear() !== now.getFullYear();
}
