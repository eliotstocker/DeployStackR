import type {ServiceResponse} from '../types';

export function formatRelative(isoStr?: string, emptyLabel = ''): string {
    if(!isoStr) {
        return emptyLabel;
    }
    const d = new Date(isoStr);
    const diffSec = Math.floor((Date.now() - d.getTime()) / 1000);
    if(diffSec < 60) {
        return 'just now';
    }
    if(diffSec < 3600) {
        return `${Math.floor(diffSec / 60)}m ago`;
    }
    if(diffSec < 86400) {
        return `${Math.floor(diffSec / 3600)}h ago`;
    }
    if(diffSec < 2592000 || emptyLabel) {
        return `${Math.floor(diffSec / 86400)}d ago`;
    }
    return d.toLocaleDateString(undefined, {month: 'short', day: 'numeric'});
}

export function formatDate(isoStr?: string, opts?: Intl.DateTimeFormatOptions): string {
    if(!isoStr) {
        return '';
    }
    try {
        return new Date(isoStr).toLocaleDateString(
            undefined,
            opts || {month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit'}
        );
    } catch(e) {
        return '';
    }
}

export function getInitials(name?: string, fallback = '?'): string {
    if(!name) {
        return fallback;
    }
    const parts = name.trim().split(/\s+/);
    if(parts.length === 1) {
        return parts[0].slice(0, 2).toUpperCase();
    }
    return (parts[0][0] + parts[parts.length - 1][0]).toUpperCase();
}

export function formatShortPath(str: string): string {
    if(!str) {
        return '';
    }
    if(str.includes('://') || str.includes('git@')) {
        return str.split('/').slice(-2).join('/');
    }
    const parts = str.split('/').filter(Boolean);
    if(parts.length <= 2) {
        return str;
    }
    return '…/' + parts.slice(-2).join('/');
}

export function formatShortRepo(str: string): string {
    if(!str) {
        return '';
    }
    const parts = str.split('/');
    if(parts.length <= 2) {
        return str;
    }
    return parts.slice(-2).join('/');
}

export function getServiceRepo(svc: ServiceResponse): string {
    if(svc.context?.repo) {
        return svc.context.repo;
    }
    if(svc.source?.repository && (svc.source.type === 'github_releases' || svc.source.repository.includes('/'))) {
        return svc.source.repository;
    }
    return '';
}

export function getContextRepoUrl(repo?: string): string {
    if(!repo) {
        return '';
    }
    const r = repo.trim();
    if(r.startsWith('git@github.com:')) {
        return `https://github.com/${r.replace('git@github.com:', '').replace(/\.git$/, '')}`;
    }
    if(r.startsWith('git@gitlab.com:')) {
        return `https://gitlab.com/${r.replace('git@gitlab.com:', '').replace(/\.git$/, '')}`;
    }
    if(r.startsWith('http://') || r.startsWith('https://')) {
        return r.replace(/\.git$/, '');
    }
    if(!r.includes('://') && r.split('/').filter(Boolean).length === 2) {
        return `https://github.com/${r.replace(/\.git$/, '')}`;
    }
    return r;
}

export function getSourceUrl(src?: {type?: string; repository?: string}): string {
    if(!src?.repository) {
        return '';
    }
    const t = (src.type || '').toLowerCase();
    if(t === 'github_releases' || t === 'github' || src.repository.includes('github.com')) {
        return getContextRepoUrl(src.repository);
    }
    return '';
}

export function getPrUrl(repo: string | undefined, prNumber: number | string): string {
    if(!repo || !prNumber) {
        return '';
    }
    let r = repo.trim();
    if(r.startsWith('git@github.com:')) {
        r = r.replace('git@github.com:', '').replace(/\.git$/, '');
    } else if(r.startsWith('https://github.com/')) {
        r = r.replace('https://github.com/', '').replace(/\.git$/, '');
    }
    if(r.includes('gitlab')) {
        return `https://gitlab.com/${r}/-/merge_requests/${prNumber}`;
    }
    return `https://github.com/${r}/pull/${prNumber}`;
}

export function extractPRsFromText(text?: string): number[] {
    if(!text) {
        return [];
    }
    const prs = new Set<number>();
    const patterns = [
        /(?:\/pull\/|\/merge_requests\/)(\d+)/gi,
        /\(#(\d+)\)/g,
        /(?:pull request|pr|gh)[-:\s]+#?(\d+)/gi
    ];
    patterns.forEach(re => {
        for(const m of text.matchAll(re)) {
            const num = parseInt(m[1], 10);
            if(!Number.isNaN(num) && num > 0 && num < 1000000) {
                prs.add(num);
            }
        }
    });
    return Array.from(prs).sort((a, b) => b - a);
}

export function portal(node: HTMLElement) {
    if(typeof document !== 'undefined') {
        document.body.appendChild(node);
    }
    return {
        destroy() {
            node.remove();
        }
    };
}

export function copyToClipboard(text: string): Promise<boolean> {
    if(!text || typeof navigator === 'undefined' || !navigator.clipboard) {
        return Promise.resolve(false);
    }
    return navigator.clipboard.writeText(text)
        .then(() => true)
        .catch(() => false);
}
