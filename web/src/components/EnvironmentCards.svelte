<script lang="ts">
    import type {
        ServiceResponse,
        EnvironmentView,
        ClusterStatus,
        TargetMismatch,
    } from '../types';
    import UserAvatar from './UserAvatar.svelte';
    import PluginCell from './plugins/PluginCell.svelte';
    import PluginIcon from './plugins/PluginIcon.svelte';
    import {pluginStore, entityKeyFor} from '../lib/plugins.svelte';
    import {
        getEnvBadgeClass,
        formatShortVersion as formatCleanVersion,
    } from '../lib/envPriority';
    import {formatRelative} from '../lib/format';

    type EnvStatusState = {
        key: 'ready' | 'deploying' | 'pending' | 'failed';
        label: string;
        tooltip: string;
    };

    type Props = {
        service: ServiceResponse;
        sortedEnvs: [string, EnvironmentView][];
        liveClusterStatuses: Record<string, ClusterStatus>;
        hoveredEnv: string | null;
        onHoverEnv: (envName: string | null) => void;
        onRollback: (envName: string) => void;
        onEmbed: (envName: string) => void;
    };

    let {
        service,
        sortedEnvs,
        liveClusterStatuses,
        hoveredEnv,
        onHoverEnv,
        onRollback,
        onEmbed,
    }: Props = $props();

    let openEnvKebab = $state<string | null>(null);
    let envBadgeSlots = $derived(pluginStore.getSlots('environment.card.badge'));
    let envMenuSlots = $derived(pluginStore.getSlots('environment.card.menu'));

    const STATUS_MAP: Record<string, {key: EnvStatusState['key']; label: string; fallback: string}> = {
        ready: {key: 'ready', label: 'Ready', fallback: 'All replicas ready'},
        progressing: {key: 'deploying', label: 'Deploying', fallback: 'Rollout in progress'},
        pending: {key: 'pending', label: 'Pending', fallback: 'Waiting for GitOps rollout to start'},
        degraded: {key: 'failed', label: 'Failed', fallback: 'Deployment degraded or failed'},
        error: {key: 'failed', label: 'Failed', fallback: 'Deployment degraded or failed'},
        not_found: {key: 'failed', label: 'Failed', fallback: 'Deployment degraded or failed'},
    };

    function getClusterStatus(envName: string, envView: EnvironmentView): ClusterStatus | undefined {
        return liveClusterStatuses[envName] || envView.cluster_status;
    }

    function getEnvStatus(envName: string, envView: EnvironmentView): EnvStatusState | null {
        if(envView.pending_pr) {
            return {
                key: 'pending',
                label: 'Pending',
                tooltip: `PR #${envView.pending_pr.pr_number || 'open'} pending for ${envView.pending_pr.target_version}`,
            };
        }

        const cs = getClusterStatus(envName, envView);
        if(!cs) {
            return null;
        }

        const meta = STATUS_MAP[cs.status];
        if(!meta) {
            return null;
        }
        return {
            key: meta.key,
            label: meta.label,
            tooltip: cs.message || meta.fallback,
        };
    }

    function formatMismatchTooltip(m: TargetMismatch): string {
        const lines = m.values.map(v => `${v.path}: ${v.value}`);
        return `Target values are not aligned:\n${lines.join('\n')}`;
    }

    function handleWindowClick(e: MouseEvent) {
        const target = e.target as HTMLElement | null;
        if(openEnvKebab && !target?.closest('.env-kebab-wrapper')) {
            openEnvKebab = null;
        }
    }

    function toggleEnvKebab(envName: string, e: MouseEvent) {
        e.stopPropagation();
        openEnvKebab = openEnvKebab === envName ? null : envName;
    }

    function triggerRollback(envName: string, e: MouseEvent) {
        e.stopPropagation();
        openEnvKebab = null;
        onRollback(envName);
    }

    function triggerEmbed(envName: string, e: MouseEvent) {
        e.stopPropagation();
        openEnvKebab = null;
        onEmbed(envName);
    }
</script>

