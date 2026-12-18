import {API_BASE, fetchPlugins, invokePluginAction} from './api';
import type {
    PluginActionRequest,
    PluginActionResult,
    PluginData,
    PluginEventEnvelope,
    PluginMap,
    PluginStatus,
    PluginUIActionTrigger,
    PluginUISlot,
    PluginUIView
} from '../types';

export type PluginTargetContext = {
    entityKind: 'service' | 'environment' | 'version' | 'deployment' | 'diff' | 'global';
    entityKey: string;
    service?: string;
    environment?: string;
    version?: string;
    basePlugins?: PluginMap;
    inlineDrawerTarget?: boolean;
};

export type ActivePluginView = {
    plugin: PluginStatus;
    viewId: string;
    view: PluginUIView;
    ctx: PluginTargetContext;
    loading: boolean;
    error: string | null;
};

export type PluginProgressState = {
    percent?: number;
    message?: string;
    runId?: string;
};

export function entityKeyFor(
    kind: PluginTargetContext['entityKind'],
    service = '',
    env = '',
    versionOrSha = '',
    toVer = ''
): string {
    switch(kind) {
        case 'service':
            return service;
        case 'environment':
            return `${service}/${env}`;
        case 'version':
            return `${service}@${versionOrSha}`;
        case 'deployment':
            return `${service}/${env}@${versionOrSha}`;
        case 'diff':
            return `${service}:${versionOrSha}..${toVer}`;
        default:
            return 'global';
    }
}

function patchKey(kind: string, key: string, pluginId: string): string {
    return `${kind}|${key}|${pluginId}`;
}

function resolveEventEntityKey(ev: PluginEventEnvelope): string {
    const t = ev.target;
    if(!t) {
        return '';
    }
    if(t.key) {
        return t.key;
    }
    switch(t.kind) {
        case 'service':
            return entityKeyFor('service', t.service || '');
        case 'environment':
            return entityKeyFor('environment', t.service || '', t.environment || '');
        case 'version':
            return entityKeyFor('version', t.service || '', '', t.version || '');
        default:
            return t.service || 'global';
    }
}

class PluginStore {
    plugins = $state<PluginStatus[]>([]);
    livePatches = $state<Record<string, PluginData>>({});
    activeProgress = $state<Record<string, PluginProgressState>>({});
    activeView = $state<ActivePluginView | null>(null);
    inlineVersionDrawer = $state<ActivePluginView | null>(null);
    runningActions = $state<Record<string, boolean>>({});
    private eventSource: EventSource | null = null;
    private initialized = false;

    init() {
        if(this.initialized) {
            return;
        }
        this.initialized = true;
        this.refresh();
        this.connectSSE();
    }

    disconnect() {
        this.initialized = false;
        if(this.eventSource) {
            this.eventSource.close();
            this.eventSource = null;
        }
        this.livePatches = {};
        this.activeProgress = {};
        this.activeView = null;
        this.inlineVersionDrawer = null;
    }

    refresh(): Promise<void> {
        return fetchPlugins()
            .then(list => {
                this.plugins = Array.isArray(list) ? list : [];
            })
            .catch(() => {
                this.plugins = [];
            });
    }

    private connectSSE() {
        if(typeof window === 'undefined' || typeof EventSource === 'undefined') {
            return;
        }
        if(this.eventSource) {
            this.eventSource.close();
        }
        const es = new EventSource(`${API_BASE}/plugins/events`, {withCredentials: true});
        const handleEvent = (raw: MessageEvent) => {
            if(!raw.data) {
                return;
            }
            try {
                const ev = JSON.parse(raw.data) as PluginEventEnvelope;
                this.applyEvent(ev);
            } catch {
                //ignore malformed sse frames
            }
        };
        ['enrichment', 'progress', 'ui_patch', 'completed', 'error', 'plugins_reloaded'].forEach(evtName => {
            es.addEventListener(evtName, handleEvent as EventListener);
        });
        this.eventSource = es;
    }

    private applyEvent(ev: PluginEventEnvelope) {
        if(ev.kind === 'plugins_reloaded') {
            this.livePatches = {};
            this.refresh();
            return;
        }

        const progKey = `${ev.plugin_id}|${ev.target?.service || ''}`;
        if(ev.kind === 'progress') {
            this.activeProgress = {
                ...this.activeProgress,
                [progKey]: {
                    percent: ev.payload?.percent,
                    message: ev.payload?.message,
                    runId: ev.run_id
                }
            };
            return;
        }

        if(ev.kind === 'completed' || ev.kind === 'error') {
            const nextProg = {...this.activeProgress};
            delete nextProg[progKey];
            this.activeProgress = nextProg;
        }

        if(ev.kind === 'enrichment' && ev.target) {
            const key = resolveEventEntityKey(ev);
            if(!key) {
                return;
            }
            const meta = this.plugins.find(p => p.id === ev.plugin_id);
            const pk = patchKey(ev.target.kind, key, ev.plugin_id);
            this.livePatches = {
                ...this.livePatches,
                [pk]: {
                    plugin_id: ev.plugin_id,
                    plugin_name: meta?.name || ev.plugin_id,
                    plugin_version: meta?.version,
                    status: 'ok',
                    updated_at: ev.timestamp || new Date().toISOString(),
                    data: ev.payload
                }
            };
        }
    }

