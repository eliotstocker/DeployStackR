export type SourceConfig = {
    type: 'oci' | 'github_releases' | 'git_tags' | string;
    repository: string;
    filter?: string;
};

export type ContextConfig = {
    repo: string;
    changelog_strategy?: string;
    tag_prefix?: string;
    prefix?: string;
};

export type DeploymentEvent = {
    service: string;
    environment: string;
    version: string;
    commit_sha: string;
    commit_message: string;
    author_name: string;
    author_email: string;
    pr_number?: number;
    deployed_at: string;
    retired_at?: string;
    active_duration?: string;
    is_active: boolean;
    plugins?: PluginMap;
};

export type PendingPR = {
    service: string;
    environment: string;
    target_version: string;
    branch?: string;
    pr_number?: number;
    pr_url?: string;
    user?: string;
    created_at: string;
};

export type ClusterStatus = {
    status: 'ready' | 'progressing' | 'pending' | 'degraded' | 'not_found' | 'error';
    ready_replicas: number;
    updated_replicas: number;
    desired_replicas: number;
    current_version?: string;
    message?: string;
};

export type TargetValue = {
    path: string;
    value: string;
};

export type TargetMismatch = {
    expected: string;
    values: TargetValue[];
};

export type EnvironmentView = {
    repo?: string;
    active_version: string;
    last_deployed?: string;
    deployed_by?: string;
    commit_sha?: string;
    pr_number?: number;
    write_strategy: 'direct' | 'pull_request' | string;
    target_file: string;
    target_path: string;
    target_paths?: string[];
    target_mismatch?: TargetMismatch;
    recent_events?: DeploymentEvent[];
    pending_pr?: PendingPR;
    cluster_status?: ClusterStatus;
    plugins?: PluginMap;
};

export type ServicePermissions = {
    github_teams?: string[];
    google_groups?: string[];
    require_repo_access?: 'read' | 'write' | 'admin' | string;
};

export type EnvironmentPermission = {
    can_deploy: boolean;
    reason?: string;
};

export type TopEnvStatus = {
    environment: string;
    active_version: string;
    latest_version: string;
    versions_behind: number;
    is_up_to_date: boolean;
    pending_pr?: PendingPR;
};

export type ServiceResponse = {
    service: string;
    display_name?: string;
    icon?: string;
    gitops_repo?: string;
    deploy_repos?: string[];
    source: SourceConfig;
    context: ContextConfig;
    permissions?: ServicePermissions;
    environment_priority?: string[];
    environments: Record<string, EnvironmentView>;
    user_permissions?: Record<string, EnvironmentPermission>;
    top_env_status?: TopEnvStatus;
    latest_version?: string;
    plugins?: PluginMap;
};

export type AuthUser = {
    id: string;
    username: string;
    name: string;
    email: string;
    avatar_url?: string;
    provider: string;
    teams: string[];
    groups: string[];
    repos: Record<string, string>;
    deploy_repos?: string[];
};

export type AuthMeResponse = {
    authenticated: boolean;
    user?: AuthUser;
};

export type DevPersona = {
    id: string;
    name: string;
    role: string;
    description: string;
};

export type AuthProvidersResponse = {
    providers: string[];
    connected_provider?: string;
    dev_mode: boolean;
    personas?: DevPersona[];
    version?: string;
};

export type VersionInfo = {
    version: string;
    released_at?: string;
    prerelease?: boolean;
    description?: string;
    changelog?: string;
    plugins?: PluginMap;
};

export type DiffEntry = {
    sha: string;
    author_name: string;
    author_email: string;
    timestamp: string;
    subject: string;
    pr_number?: number;
};

export type ChangelogDiff = {
    from_version: string;
    to_version: string;
    commits: DiffEntry[];
    diff_stat?: string;
    raw_diff?: string;
    is_rollback?: boolean;
    error?: string;
    plugins?: PluginMap;
};

export type PromotionRequest = {
    service: string;
    environment: string;
    target_version: string;
    mode?: string;
    user?: string;
    email?: string;
    comment?: string;
};

export type PromotionResult = {
    success: boolean;
    mode: string;
    commit_sha?: string;
    branch?: string;
    pr_number?: number;
    pr_url?: string;
    message: string;
    target_file: string;
    old_version?: string;
    new_version: string;
};

