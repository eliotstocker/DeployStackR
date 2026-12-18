<script lang="ts">
    import {onMount} from 'svelte';
    import {interpolatePluginTemplate} from '../../lib/pluginPointer';
    import {pluginStore, type ActivePluginView} from '../../lib/plugins.svelte';
    import PluginBlockRenderer from './PluginBlockRenderer.svelte';

    type Props = {
        active: ActivePluginView;
        onClose: () => void;
    };

    let {active, onClose}: Props = $props();

    let mergedPlugins = $derived(
        pluginStore.mergePlugins(active.ctx.entityKind, active.ctx.entityKey, active.ctx.basePlugins)
    );

    let contextVars = $derived({
        service: active.ctx.service || '',
        environment: active.ctx.environment || '',
        version: active.ctx.version || '',
    });

    let resolvedTitle = $derived(
        interpolatePluginTemplate(active.view.title, active.plugin.id, mergedPlugins, contextVars)
    );

    let progress = $derived(pluginStore.getProgress(active.plugin.id, active.ctx.service || ''));

    function handleKeydown(e: KeyboardEvent) {
        if(e.key === 'Escape') {
            onClose();
        }
    }

    onMount(() => {
        window.addEventListener('keydown', handleKeydown);
        return () => window.removeEventListener('keydown', handleKeydown);
    });
</script>

<div
    class="plugin-modal-backdrop"
    role="presentation"
    onclick={e => {
        if(e.target === e.currentTarget) {
            onClose();
        }
    }}
>
    <div class="plugin-modal-card" role="dialog" aria-modal="true" aria-label={resolvedTitle}>
        <header class="plugin-modal-header">
            <div class="plugin-modal-title-wrap">
                <h2 class="plugin-modal-title">{resolvedTitle}</h2>
                <span class="plugin-attribution-pill" title="Provided by plugin {active.plugin.id}">
                    Plugin: {active.plugin.name}
                </span>
            </div>
            <div class="plugin-modal-actions">
                {#if active.view.load_action}
                    <button
                        type="button"
                        class="plugin-refresh-btn"
                        disabled={active.loading}
                        onclick={() => pluginStore.loadViewAction(active)}
                    >
                        {active.loading ? 'Loading...' : 'Refresh'}
                    </button>
                {/if}
                <button type="button" class="plugin-close-btn" onclick={onClose} aria-label="Close modal">
                    ✕
                </button>
            </div>
        </header>

        <div class="plugin-modal-body">
            {#if active.loading}
                <div class="plugin-view-loading">
                    <div class="spinner-sm"></div>
                    <span>{progress?.message || `Running ${active.plugin.name}...`}</span>
                </div>
            {/if}

            {#if active.error}
                <div class="plugin-view-error" role="alert">{active.error}</div>
            {/if}

            <PluginBlockRenderer
                plugin={active.plugin}
                blocks={active.view.blocks || []}
                plugins={mergedPlugins}
                {contextVars}
                ctx={active.ctx}
            />
        </div>
    </div>
</div>

<style>
    .plugin-modal-backdrop {
        position: fixed;
        inset: 0;
        background: rgba(15, 23, 42, 0.45);
        -webkit-backdrop-filter: blur(4px);
        backdrop-filter: blur(4px);
        display: flex;
        align-items: center;
        justify-content: center;
        padding: 1.5rem;
        z-index: 1200;
    }

    .plugin-modal-card {
        width: min(760px, 100%);
        max-height: 85vh;
        display: flex;
        flex-direction: column;
        background: var(--glass-bg-active, #ffffff);
        border: 1px solid rgba(148, 163, 184, 0.25);
        border-radius: 16px;
        box-shadow: 0 20px 50px rgba(15, 23, 42, 0.22);
        overflow: hidden;
    }

    :global(html.dark) .plugin-modal-card {
        background: #0f172a;
        border-color: rgba(255, 255, 255, 0.14);
    }

    .plugin-modal-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 1rem;
        padding: 1rem 1.25rem;
        border-bottom: 1px solid rgba(148, 163, 184, 0.18);
    }

    .plugin-modal-title-wrap {
        display: flex;
        align-items: center;
        gap: 0.6rem;
        flex-wrap: wrap;
        min-width: 0;
    }

    .plugin-modal-title {
        margin: 0;
        font-size: 1.05rem;
        font-weight: 700;
        color: var(--text-main, #0f172a);
    }

    .plugin-attribution-pill {
        font-size: 0.7rem;
        font-weight: 600;
        padding: 0.15rem 0.55rem;
        border-radius: 9999px;
        background: rgba(99, 102, 241, 0.12);
        color: #4f46e5;
    }

    :global(html.dark) .plugin-attribution-pill {
        color: #a5b4fc;
    }

    .plugin-modal-actions {
        display: flex;
        align-items: center;
        gap: 0.5rem;
    }

    .plugin-refresh-btn {
        border: 1px solid rgba(148, 163, 184, 0.3);
        background: transparent;
        color: var(--text-main, #0f172a);
        border-radius: 9999px;
        padding: 0.28rem 0.75rem;
        font-size: 0.76rem;
        font-weight: 600;
        cursor: pointer;
    }

    .plugin-close-btn {
        border: none;
        background: transparent;
        color: var(--text-muted, #64748b);
        font-size: 1rem;
        cursor: pointer;
        padding: 0.25rem 0.45rem;
        border-radius: 8px;
    }

    .plugin-modal-body {
        padding: 1.15rem 1.25rem;
        overflow-y: auto;
        display: flex;
        flex-direction: column;
        gap: 0.85rem;
    }

    .plugin-view-loading {
        display: flex;
        align-items: center;
        gap: 0.6rem;
        font-size: 0.82rem;
        color: var(--text-muted, #64748b);
    }

    .plugin-view-error {
        padding: 0.65rem 0.85rem;
        border-radius: 10px;
        background: rgba(239, 68, 68, 0.12);
        color: #dc2626;
        font-size: 0.82rem;
    }

    .spinner-sm {
        width: 16px;
        height: 16px;
        border: 2px solid rgba(99, 102, 241, 0.2);
        border-top-color: var(--accent-coral, #f43f5e);
        border-radius: 50%;
        animation: spin 0.8s linear infinite;
    }

    @keyframes spin {
        from { transform: rotate(0deg); }
        to { transform: rotate(360deg); }
    }
</style>
