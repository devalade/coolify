/** The page props and the endpoint answers of the U-10b file browser. */
export interface U10bFilesPage {
    base: string;
}

export interface U10bEntry {
    name: string;
    type: 'dir' | 'file' | 'symlink';
    size: number;
    mtime: number;
    perms: string;
    owner: string;
    group: string;
}

export interface U10bFilesState {
    containerRunning: boolean;
    containers: string[];
    container: string;
    path: string;
    helper: boolean;
    shellUnavailable: boolean;
    helperError: string;
    entries: U10bEntry[];
    errors: Record<string, string>;
    server: string;
}

export interface U10bDownloadAnswer {
    status: 'ready' | 'preparing' | 'failed';
    token?: string;
    id?: string;
    url?: string;
    message?: string;
    error?: string;
}
