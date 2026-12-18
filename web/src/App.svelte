<script lang="ts">
    import {onMount} from 'svelte';
    import {fetchServices, triggerSync, fetchAuthMe, logoutUser} from './lib/api';
    import type {ServiceResponse, AuthUser} from './types';
    import ApplicationList from './components/ApplicationList.svelte';
    import ApplicationDetail from './components/ApplicationDetail.svelte';
    import EnvironmentReleaseHealth from './components/EnvironmentReleaseHealth.svelte';
    import SimpleDeployModal from './components/SimpleDeployModal.svelte';
    import AuraBackground from './components/AuraBackground.svelte';
    import LoginView from './components/LoginView.svelte';
    import EmbedWidget from './components/EmbedWidget.svelte';
    import PluginModal from './components/plugins/PluginModal.svelte';
    import PluginDrawer from './components/plugins/PluginDrawer.svelte';
    import {pluginStore} from './lib/plugins.svelte';

    const BASE_URL = import.meta.env.BASE_URL || '/';

    type ModalState = {
        open: boolean;
        service: ServiceResponse | null;
        env: string;
        version?: string;
    };

    function trimmedPath(): string {
        const path = window.location.pathname;
        const trimmed = path.startsWith(BASE_URL) ? path.slice(BASE_URL.length) : path;
        return trimmed.replace(/^\/+|\/+$/g, '');
    }

    function parseEmbedRoute() {
        if(typeof window === 'undefined') {
            return {active: false, serviceSlug: '', envParam: '', themeParam: 'auto', titleParam: '', isAuthPopup: false};
        }
        const params = new URLSearchParams(window.location.search);
        const embedParam = params.get('embed');
        const cleanPath = trimmedPath();
        const isLegacyEmbedPath = cleanPath === 'embed' || cleanPath.startsWith('embed/');

        if(!embedParam && !isLegacyEmbedPath) {
            return {active: false, serviceSlug: '', envParam: '', themeParam: 'auto', titleParam: '', isAuthPopup: false};
        }

        const pathSlug = cleanPath.startsWith('embed/') ? decodeURIComponent(cleanPath.slice('embed/'.length)) : '';
        const querySlug = embedParam && embedParam !== '1' && embedParam !== 'true' ? embedParam : '';
        return {
            active: true,
            serviceSlug: params.get('service') || querySlug || pathSlug,
            envParam: params.get('env') || '',
            themeParam: params.get('theme') || 'auto',
            titleParam: params.get('title') || '',
            isAuthPopup: params.get('auth_popup') === '1',
        };
    }

    const embedRoute = parseEmbedRoute();

    function getSlugFromPath(): string {
        if(typeof window === 'undefined') {
            return '';
        }
        const fromQuery = new URLSearchParams(window.location.search).get('service');
        if(fromQuery) {
            return fromQuery;
        }
        return trimmedPath();
    }

    function updateUrlSlug(svcName: string, replace = false) {
        if(typeof window === 'undefined') {
            return;
        }
        const nextUrl = svcName ? `${BASE_URL}?service=${encodeURIComponent(svcName)}` : BASE_URL;
        if(replace) {
            window.history.replaceState(null, '', nextUrl);
        } else {
            window.history.pushState(null, '', nextUrl);
        }
    }

    let authChecked = $state(false);
    let currentUser = $state<AuthUser | null>(null);

    let services = $state<ServiceResponse[]>([]);
    let selectedServiceName = $state<string>(getSlugFromPath());
    let searchQuery = $state<string>('');
    let loading = $state<boolean>(true);
    let error = $state<string>('');
    let syncing = $state<boolean>(false);

    function getInitialMobileView(): 'list' | 'overview' {
        if(typeof window !== 'undefined') {
            const stored = localStorage.getItem('deploystackr_mobile_view');
            if(stored === 'list' || stored === 'overview') {
                return stored;
            }
        }
        return 'overview';
    }

    const initialMobileView = getInitialMobileView();
    let isMobile = $state<boolean>(false);
    let mobileView = $state<'list' | 'overview'>(initialMobileView);
    let mobileActivePane = $state<'list' | 'overview' | 'detail'>(getSlugFromPath() ? 'detail' : initialMobileView);
    let mobileReturnPane = $state<'list' | 'overview'>(initialMobileView);

    function handleMobileViewChange(view: 'list' | 'overview') {
        mobileView = view;
        mobileActivePane = view;
        mobileReturnPane = view;
        if(typeof localStorage !== 'undefined') {
            localStorage.setItem('deploystackr_mobile_view', view);
        }
        if(selectedServiceName) {
            selectedServiceName = '';
            if(typeof localStorage !== 'undefined') {
                localStorage.removeItem('deploystackr_return_to');
            }
            updateUrlSlug('');
        }
    }

    function getInitialSidebarCollapsed(): boolean {
        if(typeof window !== 'undefined') {
            if(window.innerWidth < 1000) {
                const savedNarrow = localStorage.getItem('sidebar_collapsed_narrow');
                return savedNarrow !== null ? savedNarrow === 'true' : true;
            }
            const saved = localStorage.getItem('sidebar_collapsed');
            return saved !== null ? saved === 'true' : false;
        }
        return false;
    }

    let isCollapsed = $state<boolean>(getInitialSidebarCollapsed());

    function toggleSidebarCollapse() {
        isCollapsed = !isCollapsed;
        if(typeof window !== 'undefined') {
            const key = window.innerWidth < 1000 ? 'sidebar_collapsed_narrow' : 'sidebar_collapsed';
            localStorage.setItem(key, String(isCollapsed));
        }
    }

    let modalState = $state<ModalState>({
        open: false,
        service: null,
        env: '',
        version: undefined,
    });

    let selectedService = $derived(
        services.find(s => s.service === selectedServiceName) || null
    );

    let previousWidth = typeof window !== 'undefined' ? window.innerWidth : 1200;

    function checkMobile() {
        if(typeof window !== 'undefined') {
            isMobile = window.innerWidth <= 860;
        }
    }

    function handleResize() {
        checkMobile();
        if(typeof window === 'undefined') {
            return;
        }
        const currentWidth = window.innerWidth;
        if(currentWidth < 1000 && previousWidth >= 1000) {
            const savedNarrow = localStorage.getItem('sidebar_collapsed_narrow');
            isCollapsed = savedNarrow !== null ? savedNarrow === 'true' : true;
        } else if(currentWidth >= 1000 && previousWidth < 1000) {
            const savedWide = localStorage.getItem('sidebar_collapsed');
            isCollapsed = savedWide !== null ? savedWide === 'true' : false;
        }
        previousWidth = currentWidth;
    }

    function loadData(): Promise<void> {
        if(services.length < 1) {
            loading = true;
        }
        error = '';
        return fetchServices()
            .then(list => {
                const prevByService = new Map(services.map(s => [s.service, s]));
                services = list.map(svc => {
                    const prev = prevByService.get(svc.service);
                    if(!prev) {
                        return svc;
                    }
                    const mergedEnvs = {...svc.environments};
                    Object.entries(mergedEnvs).forEach(([envName, envView]) => {
                        const prevStatus = prev.environments?.[envName]?.cluster_status;
                        if(!envView.cluster_status && prevStatus && (prevStatus.status === 'pending' || prevStatus.status === 'progressing')) {
                            mergedEnvs[envName] = {...envView, cluster_status: prevStatus};
                        }
                    });
                    return {...svc, environments: mergedEnvs};
                });
                let slug = getSlugFromPath();
                if(!slug && typeof localStorage !== 'undefined') {
                    const saved = localStorage.getItem('deploystackr_return_to') || '';
                    const savedSlug = saved.replace(/^\/+/, '').split('?')[0];
                    if(savedSlug && list.some(s => s.service === savedSlug)) {
                        slug = savedSlug;
                        updateUrlSlug(savedSlug, true);
                    }
                }
                const found = slug ? list.find(s => s.service === slug) : undefined;
                selectedServiceName = found ? found.service : '';
            })
            .catch((err: any) => {
                error = err.message || 'Failed to load services';
            })
            .finally(() => {
                loading = false;
            });
    }

    function handleSync() {
        syncing = true;
        triggerSync()
            .then(() => loadData())
            .catch(err => {
                console.error('Webhook sync failed', err);
            })
            .finally(() => {
                syncing = false;
            });
    }

    function handleSelectService(svcName: string) {
        selectedServiceName = svcName;
        if(svcName) {
            if(typeof localStorage !== 'undefined') {
                localStorage.setItem('deploystackr_return_to', `/${svcName}`);
            }
            if(isMobile) {
                if(mobileActivePane === 'overview' || mobileActivePane === 'list') {
                    mobileReturnPane = mobileActivePane;
                }
                mobileActivePane = 'detail';
            }
            if(getSlugFromPath() !== svcName) {
                updateUrlSlug(svcName);
            }
        } else {
            if(typeof localStorage !== 'undefined') {
                localStorage.removeItem('deploystackr_return_to');
            }
            if(isMobile) {
                mobileActivePane = mobileReturnPane || 'overview';
            }
            updateUrlSlug('');
        }
    }

    function handleBackToList() {
        selectedServiceName = '';
        if(isMobile) {
            mobileActivePane = mobileReturnPane || 'overview';
        }
        if(typeof localStorage !== 'undefined') {
            localStorage.removeItem('deploystackr_return_to');
        }
        updateUrlSlug('');
    }

    function handleOpenPromote(svc: ServiceResponse, envName?: string, targetVersion?: string) {
        modalState = {
            open: true,
            service: svc,
            env: envName || '',
            version: targetVersion,
        };
    }

    function handleCloseModal() {
        modalState = {
            open: false,
            service: null,
            env: '',
            version: undefined,
        };
    }

    function getInitialTheme(): boolean {
        if(typeof window !== 'undefined') {
            const stored = localStorage.getItem('theme');
            if(stored === 'dark') {
                return true;
            }
            if(stored === 'light') {
                return false;
            }
            return Boolean(window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
        }
        return false;
    }

    let isDark = $state<boolean>(getInitialTheme());

    function toggleTheme() {
        isDark = !isDark;
        if(typeof window !== 'undefined') {
            localStorage.setItem('theme', isDark ? 'dark' : 'light');
            document.documentElement.classList.toggle('dark', isDark);
        }
    }

    $effect(() => {
        if(typeof window !== 'undefined') {
            document.documentElement.classList.toggle('dark', isDark);
        }
    });

    $effect(() => {
        if(typeof window !== 'undefined') {
            document.title = selectedService
                ? `${selectedService.display_name || selectedService.service} | DeployStackr`
                : 'DeployStackr | GitOps Release Registry';
        }
    });

    onMount(() => {
        if(embedRoute.active) {
            return;
        }

        handleResize();
        window.addEventListener('resize', handleResize);

        const handlePopState = () => {
            const slug = getSlugFromPath();
            if(slug) {
                const found = services.find(s => s.service === slug);
                selectedServiceName = found ? found.service : slug;
                if(found && isMobile) {
                    mobileActivePane = 'detail';
                }
            } else {
                selectedServiceName = '';
                if(isMobile) {
                    mobileActivePane = mobileReturnPane || 'overview';
                }
            }
        };
        window.addEventListener('popstate', handlePopState);

        checkAuth().then(isAuthed => {
            if(isAuthed) {
                pluginStore.init();
                loadData();
            }
        });

        const interval = setInterval(() => {
            if(currentUser) {
                loadData();
            }
        }, 30000);

        const mediaQuery = window.matchMedia('(prefers-color-scheme: dark)');
        const handleSystemChange = (e: MediaQueryListEvent) => {
            if(!localStorage.getItem('theme')) {
                isDark = e.matches;
            }
        };
        mediaQuery.addEventListener('change', handleSystemChange);

        return () => {
            window.removeEventListener('resize', handleResize);
            window.removeEventListener('popstate', handlePopState);
            mediaQuery.removeEventListener('change', handleSystemChange);
            clearInterval(interval);
            pluginStore.disconnect();
        };
    });

    function checkAuth(): Promise<boolean> {
        return fetchAuthMe()
            .then(me => {
                if(me.authenticated && me.user) {
                    currentUser = me.user;
                    return true;
                }
                currentUser = null;
                return false;
            })
            .catch(err => {
                console.warn('Failed to check auth', err);
                currentUser = null;
                return false;
            })
            .finally(() => {
                authChecked = true;
            });
    }

    function handleLogout() {
        logoutUser()
            .catch(e => {
                console.error(e);
            })
            .finally(() => {
                pluginStore.disconnect();
                currentUser = null;
                services = [];
                selectedServiceName = '';
                updateUrlSlug('', true);
            });
    }
</script>

{#if embedRoute.active}
  <EmbedWidget
    serviceSlug={embedRoute.serviceSlug}
    envParam={embedRoute.envParam}
    themeParam={embedRoute.themeParam}
    titleParam={embedRoute.titleParam}
    isAuthPopup={embedRoute.isAuthPopup}
  />
{:else}
<AuraBackground dark={isDark}>
  {#if !authChecked}
    <div class="auth-loading-screen">
      <div class="spinner"></div>
      <p class="state-msg">Checking authentication...</p>
    </div>
  {:else if !currentUser}
    <LoginView onLoginSuccess={() => checkAuth().then(ok => {
        if(ok) {
            pluginStore.init();
            loadData();
        }
    })} />
  {:else}
    <div class="app-viewport">
    {#if loading && services.length === 0}
      <div class="center-state">
        <div class="spinner"></div>
        <p class="state-msg">Hydrating GitOps manifests and deployment state...</p>
      </div>
    {:else if error && services.length === 0}
      <div class="center-state">
        <div class="error-badge">Sync Failed</div>
        <p class="state-msg error-text">{error}</p>
        <button class="primary-btn" onclick={loadData}>Retry</button>
      </div>
    {:else if !isMobile}
      <!-- Desktop: Left pane full height + Right canvas content -->
      <aside class="left-sidebar-pane" class:collapsed={isCollapsed}>
        <ApplicationList
          {services}
          selectedService={selectedServiceName}
          {searchQuery}
          {isCollapsed}
          {isDark}
          user={currentUser}
          onLogout={handleLogout}
          onToggleTheme={toggleTheme}
          onSelectService={handleSelectService}
          onSearchChange={(q) => (searchQuery = q)}
          onToggleCollapse={toggleSidebarCollapse}
        />
      </aside>

      <main class="main-canvas-area" class:sidebar-collapsed={isCollapsed}>
        {#if selectedService}
          <ApplicationDetail
            service={selectedService}
            {isMobile}
            user={currentUser}
            onLogout={handleLogout}
            onBackToList={handleBackToList}
            onPromote={handleOpenPromote}
            onSync={handleSync}
          />
        {:else}
          <EnvironmentReleaseHealth
            {services}
            {currentUser}
            isMobile={false}
            {isDark}
            {syncing}
            onSelectService={handleSelectService}
            onLogout={handleLogout}
            onSync={handleSync}
          />
        {/if}
      </main>
    {:else}
      <!-- Mobile: Single pane at a time -->
      {#if mobileActivePane === 'detail' && selectedService}
        <div class="mobile-pane">
          <ApplicationDetail
            service={selectedService}
            {isMobile}
            user={currentUser}
            onLogout={handleLogout}
            onBackToList={handleBackToList}
            onPromote={handleOpenPromote}
            onSync={handleSync}
          />
        </div>
      {:else if mobileActivePane === 'overview' || (!selectedService && mobileView === 'overview')}
        <div class="mobile-pane">
          <EnvironmentReleaseHealth
            {services}
            {currentUser}
            isMobile={true}
            {isDark}
            {syncing}
            onSelectService={handleSelectService}
            onViewChange={handleMobileViewChange}
            onToggleTheme={toggleTheme}
            onLogout={handleLogout}
            onSync={handleSync}
          />
        </div>
      {:else}
        <div class="mobile-pane">
          <ApplicationList
            {services}
            selectedService={selectedServiceName}
            {searchQuery}
            {isMobile}
            currentView="list"
            user={currentUser}
            {isDark}
            onLogout={handleLogout}
            onToggleTheme={toggleTheme}
            onSelectService={handleSelectService}
            onSearchChange={(q) => (searchQuery = q)}
            onViewChange={handleMobileViewChange}
          />
        </div>
      {/if}
    {/if}

    <!-- Deployment Modal / Popover -->
    {#if modalState.open && modalState.service}
      <SimpleDeployModal
        service={modalState.service}
        initialEnv={modalState.env}
        initialVersion={modalState.version}
        onClose={handleCloseModal}
        onSuccess={loadData}
      />
    {/if}

    {#if pluginStore.activeView}
      {#if pluginStore.activeView.view.presentation === 'drawer'}
        <PluginDrawer
          active={pluginStore.activeView}
          mode="overlay"
          onClose={() => pluginStore.closeView()}
        />
      {:else}
        <PluginModal
          active={pluginStore.activeView}
          onClose={() => pluginStore.closeView()}
        />
      {/if}
    {/if}
    </div>
  {/if}
</AuraBackground>
{/if}

<style>
  .auth-loading-screen {
    width: 100vw;
    height: 100vh;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 1rem;
  }

  .app-viewport {
    height: 100vh;
    height: 100dvh;
    width: 100%;
    display: flex;
    padding: 1rem 1.25rem;
    gap: 1.15rem;
    box-sizing: border-box;
    align-items: stretch;
    overflow: hidden;
  }

  .left-sidebar-pane {
    position: fixed;
    top: 1rem;
    left: 1.25rem;
    bottom: 1rem;
    width: 290px;
    height: auto;
    max-height: calc(100vh - 2rem);
    max-height: calc(100dvh - 2rem);
    flex-shrink: 0;
    display: flex;
    flex-direction: column;
    transition: width 0.25s cubic-bezier(0.16, 1, 0.3, 1);
    z-index: 50;
  }

  .left-sidebar-pane.collapsed {
    width: 72px;
  }

  .main-canvas-area {
    flex: 1;
    min-width: 0;
    height: 100%;
    max-height: 100%;
    min-height: 0;
    margin-left: calc(290px + 1.15rem);
    display: flex;
    flex-direction: column;
    overflow: hidden;
    transition: margin-left 0.25s cubic-bezier(0.16, 1, 0.3, 1);
  }

  .main-canvas-area.sidebar-collapsed {
    margin-left: calc(72px + 1.15rem);
  }

  .mobile-pane {
    width: 100%;
    height: 100%;
    max-height: 100%;
    min-height: 0;
    display: flex;
    flex-direction: column;
    overflow: hidden;
  }

  .mobile-pane :global(.app-list-pane) {
    flex-grow: 1;
  }

  .center-state {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: 1rem;
    padding: 3rem;
  }

  .spinner {
    width: 34px;
    height: 34px;
    border: 3px solid rgba(99, 102, 241, 0.2);
    border-top-color: var(--accent-coral);
    border-radius: 50%;
    animation: spin 0.8s linear infinite;
  }

  .state-msg {
    color: var(--text-muted);
    font-size: 0.95rem;
  }

  .error-badge {
    background: #fee2e2;
    color: #dc2626;
    font-size: 0.75rem;
    font-weight: 700;
    padding: 0.25rem 0.65rem;
    border-radius: 9999px;
  }

  .error-text {
    color: #dc2626;
  }

  .primary-btn {
    background: var(--accent-coral);
    color: #ffffff;
    border: none;
    border-radius: var(--radius-pill);
    padding: 0.55rem 1.35rem;
    font-size: 0.9rem;
    font-weight: 600;
    cursor: pointer;
    box-shadow: none;
  }

  @keyframes spin {
    from {
      transform: rotate(0deg);
    }
    to {
      transform: rotate(360deg);
    }
  }

  @media (max-width: 860px) {
    .app-viewport {
      padding: 0.75rem;
      gap: 0;
      height: 100vh;
      height: 100dvh;
      max-height: 100dvh;
      overflow: hidden;
    }
  }
</style>
