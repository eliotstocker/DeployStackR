<script lang="ts">
    import type {PluginMap} from '../../types';
    import {interpolatePluginTemplate} from '../../lib/pluginPointer';
    import {sanitizePluginStyle} from '../../lib/pluginStyle';
    import {pluginStore, type PluginTargetContext} from '../../lib/plugins.svelte';
    import PluginBlockRenderer from './PluginBlockRenderer.svelte';

    type Props = {
        slotName: string;
        positionFilter?: string;
        plugins?: PluginMap;
        contextVars?: Record<string, string>;
        ctx: PluginTargetContext;
    };

    let {
        slotName,
        positionFilter,
        plugins,
        contextVars = {},
        ctx,
    }: Props = $props();

    let entries = $derived(
        pluginStore.getSlots(slotName).filter(({plugin, slot}) => {
            if(positionFilter !== undefined) {
                const pos = slot.position || 'after_releases';
                if(pos !== positionFilter) {
                    return false;
                }
            }
            //show section if it has explicit blocks/actions or plugin data exists
            const hasData = Boolean(plugins?.[plugin.id]?.data);
            return hasData || (slot.blocks && slot.blocks.length > 0);
        })
    );
</script>

{#each entries as {plugin, slot}}
    {@const pData = plugins?.[plugin.id]}
    {@const title = slot.title ? interpolatePluginTemplate(slot.title, plugin.id, plugins, contextVars) : plugin.name}
    {@const sectionStyle = sanitizePluginStyle(slot.style)}
    <section class="plugin-section-pane" style={sectionStyle || undefined}>
        <div class="plugin-section-header">
            <div class="plugin-section-title-row">
                <h2 class="plugin-section-title">{title}</h2>
                <span class="plugin-attribution-pill" title={`Provided by ${plugin.id}`}>
                    Plugin: {plugin.name}
                </span>
            </div>
            {#if slot.on_click}
                <button
                    type="button"
                    class="plugin-section-action-btn"
                    onclick={() => pluginStore.trigger(plugin, slot.on_click, ctx)}
                >
                    {slot.label || 'Open'}
                </button>
            {/if}
        </div>

        {#if pData?.status === 'error' && pData.error}
            <div class="plugin-section-error" role="alert">{pData.error}</div>
        {/if}

        {#if slot.blocks && slot.blocks.length > 0}
            <PluginBlockRenderer
                {plugin}
                blocks={slot.blocks}
                {plugins}
                {contextVars}
                {ctx}
            />
        {:else if pData?.data !== undefined}
            <pre class="plugin-section-json"><code>{JSON.stringify(pData.data, null, 2)}</code></pre>
        {/if}
    </section>
{/each}

<style>
    .plugin-section-pane {
        background: var(--glass-bg, rgba(255, 255, 255, 0.72));
        -webkit-backdrop-filter: blur(24px);
        backdrop-filter: blur(24px);
        border-radius: var(--radius-xl, 18px);
        padding: 0.95rem 1.15rem;
        display: flex;
        flex-direction: column;
        gap: 0.75rem;
    }

    .plugin-section-header {
        display: flex;
        align-items: center;
        justify-content: space-between;
        gap: 0.75rem;
    }

    .plugin-section-title-row {
        display: flex;
        align-items: center;
        gap: 0.55rem;
        flex-wrap: wrap;
    }

    .plugin-section-title {
        margin: 0;
        font-size: 0.98rem;
        font-weight: 700;
        color: var(--text-main, #0f172a);
    }

    .plugin-attribution-pill {
        font-size: 0.68rem;
        font-weight: 600;
        padding: 0.14rem 0.52rem;
        border-radius: 9999px;
        background: rgba(99, 102, 241, 0.12);
        color: #4f46e5;
    }

    :global(html.dark) .plugin-attribution-pill {
        color: #a5b4fc;
    }

    .plugin-section-action-btn {
        border: 1px solid rgba(148, 163, 184, 0.3);
        background: transparent;
        color: var(--text-main, #0f172a);
        border-radius: 9999px;
        padding: 0.25rem 0.75rem;
        font-size: 0.76rem;
        font-weight: 600;
        cursor: pointer;
    }

    .plugin-section-error {
        padding: 0.6rem 0.8rem;
        border-radius: 8px;
        background: rgba(239, 68, 68, 0.12);
        color: #dc2626;
        font-size: 0.8rem;
    }

    .plugin-section-json {
        margin: 0;
        padding: 0.7rem;
        border-radius: 10px;
        background: rgba(15, 23, 42, 0.05);
        font-size: 0.75rem;
        overflow-x: auto;
    }
</style>
