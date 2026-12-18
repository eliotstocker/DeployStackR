<script lang="ts">
    import {interpolatePluginTemplate} from '../../lib/pluginPointer';
    import {pluginStore, type ActivePluginView} from '../../lib/plugins.svelte';
    import PluginBlockRenderer from './PluginBlockRenderer.svelte';

    type Props = {
        active: ActivePluginView;
        mode?: 'inline' | 'overlay';
        onClose: () => void;
    };

    let {active, mode = 'inline', onClose}: Props = $props();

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
</script>

{#if mode === 'overlay'}
    <div
        class="plugin-drawer-backdrop"
        role="presentation"
        onclick={e => {
            if(e.target === e.currentTarget) {
                onClose();
            }
        }}
    >
        <aside class="plugin-drawer-overlay" aria-label={resolvedTitle}>
            <header class="plugin-drawer-header">
                <div class="plugin-drawer-title-wrap">
                    <h2 class="plugin-drawer-title">{resolvedTitle}</h2>
                    <span class="plugin-attribution-pill">Plugin: {active.plugin.name}</span>
                </div>
                <button type="button" class="plugin-drawer-close" onclick={onClose} aria-label="Close drawer">✕</button>
            </header>
            <div class="plugin-drawer-body">
                {#if active.loading}
                    <div class="plugin-drawer-loading">{progress?.message || `Loading ${active.plugin.name}...`}</div>
                {/if}
                {#if active.error}
                    <div class="plugin-drawer-error" role="alert">{active.error}</div>
                {/if}
                <PluginBlockRenderer
                    plugin={active.plugin}
                    blocks={active.view.blocks || []}
                    plugins={mergedPlugins}
                    {contextVars}
                    ctx={active.ctx}
                />
            </div>
        </aside>
    </div>
{:else}
    <div class="plugin-drawer-inline">
        <header class="plugin-drawer-header">
            <div class="plugin-drawer-title-wrap">
                <h3 class="plugin-drawer-title">{resolvedTitle}</h3>
                <span class="plugin-attribution-pill">Plugin: {active.plugin.name}</span>
            </div>
            <div class="plugin-drawer-actions">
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
                <button type="button" class="plugin-drawer-close" onclick={onClose} aria-label="Close drawer">Close</button>
            </div>
        </header>
        <div class="plugin-drawer-body">
            {#if active.loading}
                <div class="plugin-drawer-loading">{progress?.message || `Loading ${active.plugin.name}...`}</div>
            {/if}
            {#if active.error}
                <div class="plugin-drawer-error" role="alert">{active.error}</div>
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
{/if}

<style>
    .plugin-drawer-backdrop {
        position: fixed;
        inset: 0;
        background: rgba(15, 23, 42, 0.45);
        -webkit-backdrop-filter: blur(4px);
        backdrop-filter: blur(4px);
        display: flex;
        justify-content: flex-end;
        z-index: 1200;
    }

    .plugin-drawer-overlay {
        width: min(520px, 100vw);
        height: 100%;
        background: var(--glass-bg-active, #ffffff);
        border-left: 1px solid rgba(148, 163, 184, 0.25);
        display: flex;
        flex-direction: column;
        box-shadow: -16px 0 40px rgba(15, 23, 42, 0.2);
    }

    :global(html.dark) .plugin-drawer-overlay {
        background: #0f172a;
        border-color: rgba(255, 255, 255, 0.14);
    }

    :global(html.dark) .plugin-drawer-inline {
        background: #1e293b;
        border-color: rgba(51, 65, 85, 0.75);
    }

    .plugin-drawer-inline {
        background: #ffffff;
        border: 1px solid rgba(203, 213, 225, 0.7);
        border-radius: var(--radius-lg, 12px);
        padding: 1rem 1.15rem;
        display: flex;
        flex-direction: column;
        gap: 0.75rem;
    }

    .plugin-drawer-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 0.75rem;
        padding: 0.85rem 1rem;
        border-bottom: 1px solid rgba(148, 163, 184, 0.18);
    }

    .plugin-drawer-inline .plugin-drawer-header {
        padding: 0 0 0.65rem;
    }

    .plugin-drawer-title-wrap {
        display: flex;
        align-items: center;
        gap: 0.5rem;
        flex-wrap: wrap;
    }

    .plugin-drawer-title {
        margin: 0;
        font-size: 0.95rem;
        font-weight: 700;
        color: var(--text-main, #0f172a);
    }

    .plugin-attribution-pill {
        font-size: 0.7rem;
        font-weight: 600;
        padding: 0.14rem 0.52rem;
        border-radius: 9999px;
        background: rgba(99, 102, 241, 0.12);
        color: #4f46e5;
    }

    :global(html.dark) .plugin-attribution-pill {
        color: #a5b4fc;
    }

    .plugin-drawer-actions {
        display: flex;
        align-items: center;
        gap: 0.45rem;
    }

    .plugin-refresh-btn,
    .plugin-drawer-close {
        border: 1px solid rgba(148, 163, 184, 0.28);
        background: transparent;
        color: var(--text-main, #0f172a);
        border-radius: 9999px;
        padding: 0.25rem 0.7rem;
        font-size: 0.75rem;
        font-weight: 600;
        cursor: pointer;
    }

    .plugin-drawer-body {
        padding: 0.85rem 1rem;
        overflow-y: auto;
        display: flex;
        flex-direction: column;
        gap: 0.75rem;
    }

    .plugin-drawer-inline .plugin-drawer-body {
        padding: 0;
    }

    .plugin-drawer-loading {
        font-size: 0.8rem;
        color: var(--text-muted, #64748b);
    }

    .plugin-drawer-error {
        padding: 0.6rem 0.8rem;
        border-radius: 8px;
        background: rgba(239, 68, 68, 0.12);
        color: #dc2626;
        font-size: 0.8rem;
    }
</style>
