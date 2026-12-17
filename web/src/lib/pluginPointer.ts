import type {
    PluginMap,
    PluginUICondition,
    PluginUIRule
} from '../types';
import {sanitizePluginStyle} from './pluginStyle';

function walkPointer(root: unknown, pointer: string): unknown {
    if(root === null || root === undefined) {
        return undefined;
    }
    if(pointer === '' || pointer === '/') {
        return root;
    }
    const path = pointer.startsWith('/') ? pointer.slice(1) : pointer;
    const segments = path.split('/').map(s => s.replace(/~1/g, '/').replace(/~0/g, '~'));
    let cur: any = root;
    for(const seg of segments) {
        if(cur === null || cur === undefined || typeof cur !== 'object') {
            return undefined;
        }
        cur = cur[seg];
    }
    return cur;
}

export function resolvePluginPointer(
    ptr: string | undefined,
    selfPluginId: string,
    plugins?: PluginMap,
    rowData?: unknown
): unknown {
    if(!ptr) {
        return undefined;
    }
    if(ptr.startsWith('@')) {
        const slashIdx = ptr.indexOf('/');
        const targetId = slashIdx > -1 ? ptr.slice(1, slashIdx) : ptr.slice(1);
        const subPtr = slashIdx > -1 ? ptr.slice(slashIdx) : '';
        const targetData = plugins?.[targetId]?.data;
        return walkPointer(targetData, subPtr);
    }
    if(rowData !== undefined) {
        const rowVal = walkPointer(rowData, ptr);
        if(rowVal !== undefined) {
            return rowVal;
        }
    }
    return walkPointer(plugins?.[selfPluginId]?.data, ptr);
}

export function interpolatePluginTemplate(
    template: string,
    selfPluginId: string,
    plugins?: PluginMap,
    contextVars: Record<string, string> = {},
    rowData?: unknown
): string {
    return template.replace(/\{\{([^}]+)\}\}/g, (_, rawKey: string) => {
        const key = rawKey.trim();
        if(key.startsWith('/') || key.startsWith('@')) {
            const val = resolvePluginPointer(key, selfPluginId, plugins, rowData);
            return val === undefined || val === null ? '' : String(val);
        }
        return contextVars[key] ?? '';
    });
}

export function evaluateCondition(
    cond: PluginUICondition | undefined,
    selfPluginId: string,
    plugins?: PluginMap,
    rowData?: unknown
): boolean {
    if(!cond) {
        return false;
    }
    const val = resolvePluginPointer(cond.ptr, selfPluginId, plugins, rowData);
    let ok = true;

    if(cond.exists !== undefined) {
        const isPresent = val !== undefined && val !== null && val !== '';
        ok = ok && (cond.exists ? isPresent : !isPresent);
    }
    if(cond.eq !== undefined) {
        ok = ok && val === cond.eq;
    }
    if(cond.neq !== undefined) {
        ok = ok && val !== cond.neq;
    }
    if(cond.gt !== undefined) {
        ok = ok && typeof val === 'number' && val > cond.gt;
    }
    if(cond.gte !== undefined) {
        ok = ok && typeof val === 'number' && val >= cond.gte;
    }
    if(cond.lt !== undefined) {
        ok = ok && typeof val === 'number' && val < cond.lt;
    }
    if(cond.lte !== undefined) {
        ok = ok && typeof val === 'number' && val <= cond.lte;
    }
    if(cond.in !== undefined) {
        ok = ok && cond.in.includes(val);
    }
    if(cond.and) {
        ok = ok && evaluateCondition(cond.and, selfPluginId, plugins, rowData);
    }
    if(cond.or) {
        ok = ok || evaluateCondition(cond.or, selfPluginId, plugins, rowData);
    }
    return ok;
}

export type ResolvedPresentation = {
    text: string;
    rawValue: unknown;
    tone: string;
    styleAttr: string;
    href?: string;
    isEmpty: boolean;
};

export function resolvePresentation(
    opts: {
        bind?: string;
        template?: string;
        empty?: string;
        tone?: string;
        hrefBind?: string;
        style?: Record<string, string>;
        rules?: PluginUIRule[];
    },
    selfPluginId: string,
    plugins?: PluginMap,
    contextVars: Record<string, string> = {},
    rowData?: unknown
): ResolvedPresentation {
    const rawValue = opts.bind ? resolvePluginPointer(opts.bind, selfPluginId, plugins, rowData) : undefined;
    let text = '';
    if(opts.template) {
        text = interpolatePluginTemplate(opts.template, selfPluginId, plugins, contextVars, rowData);
    } else if(rawValue !== undefined && rawValue !== null) {
        text = String(rawValue);
    }

    let tone = opts.tone || 'neutral';
    const mergedStyle: Record<string, string> = {...(opts.style || {})};

    if(opts.rules) {
        for(const rule of opts.rules) {
            if(evaluateCondition(rule.when, selfPluginId, plugins, rowData)) {
                if(rule.tone) {
                    tone = rule.tone;
                }
                if(rule.text !== undefined) {
                    text = interpolatePluginTemplate(rule.text, selfPluginId, plugins, contextVars, rowData);
                }
                if(rule.style) {
                    Object.assign(mergedStyle, rule.style);
                }
            }
        }
    }

    const isEmpty = text.trim().length < 1;
    if(isEmpty && opts.empty !== undefined) {
        text = opts.empty;
    }

    let href: string | undefined;
    if(opts.hrefBind) {
        const rawHref = resolvePluginPointer(opts.hrefBind, selfPluginId, plugins, rowData);
        if(typeof rawHref === 'string' && /^https?:\/\//i.test(rawHref.trim())) {
            href = rawHref.trim();
        }
    }

    return {
        text,
        rawValue,
        tone,
        styleAttr: sanitizePluginStyle(mergedStyle),
        href,
        isEmpty
    };
}
