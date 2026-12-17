<script lang="ts">
    import type {PluginMap, PluginStatus, PluginUISlot} from '../../types';
    import {resolvePresentation} from '../../lib/pluginPointer';
    import {pluginStore, type PluginTargetContext} from '../../lib/plugins.svelte';

    type Props = {
        plugin: PluginStatus;
        slot: PluginUISlot;
        plugins?: PluginMap;
        contextVars?: Record<string, string>;
        ctx: PluginTargetContext;
    };

    let {
        plugin,
        slot,
        plugins,
        contextVars = {},
        ctx,
    }: Props = $props();

    let resolved = $derived(
        resolvePresentation(
            {
                bind: slot.bind,
                template: slot.template,
                empty: slot.empty ?? '—',
                tone: slot.tone,
                hrefBind: slot.href_bind,
                style: slot.style,
                rules: slot.rules,
            },
            plugin.id,
            plugins,
            contextVars
        )
    );

    let progressVal = $derived.by(() => {
        if(typeof resolved.rawValue === 'number') {
            return Math.max(0, Math.min(100, resolved.rawValue));
        }
        const n = Number(resolved.text);
        return Number.isFinite(n) ? Math.max(0, Math.min(100, n)) : 0;
    });

    function handleClick(e: MouseEvent) {
        if(!slot.on_click) {
            return;
        }
        e.stopPropagation();
        pluginStore.trigger(plugin, slot.on_click, ctx);
    }
</script>

{#if resolved.isEmpty && !slot.on_click}
    <span class="plugin-empty" title={`Provided by ${plugin.name}`}>{resolved.text}</span>
{:else if slot.render === 'link' && resolved.href}
    <a
        class="plugin-link"
        href={resolved.href}
        target="_blank"
        rel="noopener noreferrer"
        style={resolved.styleAttr || undefined}
        title={`Provided by ${plugin.name}`}
        onclick={e => e.stopPropagation()}
    >
        {resolved.text}
    </a>
{:else if slot.render === 'progress'}
    <div
        class="plugin-progress-wrap"
        style={resolved.styleAttr || undefined}
        title={`Provided by ${plugin.name}: ${progressVal}%`}
    >
        <div class="plugin-progress-track">
            <div class="plugin-progress-fill tone-{resolved.tone}" style="width: {progressVal}%"></div>
        </div>
        <span class="plugin-progress-label">{progressVal}%</span>
    </div>
{:else if slot.on_click}
    <button
        type="button"
        class="plugin-cell-btn"
        class:plugin-badge={slot.render === 'badge'}
        class:plugin-metric={slot.render === 'metric'}
        class:tone-info={resolved.tone === 'info'}
        class:tone-success={resolved.tone === 'success'}
        class:tone-warning={resolved.tone === 'warning'}
        class:tone-danger={resolved.tone === 'danger'}
        class:tone-neutral={resolved.tone === 'neutral'}
        style={resolved.styleAttr || undefined}
        title={`Provided by ${plugin.name}`}
        onclick={handleClick}
    >
        {resolved.text}
    </button>
{:else if slot.render === 'badge'}
    <span
        class="plugin-badge tone-{resolved.tone}"
        style={resolved.styleAttr || undefined}
        title={`Provided by ${plugin.name}`}
    >
        {resolved.text}
    </span>
{:else if slot.render === 'metric'}
    <span
        class="plugin-metric tone-{resolved.tone}"
        style={resolved.styleAttr || undefined}
        title={`Provided by ${plugin.name}`}
    >
        {resolved.text}
    </span>
{:else}
    <span
        class="plugin-text tone-{resolved.tone}"
        style={resolved.styleAttr || undefined}
        title={`Provided by ${plugin.name}`}
    >
        {resolved.text}
    </span>
{/if}

<style>
    .plugin-empty {
        color: var(--text-muted, #94a3b8);
        font-size: 0.8rem;
    }

    .plugin-text {
        font-size: 0.8rem;
        color: var(--text-main, #0f172a);
    }

    .plugin-metric {
        font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
        font-size: 0.78rem;
        font-weight: 600;
        color: var(--text-main, #0f172a);
    }

    .plugin-badge,
    .plugin-cell-btn.plugin-badge {
        display: inline-flex;
        align-items: center;
        gap: 0.25rem;
        padding: 0.14rem 0.52rem;
        border-radius: 9999px;
        font-size: 0.72rem;
        font-weight: 600;
        line-height: 1.25;
        white-space: nowrap;
        border: 1px solid rgba(148, 163, 184, 0.28);
        background: rgba(148, 163, 184, 0.12);
        color: var(--text-main, #334155);
    }

    .plugin-cell-btn {
        background: transparent;
        border: none;
        padding: 0;
        font: inherit;
        color: inherit;
        cursor: pointer;
        transition: opacity 0.15s ease, transform 0.12s ease;
    }

    .plugin-cell-btn:hover {
        opacity: 0.86;
    }

    .tone-info {
        background: rgba(59, 130, 246, 0.13);
        color: #2563eb;
        border-color: rgba(59, 130, 246, 0.3);
    }

    .tone-success {
        background: rgba(16, 185, 129, 0.13);
        color: #059669;
        border-color: rgba(16, 185, 129, 0.3);
    }

    .tone-warning {
        background: rgba(245, 158, 11, 0.14);
        color: #d97706;
        border-color: rgba(245, 158, 11, 0.32);
    }

    .tone-danger {
        background: rgba(239, 68, 68, 0.14);
        color: #dc2626;
        border-color: rgba(239, 68, 68, 0.32);
    }

    :global(html.dark) .tone-info {
        color: #60a5fa;
    }

    :global(html.dark) .tone-success {
        color: #34d399;
    }

    :global(html.dark) .tone-warning {
        color: #fbbf24;
    }

    :global(html.dark) .tone-danger {
        color: #f87171;
    }

    .plugin-link {
        font-size: 0.8rem;
        font-weight: 500;
        color: var(--accent-coral, #f43f5e);
        text-decoration: none;
    }

    .plugin-link:hover {
        text-decoration: underline;
    }

    .plugin-progress-wrap {
        display: inline-flex;
        align-items: center;
        gap: 0.45rem;
        min-width: 84px;
    }

    .plugin-progress-track {
        flex: 1;
        height: 6px;
        border-radius: 9999px;
        background: rgba(148, 163, 184, 0.22);
        overflow: hidden;
    }

    .plugin-progress-fill {
        height: 100%;
        border-radius: 9999px;
        background: #3b82f6;
    }

    .plugin-progress-fill.tone-success {
        background: #10b981;
    }

    .plugin-progress-fill.tone-warning {
        background: #f59e0b;
    }

    .plugin-progress-fill.tone-danger {
        background: #ef4444;
    }

    .plugin-progress-label {
        font-size: 0.72rem;
        color: var(--text-muted, #94a3b8);
        font-variant-numeric: tabular-nums;
    }
</style>