<svelte:window onclick={handleWindowClick}/>

<section class="env-section">
    <div class="section-title-row">
        <h2 class="section-heading">Active Environments</h2>
        <span class="count-pill">{Object.keys(service.environments || {}).length} configured</span>
    </div>

    <div class="env-panes-grid">
        {#each sortedEnvs as [envName, envView]}
            {@const st = getEnvStatus(envName, envView)}
            {@const cs = getClusterStatus(envName, envView)}
            {@const mergedEnvPlugins = pluginStore.mergePlugins('environment', entityKeyFor('environment', service.service, envName), envView.plugins)}
            <div
                class="floating-pane env-card-pane {getEnvBadgeClass(envName)}"
                class:is-hovered={hoveredEnv === envName}
                class:has-open-menu={openEnvKebab === envName}
                role="group"
                aria-label="{envName} environment"
                onmouseenter={onHoverEnv.bind(null, envName)}
                onmouseleave={onHoverEnv.bind(null, null)}
            >
                <div class="env-card-header">
                    <div class="env-badge-title">
                        <span class="status-dot {getEnvBadgeClass(envName)}"></span>
                        <span class="env-title">{envName}</span>
                    </div>
                    <div class="env-header-actions">
                        {#if st}
                            <span class="env-status-pill {st.key}" title={st.tooltip}>
                                <span class="status-pill-dot"></span>
                                <span class="status-pill-text">{st.label}</span>
                            </span>
                        {/if}

                        <span
                            class="strategy-badge"
                            class:pr={envView.write_strategy === 'pull_request'}
                        >
                            {envView.write_strategy === 'pull_request' ? 'PR' : 'Direct'}
                        </span>

                        <div class="kebab-wrapper env-kebab-wrapper">
                            <button
                                class="kebab-btn env-kebab-btn"
                                class:active={openEnvKebab === envName}
                                onclick={toggleEnvKebab.bind(null, envName)}
                                type="button"
                                aria-label="Options for {envName}"
                                title="Environment options"
                            >
                                <svg width="15" height="15" viewBox="0 0 24 24" fill="currentColor">
                                    <circle cx="12" cy="12" r="2"></circle>
                                    <circle cx="12" cy="5" r="2"></circle>
                                    <circle cx="12" cy="19" r="2"></circle>
                                </svg>
                            </button>

                            {#if openEnvKebab === envName}
                                <div class="kebab-dropdown env-kebab-dropdown">
                                    <button
                                        class="kebab-item"
                                        type="button"
                                        onclick={triggerRollback.bind(null, envName)}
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
                                            <polyline points="1 4 1 10 7 10"></polyline>
                                            <path d="M3.51 15a9 9 0 1 0 2.13-9.36L1 10"></path>
                                        </svg>
                                        <span>Rollback</span>
                                    </button>
                                    <button
                                        class="kebab-item"
                                        type="button"
                                        onclick={triggerEmbed.bind(null, envName)}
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
                                            <polyline points="16 18 22 12 16 6"></polyline>
                                            <polyline points="8 6 2 12 8 18"></polyline>
                                        </svg>
                                        <span>Embed Widget</span>
                                    </button>
                                    {#if envMenuSlots.length > 0}
                                        <div class="kebab-divider"></div>
                                        {#each envMenuSlots as {plugin, slot}}
                                            <button
                                                class="kebab-item"
                                                type="button"
                                                title={`Provided by ${plugin.name}`}
                                                onclick={e => {
                                                    e.stopPropagation();
                                                    openEnvKebab = null;
                                                    pluginStore.trigger(plugin, slot.on_click, {
                                                        entityKind: 'environment',
                                                        entityKey: entityKeyFor('environment', service.service, envName),
                                                        service: service.service,
                                                        environment: envName,
                                                        version: envView.active_version,
                                                        basePlugins: envView.plugins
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
                </div>

                <div class="active-version-display">
                    <span class="version-value" title={envView.active_version}>
                        {formatCleanVersion(envView.active_version)}
                    </span>
                    {#if cs}
                        <span
                            class="cluster-replicas-count {cs.status}"
                            title={cs.message || cs.status}
                        >
                            {cs.ready_replicas}/{cs.desired_replicas} pods
                        </span>
                    {/if}
                    {#if envView.pr_number}
                        <span class="pr-pill">#{envView.pr_number}</span>
                    {/if}
                    {#if envView.target_mismatch}
                        <span
                            class="mismatch-pill"
                            title={formatMismatchTooltip(envView.target_mismatch)}
                        >
                            <svg
                                width="11"
                                height="11"
                                viewBox="0 0 24 24"
                                fill="none"
                                stroke="currentColor"
                                stroke-width="2.4"
                                stroke-linecap="round"
                                stroke-linejoin="round"
                                aria-hidden="true"
                            >
                                <path d="M10.29 3.86L1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0z"></path>
                                <line x1="12" y1="9" x2="12" y2="13"></line>
                                <line x1="12" y1="17" x2="12.01" y2="17"></line>
                            </svg>
                            <span>Targets misaligned</span>
                        </span>
                    {/if}
                    {#if envView.pending_pr}
                        {#if envView.pending_pr.pr_url}
                            <a
                                href={envView.pending_pr.pr_url}
                                target="_blank"
                                rel="noopener noreferrer"
                                class="pending-pill is-link"
                                title="Open PR #{envView.pending_pr.pr_number || ''} on GitHub"
                                onclick={e => e.stopPropagation()}
                            >
                                <span class="pending-pill-ring"></span>
                                <span>PR #{envView.pending_pr.pr_number || 'open'} pending</span>
                                <svg
                                    class="pending-pill-popout"
                                    width="11"
                                    height="11"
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
                            </a>
                        {:else}
                            <span
                                class="pending-pill"
                                title="Deploy PR #{envView.pending_pr.pr_number || ''} open for {envView.pending_pr.target_version}"
                            >
                                <span class="pending-pill-ring"></span>
                                <span>PR #{envView.pending_pr.pr_number || 'open'} pending</span>
                            </span>
                        {/if}
                    {/if}
                    {#each envBadgeSlots as {plugin, slot}}
                        <PluginCell
                            {plugin}
                            {slot}
                            plugins={mergedEnvPlugins}
                            contextVars={{service: service.service, environment: envName, version: envView.active_version}}
                            ctx={{
                                entityKind: 'environment',
                                entityKey: entityKeyFor('environment', service.service, envName),
                                service: service.service,
                                environment: envName,
                                version: envView.active_version,
                                basePlugins: envView.plugins
                            }}
                        />
                    {/each}
                </div>

                <div class="env-meta-details">
                    <div class="meta-item">
                        <UserAvatar name={envView.deployed_by} size={15}/>
                        <span class="meta-val author">{envView.deployed_by || 'system'}</span>
                        <span class="dot">•</span>
                        <span class="meta-val time">{formatRelative(envView.last_deployed)}</span>
                    </div>
                    <div class="meta-item file-item">
                        <code class="meta-code" title={envView.target_file}>{envView.target_file}</code>
                    </div>
                </div>
            </div>
        {/each}
    </div>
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

    /* Active Environments Section */
    .env-section {
        display: flex;
        flex-direction: column;
        gap: 0.45rem;
        flex-shrink: 0;
    }

    .section-title-row {
        display: flex;
        align-items: center;
        gap: 0.5rem;
        padding: 0 0.15rem;
    }

    .section-heading {
        margin: 0;
        font-size: 1rem;
        font-weight: 600;
        letter-spacing: -0.015em;
        color: var(--text-main);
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

    .env-panes-grid {
        display: grid;
        grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
        gap: 0.65rem;
    }

    .env-panes-grid:has(.env-card-pane:hover) .env-card-pane:not(:hover) {
        opacity: 0.65;
    }

    .env-card-pane {
        padding: 0.6rem 0.85rem;
        display: flex;
        flex-direction: column;
        gap: 0.3rem;
        position: relative;
        overflow: hidden;
        cursor: default;
        transition:
            transform 0.2s ease,
            opacity 0.2s ease;
    }

    .env-card-pane.has-open-menu,
    .env-card-pane:has(.env-kebab-dropdown) {
        overflow: visible;
        z-index: 50;
    }

    .env-card-pane:hover {
        transform: translateY(-2px);
        opacity: 1 !important;
    }

    .env-card-pane::before {
        content: "";
        position: absolute;
        inset: 0;
        border-radius: inherit;
        pointer-events: none;
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(148, 163, 184, 0.15) 0%,
            transparent 100%
        );
        transition: opacity 0.2s ease;
    }

    .env-card-pane.badge-prod::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(16, 185, 129, 0.22) 0%,
            transparent 100%
        );
    }

    .env-card-pane.badge-preprod::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(245, 158, 11, 0.22) 0%,
            transparent 100%
        );
    }

    .env-card-pane.badge-staging::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(59, 130, 246, 0.22) 0%,
            transparent 100%
        );
    }

    .env-card-pane.badge-dev::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(100, 116, 139, 0.16) 0%,
            transparent 100%
        );
    }

    .env-card-pane.badge-default::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(139, 92, 246, 0.22) 0%,
            transparent 100%
        );
    }

    :global(html.dark) .env-card-pane.badge-prod::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(16, 185, 129, 0.28) 0%,
            transparent 100%
        );
    }

    :global(html.dark) .env-card-pane.badge-preprod::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(245, 158, 11, 0.28) 0%,
            transparent 100%
        );
    }

    :global(html.dark) .env-card-pane.badge-staging::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(59, 130, 246, 0.28) 0%,
            transparent 100%
        );
    }

    :global(html.dark) .env-card-pane.badge-dev::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(148, 163, 184, 0.2) 0%,
            transparent 100%
        );
    }

    :global(html.dark) .env-card-pane.badge-default::before {
        background: radial-gradient(
            ellipse 100% 80% at 50% 0%,
            rgba(139, 92, 246, 0.28) 0%,
            transparent 100%
        );
    }

    .env-card-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
    }

    .env-header-actions {
        display: flex;
        align-items: center;
        gap: 0.35rem;
    }

    .env-kebab-btn {
        width: 24px;
        height: 24px;
        padding: 0;
    }

    .env-kebab-dropdown {
        right: 0;
        top: calc(100% + 4px);
        min-width: 135px;
        z-index: 70;
    }

    .env-badge-title {
        display: flex;
        align-items: center;
        gap: 0.45rem;
    }

    .status-dot {
        width: 7px;
        height: 7px;
        border-radius: 50%;
        background: #10b981;
        flex-shrink: 0;
        box-shadow: none;
        transition: background-color 0.2s ease;
    }

    .env-card-pane.badge-prod .status-dot,
    .status-dot.badge-prod {
        background: #10b981;
    }

    .env-card-pane.badge-preprod .status-dot,
    .status-dot.badge-preprod {
        background: #f59e0b;
    }

    .env-card-pane.badge-staging .status-dot,
    .status-dot.badge-staging {
        background: #3b82f6;
    }

    .env-card-pane.badge-dev .status-dot,
    .status-dot.badge-dev {
        background: #64748b;
    }

    .env-card-pane.badge-default .status-dot,
    .status-dot.badge-default {
        background: #8b5cf6;
    }

    .env-title {
        font-size: 0.85rem;
        font-weight: 600;
        letter-spacing: 0.04em;
        text-transform: uppercase;
        color: var(--text-main);
    }

    .strategy-badge {
        font-size: 0.68rem;
        font-weight: 600;
        color: var(--text-muted);
        background: rgba(255, 255, 255, 0.8);
        border: 1px solid rgba(220, 210, 235, 0.6);
        padding: 0.15rem 0.45rem;
        border-radius: var(--radius-pill);
    }

    .strategy-badge.pr {
        color: #7c3aed;
        background: rgba(237, 233, 254, 0.7);
        border-color: rgba(196, 181, 253, 0.7);
    }

    .active-version-display {
        display: flex;
        align-items: baseline;
        gap: 0.45rem;
        padding: 0.1rem 0;
    }

    .version-value {
        font-size: 1.35rem;
        font-weight: 600;
        font-family: var(--font-mono);
        color: var(--text-main);
        letter-spacing: -0.02em;
        line-height: 1.2;
    }

    .pr-pill {
        background: rgba(237, 233, 254, 0.9);
        color: #6d28d9;
        font-family: var(--font-mono);
        font-size: 0.72rem;
        font-weight: 600;
        padding: 0.1rem 0.4rem;
        border-radius: var(--radius-pill);
    }

    .env-meta-details {
        display: flex;
        flex-direction: column;
        gap: 0.25rem;
        font-size: 0.75rem;
        color: var(--text-muted);
        padding-top: 0.45rem;
    }

    .meta-item {
        display: flex;
        align-items: center;
        gap: 0.35rem;
        overflow: hidden;
    }

    .meta-val.author {
        font-weight: 600;
        color: var(--text-main);
    }

    .dot {
        color: var(--text-sub);
    }

    .meta-code {
        font-family: var(--font-mono);
        font-size: 0.7rem;
        background: rgba(240, 235, 248, 0.7);
        padding: 0.1rem 0.35rem;
        border-radius: 4px;
        color: var(--text-main);
        overflow: hidden;
        text-overflow: ellipsis;
        white-space: nowrap;
        max-width: 100%;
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

    @keyframes pendingRingPulse {
        0%, 100% {
            opacity: 1;
            transform: scale(1);
        }
        50% {
            opacity: 0.4;
            transform: scale(0.85);
        }
    }

    .pending-pill {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
        font-size: 0.68rem;
        font-weight: 600;
        color: #d97706;
        background: #fef3c7;
        padding: 0.15rem 0.5rem;
        border-radius: var(--radius-pill);
        border: 1px solid rgba(245, 158, 11, 0.3);
        animation: fadeInHighlight 0.2s ease-out;
    }

    :global(html.dark) .pending-pill {
        color: #fbbf24;
        background: rgba(245, 158, 11, 0.15);
        border-color: rgba(245, 158, 11, 0.35);
    }

    .mismatch-pill {
        display: inline-flex;
        align-items: center;
        gap: 0.3rem;
        font-size: 0.68rem;
        font-weight: 600;
        color: #b45309;
        background: #fef3c7;
        padding: 0.15rem 0.5rem;
        border-radius: var(--radius-pill);
        border: 1px solid rgba(245, 158, 11, 0.35);
        cursor: help;
    }

    :global(html.dark) .mismatch-pill {
        color: #fbbf24;
        background: rgba(245, 158, 11, 0.15);
        border-color: rgba(245, 158, 11, 0.35);
    }

    .pending-pill.is-link {
        text-decoration: none;
        cursor: pointer;
        transition: background 0.15s ease, border-color 0.15s ease, color 0.15s ease;
    }

    .pending-pill.is-link:hover {
        background: #fde68a;
        border-color: rgba(245, 158, 11, 0.6);
        color: #b45309;
    }

    :global(html.dark) .pending-pill.is-link:hover {
        background: rgba(245, 158, 11, 0.25);
        border-color: rgba(245, 158, 11, 0.55);
        color: #fcd34d;
    }

    .pending-pill-popout {
        flex-shrink: 0;
        opacity: 0.75;
        transition: transform 0.15s ease, opacity 0.15s ease;
    }

    .pending-pill.is-link:hover .pending-pill-popout {
        opacity: 1;
        transform: translate(1px, -1px);
    }

    .pending-pill-ring {
        width: 7px;
        height: 7px;
        border-radius: 50%;
        border: 2px solid #f59e0b;
        background: transparent;
        animation: pendingRingPulse 2s infinite ease-in-out;
    }

    .env-status-pill {
        display: inline-flex;
        align-items: center;
        gap: 0.35rem;
        font-size: 0.65rem;
        font-weight: 600;
        line-height: 1;
        padding: 0.2rem 0.5rem;
        border-radius: var(--radius-pill);
        letter-spacing: 0.01em;
    }

    .env-status-pill .status-pill-dot {
        width: 6px;
        height: 6px;
        border-radius: 50%;
        background: currentColor;
    }

    .env-status-pill.ready {
        color: #059669;
        background: rgba(16, 185, 129, 0.12);
        border: 1px solid rgba(16, 185, 129, 0.25);
    }

    :global(html.dark) .env-status-pill.ready {
        color: #34d399;
        background: rgba(16, 185, 129, 0.15);
        border-color: rgba(16, 185, 129, 0.35);
    }

    .env-status-pill.deploying {
        color: #d97706;
        background: rgba(245, 158, 11, 0.12);
        border: 1px solid rgba(245, 158, 11, 0.3);
    }

    :global(html.dark) .env-status-pill.deploying {
        color: #fbbf24;
        background: rgba(245, 158, 11, 0.15);
        border-color: rgba(245, 158, 11, 0.35);
    }

    .env-status-pill.deploying .status-pill-dot {
        animation: statusDotPulse 1.8s infinite ease-in-out;
    }

    .env-status-pill.pending {
        color: #4f46e5;
        background: rgba(99, 102, 241, 0.12);
        border: 1px solid rgba(99, 102, 241, 0.25);
    }

    :global(html.dark) .env-status-pill.pending {
        color: #818cf8;
        background: rgba(99, 102, 241, 0.15);
        border-color: rgba(99, 102, 241, 0.35);
    }

    .env-status-pill.pending .status-pill-dot {
        background: #6366f1;
    }

    .env-status-pill.failed {
        color: #dc2626;
        background: rgba(239, 68, 68, 0.12);
        border: 1px solid rgba(239, 68, 68, 0.25);
    }

    :global(html.dark) .env-status-pill.failed {
        color: #f87171;
        background: rgba(239, 68, 68, 0.15);
        border-color: rgba(239, 68, 68, 0.35);
    }

    @keyframes statusDotPulse {
        0%, 100% {
            opacity: 1;
            transform: scale(1);
        }
        50% {
            opacity: 0.35;
            transform: scale(0.8);
        }
    }

    .cluster-replicas-count {
        font-size: 0.72rem;
        font-weight: 600;
        font-family: var(--font-mono);
        color: var(--text-muted);
        padding: 0.12rem 0.38rem;
        background: rgba(0, 0, 0, 0.04);
        border-radius: 4px;
        align-self: center;
    }

    :global(html.dark) .cluster-replicas-count {
        background: rgba(255, 255, 255, 0.06);
    }

    .cluster-replicas-count.progressing {
        color: #d97706;
    }

    .cluster-replicas-count.pending {
        color: #8b5cf6;
    }

    :global(html.dark) .cluster-replicas-count.progressing {
        color: #fbbf24;
    }

    :global(html.dark) .cluster-replicas-count.pending {
        color: #c084fc;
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

    .pr-pill:hover {
        text-decoration: underline;
        filter: brightness(0.95);
    }

    :global(html.dark) .pr-pill:hover {
        background: rgba(147, 51, 234, 0.35);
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

    @media (max-width: 860px) {
        .env-section {
            overflow: hidden;
            margin-left: -0.25rem;
            margin-right: -0.25rem;
            padding: 0 0.25rem;
        }

        .env-panes-grid {
            display: flex;
            flex-direction: row;
            flex-wrap: nowrap;
            overflow-x: auto;
            overflow-y: hidden;
            gap: 0.75rem;
            padding-bottom: 0.4rem;
            -webkit-overflow-scrolling: touch;
            scroll-snap-type: x mandatory;
            scrollbar-width: none;
            -ms-overflow-style: none;
        }

        .env-panes-grid::-webkit-scrollbar {
            display: none;
        }

        .env-card-pane {
            flex: 0 0 240px;
            min-width: 240px;
            max-width: 260px;
            scroll-snap-align: start;
        }
    }
</style>
