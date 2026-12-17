<script lang="ts">
    import {onDestroy} from 'svelte';
    import {fetchVersions, fetchHistory, fetchServiceStatus, fetchReleasePRs} from '../lib/api';
    import type {
        ServiceResponse,
        VersionInfo,
        DeploymentEvent,
        ClusterStatus,
        AuthUser,
    } from '../types';
    import EnvironmentCards from './EnvironmentCards.svelte';
    import ReleaseHistoryTable from './ReleaseHistoryTable.svelte';
    import ChangelogModal from './ChangelogModal.svelte';
    import RollbackModal from './RollbackModal.svelte';
    import EmbedModal from './EmbedModal.svelte';
    import ServiceIcon from './ServiceIcon.svelte';
    import SourceIcon from './SourceIcon.svelte';
    import UserMenu from './UserMenu.svelte';
    import PluginCell from './plugins/PluginCell.svelte';
    import PluginIcon from './plugins/PluginIcon.svelte';
    import PluginSectionList from './plugins/PluginSectionList.svelte';
    import {pluginStore, entityKeyFor} from '../lib/plugins.svelte';
    import {sortEnvironments, getEnvBadgeClass} from '../lib/envPriority';
    import {
        formatShortPath,
        formatShortRepo,
        getContextRepoUrl,
        getSourceUrl,
        extractPRsFromText,
        copyToClipboard,
    } from '../lib/format';

    type Props = {
        service: ServiceResponse;
        isMobile: boolean;
        user?: AuthUser | null;
        onLogout?: () => void;
        onBackToList?: () => void;
        onPromote: (service: ServiceResponse, envName?: string, targetVersion?: string) => void;
        onSync: () => void;
    };

    let {
        service,
        isMobile,
        user,
        onLogout,
        onBackToList,
        onPromote,
        onSync,
    }: Props = $props();

    let versions = $state<VersionInfo[]>([]);
    let historyMap = $state<Record<string, DeploymentEvent[]>>({});
    let loadingArtifacts = $state(true);
    let versionsError = $state<string | null>(null);
    let releasePRs = $state<Record<string, number[]>>({});

    let liveClusterStatuses = $state<Record<string, ClusterStatus>>({});
    let pollTimer: ReturnType<typeof setInterval> | null = null;

    let selectedChangelog = $state<VersionInfo | null>(null);
    let activeRollbackEnv = $state<string | null>(null);
    let activeEmbedModal = $state<{envName?: string} | null>(null);

    let deployDropdownOpen = $state(false);
    let hoveredEnv = $state<string | null>(null);
    let copiedField = $state<string | null>(null);
    let copyTimeout: ReturnType<typeof setTimeout> | undefined;

    let sortedEnvs = $derived(
        sortEnvironments(service.environments || {}, service.environment_priority)
    );

    let canDeployAny = $derived(
        Object.keys(service.user_permissions || {}).length < 1
            || Object.values(service.user_permissions || {}).some(p => p.can_deploy)
    );

    let mergedServicePlugins = $derived(
        pluginStore.mergePlugins('service', entityKeyFor('service', service.service), service.plugins)
    );
    let headerActionSlots = $derived(pluginStore.getSlots('service.header.action'));
    let metaPillSlots = $derived(pluginStore.getSlots('service.meta.pill'));
    let lastPolledService = '';

    function isEnvBusy(envView: {pending_pr?: unknown; cluster_status?: ClusterStatus}, live?: ClusterStatus): boolean {
        if(envView.pending_pr) {
            return true;
        }
        const status = (live || envView.cluster_status)?.status;
        return status === 'progressing' || status === 'pending';
    }

    function checkAndPollStatuses() {
        const busy = Object.entries(service.environments || {})
            .some(([name, env]) => isEnvBusy(env, liveClusterStatuses[name]));

        if(busy && !pollTimer) {
            pollTimer = setInterval(() => {
                fetchServiceStatus(service.service)
                    .then(res => {
                        liveClusterStatuses = res;
                        //stop polling once rollout completes, fails, or cluster status is unavailable
                        const stillBusy = Object.keys(res).length > 0
                            && Object.values(res).some(s => s.status === 'progressing' || s.status === 'pending');
                        if(!stillBusy && pollTimer) {
                            clearInterval(pollTimer);
                            pollTimer = null;
                        }
                    })
                    .catch(() => {});
            }, 2500);
        } else if(!busy && pollTimer) {
            clearInterval(pollTimer);
            pollTimer = null;
        }
    }

    $effect(() => {
        const svcName = service.service;
        if(svcName !== lastPolledService) {
            lastPolledService = svcName;
            liveClusterStatuses = {};
            if(pollTimer) {
                clearInterval(pollTimer);
                pollTimer = null;
            }
        }
        const envSnapshot = Object.entries(service.environments || {})
            .map(([k, v]) => `${k}:${v.active_version}:${v.cluster_status?.status || ''}:${v.pending_pr?.pr_number || ''}`)
            .join('|');
        if(svcName && envSnapshot !== undefined) {
            fetchServiceStatus(svcName)
                .then(res => {
                    if(service.service !== svcName) {
                        return;
                    }
                    liveClusterStatuses = res;
                    if(Object.keys(res).length > 0) {
                        checkAndPollStatuses();
                    } else if(pollTimer) {
                        clearInterval(pollTimer);
                        pollTimer = null;
                    }
                })
                .catch(() => {});
        }
    });

    onDestroy(() => {
        if(pollTimer) {
            clearInterval(pollTimer);
            pollTimer = null;
        }
        if(copyTimeout) {
            clearTimeout(copyTimeout);
        }
    });

    const memoryVersionsCache = new Map<string, VersionInfo[]>();

    function getCachedVersions(svcName: string): VersionInfo[] | null {
        const mem = memoryVersionsCache.get(svcName);
        if(mem && mem.length > 0) {
            return mem;
        }
        if(typeof window === 'undefined') {
            return null;
        }
        try {
            const raw = localStorage.getItem(`deploystackr_versions_cache:${svcName}`);
            if(!raw) {
                return null;
            }
            const parsed = JSON.parse(raw);
            if(Array.isArray(parsed) && parsed.length > 0) {
                memoryVersionsCache.set(svcName, parsed);
                return parsed;
            }
        } catch {
            return null;
        }
        return null;
    }

    function setCachedVersions(svcName: string, data: VersionInfo[]) {
        memoryVersionsCache.set(svcName, data);
        if(typeof window === 'undefined') {
            return;
        }
        try {
            localStorage.setItem(`deploystackr_versions_cache:${svcName}`, JSON.stringify(data));
        } catch {
            //ignore storage quota errors
        }
    }

    function extractLocalReleasePRs(vers: VersionInfo[]): Record<string, number[]> {
        const localPRs: Record<string, number[]> = {};
        vers.forEach(v => {
            if(v.changelog) {
                const found = extractPRsFromText(v.changelog);
                if(found.length > 0) {
                    localPRs[v.version] = found;
                }
            }
        });
        return localPRs;
    }

    let lastLoadedSvc = $state('');
    $effect(() => {
        if(service.service && service.service !== lastLoadedSvc) {
            lastLoadedSvc = service.service;
            loadDetails(service.service);
        }
    });

    function loadDetails(svcName: string) {
        versionsError = null;
        const cached = getCachedVersions(svcName);
        if(cached) {
            versions = cached;
            releasePRs = extractLocalReleasePRs(cached);
            loadingArtifacts = false;
        } else {
            versions = [];
            releasePRs = {};
            loadingArtifacts = true;
        }

        Promise.allSettled([fetchVersions(svcName, true), fetchHistory(svcName)])
            .then(([versRes, histRes]) => {
                if(lastLoadedSvc !== svcName) {
                    return;
                }
                if(versRes.status === 'fulfilled') {
                    const fresh = Array.isArray(versRes.value) ? versRes.value : [];
                    versions = fresh;
                    versionsError = null;
                    setCachedVersions(svcName, fresh);
                    releasePRs = {...extractLocalReleasePRs(fresh), ...releasePRs};
                } else {
                    const reason = versRes.reason;
                    versionsError = reason instanceof Error
                        ? reason.message
                        : String(reason || 'Failed to fetch upstream versions');
                    console.error('Failed to fetch versions', reason);
                }
                if(histRes.status === 'fulfilled') {
                    historyMap = histRes.value || {};
                } else {
                    console.error('Failed to fetch history', histRes.reason);
                }
            })
            .finally(() => {
                if(lastLoadedSvc === svcName) {
                    loadingArtifacts = false;
                }
            });

        //enrich PR links asynchronously from backend
        fetchReleasePRs(svcName)
            .then(res => {
                if(lastLoadedSvc === svcName && res && typeof res === 'object') {
                    releasePRs = {...releasePRs, ...res};
                }
            })
            .catch(() => {});
    }

    function handleCopy(field: string, text: string) {
        if(!text) {
            return;
        }
        copyToClipboard(text).then(() => {
            copiedField = field;
            if(copyTimeout) {
                clearTimeout(copyTimeout);
            }
            copyTimeout = setTimeout(() => {
                copiedField = null;
            }, 1500);
        });
    }

    function handleWindowClick(e: MouseEvent) {
        const target = e.target as HTMLElement | null;
        if(deployDropdownOpen && !target?.closest('.deploy-dropdown-wrapper')) {
            deployDropdownOpen = false;
        }
    }

    function toggleDeployMenu() {
        deployDropdownOpen = !deployDropdownOpen;
    }

    function triggerHeaderPromote(envName?: string) {
        deployDropdownOpen = false;
        onPromote(service, envName);
    }

    function openEmbedModal(envName?: string) {
        activeEmbedModal = envName ? {envName} : {};
    }

    function setHoveredEnv(envName: string | null) {
        hoveredEnv = envName;
    }

    function handleRollbackSuccess() {
        loadDetails(service.service);
        onSync();
    }

    function handleRollbackPromote(svc: ServiceResponse, env?: string, ver?: string) {
        activeRollbackEnv = null;
        onPromote(svc, env, ver);
    }
