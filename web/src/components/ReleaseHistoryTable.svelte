<script lang="ts">
    import {fetchDiff} from '../lib/api';
    import type {
        ServiceResponse,
        VersionInfo,
        DeploymentEvent,
        ChangelogDiff,
        ClusterStatus,
        EnvironmentView,
    } from '../types';
    import DiffViewer from './DiffViewer.svelte';
    import PluginCell from './plugins/PluginCell.svelte';
    import PluginDrawer from './plugins/PluginDrawer.svelte';
    import PluginIcon from './plugins/PluginIcon.svelte';
    import {pluginStore, entityKeyFor} from '../lib/plugins.svelte';
    import {
        getEnvBadgeClass,
        formatShortVersion,
        areVersionsEqual,
        getEnvDeploymentInfo,
    } from '../lib/envPriority';
    import {
        formatRelative,
        formatDate,
        getServiceRepo,
        getContextRepoUrl,
        getPrUrl,
        extractPRsFromText,
    } from '../lib/format';

    type VersionSortMode = 'published' | 'version';

    type DeploymentDotInfo = {
        environment: string;
        isActive: boolean;
        isPending?: boolean;
        isDeploying?: boolean;
        isFailed?: boolean;
        statusMessage?: string;
        runningVersion?: string;
        authorName: string;
        authorEmail?: string;
        deployedAt?: string;
        activeDuration?: string;
        retiredAt?: string;
        prNumber?: number;
        commitSha?: string;
        prUrl?: string;
    };

    type Props = {
        service: ServiceResponse;
        sortedEnvs: [string, EnvironmentView][];
        versions: VersionInfo[];
        historyMap: Record<string, DeploymentEvent[]>;
        releasePRs: Record<string, number[]>;
        loadingArtifacts: boolean;
        versionsError?: string | null;
        liveClusterStatuses: Record<string, ClusterStatus>;
        hoveredEnv: string | null;
        canDeployAny: boolean;
        onPromote: (service: ServiceResponse, envName?: string, targetVersion?: string) => void;
        onRetryVersions?: () => void;
        onSelectChangelog: (versionInfo: VersionInfo) => void;
    };

    const PAGE_SIZE = 25;
    const HEADER_SKIP_PREFIXES = [
        'bug fix',
        'feature',
        'highlight',
        'mainten',
        'breaking change',
        'initial release',
        'improvements',
        'fixes',
    ];

    let {
        service,
        sortedEnvs,
        versions,
        historyMap,
        releasePRs,
        loadingArtifacts,
        versionsError = null,
        liveClusterStatuses,
        hoveredEnv,
        canDeployAny,
        onPromote,
        onRetryVersions,
        onSelectChangelog,
    }: Props = $props();

    function getSavedVersionSort(): VersionSortMode {
        if(typeof window === 'undefined') {
            return 'published';
        }
        try {
            return localStorage.getItem('deploystackr_version_sort') === 'version' ? 'version' : 'published';
        } catch(e) {
            return 'published';
        }
    }

    function getSavedShowNotes(): boolean {
        if(typeof window === 'undefined') {
            return false;
        }
        try {
            return localStorage.getItem('deploystackr_show_notes') === 'true';
        } catch(e) {
            return false;
        }
    }

    let versionSort = $state<VersionSortMode>(getSavedVersionSort());
    let showExpandedNotes = $state(getSavedShowNotes());
    let visibleCount = $state<number>(PAGE_SIZE);
    let tableWrapperEl = $state<HTMLDivElement | null>(null);
    let isLoadingMore = $state<boolean>(false);

    let expandedDiffVersion = $state<string | null>(null);
    let diffData = $state<ChangelogDiff | null>(null);
    let loadingDiff = $state(false);
    let selectedDiffEnv = $state<string>('production');

    let openKebabVersion = $state<string | null>(null);
    let openDeployRowVersion = $state<string | null>(null);
    let pluginVersionColumns = $derived(pluginStore.getSlots('releases.table.column'));
    let pluginRowMenuSlots = $derived(pluginStore.getSlots('releases.row.menu'));
    let pluginRowDrawerSlots = $derived(pluginStore.getSlots('releases.row.drawer'));
    let totalColCount = $derived(6 + pluginVersionColumns.length);

    let sortedVersions = $derived.by(() => {
        if(versionSort === 'version') {
            return versions;
        }
        return [...versions].sort((a, b) => {
            const ta = a.released_at ? Date.parse(a.released_at) : NaN;
            const tb = b.released_at ? Date.parse(b.released_at) : NaN;
            const hasA = !Number.isNaN(ta);
            const hasB = !Number.isNaN(tb);
            if(hasA && hasB) {
                return tb - ta;
            }
            if(hasA) {
                return -1;
            }
            if(hasB) {
                return 1;
            }
            return 0;
        });
    });

    let visibleVersions = $derived(sortedVersions.slice(0, visibleCount));
    let hasMore = $derived(visibleCount < sortedVersions.length);

    let diffEnvironments = $derived(
        sortedEnvs.map(([name, env]) => ({
            name,
            activeVersion: formatShortVersion(env.active_version),
        }))
    );

    let prevSvcName = $state('');
    $effect(() => {
        if(service.service && service.service !== prevSvcName) {
            prevSvcName = service.service;
            closeDiff();
            pluginStore.closeInlineDrawer();
            visibleCount = PAGE_SIZE;
            openKebabVersion = null;
            openDeployRowVersion = null;
            if(tableWrapperEl) {
                tableWrapperEl.scrollTop = 0;
            }
        }
    });

    function setVersionSort(mode: VersionSortMode) {
        if(versionSort === mode) {
            return;
        }
        versionSort = mode;
        visibleCount = PAGE_SIZE;
        if(tableWrapperEl) {
            tableWrapperEl.scrollTop = 0;
        }
        if(typeof window !== 'undefined') {
            try {
                localStorage.setItem('deploystackr_version_sort', mode);
            } catch(e) {
                //fail silently on storage write restrictions
            }
        }
    }

    function toggleExpandedNotes() {
        showExpandedNotes = !showExpandedNotes;
        if(typeof window !== 'undefined') {
            try {
                localStorage.setItem('deploystackr_show_notes', String(showExpandedNotes));
            } catch(e) {
                //fail silently on storage write restrictions
            }
        }
    }

    function loadMore() {
        if(!hasMore || isLoadingMore) {
            return;
        }
        isLoadingMore = true;
        visibleCount = Math.min(visibleCount + PAGE_SIZE, sortedVersions.length);
        setTimeout(() => {
            isLoadingMore = false;
        }, 150);
    }

    function handleTableScroll(e: Event) {
        const el = e.currentTarget as HTMLElement;
        if(!el || !hasMore) {
            return;
        }
        if(el.scrollTop + el.clientHeight >= el.scrollHeight - 120) {
            loadMore();
        }
    }

    function sentinelAction(node: HTMLElement) {
        const observer = new IntersectionObserver(entries => {
            if(entries[0]?.isIntersecting) {
                loadMore();
            }
        }, {root: tableWrapperEl, rootMargin: '100px'});

        observer.observe(node);
        return {
            destroy() {
                observer.disconnect();
            }
        };
    }

    function handleDiffEnvChange(envName: string) {
        selectedDiffEnv = envName;
        if(!expandedDiffVersion) {
            return;
        }
        diffData = null;
        loadingDiff = true;
        const rawActive = service.environments?.[envName]?.active_version || '';
        const activeVer = formatShortVersion(rawActive);
        const targetVer = formatShortVersion(expandedDiffVersion);
        fetchDiff(service.service, activeVer, targetVer)
            .then(res => {
                diffData = res;
            })
            .catch(err => {
                console.warn('Failed to load diff for env ' + envName, err);
                diffData = null;
            })
            .finally(() => {
                loadingDiff = false;
            });
    }

    function closeDiff() {
        expandedDiffVersion = null;
        diffData = null;
    }

    function toggleDiff(targetVersion: string) {
        if(expandedDiffVersion === targetVersion) {
            closeDiff();
            return;
        }
        diffData = null;
        expandedDiffVersion = targetVersion;
        if(!selectedDiffEnv || !service.environments?.[selectedDiffEnv]) {
            selectedDiffEnv = sortedEnvs[0]?.[0] || 'production';
        }
        loadingDiff = true;
        const rawActive = service.environments?.[selectedDiffEnv]?.active_version || '';
        const activeVer = formatShortVersion(rawActive);
        const targetVer = formatShortVersion(targetVersion);
        fetchDiff(service.service, activeVer, targetVer)
            .then(res => {
                diffData = res;
            })
            .catch(e => {
                console.warn('Failed to load diff', e);
                diffData = null;
            })
            .finally(() => {
                loadingDiff = false;
            });
    }

    function isHeadingLine(clean: string): boolean {
        const lower = clean.toLowerCase();
        return HEADER_SKIP_PREFIXES.some(prefix => lower.startsWith(prefix));
    }

    function getChangelogSnippet(changelog?: string): string {
        if(!changelog) {
            return '';
        }
        const lines = changelog.split('\n');
        for(const rawLine of lines) {
            const clean = rawLine.trim().replace(/^[#\s\-*]+/, '').trim();
            if(!clean || isHeadingLine(clean)) {
                continue;
            }
            if(clean.length > 5) {
                return clean;
            }
        }
        const first = lines.find(l => l.trim().length > 0)?.trim() || '';
        return first.replace(/^[#\s\-*]+/, '').trim();
    }

    function getChangelogExpandedLines(changelog?: string, maxLines = 3): string[] {
        if(!changelog) {
            return [];
        }
        const rawLines = changelog.split('\n');
        const lines: string[] = [];
        for(const raw of rawLines) {
            const clean = raw.trim().replace(/^[#\s\-*]+/, '').trim();
            if(!clean || isHeadingLine(clean)) {
                continue;
            }
            if(clean.length > 3) {
                lines.push(clean);
                if(lines.length >= maxLines) {
                    break;
                }
            }
        }
        if(lines.length < 1) {
            for(const raw of rawLines) {
                const clean = raw.replace(/^[#\s\-*]+/, '').trim();
                if(clean.length > 0) {
                    lines.push(clean);
                    if(lines.length >= maxLines) {
                        break;
                    }
                }
            }
        }
        return lines;
    }

    function getEventsForVersion(vName: string): DeploymentEvent[] {
        const list: DeploymentEvent[] = [];
        Object.values(historyMap).forEach(events => {
            events.forEach(ev => {
                if(areVersionsEqual(ev.version, vName)) {
                    list.push(ev);
                }
            });
        });
        return list;
    }

    function getDeploymentDots(version: string): DeploymentDotInfo[] {
        const dots: DeploymentDotInfo[] = [];
        const evts = getEventsForVersion(version);
        const accountedEnvs = new Set<string>();

        //process active or in-flight environment targets
        for(const [envName, envView] of Object.entries(service.environments || {})) {
            const cs = liveClusterStatuses[envName] || envView.cluster_status;
            const envHist = historyMap[envName] || envView.recent_events || [];
            const info = getEnvDeploymentInfo(envView, cs, envHist);
            const isTarget = info.targetVersion && areVersionsEqual(info.targetVersion, version);
            const isRunning = info.runningVersion && areVersionsEqual(info.runningVersion, version);

            if(isTarget && info.state !== 'ready') {
                const isSameAsRunning = areVersionsEqual(info.targetVersion || undefined, info.runningVersion || undefined);
                const shared = {
                    environment: envName,
                    isActive: false,
                    runningVersion: isSameAsRunning ? undefined : (info.runningVersion || undefined),
                    commitSha: envView.commit_sha,
                };
                if(info.state === 'failed') {
                    dots.push({
                        ...shared,
                        isFailed: true,
                        statusMessage: info.message || 'Deployment degraded or failed',
                        authorName: envView.deployed_by || 'DeployStackr',
                        deployedAt: envView.last_deployed,
                        prNumber: envView.pr_number,
                    });
                } else if(info.state === 'deploying') {
                    dots.push({
                        ...shared,
                        isDeploying: true,
                        statusMessage: info.message || 'Rollout in progress',
                        authorName: envView.deployed_by || 'DeployStackr',
                        deployedAt: envView.last_deployed,
                        prNumber: envView.pr_number,
                    });
                } else if(info.state === 'pending') {
                    dots.push({
                        ...shared,
                        isPending: true,
                        statusMessage: info.message || 'Waiting for GitOps rollout to start',
                        authorName: info.pendingPR?.user || envView.deployed_by || 'DeployStackr',
                        deployedAt: info.pendingPR?.created_at || envView.last_deployed,
                        prNumber: info.pendingPR?.pr_number || envView.pr_number,
                        prUrl: info.pendingPR?.pr_url,
                    });
                }
                accountedEnvs.add(envName);
            }

            if(isRunning && !accountedEnvs.has(envName)) {
                const activeEvt = evts.find(
                    e => e.environment === envName && (e.is_active || areVersionsEqual(e.version, version))
                );
                dots.push({
                    environment: envName,
                    isActive: true,
                    runningVersion: info.targetVersion ? (info.runningVersion || undefined) : undefined,
                    statusMessage: info.targetVersion ? `Target ${formatShortVersion(info.targetVersion)} ${info.state}` : undefined,
                    authorName: activeEvt?.author_name || envView.deployed_by || 'System',
                    authorEmail: activeEvt?.author_email,
                    deployedAt: activeEvt?.deployed_at || envView.last_deployed,
                    activeDuration: activeEvt?.active_duration,
                    prNumber: activeEvt?.pr_number || envView.pr_number,
                    commitSha: activeEvt?.commit_sha || envView.commit_sha,
                });
                accountedEnvs.add(envName);
            }
        }

        //catch active history events not listed in service.environments
        for(const e of evts) {
            if(e.is_active && !accountedEnvs.has(e.environment)) {
                dots.push({
                    environment: e.environment,
                    isActive: true,
                    authorName: e.author_name || 'System',
                    authorEmail: e.author_email,
                    deployedAt: e.deployed_at,
                    activeDuration: e.active_duration,
                    prNumber: e.pr_number,
                    commitSha: e.commit_sha,
                });
                accountedEnvs.add(e.environment);
            }
        }

        //collect retired deployments for this version
        const previousEnvs = new Set<string>();
        for(const e of evts) {
            if(!accountedEnvs.has(e.environment) && !previousEnvs.has(e.environment)) {
                dots.push({
                    environment: e.environment,
                    isActive: false,
                    isPending: false,
                    isDeploying: false,
                    isFailed: false,
                    authorName: e.author_name || 'System',
                    authorEmail: e.author_email,
                    deployedAt: e.deployed_at,
                    activeDuration: e.active_duration,
                    retiredAt: e.retired_at,
                    prNumber: e.pr_number,
                    commitSha: e.commit_sha,
                });
                previousEnvs.add(e.environment);
            }
        }

        return dots;
    }

    function isEnvActiveOnVersion(envName: string | null, version: string): boolean {
        if(!envName) {
            return false;
        }
        const env = service.environments?.[envName];
        if(!env) {
            return false;
        }
        const cs = liveClusterStatuses[envName] || env.cluster_status;
        const info = getEnvDeploymentInfo(env, cs, historyMap[envName] || env.recent_events);
        if(info.runningVersion && areVersionsEqual(info.runningVersion, version)) {
            return true;
        }
        if(areVersionsEqual(env.active_version, version)) {
            return true;
        }
        return getEventsForVersion(version).some(e => e.environment === envName && e.is_active);
    }

    function formatDotTimestamp(isoStr?: string): string {
        if(!isoStr) {
            return '';
        }
        const datePart = formatDate(isoStr);
        return datePart ? `${formatRelative(isoStr)} • ${datePart}` : formatRelative(isoStr);
    }

    function handleWindowClick(e: MouseEvent) {
        const target = e.target as HTMLElement | null;
        if(openKebabVersion && !target?.closest('.kebab-wrapper')) {
            openKebabVersion = null;
        }
        if(openDeployRowVersion && !target?.closest('.row-deploy-wrapper')) {
            openDeployRowVersion = null;
        }
    }

    function openChangelog(art: VersionInfo, e: MouseEvent) {
        e.stopPropagation();
        openKebabVersion = null;
        onSelectChangelog(art);
    }

    function toggleRowDeploy(version: string, e: MouseEvent) {
        e.stopPropagation();
        openKebabVersion = null;
        openDeployRowVersion = openDeployRowVersion === version ? null : version;
    }

    function triggerRowDeploy(envName: string, version: string, allowed: boolean, isCurrentEnv: boolean, e: MouseEvent) {
        e.stopPropagation();
        if(!allowed || isCurrentEnv) {
            return;
        }
        openDeployRowVersion = null;
        onPromote(service, envName, version);
    }

    function toggleRowKebab(version: string, e: MouseEvent) {
        e.stopPropagation();
        openDeployRowVersion = null;
        openKebabVersion = openKebabVersion === version ? null : version;
    }

    function triggerRowDiff(version: string, e: MouseEvent) {
        e.stopPropagation();
        openKebabVersion = null;
        toggleDiff(version);
    }
</script>

<svelte:window onclick={handleWindowClick}/>

<section class="floating-pane artifacts-pane">
    <div class="artifacts-pane-header">
        <div class="pane-header-row">
            <div class="title-with-count">
                <h2 class="pane-title">Artifacts & Release History</h2>
                <span class="count-pill">{versions.length} versions</span>
            </div>
            <div class="pane-header-controls">
                <div class="sort-toggle-group" role="group" aria-label="Order versions by">
                    <button
                        type="button"
                        class="sort-toggle-btn"
                        class:is-active={versionSort === 'published'}
                        onclick={setVersionSort.bind(null, 'published')}
                        aria-pressed={versionSort === 'published'}
                        title="Order by date published (newest first)"
                    >
                        <svg
                            class="sort-toggle-icon"
                            width="12"
                            height="12"
                            viewBox="0 0 24 24"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="2"
                            stroke-linecap="round"
                            stroke-linejoin="round"
                            aria-hidden="true"
                        >
                            <circle cx="12" cy="12" r="10"></circle>
                            <polyline points="12 6 12 12 16 14"></polyline>
                        </svg>
                        <span>Published</span>
                    </button>
                    <button
                        type="button"
                        class="sort-toggle-btn"
                        class:is-active={versionSort === 'version'}
                        onclick={setVersionSort.bind(null, 'version')}
                        aria-pressed={versionSort === 'version'}
                        title="Order by version number (highest first)"
                    >
                        <svg
                            class="sort-toggle-icon"
                            width="12"
                            height="12"
                            viewBox="0 0 24 24"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="2"
                            stroke-linecap="round"
                            stroke-linejoin="round"
                            aria-hidden="true"
                        >
                            <path d="M20.59 13.41l-7.17 7.17a2 2 0 0 1-2.83 0L2 12V2h10l8.59 8.59a2 2 0 0 1 0 2.82z"></path>
                            <line x1="7" y1="7" x2="7.01" y2="7"></line>
                        </svg>
                        <span>Version</span>
                    </button>
                </div>
                <button
                    type="button"
                    class="notes-toggle-pill"
                    class:is-active={showExpandedNotes}
                    onclick={toggleExpandedNotes}
                    title={showExpandedNotes ? 'Collapse release notes' : 'Show more release notes per version'}
                    aria-pressed={showExpandedNotes}
                >
                    <svg
                        class="notes-toggle-icon"
                        width="13"
                        height="13"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        stroke-width="2"
                        stroke-linecap="round"
                        stroke-linejoin="round"
                        aria-hidden="true"
                    >
                        <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"></path>
                        <polyline points="14 2 14 8 20 8"></polyline>
                        <line x1="16" y1="13" x2="8" y2="13"></line>
                        <line x1="16" y1="17" x2="8" y2="17"></line>
                        <polyline points="10 9 9 9 8 9"></polyline>
                    </svg>
                    <span class="notes-toggle-label">
                        <span class="label-full">Release notes</span>
                        <span class="label-short">Notes</span>
                    </span>
                    <span class="notes-toggle-track" aria-hidden="true">
                        <span class="notes-toggle-thumb"></span>
                    </span>
                </button>
            </div>
        </div>
        <p class="pane-subtitle">
            Upstream release candidates and complete deployment lifetimes
        </p>
    </div>

    {#if loadingArtifacts}
        <div class="loading-box">
            <div class="spinner"></div>
            <span>Loading artifacts & history timeline...</span>
        </div>
    {:else if versionsError && versions.length < 1}
        <div class="versions-error-box" role="alert">
            <div class="versions-error-icon" aria-hidden="true">
                <svg width="24" height="24" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
                    <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"></path>
                    <line x1="12" y1="9" x2="12" y2="13"></line>
                    <line x1="12" y1="17" x2="12.01" y2="17"></line>
                </svg>
            </div>
            <div class="versions-error-content">
                <div class="versions-error-title">Unable to load upstream versions</div>
                <p class="versions-error-detail">{versionsError}</p>
            </div>
            {#if onRetryVersions}
                <button type="button" class="retry-versions-btn" onclick={onRetryVersions}>
                    Retry
                </button>
            {/if}
        </div>
    {:else if versions.length < 1}
        <div class="empty-box">No artifacts found for this service.</div>
    {:else}
        {#if versionsError}
            <div class="versions-stale-banner" role="alert">
                <div class="versions-stale-msg">
                    <svg class="versions-stale-icon" width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
                        <path d="m21.73 18-8-14a2 2 0 0 0-3.48 0l-8 14A2 2 0 0 0 4 21h16a2 2 0 0 0 1.73-3Z"></path>
                        <line x1="12" y1="9" x2="12" y2="13"></line>
                        <line x1="12" y1="17" x2="12.01" y2="17"></line>
                    </svg>
                    <span>Showing cached versions (refresh failed: {versionsError})</span>
                </div>
                {#if onRetryVersions}
                    <button type="button" class="retry-versions-btn retry-versions-btn--inline" onclick={onRetryVersions}>
                        Retry
                    </button>
                {/if}
            </div>
        {/if}
        <div
            class="table-responsive-wrapper"
            bind:this={tableWrapperEl}
            onscroll={handleTableScroll}
        >
            <table
                class="artifacts-data-table"
                class:has-expanded-notes={showExpandedNotes}
                class:has-env-hovered={hoveredEnv !== null}
            >
                <thead>
                    <tr>
                        <th class="th-version">Version</th>
                        <th class="th-status"><span class="th-status-title">Deployment Status</span></th>
                        <th class="th-commit"><span class="th-commit-full">Deploy Commit</span><span class="th-commit-short">Commit</span></th>
                        <th class="th-prs">Included PRs</th>
                        <th class="th-time">Published</th>
                        {#each pluginVersionColumns as {plugin, slot}}
                            <th
                                class="th-plugin align-{slot.align || 'left'}"
                                style={slot.width ? `width: ${slot.width}` : undefined}
                                title={`Provided by ${plugin.name}`}
                            >
                                {slot.header || slot.label || plugin.name}
                            </th>
                        {/each}
                        <th class="th-actions">Actions</th>
                    </tr>
                </thead>
                <tbody>
                    {#each visibleVersions as art, artIndex}
                        {@const evts = getEventsForVersion(art.version)}
                        {@const activeEvt = evts.find(e => e.is_active) || (evts.length > 0 ? evts[0] : null)}
                        {@const dots = getDeploymentDots(art.version)}
                        {@const hasActive = dots.some(d => d.isActive)}
                        {@const isExpanded = expandedDiffVersion === art.version}
                        {@const isHighlighted = hoveredEnv ? isEnvActiveOnVersion(hoveredEnv, art.version) : false}
                        {@const vPRs = releasePRs[art.version] || extractPRsFromText(art.changelog)}
                        {@const mergedVerPlugins = pluginStore.mergePlugins('version', entityKeyFor('version', service.service, '', art.version), art.plugins)}
                        {@const inlineDrawer = pluginStore.inlineVersionDrawer?.ctx.service === service.service && pluginStore.inlineVersionDrawer?.ctx.version === art.version ? pluginStore.inlineVersionDrawer : null}

                        <tr
                            class="table-row"
                            class:has-active={hasActive}
                            class:env-highlighted={isHighlighted}
                            class:row-expanded-notes={showExpandedNotes}
                            data-highlight-env={isHighlighted ? getEnvBadgeClass(hoveredEnv || '') : undefined}
                        >
                            <td class="td-version">
                                <div class="version-cell" class:has-expanded={showExpandedNotes}>
                                    <div class="version-name-row">
                                        <span class="version-name">{art.version}</span>
                                        {#if isHighlighted && hoveredEnv}
                                            <span class="deployed-highlight-badge {getEnvBadgeClass(hoveredEnv)}">
                                                Active in {hoveredEnv}
                                            </span>
                                        {/if}
                                        {#if art.prerelease}
                                            <span class="prerelease-tag">Pre-release</span>
                                        {/if}
                                    </div>

                                    {#if !showExpandedNotes}
                                        {#if art.changelog}
                                            <button
                                                type="button"
                                                class="changelog-preview-btn"
                                                onclick={openChangelog.bind(null, art)}
                                                title="View release notes"
                                            >
                                                <span class="changelog-preview-text">{getChangelogSnippet(art.changelog)}</span>
                                                <span class="changelog-more-tag">more</span>
                                            </button>
                                        {/if}
                                    {:else}
                                        <div class="version-notes-block">
                                            {#if art.changelog}
                                                {@const previewLines = getChangelogExpandedLines(art.changelog, 3)}
                                                <div class="version-notes-content">
                                                    {#each previewLines as line}
                                                        <div class="version-notes-item">
                                                            <span class="notes-bullet">•</span>
                                                            <span class="notes-text">{line}</span>
                                                        </div>
                                                    {/each}
                                                </div>
                                                <button
                                                    type="button"
                                                    class="version-notes-more-btn"
                                                    onclick={openChangelog.bind(null, art)}
                                                    title="View full release notes"
                                                >
                                                    more
                                                </button>
                                            {:else}
                                                <span class="version-notes-empty">No release notes</span>
                                            {/if}
                                        </div>
                                    {/if}
                                </div>
                            </td>

                            <td class="td-status">
                                {#if dots.length < 1}
                                    <span class="muted-dash">—</span>
                                {:else}
                                    <div class="status-dots-group">
                                        {#each dots as dot}
                                            {@const badgeClass = getEnvBadgeClass(dot.environment)}
                                            <span
                                                class="status-dot-target"
                                                class:is-active-target={hoveredEnv === dot.environment && (dot.isActive || dot.isDeploying || dot.isPending || dot.isFailed)}
                                                class:is-failed-target={dot.isFailed}
                                                aria-label="{dot.environment} ({dot.isActive ? 'Active' : dot.isDeploying ? 'Deploying' : dot.isPending ? 'Pending' : dot.isFailed ? 'Failed' : 'Previous'})"
                                            >
                                                <span
                                                    class="status-dot-circle {badgeClass}"
                                                    class:is-previous={!dot.isActive && !dot.isPending && !dot.isDeploying && !dot.isFailed}
                                                    class:is-active={dot.isActive}
                                                    class:is-pending={dot.isPending}
                                                    class:is-deploying={dot.isDeploying}
                                                    class:is-failed={dot.isFailed}
                                                >
                                                    {#if dot.isFailed}
                                                        <span class="failed-inner-mark">!</span>
                                                    {/if}
                                                </span>

                                                <div
                                                    class="dot-tooltip"
                                                    class:tooltip-up={artIndex >= Math.max(0, visibleVersions.length - 3)}
                                                    role="tooltip"
                                                >
                                                    <div class="tooltip-header">
                                                        <span
                                                            class="tooltip-header-dot {badgeClass}"
                                                            class:is-previous={!dot.isActive && !dot.isPending && !dot.isDeploying && !dot.isFailed}
                                                            class:is-pending={dot.isPending}
                                                            class:is-deploying={dot.isDeploying}
                                                            class:is-failed={dot.isFailed}
                                                        >
                                                            {#if dot.isFailed}
                                                                <span class="failed-inner-mark mini">!</span>
                                                            {/if}
                                                        </span>
                                                        <span class="tooltip-env-title">{dot.environment}</span>
                                                        <span
                                                            class="tooltip-status-tag"
                                                            class:tag-active={dot.isActive}
                                                            class:tag-deploying={dot.isDeploying}
                                                            class:tag-pending={dot.isPending}
                                                            class:tag-failed={dot.isFailed}
                                                            class:tag-previous={!dot.isActive && !dot.isPending && !dot.isDeploying && !dot.isFailed}
                                                        >
                                                            {dot.isActive ? 'Active' : dot.isDeploying ? 'Deploying' : dot.isPending ? 'Pending' : dot.isFailed ? 'Failed' : 'Previous'}
                                                        </span>
                                                    </div>

                                                    <div class="tooltip-details">
                                                        {#if dot.isFailed}
                                                            <div class="tooltip-detail-row">
                                                                <span class="tooltip-label">Status:</span>
                                                                <span class="tooltip-value failed-status-val">{dot.statusMessage || 'Deployment failed'}</span>
                                                            </div>
                                                            {#if dot.runningVersion}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Serving:</span>
                                                                    <span class="tooltip-value serving-status-val">{formatShortVersion(dot.runningVersion)} (still running)</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.authorName}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Triggered by:</span>
                                                                    <span class="tooltip-value author-name">{dot.authorName}</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.deployedAt}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Triggered:</span>
                                                                    <span class="tooltip-value">{formatDotTimestamp(dot.deployedAt)}</span>
                                                                </div>
                                                            {/if}
                                                        {:else if dot.isDeploying}
                                                            <div class="tooltip-detail-row">
                                                                <span class="tooltip-label">Status:</span>
                                                                <span class="tooltip-value deploying-status-val">{dot.statusMessage || 'Rollout in progress...'}</span>
                                                            </div>
                                                            {#if dot.runningVersion}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Serving:</span>
                                                                    <span class="tooltip-value serving-status-val">{formatShortVersion(dot.runningVersion)} (active until ready)</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.authorName}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Triggered by:</span>
                                                                    <span class="tooltip-value author-name">{dot.authorName}</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.deployedAt}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Started:</span>
                                                                    <span class="tooltip-value">{formatDotTimestamp(dot.deployedAt)}</span>
                                                                </div>
                                                            {/if}
                                                        {:else if dot.isPending}
                                                            <div class="tooltip-detail-row">
                                                                <span class="tooltip-label">Status:</span>
                                                                <span class="tooltip-value pending-status-val">
                                                                    {#if dot.prNumber}
                                                                        Deploy PR #{dot.prNumber} open
                                                                    {:else}
                                                                        {dot.statusMessage || 'Waiting for GitOps rollout to start'}
                                                                    {/if}
                                                                </span>
                                                            </div>
                                                            {#if dot.runningVersion}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Serving:</span>
                                                                    <span class="tooltip-value serving-status-val">{formatShortVersion(dot.runningVersion)} (currently active)</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.authorName}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Requested by:</span>
                                                                    <span class="tooltip-value author-name">{dot.authorName}</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.deployedAt}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Created:</span>
                                                                    <span class="tooltip-value">{formatDotTimestamp(dot.deployedAt)}</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.prUrl}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">PR Link:</span>
                                                                    <a
                                                                        href={dot.prUrl}
                                                                        target="_blank"
                                                                        rel="noopener noreferrer"
                                                                        class="tooltip-pr-link"
                                                                    >
                                                                        View PR &nearr;
                                                                    </a>
                                                                </div>
                                                            {/if}
                                                        {:else}
                                                            {#if dot.authorName}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Deployed by:</span>
                                                                    <span class="tooltip-value author-name">{dot.authorName}</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.deployedAt}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Deployed:</span>
                                                                    <span class="tooltip-value">{formatDotTimestamp(dot.deployedAt)}</span>
                                                                </div>
                                                            {/if}
                                                            {#if !dot.isActive && dot.retiredAt}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">Retired:</span>
                                                                    <span class="tooltip-value">{formatDotTimestamp(dot.retiredAt)}</span>
                                                                </div>
                                                            {/if}
                                                            {#if dot.activeDuration}
                                                                <div class="tooltip-detail-row">
                                                                    <span class="tooltip-label">{dot.isActive ? 'Duration:' : 'Active for:'}</span>
                                                                    <span class="tooltip-value">{dot.activeDuration}</span>
                                                                </div>
                                                            {/if}
                                                        {/if}
                                                    </div>
                                                </div>
                                            </span>
                                        {/each}
                                    </div>
                                {/if}
                            </td>

                            <td class="td-commit">
                                {#if activeEvt?.commit_sha}
                                    <div class="commit-cell">
                                        {#if activeEvt.pr_number}
                                            {@const gitopsUrl = getPrUrl(service.gitops_repo, activeEvt.pr_number)}
                                            {#if gitopsUrl}
                                                <a
                                                    href={gitopsUrl}
                                                    target="_blank"
                                                    rel="noopener noreferrer"
                                                    class="pr-pill gitops-pr"
                                                    title="Open deploy PR #{activeEvt.pr_number} on GitHub"
                                                    onclick={e => e.stopPropagation()}
                                                >
                                                    #{activeEvt.pr_number}
                                                </a>
                                            {:else}
                                                <span class="pr-pill gitops-pr">#{activeEvt.pr_number}</span>
                                            {/if}
                                        {/if}
                                        <span class="commit-sha" title="GitOps commit {activeEvt.commit_sha}">
                                            {activeEvt.commit_sha.slice(0, 7)}
                                        </span>
                                    </div>
                                {:else}
                                    <span class="muted-dash">—</span>
                                {/if}
                            </td>

                            <td class="td-prs">
                                {#if vPRs.length > 0}
                                    <div class="included-prs-cell">
                                        {#each vPRs.slice(0, 3) as pr}
                                            {@const prLink = getPrUrl(getServiceRepo(service), pr)}
                                            {#if prLink}
                                                <a
                                                    href={prLink}
                                                    target="_blank"
                                                    rel="noopener noreferrer"
                                                    class="pr-pill release-pr"
                                                    title="Open PR #{pr} on GitHub"
                                                    onclick={e => e.stopPropagation()}
                                                >
                                                    #{pr}
                                                </a>
                                            {:else}
                                                <span class="pr-pill release-pr">#{pr}</span>
                                            {/if}
                                        {/each}
                                        {#if vPRs.length > 3}
                                            <button
                                                type="button"
                                                class="pr-more-btn"
                                                title="View all {vPRs.length} PRs in release notes"
                                                onclick={openChangelog.bind(null, art)}
                                            >
                                                +{vPRs.length - 3} more
                                            </button>
                                        {/if}
                                    </div>
                                {:else}
                                    <span class="muted-dash">—</span>
                                {/if}
                            </td>

                            <td class="td-time">
                                {#if activeEvt?.deployed_at}
                                    <span class="time-text">{formatRelative(activeEvt.deployed_at)}</span>
                                {:else if art.released_at}
                                    <span class="time-text">{formatRelative(art.released_at)}</span>
                                {:else}
                                    <span class="muted-dash">—</span>
                                {/if}
                            </td>

                            {#each pluginVersionColumns as {plugin, slot}}
                                <td class="td-plugin align-{slot.align || 'left'}">
                                    <PluginCell
                                        {plugin}
                                        {slot}
                                        plugins={mergedVerPlugins}
                                        contextVars={{service: service.service, version: art.version}}
                                        ctx={{
                                            entityKind: 'version',
                                            entityKey: entityKeyFor('version', service.service, '', art.version),
                                            service: service.service,
                                            version: art.version,
                                            basePlugins: art.plugins,
                                            inlineDrawerTarget: true
                                        }}
                                    />
                                </td>
                            {/each}

                            <td class="td-actions">
                                <div class="actions-group">
                                    <div class="row-deploy-wrapper">
                                        <button
                                            class="deploy-pill-btn"
                                            class:active={openDeployRowVersion === art.version}
                                            class:disabled={!canDeployAny}
                                            disabled={!canDeployAny}
                                            title={!canDeployAny ? 'Insufficient permissions to deploy this service' : 'Deploy to environment'}
                                            onclick={toggleRowDeploy.bind(null, art.version)}
                                            type="button"
                                            aria-label="Deploy {art.version}"
                                            aria-expanded={openDeployRowVersion === art.version}
                                        >
                                            <svg
                                                class="deploy-btn-icon"
                                                width="13"
                                                height="13"
                                                viewBox="0 0 24 24"
                                                fill="none"
                                                stroke="currentColor"
                                                stroke-width="2.2"
                                                stroke-linecap="round"
                                                stroke-linejoin="round"
                                            >
                                                <path d="M4.5 16.5c-1.5 1.26-2 5-2 5s3.74-.5 5-2c.71-.84.7-2.13-.09-2.91a2.18 2.18 0 0 0-2.91-.09z"/>
                                                <path d="m12 15-3-3a22 22 0 0 1 2-3.95A12.88 12.88 0 0 1 22 2c0 2.72-.78 7.5-6 11a22.35 22.35 0 0 1-4 2z"/>
                                                <path d="M9 12H4s.55-3.03 2-4c1.62-1.08 5 0 5 0"/>
                                                <path d="M12 15v5s3.03-.55 4-2c1.08-1.62 0-5 0-5"/>
                                            </svg>
                                            <span class="deploy-btn-text">Deploy</span>
                                            <svg
                                                class="deploy-chevron"
                                                class:open={openDeployRowVersion === art.version}
                                                width="10"
                                                height="10"
                                                viewBox="0 0 24 24"
                                                fill="none"
                                                stroke="currentColor"
                                                stroke-width="2.5"
                                            >
                                                <polyline points="6 9 12 15 18 9"></polyline>
                                            </svg>
                                        </button>

                                        {#if openDeployRowVersion === art.version}
                                            <div
                                                class="row-deploy-dropdown"
                                                class:drop-up={artIndex >= Math.max(0, visibleVersions.length - 2)}
                                            >
                                                <div class="row-deploy-header">Deploy to:</div>
                                                {#each sortedEnvs as [envName]}
                                                    {@const perm = service.user_permissions?.[envName]}
                                                    {@const allowed = perm ? perm.can_deploy : true}
                                                    {@const isCurrentEnv = isEnvActiveOnVersion(envName, art.version)}
                                                    <button
                                                        class="row-deploy-item"
                                                        class:disabled={!allowed || isCurrentEnv}
                                                        disabled={!allowed || isCurrentEnv}
                                                        title={isCurrentEnv ? `Already active in ${envName}` : !allowed ? perm?.reason || 'No deploy permission' : `Deploy ${art.version} to ${envName}`}
                                                        onclick={triggerRowDeploy.bind(null, envName, art.version, allowed, isCurrentEnv)}
                                                        type="button"
                                                    >
                                                        <div class="item-left">
                                                            <span class="menu-item-dot {getEnvBadgeClass(envName)}"></span>
                                                            <span class="item-name">{envName}</span>
                                                        </div>
                                                        <div class="item-right">
                                                            {#if isCurrentEnv}
                                                                <span class="current-badge">Active</span>
                                                            {:else if !allowed}
                                                                <svg
                                                                    class="lock-icon"
                                                                    width="11"
                                                                    height="11"
                                                                    viewBox="0 0 24 24"
                                                                    fill="none"
                                                                    stroke="currentColor"
                                                                    stroke-width="2"
                                                                >
                                                                    <rect x="3" y="11" width="18" height="11" rx="2" ry="2"></rect>
                                                                    <path d="M7 11V7a5 5 0 0 1 10 0v4"></path>
                                                                </svg>
                                                            {/if}
                                                        </div>
                                                    </button>
                                                {/each}
                                            </div>
                                        {/if}
                                    </div>

                                    <div class="kebab-wrapper">
                                        <button
                                            class="kebab-btn"
                                            class:active={openKebabVersion === art.version}
                                            onclick={toggleRowKebab.bind(null, art.version)}
                                            type="button"
                                            aria-label="More actions"
                                            title="More actions"
                                        >
                                            <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor">
                                                <circle cx="12" cy="12" r="2"></circle>
                                                <circle cx="12" cy="5" r="2"></circle>
                                                <circle cx="12" cy="19" r="2"></circle>
                                            </svg>
                                        </button>

                                        {#if openKebabVersion === art.version}
                                            <div
                                                class="kebab-dropdown"
                                                class:drop-up={artIndex >= Math.max(0, visibleVersions.length - 2)}
                                            >
                                                <button
                                                    class="kebab-item"
                                                    type="button"
                                                    onclick={triggerRowDiff.bind(null, art.version)}
                                                >
                                                    <svg
                                                        width="14"
                                                        height="14"
                                                        viewBox="0 0 24 24"
                                                        fill="none"
                                                        stroke="currentColor"
                                                        stroke-width="2"
                                                        stroke-linecap="round"
                                                        stroke-linejoin="round"
                                                    >
                                                        <circle cx="18" cy="18" r="3"></circle>
                                                        <circle cx="6" cy="6" r="3"></circle>
                                                        <path d="M6 9v12"></path>
                                                        <path d="M21 15a9 9 0 0 0-9-9H6"></path>
                                                    </svg>
                                                    <span>{isExpanded ? 'Hide Diff' : 'Git Diff'}</span>
                                                </button>

                                                {#if art.changelog}
                                                    <button
                                                        class="kebab-item"
                                                        type="button"
                                                        onclick={openChangelog.bind(null, art)}
                                                    >
                                                        <svg
                                                            width="14"
                                                            height="14"
                                                            viewBox="0 0 24 24"
                                                            fill="none"
                                                            stroke="currentColor"
                                                            stroke-width="2"
                                                            stroke-linecap="round"
                                                            stroke-linejoin="round"
                                                        >
                                                            <path d="M14 2H6a2 2 0 0 0-2 2v16a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8z"></path>
                                                            <polyline points="14 2 14 8 20 8"></polyline>
                                                            <line x1="16" y1="13" x2="8" y2="13"></line>
                                                            <line x1="16" y1="17" x2="8" y2="17"></line>
                                                            <polyline points="10 9 9 9 8 9"></polyline>
                                                        </svg>
                                                        <span>Release Notes</span>
                                                    </button>
                                                {/if}

                                                {#if pluginRowMenuSlots.length > 0}
                                                    <div class="kebab-divider"></div>
                                                    {#each pluginRowMenuSlots as {plugin, slot}}
                                                        <button
                                                            class="kebab-item"
                                                            type="button"
                                                            title={`Provided by ${plugin.name}`}
                                                            onclick={e => {
                                                                e.stopPropagation();
                                                                openKebabVersion = null;
                                                                pluginStore.trigger(plugin, slot.on_click, {
                                                                    entityKind: 'version',
                                                                    entityKey: entityKeyFor('version', service.service, '', art.version),
                                                                    service: service.service,
                                                                    version: art.version,
                                                                    basePlugins: art.plugins,
                                                                    inlineDrawerTarget: true
                                                                });
                                                            }}
                                                        >
                                                            <PluginIcon name={slot.icon} size={14}/>
                                                            <span>{slot.label || slot.title || plugin.name}</span>
                                                        </button>
                                                    {/each}
                                                {/if}
                                            </div>
                                        {/if}
                                    </div>
                                </div>
                            </td>
                        </tr>

                        {#if isExpanded || inlineDrawer}
                            <tr class="diff-expand-row">
                                <td colspan={totalColCount} class="diff-expand-cell">
                                    <div class="diff-container-inline">
                                        {#if isExpanded}
                                            <DiffViewer
                                                diff={diffData}
                                                loading={loadingDiff}
                                                environments={diffEnvironments}
                                                selectedEnvironment={selectedDiffEnv}
                                                targetVersion={art.version}
                                                serviceName={service.service}
                                                repoUrl={getContextRepoUrl(getServiceRepo(service))}
                                                onSelectEnvironment={handleDiffEnvChange}
                                                onClose={closeDiff}
                                            />
                                        {/if}
                                        {#if inlineDrawer}
                                            <PluginDrawer
                                                active={inlineDrawer}
                                                mode="inline"
                                                onClose={() => pluginStore.closeInlineDrawer()}
                                            />
                                        {/if}
                                        {#if isExpanded && pluginRowDrawerSlots.length > 0}
                                            {#each pluginRowDrawerSlots as {plugin, slot}}
                                                {#if mergedVerPlugins[plugin.id]?.data}
                                                    <PluginDrawer
                                                        active={{
                                                            plugin,
                                                            viewId: slot.id,
                                                            view: {
                                                                presentation: 'drawer',
                                                                title: slot.title || plugin.name,
                                                                blocks: slot.blocks || []
                                                            },
                                                            ctx: {
                                                                entityKind: 'version',
                                                                entityKey: entityKeyFor('version', service.service, '', art.version),
                                                                service: service.service,
                                                                version: art.version,
                                                                basePlugins: art.plugins,
                                                                inlineDrawerTarget: true
                                                            },
                                                            loading: false,
                                                            error: null
                                                        }}
                                                        mode="inline"
                                                        onClose={closeDiff}
                                                    />
                                                {/if}
                                            {/each}
                                        {/if}
                                    </div>
                                </td>
                            </tr>
                        {/if}
                    {/each}
                    {#if hasMore}
                        <tr class="scroll-loader-row" use:sentinelAction>
                            <td colspan={totalColCount}>
                                <div class="scroll-loader-content">
                                    <span class="scroll-loader-spinner"></span>
                                    <span class="scroll-loader-text">Loading older versions ({visibleVersions.length} of {versions.length})...</span>
                                </div>
                            </td>
                        </tr>
                    {/if}
                </tbody>
            </table>
        </div>
    {/if}
</section>

<style>
    /* Floating Pane Base: Clean rounded glass cards floating directly on canvas */
    .floating-pane {
        background: var(--glass-bg);
        -webkit-backdrop-filter: blur(24px);
        backdrop-filter: blur(24px);
        border: none;
        border-radius: var(--radius-xl);
        box-shadow: none;
    }

    .menu-item-dot.badge-prod {
        background: #10b981;
    }

    .menu-item-dot.badge-preprod {
        background: #f59e0b;
    }

    .menu-item-dot.badge-staging {
        background: #3b82f6;
    }

    .menu-item-dot.badge-dev {
        background: #64748b;
    }

    .menu-item-dot.badge-default {
        background: #8b5cf6;
    }

    .menu-item-arrow {
        font-size: 0.85rem;
        color: var(--text-muted);
        transition: transform 0.15s ease;
    }


    .lock-icon {
        color: var(--text-sub);
        flex-shrink: 0;
    }

    .deploy-pill-btn.disabled {
        opacity: 0.4;
        cursor: not-allowed;
        pointer-events: none;
    }

    .count-pill {
        background: rgba(255, 255, 255, 0.85);
        border: 1px solid rgba(220, 210, 235, 0.6);
        font-size: 0.72rem;
        font-weight: 600;
        color: var(--text-muted);
        padding: 0.12rem 0.5rem;
        border-radius: var(--radius-pill);
    }

    /* Artifacts & Release History Floating Pane */
    .artifacts-pane {
        padding: 0.85rem 1.15rem;
        display: flex;
        flex-direction: column;
        gap: 0.45rem;
        flex: 1;
        min-height: 0;
        overflow: hidden;
    }

    .artifacts-pane-header {
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
        flex-shrink: 0;
    }

    .pane-header-row {
        display: flex;
        align-items: center;
        justify-content: space-between;
        flex-wrap: wrap;
        gap: 0.75rem;
    }

    .pane-header-controls {
        display: inline-flex;
        align-items: center;
        flex-wrap: wrap;
        gap: 0.5rem;
    }

    .sort-toggle-group {
        display: inline-flex;
        align-items: center;
        padding: 2px;
        border-radius: var(--radius-pill);
        background: rgba(241, 245, 249, 0.6);
        border: 1px solid rgba(226, 232, 240, 0.8);
        gap: 2px;
    }

    :global(html.dark) .sort-toggle-group {
        background: rgba(15, 23, 42, 0.4);
        border-color: rgba(51, 65, 85, 0.6);
    }

    .sort-toggle-btn {
        display: inline-flex;
        align-items: center;
        gap: 0.3rem;
        padding: 0.16rem 0.5rem;
        border: none;
        border-radius: var(--radius-pill);
        background: transparent;
        color: var(--text-muted);
        font-size: 0.72rem;
        font-weight: 500;
        cursor: pointer;
        transition: all 0.15s ease;
        user-select: none;
        -webkit-user-select: none;
    }

    :global(html.dark) .sort-toggle-btn {
        color: #94a3b8;
    }

    .sort-toggle-btn:hover {
        color: var(--text-main);
    }

    :global(html.dark) .sort-toggle-btn:hover {
        color: #f1f5f9;
    }

    .sort-toggle-btn.is-active {
        background: #ffffff;
        color: #2563eb;
        box-shadow: 0 1px 2px rgba(15, 23, 42, 0.08);
    }

    :global(html.dark) .sort-toggle-btn.is-active {
        background: rgba(59, 130, 246, 0.22);
        color: #93c5fd;
        box-shadow: none;
    }

    .sort-toggle-icon {
        flex-shrink: 0;
        opacity: 0.8;
    }

    .sort-toggle-btn.is-active .sort-toggle-icon {
        opacity: 1;
    }

    .notes-toggle-pill {
        display: inline-flex;
        align-items: center;
        gap: 0.45rem;
        padding: 0.2rem 0.55rem;
        border-radius: var(--radius-pill);
        background: rgba(241, 245, 249, 0.6);
        border: 1px solid rgba(226, 232, 240, 0.8);
        color: var(--text-muted);
        font-size: 0.72rem;
        font-weight: 500;
        cursor: pointer;
        transition: all 0.15s ease;
        user-select: none;
        -webkit-user-select: none;
    }

    :global(html.dark) .notes-toggle-pill {
        background: rgba(15, 23, 42, 0.4);
        border-color: rgba(51, 65, 85, 0.6);
        color: #94a3b8;
    }

    .notes-toggle-pill:hover {
        color: var(--text-main);
        border-color: rgba(148, 163, 184, 0.5);
        background: rgba(241, 245, 249, 0.9);
    }

    :global(html.dark) .notes-toggle-pill:hover {
        border-color: rgba(100, 116, 139, 0.6);
        background: rgba(30, 41, 59, 0.6);
        color: #f1f5f9;
    }

    .notes-toggle-pill.is-active {
        background: rgba(59, 130, 246, 0.1);
        border-color: rgba(59, 130, 246, 0.4);
        color: #2563eb;
    }

    :global(html.dark) .notes-toggle-pill.is-active {
        background: rgba(59, 130, 246, 0.18);
        border-color: rgba(96, 165, 250, 0.45);
        color: #93c5fd;
    }

    .notes-toggle-icon {
        flex-shrink: 0;
        opacity: 0.8;
    }

    .notes-toggle-pill.is-active .notes-toggle-icon {
        opacity: 1;
    }

    .notes-toggle-label {
        letter-spacing: -0.01em;
    }

    .notes-toggle-label .label-short {
        display: none;
    }

    .notes-toggle-track {
        width: 22px;
        height: 12px;
        border-radius: 9999px;
        background: rgba(148, 163, 184, 0.3);
        position: relative;
        transition: background-color 0.15s ease;
        flex-shrink: 0;
    }

    :global(html.dark) .notes-toggle-track {
        background: rgba(100, 116, 139, 0.4);
    }

    .notes-toggle-pill.is-active .notes-toggle-track {
        background: #3b82f6;
    }

    .notes-toggle-thumb {
        width: 8px;
        height: 8px;
        border-radius: 50%;
        background: #ffffff;
        position: absolute;
        top: 2px;
        left: 2px;
        transition: transform 0.15s ease;
        box-shadow: 0 1px 2px rgba(0, 0, 0, 0.2);
    }

    .notes-toggle-pill.is-active .notes-toggle-thumb {
        transform: translateX(10px);
    }

    .title-with-count {
        display: flex;
        align-items: center;
        gap: 0.5rem;
    }

    .pane-title {
        margin: 0;
        font-size: 1rem;
        font-weight: 600;
        letter-spacing: -0.015em;
        color: var(--text-main);
    }

    .pane-subtitle {
        margin: 0;
        font-size: 0.75rem;
        color: var(--text-muted);
    }

    /* Table styling - NO BACKGROUND ON ITEMS, super simple clean table with headers */
    .table-responsive-wrapper {
        width: 100%;
        flex: 1;
        min-height: 0;
        overflow-x: auto;
        overflow-y: auto;
    }

    .artifacts-data-table {
        width: 100%;
        table-layout: fixed;
        border-collapse: separate;
        border-spacing: 0;
        text-align: left;
    }

    .artifacts-data-table thead {
        position: sticky;
        top: 0;
        z-index: 10;
        -webkit-backdrop-filter: blur(6px) brightness(1.5) contrast(0.9);
        backdrop-filter: blur(6px) brightness(1.5) contrast(0.9);
        border-radius: 10px;
        overflow: hidden;
    }

    .artifacts-data-table thead tr {
        height: 45px;
    }

    .artifacts-data-table th {
        position: sticky;
        top: 0;
        z-index: 10;
        height: 45px;
        box-sizing: border-box;
        padding: 0 0.75rem;
        font-size: 0.65rem;
        font-weight: 600;
        text-transform: uppercase;
        letter-spacing: 0.05em;
        vertical-align: middle;
    }

    .artifacts-data-table th:first-child {
        border-top-left-radius: 8px;
    }

    .artifacts-data-table th:last-child {
        border-top-right-radius: 8px;
    }

    .artifacts-data-table th.th-version {
        width: auto;
    }

    .artifacts-data-table th.th-status {
        width: 160px;
    }

    .artifacts-data-table th.th-commit {
        width: 135px;
    }

    .artifacts-data-table th.th-prs {
        width: 125px;
    }

    .artifacts-data-table th.th-time {
        width: 95px;
    }

    .artifacts-data-table th.th-actions {
        width: 135px;
        text-align: right;
        padding-right: 1.25rem;
    }

    .artifacts-data-table td {
        padding: 0.15rem 0.75rem;
        height: 45px;
        box-sizing: border-box;
        vertical-align: middle;
        border-bottom: none;
        background: transparent;
    }

    .scroll-loader-row td {
        padding: 1rem 0.5rem;
        text-align: center;
    }

    .scroll-loader-content {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        gap: 0.65rem;
        color: var(--text-muted);
        font-size: 0.78rem;
        font-weight: 500;
    }

    .scroll-loader-spinner {
        width: 14px;
        height: 14px;
        border: 2px solid rgba(100, 116, 139, 0.2);
        border-top-color: var(--text-muted);
        border-radius: 50%;
        animation: spin 0.8s linear infinite;
    }

    /* Table row transitions and hover states */
    .artifacts-data-table.has-env-hovered .table-row:not(.env-highlighted) {
        opacity: 0.35;
    }

    .artifacts-data-table tbody tr {
        height: 45px;
    }

    .table-row {
        background: transparent;
        border: none;
        box-shadow: none;
        height: 45px;
        transition:
            background-color 0.15s ease,
            opacity 0.2s cubic-bezier(0.16, 1, 0.3, 1);
    }

    .table-row.env-highlighted {
        opacity: 1 !important;
        background-color: rgba(255, 255, 255, 0.85);
    }

    .table-row.env-highlighted[data-highlight-env="badge-prod"] {
        background-color: rgba(16, 185, 129, 0.14);
    }

    .table-row.env-highlighted[data-highlight-env="badge-preprod"] {
        background-color: rgba(245, 158, 11, 0.16);
    }

    .table-row.env-highlighted[data-highlight-env="badge-staging"] {
        background-color: rgba(59, 130, 246, 0.14);
    }

    .table-row.env-highlighted[data-highlight-env="badge-dev"] {
        background-color: rgba(100, 116, 139, 0.12);
    }

    .table-row.env-highlighted[data-highlight-env="badge-default"] {
        background-color: rgba(139, 92, 246, 0.14);
    }

    :global(html.dark) .table-row.env-highlighted {
        background-color: rgba(255, 255, 255, 0.12);
    }

    :global(html.dark)
        .table-row.env-highlighted[data-highlight-env="badge-prod"] {
        background-color: rgba(16, 185, 129, 0.22);
    }

    :global(html.dark)
        .table-row.env-highlighted[data-highlight-env="badge-preprod"] {
        background-color: rgba(245, 158, 11, 0.24);
    }

    :global(html.dark)
        .table-row.env-highlighted[data-highlight-env="badge-staging"] {
        background-color: rgba(59, 130, 246, 0.22);
    }

    :global(html.dark)
        .table-row.env-highlighted[data-highlight-env="badge-dev"] {
        background-color: rgba(100, 116, 139, 0.2);
    }

    :global(html.dark)
        .table-row.env-highlighted[data-highlight-env="badge-default"] {
        background-color: rgba(139, 92, 246, 0.22);
    }

    .table-row.env-highlighted .version-name {
        font-weight: 700;
    }

    .version-cell {
        display: flex;
        flex-direction: column;
        align-items: flex-start;
        gap: 0.1rem;
        min-width: 0;
        max-width: 100%;
        width: 100%;
    }

    .version-cell.has-expanded {
        gap: 0.25rem;
    }

    .version-notes-block {
        display: flex;
        flex-direction: column;
        gap: 0.2rem;
        margin-top: 0.25rem;
        width: 100%;
    }

    .version-notes-content {
        display: flex;
        flex-direction: column;
        gap: 0.18rem;
    }

    .version-notes-item {
        display: flex;
        align-items: flex-start;
        gap: 0.35rem;
        font-size: 0.72rem;
        line-height: 1.35;
        color: var(--text-muted);
    }

    :global(html.dark) .version-notes-item {
        color: #94a3b8;
    }

    .notes-bullet {
        color: var(--text-muted);
        opacity: 0.6;
        font-size: 0.75rem;
        line-height: 1.35;
        flex-shrink: 0;
    }

    .notes-text {
        overflow: hidden;
        display: -webkit-box;
        -webkit-line-clamp: 2;
        -webkit-box-orient: vertical;
        word-break: break-word;
    }

    .version-notes-more-btn {
        align-self: flex-start;
        padding: 0.05rem 0.3rem;
        margin-left: 0.65rem;
        background: transparent;
        border: none;
        border-radius: var(--radius-sm);
        color: #3b82f6;
        font-size: 0.68rem;
        font-weight: 600;
        cursor: pointer;
        transition: opacity 0.15s ease;
    }

    :global(html.dark) .version-notes-more-btn {
        color: #60a5fa;
    }

    .version-notes-more-btn:hover {
        text-decoration: underline;
    }

    .version-notes-empty {
        font-size: 0.7rem;
        font-style: italic;
        color: var(--text-muted);
        opacity: 0.65;
        margin-top: 0.1rem;
    }

    .artifacts-data-table.has-expanded-notes tbody tr.table-row {
        height: auto;
        min-height: 75px;
    }

    .artifacts-data-table.has-expanded-notes td {
        height: auto;
        vertical-align: top;
        padding-top: 0.75rem;
        padding-bottom: 0.75rem;
    }

    .artifacts-data-table.has-expanded-notes .td-status .status-dots-group {
        padding-top: 0.2rem;
    }

    @media (min-width: 861px) {
        .artifacts-data-table.has-expanded-notes .th-version,
        .artifacts-data-table.has-expanded-notes .td-version {
            min-width: 180px;
            max-width: 520px;
        }
    }

    .version-name-row {
        display: inline-flex;
        align-items: center;
        gap: 0.5rem;
    }

    .changelog-preview-btn {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
        padding: 0.1rem 0.35rem;
        margin-left: -0.35rem;
        background: transparent;
        border: none;
        border-radius: var(--radius-sm);
        cursor: pointer;
        text-align: left;
        width: 100%;
        max-width: 100%;
        min-width: 0;
        box-sizing: border-box;
        transition: all 0.15s ease;
    }

    .changelog-preview-btn:hover {
        background: rgba(100, 116, 139, 0.1);
    }

    .changelog-preview-text {
        font-size: 0.73rem;
        color: var(--text-muted);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        min-width: 0;
        flex: 1 1 auto;
    }

    .changelog-preview-btn:hover .changelog-preview-text {
        color: var(--text-main);
    }

    .changelog-more-tag {
        font-size: 0.68rem;
        font-weight: 600;
        color: var(--text-muted);
        opacity: 0.85;
        flex-shrink: 0;
    }

    :global(html.dark) .changelog-more-tag {
        color: #94a3b8;
    }

    .changelog-preview-btn:hover .changelog-more-tag {
        opacity: 1;
        text-decoration: underline;
    }

    .version-name {
        font-family: var(--font-mono);
        font-size: 0.95rem;
        font-weight: 600;
        color: var(--text-main);
    }

    .prerelease-tag {
        font-size: 0.65rem;
        font-weight: 600;
        text-transform: uppercase;
        background: #fef3c7;
        color: #d97706;
        padding: 0.15rem 0.4rem;
        border-radius: var(--radius-pill);
    }

    .deployed-highlight-badge {
        font-size: 0.68rem;
        font-weight: 600;
        text-transform: uppercase;
        letter-spacing: 0.04em;
        padding: 0.15rem 0.55rem;
        border-radius: var(--radius-pill);
        display: inline-flex;
        align-items: center;
        animation: fadeInHighlight 0.15s ease-out;
    }

    .deployed-highlight-badge.badge-prod {
        background: rgba(16, 185, 129, 0.15);
        color: #10b981;
    }

    .deployed-highlight-badge.badge-preprod {
        background: rgba(245, 158, 11, 0.15);
        color: #f59e0b;
    }

    .deployed-highlight-badge.badge-staging {
        background: rgba(59, 130, 246, 0.15);
        color: #3b82f6;
    }

    .deployed-highlight-badge.badge-dev {
        background: rgba(100, 116, 139, 0.15);
        color: #64748b;
    }

    .deployed-highlight-badge.badge-default {
        background: rgba(139, 92, 246, 0.15);
        color: #8b5cf6;
    }

    @keyframes fadeInHighlight {
        from {
            opacity: 0;
            transform: scale(0.94);
        }
        to {
            opacity: 1;
            transform: scale(1);
        }
    }

    .status-dots-group {
        display: inline-flex;
        align-items: center;
        gap: 0.45rem;
    }

    .status-dot-target {
        position: relative;
        display: inline-flex;
        align-items: center;
        justify-content: center;
        width: 22px;
        height: 22px;
        border-radius: 50%;
        cursor: pointer;
        transition:
            transform 0.15s ease,
            background-color 0.15s ease;
    }

    .status-dot-target:hover {
        background-color: rgba(0, 0, 0, 0.06);
    }

    :global(html.dark) .status-dot-target:hover {
        background-color: rgba(255, 255, 255, 0.1);
    }

    .status-dot-circle {
        width: 9px;
        height: 9px;
        border-radius: 50%;
        display: inline-block;
        flex-shrink: 0;
        transition:
            transform 0.15s ease,
            box-shadow 0.15s ease,
            opacity 0.15s ease;
    }

    .status-dot-target:hover .status-dot-circle,
    .status-dot-target.is-active-target .status-dot-circle {
        transform: scale(1.35);
    }

    /* Active environment dot colors */
    .status-dot-circle.badge-prod {
        background: #10b981;
        box-shadow: 0 0 6px rgba(16, 185, 129, 0.5);
    }

    .status-dot-circle.badge-preprod {
        background: #f59e0b;
        box-shadow: 0 0 6px rgba(245, 158, 11, 0.5);
    }

    .status-dot-circle.badge-staging {
        background: #3b82f6;
        box-shadow: 0 0 6px rgba(59, 130, 246, 0.5);
    }

    .status-dot-circle.badge-dev {
        background: #64748b;
        box-shadow: 0 0 6px rgba(100, 116, 139, 0.5);
    }

    .status-dot-circle.badge-default {
        background: #8b5cf6;
        box-shadow: 0 0 6px rgba(139, 92, 246, 0.5);
    }

    /* Previous/retired deployment grey dots */
    .status-dot-circle.is-previous {
        background: #94a3b8;
        box-shadow: none;
        opacity: 0.7;
    }

    :global(html.dark) .status-dot-circle.is-previous {
        background: #64748b;
    }

    .status-dot-target:hover .status-dot-circle.is-previous {
        opacity: 1;
        box-shadow: 0 0 5px rgba(148, 163, 184, 0.5);
    }

    /* Rich instant custom tooltip */
    .dot-tooltip {
        position: absolute;
        top: calc(100% + 7px);
        left: 50%;
        transform: translateX(-50%) translateY(-4px);
        background: #0f172a;
        color: #f8fafc;
        border: 1px solid rgba(255, 255, 255, 0.15);
        border-radius: 6px;
        box-shadow:
            0 8px 24px rgba(0, 0, 0, 0.4),
            0 2px 6px rgba(0, 0, 0, 0.2);
        padding: 0.45rem 0.65rem;
        white-space: nowrap;
        pointer-events: none;
        opacity: 0;
        visibility: hidden;
        transition:
            opacity 0.12s ease,
            transform 0.12s ease,
            visibility 0.12s ease;
        z-index: 1000;
        display: flex;
        flex-direction: column;
        gap: 0.3rem;
    }

    .dot-tooltip::after {
        content: "";
        position: absolute;
        bottom: 100%;
        left: 50%;
        transform: translateX(-50%);
        border-width: 5px;
        border-style: solid;
        border-color: transparent transparent #0f172a transparent;
    }

    /* Upward tooltip positioning for bottom rows */
    .dot-tooltip.tooltip-up {
        top: auto;
        bottom: calc(100% + 7px);
        transform: translateX(-50%) translateY(4px);
    }

    .dot-tooltip.tooltip-up::after {
        bottom: auto;
        top: 100%;
        border-color: #0f172a transparent transparent transparent;
    }

    .status-dot-target:hover .dot-tooltip {
        opacity: 1;
        visibility: visible;
        transform: translateX(-50%) translateY(0);
    }

    .status-dot-target:hover .dot-tooltip.tooltip-up {
        transform: translateX(-50%) translateY(0);
    }

    :global(html.dark) .dot-tooltip {
        background: #090d16;
        border-color: rgba(255, 255, 255, 0.2);
    }

    :global(html.dark) .dot-tooltip::after {
        border-color: transparent transparent #090d16 transparent;
    }

    :global(html.dark) .dot-tooltip.tooltip-up::after {
        border-color: #090d16 transparent transparent transparent;
    }

    /* Tooltip internal elements */
    .tooltip-header {
        display: flex;
        align-items: center;
        gap: 0.45rem;
        padding-bottom: 0.25rem;
        border-bottom: 1px solid rgba(255, 255, 255, 0.12);
    }

    .tooltip-header-dot {
        width: 7px;
        height: 7px;
        border-radius: 50%;
        flex-shrink: 0;
    }

    .tooltip-header-dot.badge-prod {
        background: #10b981;
    }

    .tooltip-header-dot.badge-preprod {
        background: #f59e0b;
    }

    .tooltip-header-dot.badge-staging {
        background: #3b82f6;
    }

    .tooltip-header-dot.badge-dev {
        background: #64748b;
    }

    .tooltip-header-dot.badge-default {
        background: #8b5cf6;
    }

    .tooltip-header-dot.is-previous {
        background: #94a3b8;
    }

    .tooltip-env-title {
        font-size: 0.72rem;
        font-weight: 700;
        color: #ffffff;
        text-transform: capitalize;
    }

    .tooltip-status-tag {
        font-size: 0.6rem;
        font-weight: 600;
        padding: 0.08rem 0.35rem;
        border-radius: 3px;
        text-transform: uppercase;
        letter-spacing: 0.03em;
    }

    .tooltip-status-tag.tag-active {
        background: rgba(16, 185, 129, 0.2);
        color: #34d399;
        border: 1px solid rgba(16, 185, 129, 0.35);
    }

    .tooltip-status-tag.tag-previous {
        background: rgba(148, 163, 184, 0.2);
        color: #cbd5e1;
        border: 1px solid rgba(148, 163, 184, 0.3);
    }

    .tooltip-details {
        display: flex;
        flex-direction: column;
        gap: 0.2rem;
    }

    .tooltip-detail-row {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 0.8rem;
        font-size: 0.68rem;
    }

    .tooltip-label {
        color: #94a3b8;
        font-weight: 500;
    }

    .tooltip-value {
        color: #f1f5f9;
        font-weight: 600;
    }

    .tooltip-value.author-name {
        color: #ffffff;
    }

    .commit-cell {
        display: inline-flex;
        align-items: center;
        gap: 0.4rem;
    }

    /* Flashing dots for in-flight pending and deploying promotions */
    .status-dot-circle.is-pending,
    .status-dot-circle.is-deploying {
        position: relative;
        animation: dotPulseFlash 1s cubic-bezier(0.4, 0, 0.2, 1) infinite alternate;
    }

    @keyframes dotPulseFlash {
        0% {
            opacity: 1;
            transform: scale(1.15);
        }
        100% {
            opacity: 0.3;
            transform: scale(0.85);
        }
    }

    .status-dot-circle.is-pending::after,
    .status-dot-circle.is-deploying::after {
        content: "";
        position: absolute;
        top: -2px;
        left: -2px;
        right: -2px;
        bottom: -2px;
        border-radius: 50%;
        border: 1.5px solid currentColor;
        opacity: 0;
        animation: dotPing 1.5s cubic-bezier(0, 0, 0.2, 1) infinite;
    }

    @keyframes dotPing {
        0% {
            transform: scale(1);
            opacity: 0.85;
        }
        75%, 100% {
            transform: scale(2);
            opacity: 0;
        }
    }

    .status-dot-circle.is-pending.badge-prod,
    .status-dot-circle.is-deploying.badge-prod {
        background: #10b981 !important;
        color: #10b981;
        box-shadow: 0 0 8px rgba(16, 185, 129, 0.7);
    }

    .status-dot-circle.is-pending.badge-preprod,
    .status-dot-circle.is-deploying.badge-preprod {
        background: #f59e0b !important;
        color: #f59e0b;
        box-shadow: 0 0 8px rgba(245, 158, 11, 0.7);
    }

    .status-dot-circle.is-pending.badge-staging,
    .status-dot-circle.is-deploying.badge-staging {
        background: #3b82f6 !important;
        color: #3b82f6;
        box-shadow: 0 0 8px rgba(59, 130, 246, 0.7);
    }

    .status-dot-circle.is-pending.badge-dev,
    .status-dot-circle.is-deploying.badge-dev {
        background: #64748b !important;
        color: #64748b;
        box-shadow: 0 0 8px rgba(100, 116, 139, 0.7);
    }

    .status-dot-circle.is-pending.badge-default,
    .status-dot-circle.is-deploying.badge-default {
        background: #8b5cf6 !important;
        color: #8b5cf6;
        box-shadow: 0 0 8px rgba(139, 92, 246, 0.7);
    }

    /* Clear failed state on failure */
    .status-dot-circle.is-failed {
        background: #ef4444 !important;
        color: #ef4444;
        box-shadow: 0 0 0 2px rgba(239, 68, 68, 0.4), 0 0 8px rgba(239, 68, 68, 0.7) !important;
        display: inline-flex;
        align-items: center;
        justify-content: center;
        position: relative;
    }

    .status-dot-circle.is-failed .failed-inner-mark {
        font-size: 7px;
        font-weight: 900;
        line-height: 1;
        color: #ffffff;
        user-select: none;
        transform: translateY(-0.5px);
    }

    .status-dot-target:hover .status-dot-circle.is-failed {
        box-shadow: 0 0 0 2px rgba(239, 68, 68, 0.6), 0 0 10px rgba(239, 68, 68, 0.9) !important;
    }

    /* Tooltip header dot styles */
    .tooltip-header-dot.is-failed {
        background: #ef4444 !important;
        box-shadow: 0 0 6px rgba(239, 68, 68, 0.6);
        display: inline-flex;
        align-items: center;
        justify-content: center;
    }

    .tooltip-header-dot.is-failed .failed-inner-mark.mini {
        font-size: 6px;
        font-weight: 900;
        line-height: 1;
        color: #ffffff;
        user-select: none;
    }

    .tooltip-header-dot.is-deploying,
    .tooltip-header-dot.is-pending {
        animation: dotPulseFlash 1s cubic-bezier(0.4, 0, 0.2, 1) infinite alternate;
    }

    .tooltip-header-dot.is-deploying.badge-prod,
    .tooltip-header-dot.is-pending.badge-prod { background: #10b981; }
    .tooltip-header-dot.is-deploying.badge-preprod,
    .tooltip-header-dot.is-pending.badge-preprod { background: #f59e0b; }
    .tooltip-header-dot.is-deploying.badge-staging,
    .tooltip-header-dot.is-pending.badge-staging { background: #3b82f6; }
    .tooltip-header-dot.is-deploying.badge-dev,
    .tooltip-header-dot.is-pending.badge-dev { background: #64748b; }
    .tooltip-header-dot.is-deploying.badge-default,
    .tooltip-header-dot.is-pending.badge-default { background: #8b5cf6; }

    /* Tooltip tags and status text */
    .tooltip-status-tag.tag-deploying {
        background: rgba(59, 130, 246, 0.2);
        color: #60a5fa;
        border: 1px solid rgba(59, 130, 246, 0.4);
    }

    .tooltip-status-tag.tag-failed {
        background: rgba(239, 68, 68, 0.2);
        color: #f87171;
        border: 1px solid rgba(239, 68, 68, 0.45);
    }

    .tooltip-status-tag.tag-pending {
        background: rgba(245, 158, 11, 0.2);
        color: #fbbf24;
        border: 1px solid rgba(245, 158, 11, 0.4);
    }

    .failed-status-val {
        color: #f87171 !important;
        font-weight: 600;
    }

    .deploying-status-val {
        color: #60a5fa !important;
        font-weight: 600;
    }

    .serving-status-val {
        color: #34d399 !important;
        font-weight: 600;
    }

    .pending-status-val {
        color: #fbbf24 !important;
        font-weight: 600;
    }

    .tooltip-pr-link {
        color: #60a5fa;
        text-decoration: none;
        font-weight: 600;
    }

    .tooltip-pr-link:hover {
        text-decoration: underline;
    }


    .pr-pill {
        font-size: 0.68rem;
        font-weight: 600;
        color: #7c3aed;
        background: #ede9fe;
        padding: 0.15rem 0.45rem;
        border-radius: var(--radius-pill);
        text-decoration: none;
        display: inline-flex;
        align-items: center;
        transition: all 0.15s ease;
    }

    .pr-pill.gitops-pr {
        color: #059669;
        background: #ecfdf5;
        border: 1px solid rgba(16, 185, 129, 0.3);
    }

    :global(html.dark) .pr-pill.gitops-pr {
        color: #34d399;
        background: rgba(16, 185, 129, 0.15);
        border-color: rgba(16, 185, 129, 0.3);
    }

    .pr-pill.release-pr {
        color: #7c3aed;
        background: #ede9fe;
        border: 1px solid rgba(124, 58, 237, 0.25);
    }

    :global(html.dark) .pr-pill.release-pr {
        color: #c084fc;
        background: rgba(147, 51, 234, 0.2);
        border-color: rgba(168, 85, 247, 0.3);
    }

    .pr-pill:hover {
        text-decoration: underline;
        filter: brightness(0.95);
    }

    :global(html.dark) .pr-pill:hover {
        background: rgba(147, 51, 234, 0.35);
    }

    .commit-cell {
        display: flex;
        flex-direction: column;
        gap: 0.3rem;
    }

    .included-prs-cell {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
        flex-wrap: wrap;
        max-width: 240px;
    }

    .pr-more-btn {
        font-size: 0.65rem;
        font-weight: 600;
        color: var(--text-muted);
        background: rgba(100, 116, 139, 0.1);
        border: 1px solid rgba(100, 116, 139, 0.2);
        padding: 0.1rem 0.35rem;
        border-radius: var(--radius-pill);
        cursor: pointer;
        transition: all 0.15s ease;
        line-height: 1.2;
    }

    .pr-more-btn:hover {
        color: var(--text-main);
        background: rgba(100, 116, 139, 0.2);
    }

    .commit-sha {
        font-family: var(--font-mono);
        font-size: 0.75rem;
        color: var(--text-sub);
        background: rgba(255, 255, 255, 0.6);
        border: 1px solid rgba(203, 213, 225, 0.6);
        padding: 0.15rem 0.4rem;
        border-radius: 4px;
    }

    .time-text {
        font-size: 0.8rem;
        color: var(--text-muted);
    }

    .muted-dash {
        color: var(--text-sub);
        opacity: 0.6;
    }

    .actions-group {
        display: flex;
        align-items: center;
        justify-content: flex-end;
        gap: 0.45rem;
    }

    .deploy-pill-btn {
        background: var(--accent-coral);
        color: #ffffff;
        border: none;
        padding: 0.35rem 0.75rem 0.35rem 0.85rem;
        border-radius: var(--radius-pill);
        font-size: 0.75rem;
        font-weight: 600;
        cursor: pointer;
        box-shadow: none;
        transition: all 0.15s ease;
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
    }

    .deploy-pill-btn:hover {
        background: var(--accent-coral-hover);
        transform: translateY(-1px);
    }

    .deploy-pill-btn .deploy-btn-icon {
        display: none;
    }

    .deploy-pill-btn .deploy-chevron {
        transition: transform 0.2s ease;
    }

    .deploy-pill-btn .deploy-chevron.open {
        transform: rotate(180deg);
    }

    :global(html.dark) .deploy-pill-btn {
        color: #0f172a;
    }

    .row-deploy-wrapper {
        position: relative;
        display: inline-flex;
        align-items: center;
    }

    .row-deploy-dropdown {
        position: absolute;
        right: 0;
        top: calc(100% + 4px);
        z-index: 60;
        min-width: 175px;
        background: #ffffff;
        border: 1px solid rgba(226, 232, 240, 0.95);
        border-radius: var(--radius-md);
        box-shadow: 0 10px 25px -5px rgba(0, 0, 0, 0.15), 0 4px 6px -2px rgba(0, 0, 0, 0.05);
        padding: 0.35rem;
        display: flex;
        flex-direction: column;
        gap: 0.15rem;
        animation: fadeInMenu 0.12s ease;
    }

    .row-deploy-dropdown.drop-up {
        top: auto;
        bottom: calc(100% + 4px);
    }

    :global(html.dark) .row-deploy-dropdown {
        background: #1e293b;
        border-color: rgba(51, 65, 85, 0.8);
        box-shadow: 0 15px 30px -5px rgba(0, 0, 0, 0.5);
    }

    .row-deploy-header {
        font-size: 0.68rem;
        font-weight: 700;
        text-transform: uppercase;
        letter-spacing: 0.04em;
        color: var(--text-sub);
        padding: 0.3rem 0.55rem 0.2rem 0.55rem;
    }

    .row-deploy-item {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 0.5rem;
        padding: 0.4rem 0.6rem;
        border-radius: var(--radius-sm);
        border: none;
        background: transparent;
        cursor: pointer;
        font-size: 0.78rem;
        font-weight: 500;
        color: var(--text-main);
        transition: background 0.12s ease;
        text-align: left;
        width: 100%;
    }

    .row-deploy-item:hover:not(:disabled) {
        background: rgba(148, 163, 184, 0.12);
    }

    :global(html.dark) .row-deploy-item:hover:not(:disabled) {
        background: rgba(51, 65, 85, 0.6);
    }

    .row-deploy-item.disabled,
    .row-deploy-item:disabled {
        opacity: 0.45;
        cursor: not-allowed;
    }

    .row-deploy-item .item-left {
        display: flex;
        align-items: center;
        gap: 0.45rem;
    }

    .row-deploy-item .item-name {
        font-weight: 600;
        text-transform: capitalize;
    }

    .row-deploy-item .item-right {
        display: flex;
        align-items: center;
        gap: 0.3rem;
    }

    .current-badge {
        font-size: 0.65rem;
        font-weight: 600;
        background: rgba(16, 185, 129, 0.15);
        color: #10b981;
        padding: 0.05rem 0.35rem;
        border-radius: var(--radius-pill);
    }

    :global(html.dark) .current-badge {
        background: rgba(16, 185, 129, 0.25);
        color: #34d399;
    }

    /* Kebab menu styling */
    .kebab-wrapper {
        position: relative;
        display: inline-flex;
        align-items: center;
    }

    .kebab-btn {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        width: 28px;
        height: 28px;
        border-radius: var(--radius-sm);
        border: 1px solid transparent;
        background: transparent;
        color: var(--text-muted);
        cursor: pointer;
        transition: all 0.15s ease;
    }

    .kebab-btn:hover,
    .kebab-btn.active {
        background: rgba(255, 255, 255, 0.75);
        border-color: rgba(203, 213, 225, 0.8);
        color: var(--text-main);
    }

    :global(html.dark) .kebab-btn:hover,
    :global(html.dark) .kebab-btn.active {
        background: rgba(51, 65, 85, 0.6);
        border-color: rgba(71, 85, 105, 0.7);
        color: #f1f5f9;
    }

    .kebab-dropdown {
        position: absolute;
        right: 0;
        top: calc(100% + 4px);
        z-index: 60;
        min-width: 145px;
        background: #ffffff;
        border: 1px solid rgba(226, 232, 240, 0.95);
        border-radius: var(--radius-md);
        box-shadow:
            0 10px 25px -5px rgba(0, 0, 0, 0.15),
            0 8px 10px -6px rgba(0, 0, 0, 0.1);
        padding: 0.35rem;
        display: flex;
        flex-direction: column;
        gap: 0.15rem;
        animation: kebabFadeIn 0.12s ease-out;
    }

    .kebab-dropdown.drop-up {
        top: auto;
        bottom: calc(100% + 4px);
    }

    @keyframes kebabFadeIn {
        from {
            opacity: 0;
            transform: translateY(-4px) scale(0.97);
        }
        to {
            opacity: 1;
            transform: translateY(0) scale(1);
        }
    }

    :global(html.dark) .kebab-dropdown {
        background: #1e293b;
        border-color: rgba(51, 65, 85, 0.9);
        box-shadow: 0 10px 25px -5px rgba(0, 0, 0, 0.6);
    }

    .kebab-item {
        display: flex;
        align-items: center;
        gap: 0.55rem;
        width: 100%;
        padding: 0.45rem 0.65rem;
        border-radius: var(--radius-sm);
        border: none;
        background: transparent;
        color: var(--text-main);
        font-size: 0.78rem;
        font-weight: 500;
        cursor: pointer;
        text-align: left;
        white-space: nowrap;
        transition:
            background 0.12s ease,
            color 0.12s ease;
    }

    .kebab-item:hover {
        background: rgba(241, 245, 249, 0.9);
        color: var(--text-main);
    }

    :global(html.dark) .kebab-item {
        color: #cbd5e1;
    }

    :global(html.dark) .kebab-item:hover {
        background: rgba(51, 65, 85, 0.7);
        color: #ffffff;
    }

    .kebab-item svg {
        flex-shrink: 0;
        opacity: 0.75;
    }

    .kebab-item:hover svg {
        opacity: 1;
    }

    .kebab-divider {
        height: 1px;
        margin: 0.2rem 0.4rem;
        background: rgba(148, 163, 184, 0.22);
    }

    .th-plugin.align-center,
    .td-plugin.align-center {
        text-align: center;
    }

    .th-plugin.align-right,
    .td-plugin.align-right {
        text-align: right;
    }

    .diff-expand-row td {
        padding: 0;
        border-bottom: 1px solid rgba(226, 232, 240, 0.6);
        background: rgba(248, 250, 252, 0.45);
    }

    :global(html.dark) .diff-expand-row td {
        background: rgba(15, 23, 42, 0.3);
        border-bottom-color: rgba(51, 65, 85, 0.5);
    }

    .diff-expand-cell {
        padding: 0.75rem 1.25rem 1.25rem 1.25rem !important;
    }

    .diff-container-inline {
        width: 100%;
    }

    .loading-box,
    .empty-box {
        text-align: center;
        padding: 3rem 1rem;
        color: var(--text-muted);
        font-size: 0.9rem;
    }

    .versions-error-box {
        margin: 1rem 1.25rem;
        padding: 1.5rem 1.25rem;
        border-radius: var(--radius-md);
        background: rgba(239, 68, 68, 0.08);
        border: 1px solid rgba(220, 38, 38, 0.25);
        color: #991b1b;
        display: flex;
        flex-direction: column;
        align-items: center;
        text-align: center;
        gap: 0.65rem;
    }

    .versions-error-icon {
        color: #b91c1c;
        display: flex;
        align-items: center;
        justify-content: center;
    }

    .versions-error-content {
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
        max-width: 56ch;
    }

    .versions-error-title {
        font-size: 0.95rem;
        font-weight: 700;
        color: #991b1b;
    }

    .versions-error-detail {
        font-size: 0.82rem;
        color: #7f1d1d;
        line-height: 1.45;
        word-break: break-word;
    }

    .versions-stale-banner {
        margin: 0.75rem 1.25rem 0;
        padding: 0.55rem 0.85rem;
        border-radius: var(--radius-md);
        background: rgba(239, 68, 68, 0.08);
        border: 1px solid rgba(220, 38, 38, 0.25);
        color: #991b1b;
        font-size: 0.8rem;
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 0.75rem;
    }

    .versions-stale-msg {
        display: flex;
        align-items: center;
        gap: 0.5rem;
        min-width: 0;
        word-break: break-word;
    }

    .versions-stale-icon {
        flex-shrink: 0;
        color: #b91c1c;
    }

    .retry-versions-btn {
        min-block-size: 32px;
        padding: 0.35rem 0.85rem;
        border-radius: var(--radius-sm);
        border: 1px solid rgba(220, 38, 38, 0.4);
        background: rgba(255, 255, 255, 0.85);
        color: #991b1b;
        font-size: 0.8rem;
        font-weight: 600;
        cursor: pointer;
        flex-shrink: 0;
        transition: background-color 0.15s ease, border-color 0.15s ease;
    }

    .retry-versions-btn:hover {
        background: #ffffff;
        border-color: rgba(185, 28, 28, 0.65);
    }

    .retry-versions-btn:focus-visible {
        outline: 2px solid currentColor;
        outline-offset: 2px;
    }

    .retry-versions-btn--inline {
        padding: 0.25rem 0.7rem;
        font-size: 0.75rem;
    }

    :global(html.dark) .versions-error-box,
    :global(html.dark) .versions-stale-banner {
        background: rgba(239, 68, 68, 0.14);
        border-color: rgba(248, 113, 113, 0.35);
        color: #fecaca;
    }

    :global(html.dark) .versions-error-icon,
    :global(html.dark) .versions-stale-icon {
        color: #f87171;
    }

    :global(html.dark) .versions-error-title {
        color: #fecaca;
    }

    :global(html.dark) .versions-error-detail {
        color: #fee2e2;
    }

    :global(html.dark) .retry-versions-btn {
        background: rgba(127, 29, 29, 0.45);
        border-color: rgba(248, 113, 113, 0.45);
        color: #fecaca;
    }

    :global(html.dark) .retry-versions-btn:hover {
        background: rgba(153, 27, 27, 0.65);
        border-color: rgba(252, 165, 165, 0.7);
    }

    .spinner {
        width: 28px;
        height: 28px;
        border: 3px solid rgba(99, 102, 241, 0.2);
        border-top-color: var(--accent-coral);
        border-radius: 50%;
        animation: spin 0.8s linear infinite;
        margin: 0 auto 0.75rem;
    }


    .th-commit-short {
        display: none;
    }

    @keyframes spin {
        from {
            transform: rotate(0deg);
        }
        to {
            transform: rotate(360deg);
        }
    }

    /* Desktop breakpoint: hide included PRs when screen narrows <= 1250px */
    @media (max-width: 1250px) {
        .th-prs,
        .td-prs {
            display: none !important;
        }
    }

    /* When screen is <= 1100px and sidebar is open, hide deploy commit column to prevent overflow */
    @media (max-width: 1100px) {
        .th-commit,
        .td-commit {
            display: none !important;
        }
    }

    /* Mobile/tablet breakpoint: flex layout, status to left, icon deploy, keep notes and commit */

    @media (max-width: 860px) {
        .artifacts-pane {
            flex: 1 1 0%;
            min-height: 0;
            overflow: hidden;
        }

        .th-commit-full {
            display: none;
        }

        .th-commit-short {
            display: inline;
        }

        .table-responsive-wrapper {
            flex: 1 1 0%;
            min-height: 0;
            overflow-x: hidden;
            overflow-y: auto;
            -webkit-overflow-scrolling: touch;
        }

        .artifacts-data-table {
            display: block;
            width: 100%;
        }

        .artifacts-data-table thead,
        .artifacts-data-table tbody {
            display: block;
            width: 100%;
        }

        .artifacts-data-table thead {
            position: sticky;
            top: 0;
            z-index: 10;
        }

        .artifacts-data-table thead tr,
        .artifacts-data-table tr.table-row {
            display: flex;
            align-items: center;
            width: 100%;
            height: 45px;
            box-sizing: border-box;
            padding: 0 0.5rem;
        }

        .artifacts-data-table.has-expanded-notes tr.table-row {
            height: auto;
            min-height: 80px;
            align-items: flex-start;
            padding-top: 0.65rem;
            padding-bottom: 0.65rem;
            border-bottom: 1px solid rgba(148, 163, 184, 0.1);
        }

        .artifacts-data-table th,
        .artifacts-data-table td {
            border: none;
            box-sizing: border-box;
            position: static;
            background: transparent;
            -webkit-backdrop-filter: none;
            backdrop-filter: none;
            display: flex;
            align-items: center;
            height: 45px;
        }

        .artifacts-data-table.has-expanded-notes td {
            height: auto;
            align-items: flex-start;
        }

        .artifacts-data-table.has-expanded-notes .td-status {
            padding-top: 0.22rem !important;
        }

        .artifacts-data-table.has-expanded-notes .th-version,
        .artifacts-data-table.has-expanded-notes .td-version {
            padding-top: 0 !important;
            min-width: 0 !important;
            max-width: none !important;
            flex: 1 1 0% !important;
        }

        .artifacts-data-table.has-expanded-notes .td-commit {
            padding-top: 0.2rem !important;
        }

        .artifacts-data-table.has-expanded-notes .td-time {
            padding-top: 0.22rem !important;
        }

        .artifacts-data-table.has-expanded-notes .td-actions {
            padding-top: 0.05rem !important;
            flex: 0 0 auto !important;
        }

        /* Move deploy status to the very left without a title */
        .th-status,
        .td-status {
            order: 1;
            flex: 0 0 26px;
            width: 26px;
            min-width: 26px;
            padding: 0 0.5rem 0 0.15rem !important;
            display: inline-flex;
            align-items: center;
        }

        .th-status .th-status-title {
            display: none !important;
        }

        /* Version column next */
        .th-version,
        .td-version {
            order: 2;
            flex: 1 1 0%;
            min-width: 0;
            padding: 0 0.5rem 0 0 !important;
            justify-content: flex-start;
        }

        .version-cell {
            justify-content: center;
        }

        /* Keep first line of release notes */
        .changelog-preview-btn {
            max-width: 100%;
            min-width: 0;
        }

        /* Keep deploy commit */
        .th-commit,
        .td-commit {
            order: 3;
            flex: 0 0 auto;
            min-width: 75px;
            padding: 0 0.5rem 0 0 !important;
            justify-content: flex-start;
        }

        /* Included PRs hidden */
        .th-prs,
        .td-prs {
            display: none !important;
        }

        /* Published */
        .th-time,
        .td-time {
            order: 4;
            flex: 0 0 68px;
            min-width: 68px;
            text-align: right;
            padding: 0 0.5rem 0 0 !important;
            white-space: nowrap;
            font-size: 0.72rem;
            justify-content: flex-end;
        }

        /* Actions */
        .th-actions,
        .td-actions {
            order: 5;
            flex: 0 0 64px;
            min-width: 64px;
            text-align: right;
            padding: 0 !important;
            justify-content: flex-end;
        }

        .th-actions {
            display: flex;
            justify-content: flex-end;
        }

        /* Deploy button as icon-only on mobile */
        .deploy-pill-btn {
            padding: 0;
            width: 28px;
            height: 28px;
            min-width: 28px;
            border-radius: var(--radius-pill);
            display: inline-flex;
            align-items: center;
            justify-content: center;
        }

        .deploy-pill-btn .deploy-btn-text,
        .deploy-pill-btn .deploy-chevron {
            display: none !important;
        }

        .deploy-pill-btn .deploy-btn-icon {
            display: inline-flex;
            align-items: center;
            justify-content: center;
        }

        /* Expandable diff full width */
        .diff-expand-row {
            display: block;
            width: 100%;
        }

        .diff-expand-cell {
            display: block;
            width: 100%;
            padding: 0.5rem 0 0.75rem 0 !important;
            box-sizing: border-box;
        }

        /* Adjust dot tooltip on far left */
        .dot-tooltip {
            left: 0;
            transform: translateY(-4px);
        }

        .dot-tooltip::after {
            left: 10px;
            transform: none;
        }

        .status-dot-target:hover .dot-tooltip {
            transform: translateY(0);
        }

        .dot-tooltip.tooltip-up {
            transform: translateY(4px);
        }

        .status-dot-target:hover .dot-tooltip.tooltip-up {
            transform: translateY(0);
        }
    }

    /* Compact mobile breakpoint: drop deploy commit, keep first line of release notes */
    @media (max-width: 620px) {
        .pane-header-row {
            gap: 0.5rem;
        }

        .th-commit,
        .td-commit {
            display: none !important;
        }

        .changelog-preview-btn {
            max-width: 100%;
            min-width: 0;
        }

        .changelog-preview-btn .changelog-more-tag {
            display: inline-flex !important;
        }

        .th-time,
        .td-time {
            order: 3;
            flex: 0 0 68px;
            min-width: 68px;
        }

        .th-actions,
        .td-actions {
            order: 4;
            flex: 0 0 64px;
            min-width: 64px;
        }
    }

    @media (max-width: 520px) {
        .notes-toggle-label .label-full {
            display: none;
        }

        .notes-toggle-label .label-short {
            display: inline;
        }

        .title-with-count {
            gap: 0.35rem;
        }

        .pane-title {
            font-size: 0.92rem;
        }

        .count-pill {
            font-size: 0.62rem;
            padding: 0.1rem 0.4rem;
        }
    }

    /* Ultra-compact mobile breakpoint */
    @media (max-width: 480px) {
        .pane-header-row {
            align-items: center;
        }

        .notes-toggle-pill {
            padding: 0.18rem 0.45rem;
            font-size: 0.68rem;
        }

        .changelog-preview-btn .changelog-more-tag {
            display: none !important;
        }

        .changelog-preview-btn {
            max-width: 100%;
            min-width: 0;
        }

        .changelog-preview-text {
            max-width: 100%;
        }
    }
</style>
