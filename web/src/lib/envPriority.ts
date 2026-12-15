import type {ClusterStatus, DeploymentEvent, EnvironmentView, PendingPR, ServiceResponse} from '../types';

export type EnvDeploymentInfo = {
    state: 'ready' | 'pending' | 'deploying' | 'failed';
    targetVersion: string | null;
    runningVersion: string | null;
    message?: string;
    cs?: ClusterStatus;
    pendingPR?: PendingPR;
};

export function getEnvRank(envName: string, priorityList?: string[]): number {
    const name = envName.toLowerCase().trim();

    if(priorityList && priorityList.length > 0) {
        const idx = priorityList.findIndex(p => p.toLowerCase().trim() === name);
        if(idx > -1) {
            return idx;
        }
    }

    const base = 100;
    if(name.includes('prod') || name.includes('live') || name === 'main' || name === 'release') {
        return base + 10;
    }
    if(name.includes('pre') || name.includes('canary') || name.includes('uat')) {
        return base + 20;
    }
    if(name.includes('stag') || name.includes('qa') || name.includes('test')) {
        return base + 30;
    }
    if(name.includes('dev') || name.includes('sandbox') || name.includes('local') || name.includes('preview')) {
        return base + 40;
    }

    return base + 50;
}

export function sortEnvironments<T>(
    envs: Record<string, T> | [string, T][],
    priorityList?: string[]
): [string, T][] {
    const entries: [string, T][] = Array.isArray(envs) ? [...envs] : Object.entries(envs || {});
    return entries.sort(([aName], [bName]) => {
        const rankA = getEnvRank(aName, priorityList);
        const rankB = getEnvRank(bName, priorityList);
        if(rankA !== rankB) {
            return rankA - rankB;
        }
        return aName.localeCompare(bName);
    });
}

export function getEnvBadgeClass(envName: string): string {
    const lower = envName.toLowerCase();
    if(lower.includes('pre')) {
        return 'badge-preprod';
    }
    if(lower.includes('prod')) {
        return 'badge-prod';
    }
    if(lower.includes('stag')) {
        return 'badge-staging';
    }
    if(lower.includes('dev')) {
        return 'badge-dev';
    }
    return 'badge-default';
}

export function formatShortVersion(v?: string, emptyLabel = 'n/a'): string {
    if(!v || v === 'unknown') {
        return emptyLabel;
    }
    let short = v;
    if(short.includes(':')) {
        const parts = short.split(':');
        short = parts[parts.length - 1];
    }
    //strip trailing tags/prerelease metadata from semver versions
    const semverMatch = short.match(/^(v?\d+\.\d+\.\d+)(?:[-_+].*)?$/);
    if(semverMatch) {
        return semverMatch[1];
    }
    return short;
}

export function cleanTag(v?: string): string {
    if(!v || v === 'unknown') {
        return '';
    }
    let tag = v.trim();
    if(tag.includes(':')) {
        tag = tag.split(':').pop() || tag;
    }
    if(tag.includes('@')) {
        tag = tag.split('@')[0];
    }
    return tag.replace(/^v/, '');
}

export function areVersionsEqual(v1?: string, v2?: string): boolean {
    if(!v1 || !v2) {
        return false;
    }
    if(v1 === v2) {
        return true;
    }
    const c1 = cleanTag(v1);
    const c2 = cleanTag(v2);
    if(c1 && c1 === c2) {
        return true;
    }
    if(v1.endsWith(':' + v2) || v2.endsWith(':' + v1)) {
        return true;
    }
    return false;
}

export function getTopEnvStatus(svc: ServiceResponse) {
    if(svc.top_env_status) {
        return svc.top_env_status;
    }
    const envs = sortEnvironments(svc.environments || {}, svc.environment_priority);
    if(envs.length < 1) {
        return null;
    }
    const [envName, envView] = envs[0];
    const active = envView.active_version || 'unknown';
    const latest = svc.latest_version || '';
    const isUp = latest ? areVersionsEqual(active, latest) : false;
    return {
        environment: envName,
        active_version: active,
        latest_version: latest,
        versions_behind: !latest || isUp ? 0 : 1,
        is_up_to_date: isUp,
        pending_pr: envView.pending_pr
    };
}

function findPreviousVersion(events: DeploymentEvent[], targetVersion?: string | null): string | null {
    for(const e of events) {
        if(e.version && !areVersionsEqual(e.version, targetVersion || undefined)) {
            return e.version;
        }
    }
    return null;
}

export function getEnvDeploymentInfo(
    envView: EnvironmentView,
    liveClusterStatus?: ClusterStatus,
    historyEvents?: DeploymentEvent[]
): EnvDeploymentInfo {
    const cs = liveClusterStatus || envView.cluster_status;
    const pendingPR = envView.pending_pr;
    const events = historyEvents || envView.recent_events || [];

    if(pendingPR) {
        return {
            state: 'pending',
            targetVersion: pendingPR.target_version,
            runningVersion: envView.active_version || null,
            message: `PR #${pendingPR.pr_number || 'open'} pending`,
            cs,
            pendingPR
        };
    }

    if(cs && (cs.status === 'progressing' || cs.status === 'pending' || cs.status === 'degraded' || cs.status === 'error')) {
        const targetVersion = envView.active_version;
        const runningVersion = cs.current_version
            || findPreviousVersion(events, targetVersion)
            || envView.active_version;

        if(cs.status === 'progressing') {
            return {
                state: 'deploying',
                targetVersion,
                runningVersion,
                message: cs.message || 'Rollout in progress',
                cs
            };
        }
        if(cs.status === 'pending') {
            return {
                state: 'pending',
                targetVersion,
                runningVersion,
                message: cs.message || 'Waiting for GitOps rollout to start',
                cs
            };
        }
        return {
            state: 'failed',
            targetVersion,
            runningVersion,
            message: cs.message || 'Deployment degraded or failed',
            cs
        };
    }

    return {
        state: 'ready',
        targetVersion: null,
        runningVersion: envView.active_version || null,
        cs
    };
}
