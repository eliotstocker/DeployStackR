<script lang="ts">
    import type {PluginMap, PluginStatus, PluginUIBlock} from '../../types';
    import {
        interpolatePluginTemplate,
        resolvePluginPointer,
        resolvePresentation
    } from '../../lib/pluginPointer';
    import {sanitizePluginStyle} from '../../lib/pluginStyle';
    import {pluginStore, type PluginTargetContext} from '../../lib/plugins.svelte';

    type Props = {
        plugin: PluginStatus;
        blocks?: PluginUIBlock[];
        plugins?: PluginMap;
        contextVars?: Record<string, string>;
        ctx: PluginTargetContext;
    };

    let {
        plugin,
        blocks = [],
        plugins,
        contextVars = {},
        ctx,
    }: Props = $props();

    function resolveBlockText(block: PluginUIBlock): string {
        if(block.template) {
            return interpolatePluginTemplate(block.template, plugin.id, plugins, contextVars);
        }
        if(block.bind) {
            const val = resolvePluginPointer(block.bind, plugin.id, plugins);
            return val === undefined || val === null ? '' : String(val);
        }
        return block.text || '';
    }

    function resolveTableRows(block: PluginUIBlock): any[] {
        if(!block.bind) {
            return [];
        }
        const val = resolvePluginPointer(block.bind, plugin.id, plugins);
        return Array.isArray(val) ? val : [];
    }

    function parseMarkdownLines(raw: string): {kind: 'h' | 'li' | 'p'; text: string}[] {
        return raw
            .split('\n')
            .map(l => l.trim())
            .filter(Boolean)
            .map(line => {
                if(line.startsWith('#')) {
                    return {kind: 'h', text: line.replace(/^#+\s*/, '')};
                }
                if(line.startsWith('- ') || line.startsWith('* ')) {
                    return {kind: 'li', text: line.slice(2)};
                }
                return {kind: 'p', text: line};
            });
    }
</script>

<div class="plugin-blocks-stack">
    {#each blocks as block}
        {@const blockStyle = sanitizePluginStyle(block.style)}
        {#if block.kind === 'heading'}
            <h3 class="pb-heading" style={blockStyle || undefined}>
                {block.title || resolveBlockText(block)}
            </h3>
        {:else if block.kind === 'text'}
            <p class="pb-text" style={blockStyle || undefined}>
                {resolveBlockText(block)}
            </p>
        {:else if block.kind === 'markdown'}
            {@const lines = parseMarkdownLines(resolveBlockText(block))}
            <div class="pb-markdown" style={blockStyle || undefined}>
                {#each lines as ln}
                    {#if ln.kind === 'h'}
                        <h4>{ln.text}</h4>
                    {:else if ln.kind === 'li'}
                        <div class="pb-md-li">• {ln.text}</div>
                    {:else}
                        <p>{ln.text}</p>
                    {/if}
                {/each}
            </div>
        {:else if block.kind === 'alert'}
            <div class="pb-alert tone-{block.tone || 'info'}" style={blockStyle || undefined} role="status">
                {#if block.title}
                    <div class="pb-alert-title">{block.title}</div>
                {/if}
                <div class="pb-alert-body">{resolveBlockText(block)}</div>
            </div>
        {:else if block.kind === 'code'}
            <pre class="pb-code" style={blockStyle || undefined}><code>{resolveBlockText(block)}</code></pre>
        {:else if block.kind === 'progress'}
            {@const rawNum = Number(resolveBlockText(block))}
            {@const pct = Number.isFinite(rawNum) ? Math.max(0, Math.min(100, rawNum)) : 0}
            <div class="pb-progress" style={blockStyle || undefined}>
                {#if block.title}
                    <div class="pb-progress-header">
                        <span>{block.title}</span>
                        <span>{pct}%</span>
                    </div>
                {/if}
                <div class="pb-progress-track">
                    <div class="pb-progress-fill tone-{block.tone || 'info'}" style="width: {pct}%"></div>
                </div>
            </div>
        {:else if block.kind === 'stat_grid'}
            <div class="pb-stat-grid" style={blockStyle || undefined}>
                {#each block.items || [] as item}
                    {@const pres = resolvePresentation(
                        {
                            bind: item.bind,
                            template: item.template,
                            empty: '—',
                            tone: item.tone,
                            style: item.style,
                            rules: item.rules,
                        },
                        plugin.id,
                        plugins,
                        contextVars
                    )}
                    <div class="pb-stat-card tone-{pres.tone}" style={pres.styleAttr || undefined}>
                        <span class="pb-stat-label">{item.label}</span>
                        <span class="pb-stat-value">{pres.text}</span>
                    </div>
                {/each}
            </div>
        {:else if block.kind === 'kv_list'}
            <dl class="pb-kv-list" style={blockStyle || undefined}>
                {#each block.items || [] as item}
                    {@const pres = resolvePresentation(
                        {
                            bind: item.bind,
                            template: item.template,
                            empty: '—',
                            tone: item.tone,
                            hrefBind: item.href_bind,
                            style: item.style,
                            rules: item.rules,
                        },
                        plugin.id,
                        plugins,
                        contextVars
                    )}
                    <div class="pb-kv-row">
                        <dt>{item.label}</dt>
                        <dd style={pres.styleAttr || undefined}>
                            {#if pres.href}
                                <a href={pres.href} target="_blank" rel="noopener noreferrer">{pres.text}</a>
                            {:else if item.render === 'badge'}
                                <span class="pb-badge tone-{pres.tone}">{pres.text}</span>
                            {:else}
                                {pres.text}
                            {/if}
                        </dd>
                    </div>
                {/each}
            </dl>
        {:else if block.kind === 'table'}
            {@const rows = resolveTableRows(block)}
            {#if rows.length < 1}
                <div class="pb-empty">No entries available.</div>
            {:else}
                <div class="pb-table-wrap" style={blockStyle || undefined}>
                    <table class="pb-table">
                        <thead>
                            <tr>
                                {#each block.columns || [] as col}
                                    <th style={col.width ? `width: ${col.width}` : undefined} class="align-{col.align || 'left'}">
                                        {col.header}
                                    </th>
                                {/each}
                            </tr>
                        </thead>
                        <tbody>
                            {#each rows as row}
                                <tr>
                                    {#each block.columns || [] as col}
                                        {@const cell = resolvePresentation(
                                            {
                                                bind: col.bind,
                                                template: col.template,
                                                empty: '—',
                                                hrefBind: col.href_bind,
                                                style: col.style,
                                                rules: col.rules,
                                            },
                                            plugin.id,
                                            plugins,
                                            contextVars,
                                            row
                                        )}
                                        <td class="align-{col.align || 'left'}" style={cell.styleAttr || undefined}>
                                            {#if cell.href}
                                                <a href={cell.href} target="_blank" rel="noopener noreferrer" class="pb-link">{cell.text}</a>
                                            {:else if col.render === 'badge'}
                                                <span class="pb-badge tone-{cell.tone}">{cell.text}</span>
                                            {:else}
                                                {cell.text}
                                            {/if}
                                        </td>
                                    {/each}
                                </tr>
                            {/each}
                        </tbody>
                    </table>
                </div>
            {/if}
        {:else if block.kind === 'action_bar'}
            <div class="pb-action-bar" style={blockStyle || undefined}>
                {#each block.actions || [] as act}
                    <button
                        type="button"
                        class="pb-action-btn tone-{act.tone || 'neutral'}"
                        onclick={() => pluginStore.trigger(plugin, act.on_click, ctx)}
                    >
                        {act.label}
                    </button>
                {/each}
            </div>
        {:else if block.kind === 'empty'}
            <div class="pb-empty" style={blockStyle || undefined}>{block.text || 'No data'}</div>
        {/if}
    {/each}
</div>

<style>
    .plugin-blocks-stack {
        display: flex;
        flex-direction: column;
        gap: 0.75rem;
    }

    .pb-heading {
        margin: 0;
        font-size: 0.95rem;
        font-weight: 700;
        color: var(--text-main, #0f172a);
    }

    .pb-text {
        margin: 0;
        font-size: 0.85rem;
        line-height: 1.5;
        color: var(--text-main, #334155);
    }

    .pb-markdown h4 {
        margin: 0.35rem 0 0.2rem;
        font-size: 0.85rem;
        font-weight: 700;
    }

    .pb-markdown p,
    .pb-md-li {
        margin: 0.15rem 0;
        font-size: 0.82rem;
        line-height: 1.45;
    }

    .pb-alert {
        padding: 0.65rem 0.85rem;
        border-radius: 10px;
        border: 1px solid rgba(148, 163, 184, 0.25);
        background: rgba(148, 163, 184, 0.08);
        font-size: 0.82rem;
    }

    .pb-alert-title {
        font-weight: 700;
        margin-bottom: 0.2rem;
    }

    .pb-code {
        margin: 0;
        padding: 0.75rem;
        border-radius: 10px;
        background: rgba(15, 23, 42, 0.06);
        font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
        font-size: 0.76rem;
        overflow-x: auto;
    }

    :global(html.dark) .pb-code {
        background: rgba(2, 6, 23, 0.5);
    }

    .pb-stat-grid {
        display: grid;
        grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
        gap: 0.65rem;
    }

    .pb-stat-card {
        padding: 0.65rem 0.8rem;
        border-radius: 12px;
        background: rgba(148, 163, 184, 0.09);
        border: 1px solid rgba(148, 163, 184, 0.2);
        display: flex;
        flex-direction: column;
        gap: 0.2rem;
    }

    .pb-stat-label {
        font-size: 0.72rem;
        color: var(--text-muted, #64748b);
        font-weight: 600;
    }

    .pb-stat-value {
        font-size: 1.15rem;
        font-weight: 700;
        color: var(--text-main, #0f172a);
    }

    .pb-kv-list {
        margin: 0;
        display: flex;
        flex-direction: column;
        gap: 0.45rem;
    }

    .pb-kv-row {
        display: flex;
        justify-content: space-between;
        align-items: center;
        gap: 1rem;
        padding: 0.35rem 0;
        border-bottom: 1px solid rgba(148, 163, 184, 0.14);
        font-size: 0.82rem;
    }

    .pb-kv-row dt {
        color: var(--text-muted, #64748b);
        font-weight: 600;
    }

    .pb-kv-row dd {
        margin: 0;
        color: var(--text-main, #0f172a);
        text-align: right;
    }

    .pb-table-wrap {
        width: 100%;
        overflow-x: auto;
        border: 1px solid rgba(148, 163, 184, 0.2);
        border-radius: 10px;
    }

    .pb-table {
        width: 100%;
        border-collapse: collapse;
        font-size: 0.8rem;
    }

    .pb-table th,
    .pb-table td {
        padding: 0.5rem 0.75rem;
        border-bottom: 1px solid rgba(148, 163, 184, 0.14);
    }

    .pb-table th {
        font-size: 0.72rem;
        text-transform: uppercase;
        letter-spacing: 0.03em;
        color: var(--text-muted, #64748b);
        background: rgba(148, 163, 184, 0.07);
    }

    .pb-table tbody tr:last-child td {
        border-bottom: none;
    }

    .align-left { text-align: left; }
    .align-center { text-align: center; }
    .align-right { text-align: right; }

    .pb-badge {
        display: inline-flex;
        align-items: center;
        padding: 0.12rem 0.5rem;
        border-radius: 9999px;
        font-size: 0.72rem;
        font-weight: 600;
        border: 1px solid rgba(148, 163, 184, 0.25);
        background: rgba(148, 163, 184, 0.12);
    }

    .pb-link {
        color: var(--accent-coral, #f43f5e);
        text-decoration: none;
        font-weight: 600;
    }

    .pb-link:hover {
        text-decoration: underline;
    }

    .pb-action-bar {
        display: flex;
        flex-wrap: wrap;
        gap: 0.5rem;
    }

    .pb-action-btn {
        padding: 0.42rem 0.85rem;
        border-radius: 9999px;
        border: 1px solid rgba(148, 163, 184, 0.3);
        background: rgba(148, 163, 184, 0.1);
        color: var(--text-main, #0f172a);
        font-size: 0.8rem;
        font-weight: 600;
        cursor: pointer;
    }

    .pb-progress-header {
        display: flex;
        justify-content: space-between;
        font-size: 0.78rem;
        margin-bottom: 0.25rem;
    }

    .pb-progress-track {
        height: 7px;
        border-radius: 9999px;
        background: rgba(148, 163, 184, 0.22);
        overflow: hidden;
    }

    .pb-progress-fill {
        height: 100%;
        background: #3b82f6;
    }

    .pb-empty {
        padding: 0.9rem;
        text-align: center;
        color: var(--text-muted, #94a3b8);
        font-size: 0.82rem;
    }

    .tone-info { background: rgba(59, 130, 246, 0.12); color: #2563eb; border-color: rgba(59, 130, 246, 0.28); }
    .tone-success { background: rgba(16, 185, 129, 0.12); color: #059669; border-color: rgba(16, 185, 129, 0.28); }
    .tone-warning { background: rgba(245, 158, 11, 0.12); color: #d97706; border-color: rgba(245, 158, 11, 0.28); }
    .tone-danger { background: rgba(239, 68, 68, 0.12); color: #dc2626; border-color: rgba(239, 68, 68, 0.28); }

    :global(html.dark) .tone-info { color: #60a5fa; }
    :global(html.dark) .tone-success { color: #34d399; }
    :global(html.dark) .tone-warning { color: #fbbf24; }
    :global(html.dark) .tone-danger { color: #f87171; }
</style>