</script>

<svelte:window onclick={handleWindowClick}/>

<div class="canvas-flow">
    <header class="canvas-header">
        <div class="header-main-col">
            {#if isMobile && onBackToList}
                <button class="back-btn" onclick={onBackToList} type="button">
                    ← Back to Apps
                </button>
            {/if}

            <div class="title-row">
                <span class="title-icon">
                    <ServiceIcon icon={service.icon} name={service.service} size={26}/>
                </span>
                <h1 class="page-title">{service.display_name || service.service}</h1>
            </div>
        </div>

        <div class="header-action-buttons">
            <div class="sync-git-tooltip-wrap">
                <button
                    class="sync-icon-btn"
                    onclick={onSync}
                    type="button"
                    aria-label="Sync Git"
                >
                    <svg
                        width="17"
                        height="17"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        stroke-width="2.2"
                        stroke-linecap="round"
                        stroke-linejoin="round"
                    >
                        <path d="M21.5 2v6h-6M21.34 15.57a10 10 0 1 1-.57-8.38l5.67-5.67"/>
                    </svg>
                </button>
                <span class="custom-tooltip" role="tooltip">Sync Git</span>
            </div>

            <div class="sync-git-tooltip-wrap">
                <button
                    class="sync-icon-btn"
                    onclick={openEmbedModal.bind(null, undefined)}
                    type="button"
                    aria-label="Embed Widget"
                >
                    <svg
                        width="17"
                        height="17"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        stroke-width="2.2"
                        stroke-linecap="round"
                        stroke-linejoin="round"
                    >
                        <polyline points="16 18 22 12 16 6"></polyline>
                        <polyline points="8 6 2 12 8 18"></polyline>
                    </svg>
                </button>
                <span class="custom-tooltip" role="tooltip">Embed Widget</span>
            </div>

            <div class="deploy-dropdown-wrapper">
                <div class="deploy-tooltip-wrap">
                    <button
                        class="deploy-icon-btn"
                        class:active={deployDropdownOpen}
                        onclick={toggleDeployMenu}
                        type="button"
                        aria-label="Deploy to..."
                        aria-expanded={deployDropdownOpen}
                    >
                        <svg
                            width="17"
                            height="17"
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
                    </button>
                    {#if !deployDropdownOpen}
                        <span class="custom-tooltip" role="tooltip">Deploy to...</span>
                    {/if}
                </div>

                {#if deployDropdownOpen}
                    <div class="deploy-menu-popover">
                        <div class="deploy-menu-header">Select Target Environment</div>
                        {#each sortedEnvs as [envName]}
                            {@const perm = service.user_permissions?.[envName]}
                            {@const allowed = perm ? perm.can_deploy : true}
                            <button
                                class="deploy-menu-item"
                                class:disabled={!allowed}
                                disabled={!allowed}
                                title={!allowed ? perm?.reason : undefined}
                                onclick={triggerHeaderPromote.bind(null, envName)}
                                type="button"
                            >
                                <div class="menu-item-left">
                                    <span class="menu-item-dot {getEnvBadgeClass(envName)}"></span>
                                    <div class="menu-item-meta">
                                        <span class="menu-item-name">{envName}</span>
                                        {#if !allowed && perm?.reason}
                                            <span class="menu-item-reason">{perm.reason}</span>
                                        {/if}
                                    </div>
                                </div>
                                {#if !allowed}
                                    <svg
                                        class="lock-icon"
                                        width="12"
                                        height="12"
                                        viewBox="0 0 24 24"
                                        fill="none"
                                        stroke="currentColor"
                                        stroke-width="2.5"
                                    >
                                        <rect x="3" y="11" width="18" height="11" rx="2" ry="2"></rect>
                                        <path d="M7 11V7a5 5 0 0 1 10 0v4"></path>
                                    </svg>
                                {:else}
                                    <span class="menu-item-arrow">→</span>
                                {/if}
                            </button>
                        {/each}
                        {#if Object.keys(service.environments || {}).length < 1}
                            <button
                                class="deploy-menu-item"
                                onclick={triggerHeaderPromote.bind(null, undefined)}
                                type="button"
                            >
                                <span class="menu-item-name">Default Environment</span>
                                <span class="menu-item-arrow">→</span>
                            </button>
                        {/if}
                    </div>
                {/if}
            </div>

            {#if user}
                <UserMenu {user} {service} {onLogout}/>
            {/if}

            {#each headerActionSlots as {plugin, slot}}
                <div class="sync-git-tooltip-wrap">
                    <button
                        class="sync-icon-btn"
                        type="button"
                        aria-label={slot.label || plugin.name}
                        onclick={() => pluginStore.trigger(plugin, slot.on_click, {
                            entityKind: 'service',
                            entityKey: entityKeyFor('service', service.service),
                            service: service.service,
                            basePlugins: service.plugins
                        })}
                    >
                        <PluginIcon name={slot.icon} size={16}/>
                    </button>
                    <span class="custom-tooltip" role="tooltip">
                        {slot.label || plugin.name} ({plugin.name})
                    </span>
                </div>
            {/each}
        </div>
    </header>

    <EnvironmentCards
        {service}
        {sortedEnvs}
        {liveClusterStatuses}
        {hoveredEnv}
        onHoverEnv={setHoveredEnv}
        onRollback={envName => {
            activeRollbackEnv = envName;
        }}
        onEmbed={openEmbedModal}
    />

    <PluginSectionList
        slotName="service.section"
        positionFilter="after_environments"
        plugins={mergedServicePlugins}
        contextVars={{service: service.service}}
        ctx={{
            entityKind: 'service',
            entityKey: entityKeyFor('service', service.service),
            service: service.service,
            basePlugins: service.plugins
        }}
    />

    <div class="repo-meta-strip">
        {#if getSourceUrl(service.source)}
            {@const sourceUrl = getSourceUrl(service.source)}
            <a
                class="meta-pill meta-link"
                href={sourceUrl}
                target="_blank"
                rel="noopener noreferrer"
                title="Open {service.source.repository} on GitHub"
            >
                <span class="meta-k">Source:</span>
                <span class="meta-context-wrap">
                    <SourceIcon type={service.source.type} size={13} class="meta-provider-icon"/>
                    <span class="meta-v">{formatShortRepo(service.source.repository)}</span>
                    <svg
                        class="meta-external-icon"
                        width="10"
                        height="10"
                        viewBox="0 0 24 24"
                        fill="none"
                        stroke="currentColor"
                        stroke-width="2.5"
                        stroke-linecap="round"
                        stroke-linejoin="round"
                    >
                        <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"></path>
                        <polyline points="15 3 21 3 21 9"></polyline>
                        <line x1="10" y1="14" x2="21" y2="3"></line>
                    </svg>
                </span>
            </a>
        {:else}
            <button
                class="meta-pill"
                onclick={handleCopy.bind(null, 'source', `${service.source.type} (${service.source.repository})`)}
                type="button"
                title="{service.source.type} ({service.source.repository}) - Click to copy"
            >
                <span class="meta-k">Source:</span>
                <span class="meta-context-wrap">
                    <SourceIcon type={service.source.type} size={13} class="meta-provider-icon"/>
                    <span class="meta-v">{formatShortRepo(service.source.repository)}</span>
                </span>
                {#if copiedField === 'source'}
                    <span class="copied-indicator">Copied!</span>
                {/if}
            </button>
        {/if}

        {#if service.source.filter}
            <button
                class="meta-pill"
                onclick={handleCopy.bind(null, 'filter', service.source.filter || '')}
                type="button"
                title="{service.source.filter} - Click to copy"
            >
                <span class="meta-k">Filter:</span>
                <code class="meta-c">{service.source.filter}</code>
                {#if copiedField === 'filter'}
                    <span class="copied-indicator">Copied!</span>
                {/if}
            </button>
        {/if}

        {#if service.context?.repo}
            {@const repoUrl = getContextRepoUrl(service.context.repo)}
            {#if repoUrl}
                <a
                    class="meta-pill meta-link"
                    href={repoUrl}
                    target="_blank"
                    rel="noopener noreferrer"
                    title="Open {service.context.repo} on GitHub"
                >
                    <span class="meta-k">Context:</span>
                    <span class="meta-context-wrap">
                        {#if repoUrl.toLowerCase().includes('gitlab')}
                            <svg
                                class="meta-provider-icon"
                                width="13"
                                height="13"
                                viewBox="0 0 24 24"
                                fill="currentColor"
                                aria-hidden="true"
                            >
                                <path d="M22.65 14.39L20.6 8.04a.79.79 0 0 0-.3-.41.8.8 0 0 0-.52-.08.8.8 0 0 0-.44.25.82.82 0 0 0-.17.51l-1.39 4.27H6.22l-1.39-4.27a.82.82 0 0 0-.17-.51.8.8 0 0 0-.44-.25.8.8 0 0 0-.52.08.79.79 0 0 0-.3.41L1.35 14.39a.84.84 0 0 0 .3.94l10.05 7.3a.58.58 0 0 0 .6 0l10.05-7.3a.84.84 0 0 0 .3-.94z"/>
                            </svg>
                        {:else}
                            <svg
                                class="meta-provider-icon"
                                width="13"
                                height="13"
                                viewBox="0 0 24 24"
                                fill="currentColor"
                                aria-hidden="true"
                            >
                                <path
                                    fill-rule="evenodd"
                                    clip-rule="evenodd"
                                    d="M12 2C6.477 2 2 6.484 2 12.017c0 4.425 2.865 8.18 6.839 9.504.5.092.682-.217.682-.483 0-.237-.008-.868-.013-1.703-2.782.605-3.369-1.343-3.369-1.343-.454-1.158-1.11-1.466-1.11-1.466-.908-.62.069-.608.069-.608 1.003.07 1.53 1.032 1.53 1.032.892 1.53 2.341 1.088 2.91.832.092-.647.35-1.088.636-1.338-2.22-.253-4.555-1.113-4.555-4.951 0-1.093.39-1.988 1.029-2.688-.103-.253-.446-1.272.098-2.65 0 0 .84-.27 2.75 1.026A9.564 9.564 0 0112 6.844c.85.004 1.705.115 2.504.337 1.909-1.296 2.747-1.027 2.747-1.027.546 1.379.202 2.398.1 2.651.64.7 1.028 1.595 1.028 2.688 0 3.848-2.339 4.695-4.566 4.943.359.309.678.92.678 1.855 0 1.338-.012 2.419-.012 2.747 0 .268.18.58.688.482A10.019 10.019 0 0022 12.017C22 6.484 17.522 2 12 2z"
                                />
                            </svg>
                        {/if}
                        <span class="meta-v">{formatShortPath(service.context.repo)}</span>
                        <svg
                            class="meta-external-icon"
                            width="10"
                            height="10"
                            viewBox="0 0 24 24"
                            fill="none"
                            stroke="currentColor"
                            stroke-width="2.5"
                            stroke-linecap="round"
                            stroke-linejoin="round"
                            aria-hidden="true"
                        >
                            <path d="M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6"></path>
                            <polyline points="15 3 21 3 21 9"></polyline>
                            <line x1="10" y1="14" x2="21" y2="3"></line>
                        </svg>
                    </span>
                </a>
            {:else}
                <button
                    class="meta-pill"
                    onclick={handleCopy.bind(null, 'context', service.context.repo)}
                    type="button"
                    title="{service.context.repo} - Click to copy"
                >
                    <span class="meta-k">Context:</span>
                    <span class="meta-v">{formatShortPath(service.context.repo)}</span>
                    {#if copiedField === 'context'}
                        <span class="copied-indicator">Copied!</span>
                    {/if}
                </button>
            {/if}
        {/if}

        {#each metaPillSlots as {plugin, slot}}
            <span class="meta-pill" title={`Provided by ${plugin.name}`}>
                {#if slot.label}
                    <span class="meta-k">{slot.label}:</span>
                {/if}
                <PluginCell
                    {plugin}
                    {slot}
                    plugins={mergedServicePlugins}
                    contextVars={{service: service.service}}
                    ctx={{
                        entityKind: 'service',
                        entityKey: entityKeyFor('service', service.service),
                        service: service.service,
                        basePlugins: service.plugins
                    }}
                />
            </span>
        {/each}
    </div>

    <ReleaseHistoryTable
        {service}
        {sortedEnvs}
        {versions}
        {historyMap}
        {releasePRs}
        {loadingArtifacts}
        {versionsError}
        {liveClusterStatuses}
        {hoveredEnv}
        {canDeployAny}
        {onPromote}
        onRetryVersions={loadDetails.bind(null, service.service)}
        onSelectChangelog={v => {
            selectedChangelog = v;
        }}
    />

    <PluginSectionList
        slotName="service.section"
        positionFilter="after_releases"
        plugins={mergedServicePlugins}
        contextVars={{service: service.service}}
        ctx={{
            entityKind: 'service',
            entityKey: entityKeyFor('service', service.service),
            service: service.service,
            basePlugins: service.plugins
        }}
    />

    {#if selectedChangelog}
        <ChangelogModal
            versionInfo={selectedChangelog}
            {service}
            prs={releasePRs[selectedChangelog.version] || extractPRsFromText(selectedChangelog.changelog)}
            onClose={() => {
                selectedChangelog = null;
            }}
            onDeploy={onPromote}
        />
    {/if}

    {#if activeRollbackEnv}
        <RollbackModal
            {service}
            envName={activeRollbackEnv}
            events={historyMap[activeRollbackEnv] || service.environments?.[activeRollbackEnv]?.recent_events || []}
            {user}
            onClose={() => {
                activeRollbackEnv = null;
            }}
            onPromote={handleRollbackPromote}
            onSuccess={handleRollbackSuccess}
        />
    {/if}

    {#if activeEmbedModal}
        <EmbedModal
            serviceName={service.service}
            envName={activeEmbedModal.envName}
            onClose={() => {
                activeEmbedModal = null;
            }}
        />
    {/if}
</div>

<style>
    .canvas-flow {
        display: flex;
        flex-direction: column;
        gap: 0.75rem;
        height: 100%;
        max-height: 100%;
        min-height: 0;
        box-sizing: border-box;
        overflow: hidden;
    }

    /* Top Canvas Header: Floating with NO background */
    .canvas-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        flex-wrap: wrap;
        gap: 0.75rem;
        padding: 0 0.15rem;
        background: transparent;
        border: none;
        flex-shrink: 0;
    }

    .header-main-col {
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
    }

    .back-btn {
        align-self: flex-start;
        background: rgba(255, 255, 255, 0.85);
        border: 1px solid rgba(203, 213, 225, 0.6);
        padding: 0.25rem 0.65rem;
        border-radius: var(--radius-pill);
        font-size: 0.75rem;
        font-weight: 600;
        color: var(--text-main);
        cursor: pointer;
        margin-bottom: 0.35rem;
    }

    .title-row {
        display: flex;
        align-items: center;
        gap: 0.75rem;
    }

    .title-icon {
        display: inline-flex;
        align-items: center;
        justify-content: center;
        color: var(--text-main);
        flex-shrink: 0;
    }

    .page-title {
        margin: 0;
        font-size: 1.45rem;
        font-weight: 600;
        letter-spacing: -0.025em;
        color: var(--text-main);
    }

    .header-action-buttons {
        display: flex;
        align-items: center;
        gap: 0.75rem;
    }

    .sync-git-tooltip-wrap,
    .deploy-tooltip-wrap {
        position: relative;
        display: inline-flex;
        align-items: center;
        justify-content: center;
    }

    .sync-icon-btn,
    .deploy-icon-btn {
        background: transparent;
        border: none;
        padding: 0.45rem;
        margin: 0;
        display: inline-flex;
        align-items: center;
        justify-content: center;
        color: var(--text-muted);
        cursor: pointer;
        border-radius: var(--radius-sm, 6px);
        transition:
            color 0.15s ease,
            background-color 0.15s ease,
            transform 0.25s ease;
    }

    .sync-icon-btn:hover,
    .deploy-icon-btn:hover,
    .deploy-icon-btn.active {
        color: var(--text-main);
        background: rgba(148, 163, 184, 0.12);
    }

    :global(html.dark) .sync-icon-btn:hover,
    :global(html.dark) .deploy-icon-btn:hover,
    :global(html.dark) .deploy-icon-btn.active {
        background: rgba(255, 255, 255, 0.1);
    }

    .sync-icon-btn:active svg {
        transform: rotate(180deg);
    }

    .sync-git-tooltip-wrap .custom-tooltip,
    .deploy-tooltip-wrap .custom-tooltip {
        position: absolute;
        bottom: -32px;
        left: 50%;
        transform: translateX(-50%) translateY(4px);
        background: rgba(15, 23, 42, 0.92);
        color: #f8fafc;
        padding: 0.25rem 0.55rem;
        border-radius: var(--radius-sm, 6px);
        font-size: 0.725rem;
        font-weight: 500;
        white-space: nowrap;
        pointer-events: none;
        opacity: 0;
        visibility: hidden;
        transition:
            opacity 0.15s ease,
            transform 0.15s ease;
        box-shadow: 0 4px 12px rgba(0, 0, 0, 0.2);
        z-index: 50;
    }

    :global(html.dark) .sync-git-tooltip-wrap .custom-tooltip,
    :global(html.dark) .deploy-tooltip-wrap .custom-tooltip {
        background: rgba(30, 41, 59, 0.95);
        border: 1px solid rgba(255, 255, 255, 0.1);
    }

    .sync-git-tooltip-wrap:hover .custom-tooltip,
    .deploy-tooltip-wrap:hover .custom-tooltip {
        opacity: 1;
        visibility: visible;
        transform: translateX(-50%) translateY(0);
    }

    .deploy-dropdown-wrapper {
        position: relative;
    }

    .deploy-menu-popover {
        position: absolute;
        top: calc(100% + 8px);
        right: 0;
        min-width: 220px;
        background: rgba(255, 255, 255, 0.96);
        -webkit-backdrop-filter: blur(24px);
        backdrop-filter: blur(24px);
        border: 1px solid rgba(220, 210, 235, 0.85);
        border-radius: var(--radius-lg);
        box-shadow: none;
        padding: 0.45rem;
        z-index: 100;
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
        animation: fadeInDropdown 0.15s ease-out;
    }

    @keyframes fadeInDropdown {
        from {
            opacity: 0;
            transform: translateY(-4px);
        }
        to {
            opacity: 1;
            transform: translateY(0);
        }
    }

    .deploy-menu-header {
        font-size: 0.68rem;
        font-weight: 600;
        text-transform: uppercase;
        letter-spacing: 0.05em;
        color: var(--text-sub);
        padding: 0.35rem 0.65rem 0.2rem;
    }

    .deploy-menu-item {
        display: flex;
        align-items: center;
        justify-content: space-between;
        width: 100%;
        padding: 0.55rem 0.75rem;
        border-radius: var(--radius-md);
        border: none;
        background: transparent;
        cursor: pointer;
        font-size: 0.85rem;
        font-weight: 600;
        color: var(--text-main);
        transition: all 0.15s ease;
    }

    .deploy-menu-item:hover {
        background: rgba(99, 102, 241, 0.08);
        color: var(--accent-coral);
    }

    .menu-item-left {
        display: flex;
        align-items: center;
        gap: 0.55rem;
    }

    .menu-item-dot {
        width: 8px;
        height: 8px;
        border-radius: 50%;
        background: var(--text-sub);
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

    .deploy-menu-item:hover .menu-item-arrow {
        transform: translateX(2px);
        color: var(--accent-coral);
    }

    .deploy-menu-item.disabled {
        opacity: 0.55;
        cursor: not-allowed;
    }

    .deploy-menu-item.disabled:hover {
        background: transparent;
        color: var(--text-main);
    }

    .menu-item-meta {
        display: flex;
        flex-direction: column;
        align-items: flex-start;
        text-align: left;
    }

    .menu-item-reason {
        font-size: 0.675rem;
        color: var(--text-sub);
        font-weight: 500;
        max-width: 140px;
        white-space: nowrap;
        overflow: hidden;
        text-overflow: ellipsis;
    }

    .lock-icon {
        color: var(--text-sub);
        flex-shrink: 0;
    }


    /* Repo Context Strip: Compact single-line pill bar */
    .repo-meta-strip {
        display: flex;
        align-items: center;
        flex-wrap: nowrap;
        gap: 0.4rem;
        padding: 0;
        margin: -0.2rem 0 0 0;
        background: transparent;
        border: none;
        box-shadow: none;
        overflow-x: auto;
        scrollbar-width: none;
        -ms-overflow-style: none;
        flex-shrink: 0;
    }

    .repo-meta-strip::-webkit-scrollbar {
        display: none;
    }

    .meta-pill {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
        padding: 0.15rem 0.5rem;
        border-radius: var(--radius-pill, 9999px);
        background: rgba(100, 116, 139, 0.08);
        border: 1px solid rgba(100, 116, 139, 0.16);
        font-size: 0.7rem;
        cursor: pointer;
        color: var(--text-muted);
        transition: all 0.15s ease;
        white-space: nowrap;
        line-height: 1.2;
        margin: 0;
        text-align: left;
        text-decoration: none;
    }

    .meta-context-wrap {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
    }

    .meta-provider-icon {
        flex-shrink: 0;
        color: var(--text-muted);
        transition: color 0.15s ease;
    }

    .meta-pill:hover .meta-provider-icon {
        color: var(--text-main);
    }

    .meta-external-icon {
        flex-shrink: 0;
        opacity: 0.55;
        transition: opacity 0.15s ease, transform 0.15s ease;
    }

    .meta-pill:hover .meta-external-icon {
        opacity: 0.95;
        transform: translate(1px, -1px);
    }

    :global(html.dark) .meta-pill {
        background: rgba(255, 255, 255, 0.04);
        border-color: rgba(255, 255, 255, 0.09);
    }

    .meta-pill:hover {
        background: rgba(100, 116, 139, 0.15);
        border-color: rgba(100, 116, 139, 0.3);
        color: var(--text-main);
    }

    :global(html.dark) .meta-pill:hover {
        background: rgba(255, 255, 255, 0.08);
        border-color: rgba(255, 255, 255, 0.16);
    }

    .meta-k {
        font-weight: 700;
        font-size: 0.65rem;
        text-transform: uppercase;
        color: var(--text-sub);
        letter-spacing: 0.05em;
    }


    .meta-v {
        font-weight: 500;
        color: var(--text-main);
        max-width: 200px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
    }

    .meta-c {
        font-family: var(--font-mono);
        color: var(--text-muted);
        font-size: 0.7rem;
        max-width: 140px;
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        background: transparent;
        padding: 0;
    }

    .copied-indicator {
        font-size: 0.65rem;
        font-weight: 600;
        color: #10b981;
        margin-left: 0.15rem;
        animation: fadeIn 0.15s ease-out;
    }

    @keyframes fadeIn {
        from {
            opacity: 0;
            transform: scale(0.9);
        }
        to {
            opacity: 1;
            transform: scale(1);
        }
    }


    @media (max-width: 860px) {
        .canvas-flow {
            height: 100%;
            max-height: 100%;
            min-height: 0;
            overflow: hidden;
            padding-bottom: 0;
        }
    }
</style>