    getSlots(slotName: string): {plugin: PluginStatus; slot: PluginUISlot}[] {
        const out: {plugin: PluginStatus; slot: PluginUISlot}[] = [];
        for(const p of this.plugins) {
            if(!p.enabled || !p.loaded || !p.ui?.slots) {
                continue;
            }
            for(const sl of p.ui.slots) {
                if(sl.slot === slotName) {
                    out.push({plugin: p, slot: sl});
                }
            }
        }
        return out;
    }

    mergePlugins(kind: string, key: string, base?: PluginMap): PluginMap {
        const out: PluginMap = base ? {...base} : {};
        const prefix = `${kind}|${key}|`;
        for(const [pk, pdata] of Object.entries(this.livePatches)) {
            if(pk.startsWith(prefix)) {
                out[pdata.plugin_id] = pdata;
            }
        }
        return out;
    }

    getProgress(pluginId: string, service = ''): PluginProgressState | undefined {
        return this.activeProgress[`${pluginId}|${service}`];
    }

    isRunning(pluginId: string, actionId: string, targetKey = ''): boolean {
        return Boolean(this.runningActions[`${pluginId}:${actionId}:${targetKey}`]);
    }

    openView(plugin: PluginStatus, viewId: string, ctx: PluginTargetContext) {
        const view = plugin.ui?.views?.[viewId];
        if(!view) {
            return;
        }
        const entry: ActivePluginView = {
            plugin,
            viewId,
            view,
            ctx,
            loading: false,
            error: null
        };
        if(ctx.inlineDrawerTarget && view.presentation === 'drawer') {
            this.inlineVersionDrawer = entry;
        } else {
            this.activeView = entry;
        }

        const merged = this.mergePlugins(ctx.entityKind, ctx.entityKey, ctx.basePlugins);
        if(view.load_action && !merged[plugin.id]?.data) {
            this.loadViewAction(entry);
        }
    }

    loadViewAction(target: ActivePluginView) {
        if(!target.view.load_action) {
            return;
        }
        const isInline = target.ctx.inlineDrawerTarget && target.view.presentation === 'drawer';
        const setTarget = (next: ActivePluginView | null) => {
            if(isInline) {
                this.inlineVersionDrawer = next;
            } else {
                this.activeView = next;
            }
        };

        setTarget({...target, loading: true, error: null});
        this.runAction(target.plugin.id, target.view.load_action, {
            service: target.ctx.service,
            environment: target.ctx.environment,
            version: target.ctx.version
        }, target.ctx.entityKey)
            .then(res => {
                const cur = isInline ? this.inlineVersionDrawer : this.activeView;
                if(!cur || cur.plugin.id !== target.plugin.id || cur.viewId !== target.viewId) {
                    return;
                }
                if(res.result && !res.enrichment) {
                    //expose returned action result directly as transient view data when no enrichment target was returned
                    const pk = patchKey(target.ctx.entityKind, target.ctx.entityKey, target.plugin.id);
                    this.livePatches = {
                        ...this.livePatches,
                        [pk]: {
                            plugin_id: target.plugin.id,
                            plugin_name: target.plugin.name,
                            plugin_version: target.plugin.version,
                            status: 'ok',
                            updated_at: new Date().toISOString(),
                            data: res.result
                        }
                    };
                }
                setTarget({...cur, loading: false, error: res.error || null});
            })
            .catch((err: any) => {
                const cur = isInline ? this.inlineVersionDrawer : this.activeView;
                if(!cur) {
                    return;
                }
                setTarget({...cur, loading: false, error: err?.message || 'Failed to load plugin view'});
            });
    }

    closeView() {
        this.activeView = null;
    }

    closeInlineDrawer() {
        this.inlineVersionDrawer = null;
    }

    runAction(
        pluginId: string,
        actionId: string,
        req: PluginActionRequest = {},
        targetKey = ''
    ): Promise<PluginActionResult> {
        const key = `${pluginId}:${actionId}:${targetKey}`;
        this.runningActions = {...this.runningActions, [key]: true};
        return invokePluginAction(pluginId, actionId, req)
            .then(res => {
                if(res.enrichment && res.enrichment.entity_kind && res.enrichment.entity_key) {
                    const meta = this.plugins.find(p => p.id === pluginId);
                    const pk = patchKey(res.enrichment.entity_kind, res.enrichment.entity_key, pluginId);
                    this.livePatches = {
                        ...this.livePatches,
                        [pk]: {
                            plugin_id: pluginId,
                            plugin_name: meta?.name || pluginId,
                            plugin_version: meta?.version,
                            status: 'ok',
                            updated_at: new Date().toISOString(),
                            data: res.enrichment.data
                        }
                    };
                }
                return res;
            })
            .finally(() => {
                const next = {...this.runningActions};
                delete next[key];
                this.runningActions = next;
            });
    }

    trigger(plugin: PluginStatus, trigger: PluginUIActionTrigger | undefined, ctx: PluginTargetContext) {
        if(!trigger) {
            return;
        }
        if(trigger.confirm && typeof window !== 'undefined' && !window.confirm(trigger.confirm)) {
            return;
        }
        if(trigger.open_view) {
            this.openView(plugin, trigger.open_view, ctx);
            return;
        }
        if(trigger.invoke_action) {
            this.runAction(plugin.id, trigger.invoke_action, {
                service: ctx.service,
                environment: ctx.environment,
                version: ctx.version,
                input: trigger.params
            }, ctx.entityKey).catch(err => {
                console.error(`Plugin action ${plugin.id}/${trigger.invoke_action} failed`, err);
            });
        }
    }
}

export const pluginStore = new PluginStore();