export type PluginData = {
    plugin_id: string;
    plugin_name?: string;
    plugin_version?: string;
    status: 'ok' | 'running' | 'stale' | 'error' | string;
    updated_at: string;
    error?: string;
    data?: Record<string, any> | any;
};

export type PluginMap = Record<string, PluginData>;

export type PluginUICondition = {
    ptr: string;
    eq?: unknown;
    neq?: unknown;
    gt?: number;
    gte?: number;
    lt?: number;
    lte?: number;
    exists?: boolean;
    in?: unknown[];
    and?: PluginUICondition;
    or?: PluginUICondition;
};

export type PluginUIRule = {
    when: PluginUICondition;
    tone?: 'neutral' | 'info' | 'success' | 'warning' | 'danger' | string;
    text?: string;
    style?: Record<string, string>;
};

export type PluginUIActionTrigger = {
    open_view?: string;
    invoke_action?: string;
    params?: Record<string, any>;
    confirm?: string;
};

export type PluginUIBlockItem = {
    label: string;
    bind?: string;
    template?: string;
    render?: string;
    href_bind?: string;
    tone?: string;
    style?: Record<string, string>;
    rules?: PluginUIRule[];
};

export type PluginUITableColumn = {
    header: string;
    bind?: string;
    template?: string;
    render?: string;
    href_bind?: string;
    align?: 'left' | 'center' | 'right' | string;
    width?: string;
    style?: Record<string, string>;
    rules?: PluginUIRule[];
};

export type PluginUIBlockAction = {
    label: string;
    icon?: string;
    tone?: string;
    on_click?: PluginUIActionTrigger;
};

export type PluginUIBlock = {
    kind: 'heading' | 'text' | 'markdown' | 'kv_list' | 'stat_grid' | 'table' | 'alert' | 'code' | 'progress' | 'action_bar' | 'empty' | string;
    title?: string;
    text?: string;
    bind?: string;
    template?: string;
    tone?: string;
    style?: Record<string, string>;
    items?: PluginUIBlockItem[];
    columns?: PluginUITableColumn[];
    actions?: PluginUIBlockAction[];
    rules?: PluginUIRule[];
};

export type PluginUIView = {
    presentation: 'modal' | 'drawer' | string;
    title: string;
    load_action?: string;
    blocks?: PluginUIBlock[];
};

export type PluginUISlot = {
    id: string;
    slot: string;
    header?: string;
    label?: string;
    title?: string;
    icon?: string;
    position?: string;
    align?: 'left' | 'center' | 'right' | string;
    width?: string;
    bind?: string;
    template?: string;
    empty?: string;
    render?: 'text' | 'badge' | 'metric' | 'link' | 'progress' | string;
    href_bind?: string;
    tone?: string;
    style?: Record<string, string>;
    rules?: PluginUIRule[];
    blocks?: PluginUIBlock[];
    on_click?: PluginUIActionTrigger;
};

export type PluginUISpec = {
    views?: Record<string, PluginUIView>;
    slots?: PluginUISlot[];
};

export type PluginActionSpec = {
    id: string;
    title: string;
    description?: string;
    scope?: string;
    required_permission?: string;
    expose_mcp?: boolean;
    input_schema?: Record<string, any>;
};

export type PluginStatus = {
    id: string;
    name: string;
    version: string;
    description?: string;
    enabled: boolean;
    loaded: boolean;
    error?: string;
    depends_on?: string[];
    actions?: PluginActionSpec[];
    ui?: PluginUISpec;
};

export type PluginEventEnvelope = {
    schema_version: string;
    plugin_id: string;
    run_id?: string;
    seq: number;
    timestamp: string;
    target?: {
        kind: string;
        service?: string;
        environment?: string;
        version?: string;
        key?: string;
    };
    kind: string;
    payload?: any;
};

export type PluginActionRequest = {
    service?: string;
    environment?: string;
    version?: string;
    input?: Record<string, any>;
};

export type PluginActionResult = {
    run_id: string;
    plugin_id: string;
    action: string;
    status: string;
    result?: any;
    enrichment?: {
        entity_kind: string;
        entity_key: string;
        data: any;
    };
    error?: string;
};
