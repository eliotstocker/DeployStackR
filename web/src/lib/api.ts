import type {
    ServiceResponse,
    VersionInfo,
    DeploymentEvent,
    ChangelogDiff,
    PromotionRequest,
    PromotionResult,
    AuthMeResponse,
    AuthProvidersResponse,
    ClusterStatus
} from '../types';
import {
    demoFetchAuthMe,
    demoFetchAuthProviders,
    demoLoginDev,
    demoLogoutUser,
    demoFetchServices,
    demoFetchVersions,
    demoFetchHistory,
    demoFetchDiff,
    demoPromote,
    demoTriggerSync,
    demoFetchServiceStatus,
    demoFetchReleasePRs
} from './demoBackend';

const IS_DEMO = import.meta.env.VITE_DEMO_MODE === 'true';

export const API_BASE =
    import.meta.env.VITE_API_BASE
    ?? (typeof window !== 'undefined' && window.location.port === '5173'
        ? 'http://localhost:8080/api'
        : '/api');

function request<T>(path: string, errorMsg: string, init?: RequestInit): Promise<T> {
    return fetch(`${API_BASE}${path}`, {credentials: 'include', ...init}).then(res => {
        if(!res.ok) {
            throw new Error(`${errorMsg}: ${res.statusText}`);
        }
        return res.json() as Promise<T>;
    });
}

export function fetchAuthMe(): Promise<AuthMeResponse> {
    if(IS_DEMO) {
        return demoFetchAuthMe();
    }
    return request<AuthMeResponse>('/auth/me', 'Failed to check auth status');
}

export function fetchAuthProviders(): Promise<AuthProvidersResponse> {
    if(IS_DEMO) {
        return demoFetchAuthProviders();
    }
    return request<AuthProvidersResponse>('/auth/providers', 'Failed to fetch auth providers');
}

export function loginDev(personaId: string): Promise<AuthMeResponse> {
    if(IS_DEMO) {
        return demoLoginDev(personaId);
    }
    return request<AuthMeResponse>(
        `/auth/login/dev?persona=${encodeURIComponent(personaId)}&format=json`,
        'Dev login failed',
        {headers: {Accept: 'application/json'}}
    );
}

export function logoutUser(): Promise<void> {
    if(IS_DEMO) {
        return demoLogoutUser();
    }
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
    if(IS_DEMO) {
        return demoFetchServices();
    }
    return request<ServiceResponse[]>('/services', 'Failed to fetch services');
}

export function fetchVersions(service: string): Promise<VersionInfo[]> {
    if(IS_DEMO) {
        return demoFetchVersions(service);
    }
    return request<VersionInfo[]>(`/services/${encodeURIComponent(service)}/versions`, `Failed to fetch versions for ${service}`);
}

export function fetchHistory(service: string): Promise<Record<string, DeploymentEvent[]>> {
    if(IS_DEMO) {
        return demoFetchHistory(service);
    }
    return request<Record<string, DeploymentEvent[]>>(`/services/${encodeURIComponent(service)}/history`, `Failed to fetch history for ${service}`);
}

export function fetchDiff(service: string, fromVersion?: string, toVersion?: string): Promise<ChangelogDiff> {
    if(IS_DEMO) {
        return demoFetchDiff(service, fromVersion, toVersion);
    }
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
    if(IS_DEMO) {
        return demoPromote(payload);
    }
    return fetch(`${API_BASE}/promote`, {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        credentials: 'include',
        body: JSON.stringify(payload)
    }).then(res => {
        return res.json().then(data => {
            if(!res.ok) {
                throw new Error(data.error || 'Promotion failed');
            }
            return data as PromotionResult;
        });
    });
}

export function triggerSync(): Promise<{status: string; message: string}> {
    if(IS_DEMO) {
        return demoTriggerSync();
    }
    return request<{status: string; message: string}>('/webhook', 'Failed to trigger sync', {
        method: 'POST',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({event: 'manual_sync'})
    });
}

export function fetchServiceStatus(service: string, env?: string): Promise<Record<string, ClusterStatus>> {
    if(IS_DEMO) {
        return demoFetchServiceStatus(service, env);
    }
    const suffix = env ? `?env=${encodeURIComponent(env)}` : '';
    return request<Record<string, ClusterStatus>>(
        `/services/${encodeURIComponent(service)}/status${suffix}`,
        `Failed to fetch status for ${service}`
    );
}

export function fetchReleasePRs(service: string): Promise<Record<string, number[]>> {
    if(IS_DEMO) {
        return demoFetchReleasePRs(service);
    }
    return fetch(`${API_BASE}/services/${encodeURIComponent(service)}/prs`, {credentials: 'include'})
        .then(res => (res.ok ? res.json() : {}))
        .catch(() => ({}));
}
