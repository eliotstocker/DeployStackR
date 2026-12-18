import type {
    ServiceResponse,
    VersionInfo,
    DeploymentEvent,
    ChangelogDiff,
    PromotionRequest,
    PromotionResult,
    AuthMeResponse,
    AuthProvidersResponse,
    ClusterStatus,
    PluginStatus,
    PluginActionRequest,
    PluginActionResult
} from '../types';

export type ApiClient = {
    API_BASE: string;
    fetchAuthMe: () => Promise<AuthMeResponse>;
    fetchAuthProviders: () => Promise<AuthProvidersResponse>;
    loginDev: (personaId: string) => Promise<AuthMeResponse>;
    logoutUser: () => Promise<void>;
    fetchServices: () => Promise<ServiceResponse[]>;
    fetchVersions: (service: string, refresh?: boolean) => Promise<VersionInfo[]>;
    fetchHistory: (service: string) => Promise<Record<string, DeploymentEvent[]>>;
    fetchDiff: (service: string, fromVersion?: string, toVersion?: string) => Promise<ChangelogDiff>;
    promote: (payload: PromotionRequest) => Promise<PromotionResult>;
    triggerSync: () => Promise<{status: string; message: string}>;
    fetchServiceStatus: (service: string, env?: string) => Promise<Record<string, ClusterStatus>>;
    fetchReleasePRs: (service: string) => Promise<Record<string, number[]>>;
    fetchPlugins: () => Promise<PluginStatus[]>;
    invokePluginAction: (pluginId: string, actionId: string, payload?: PluginActionRequest) => Promise<PluginActionResult>;
};

export const API_BASE: string =
    import.meta.env.VITE_API_BASE
    ?? (typeof window !== 'undefined' && window.location.port === '5173'
        ? 'http://localhost:8080/api'
        : '/api');

function readErrorDetail(res: Response): Promise<string> {
    return res.text()
        .catch(() => '')
        .then(raw => {
            const text = raw.trim();
            if(text.length > 0) {
                try {
                    const data = JSON.parse(text);
                    if(data && typeof data.error === 'string' && data.error.trim()) {
                        return data.error.trim();
                    }
                } catch(_) {
                    //fall back to raw text for non-json gateway errors
                    if(!text.startsWith('<')) {
                        return `HTTP ${res.status}: ${text.slice(0, 200)}`;
                    }
                }
            }
            return res.statusText ? `${res.status} ${res.statusText}` : `HTTP ${res.status}`;
        });
}

function request<T>(path: string, errorMsg: string, init?: RequestInit): Promise<T> {
    return fetch(`${API_BASE}${path}`, {credentials: 'include', ...init}).then(res => {
        if(!res.ok) {
            return readErrorDetail(res).then(detail => {
                throw new Error(`${errorMsg}: ${detail}`);
            });
        }
        return res.json() as Promise<T>;
    });
}

export function fetchAuthMe(): Promise<AuthMeResponse> {
    return request<AuthMeResponse>('/auth/me', 'Failed to check auth status');
}

export function fetchAuthProviders(): Promise<AuthProvidersResponse> {
    return request<AuthProvidersResponse>('/auth/providers', 'Failed to fetch auth providers');
}

export function loginDev(personaId: string): Promise<AuthMeResponse> {
    return request<AuthMeResponse>(
        `/auth/login/dev?persona=${encodeURIComponent(personaId)}&format=json`,
        'Dev login failed',
        {headers: {Accept: 'application/json'}}
    );
}

export function logoutUser(): Promise<void> {
    return fetch(`${API_BASE}/auth/logout`, {
        method: 'POST',
        credentials: 'include'
    }).then(res => {
        if(!res.ok) {
            throw new Error(`Logout failed: ${res.statusText}`);
        }
    });
}

export function fetchServices(): Promise<ServiceResponse[]> {
    return request<ServiceResponse[]>('/services', 'Failed to fetch services');
}

export function fetchVersions(service: string, refresh = false): Promise<VersionInfo[]> {
    const qs = refresh ? '?refresh=true' : '';
    return request<VersionInfo[]>(
        `/services/${encodeURIComponent(service)}/versions${qs}`,
        `Failed to fetch versions for ${service}`
    );
}

export function fetchHistory(service: string): Promise<Record<string, DeploymentEvent[]>> {
    return request<Record<string, DeploymentEvent[]>>(`/services/${encodeURIComponent(service)}/history`, `Failed to fetch history for ${service}`);
}

export function fetchDiff(service: string, fromVersion?: string, toVersion?: string): Promise<ChangelogDiff> {
    const params = new URLSearchParams();
    if(fromVersion) {
        params.set('from', fromVersion);
    }
    if(toVersion) {
        params.set('to', toVersion);
    }
    return request<ChangelogDiff>(
        `/services/${encodeURIComponent(service)}/diff?${params.toString()}`,
        'Failed to fetch diff'
    );
}

export function promote(payload: PromotionRequest): Promise<PromotionResult> {
    return request<PromotionResult>('/promote', 'Promotion failed', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify(payload)
    });
}

export function triggerSync(): Promise<{status: string; message: string}> {
    return request<{status: string; message: string}>('/webhook', 'Failed to trigger sync', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({event: 'manual_sync'})
    });
}

export function fetchServiceStatus(service: string, env?: string): Promise<Record<string, ClusterStatus>> {
    const suffix = env ? `?env=${encodeURIComponent(env)}` : '';
    return request<Record<string, ClusterStatus>>(
        `/services/${encodeURIComponent(service)}/status${suffix}`,
        `Failed to fetch status for ${service}`
    );
}

export function fetchReleasePRs(service: string): Promise<Record<string, number[]>> {
    return fetch(`${API_BASE}/services/${encodeURIComponent(service)}/prs`, {credentials: 'include'})
        .then(res => (res.ok ? res.json() : {}))
        .catch(() => ({}));
}

export function fetchPlugins(): Promise<PluginStatus[]> {
    return fetch(`${API_BASE}/plugins`, {credentials: 'include'})
        .then(res => (res.ok ? res.json() : []))
        .catch(() => []);
}

export function invokePluginAction(
    pluginId: string,
    actionId: string,
    payload: PluginActionRequest = {}
): Promise<PluginActionResult> {
    return request<PluginActionResult>(
        `/plugins/${encodeURIComponent(pluginId)}/actions/${encodeURIComponent(actionId)}`,
        `Plugin action ${pluginId}/${actionId} failed`,
        {
            method: 'POST',
            headers: {'Content-Type': 'application/json'},
            body: JSON.stringify(payload)
        }
    );
}

type AssertExtends<T extends U, U> = T;
type _LiveApiCheck = AssertExtends<{
    API_BASE: typeof API_BASE;
    fetchAuthMe: typeof fetchAuthMe;
    fetchAuthProviders: typeof fetchAuthProviders;
    loginDev: typeof loginDev;
    logoutUser: typeof logoutUser;
    fetchServices: typeof fetchServices;
    fetchVersions: typeof fetchVersions;
    fetchHistory: typeof fetchHistory;
    fetchDiff: typeof fetchDiff;
    promote: typeof promote;
    triggerSync: typeof triggerSync;
    fetchServiceStatus: typeof fetchServiceStatus;
    fetchReleasePRs: typeof fetchReleasePRs;
    fetchPlugins: typeof fetchPlugins;
    invokePluginAction: typeof invokePluginAction;
}, ApiClient>;
