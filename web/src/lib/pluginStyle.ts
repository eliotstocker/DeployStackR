const ALLOWED_CSS_PROPS: Record<string, string> = {
    color: 'color',
    background: 'background',
    backgroundColor: 'background-color',
    border: 'border',
    borderColor: 'border-color',
    borderRadius: 'border-radius',
    fontSize: 'font-size',
    fontWeight: 'font-weight',
    fontFamily: 'font-family',
    letterSpacing: 'letter-spacing',
    padding: 'padding',
    margin: 'margin',
    gap: 'gap',
    opacity: 'opacity',
    textAlign: 'text-align',
    whiteSpace: 'white-space',
    minWidth: 'min-width',
    maxWidth: 'max-width',
    display: 'display',
    alignItems: 'align-items',
    justifyContent: 'justify-content',
    gridTemplateColumns: 'grid-template-columns',
};

const UNSAFE_CSS_VALUE_RE = /(?:url\s*\(|expression\s*\(|@import|javascript:|;|[{}]|[\r\n])/i;

export function sanitizePluginStyle(style?: Record<string, string>): string {
    if(!style) {
        return '';
    }
    const parts: string[] = [];
    for(const [rawKey, rawVal] of Object.entries(style)) {
        const cssProp = ALLOWED_CSS_PROPS[rawKey] || ALLOWED_CSS_PROPS[toCamelCase(rawKey)];
        if(!cssProp || typeof rawVal !== 'string') {
            continue;
        }
        const val = rawVal.trim();
        if(!val || val.length > 240 || UNSAFE_CSS_VALUE_RE.test(val)) {
            continue;
        }
        parts.push(`${cssProp}: ${val}`);
    }
    return parts.join('; ');
}

function toCamelCase(prop: string): string {
    return prop.replace(/-([a-z])/g, (_, ch: string) => ch.toUpperCase());
}
