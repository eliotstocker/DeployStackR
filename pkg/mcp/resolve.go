package mcp

import (
	"fmt"
	"net/url"
	"path/filepath"
	"strings"

	"deploystackr/pkg/config"
)

type ResolvedService struct {
	Name   string
	Config *config.ServiceConfig
}

func NormalizeRepoSlug(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) < 1 {
		return ""
	}

	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") {
		return filepath.Clean(s)
	}

	s = strings.TrimRight(s, "/")
	s = strings.TrimSuffix(s, ".git")
	s = strings.TrimRight(s, "/")

	if !strings.Contains(s, "://") {
		//strip scp-style user@host: prefix such as git@github.com:org/repo
		if colonIdx := strings.Index(s, ":"); colonIdx > -1 && strings.Contains(s[:colonIdx], "@") {
			s = s[colonIdx+1:]
		}
	} else if u, err := url.Parse(s); err == nil && u.Path != "" {
		s = u.Path
	}

	s = strings.TrimPrefix(s, "/")
	parts := strings.Split(s, "/")
	if len(parts) >= 3 && (strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":")) {
		s = strings.Join(parts[1:], "/")
	}

	return strings.ToLower(strings.TrimSpace(s))
}

func OrderedServiceNames(cfg *config.Config) []string {
	return cfg.OrderedServiceNames()
}

func OrderedEnvironments(svcCfg *config.ServiceConfig, globalPriority []string) []string {
	return config.OrderedEnvironments(svcCfg, globalPriority)
}

func ResolveServices(cfg *config.Config, service, contextRepo string) ([]ResolvedService, error) {
	service = strings.TrimSpace(service)
	contextRepo = strings.TrimSpace(contextRepo)

	if cfg == nil || len(cfg.Services) < 1 {
		if service != "" || contextRepo != "" {
			return nil, fmt.Errorf("no services are configured")
		}
		return []ResolvedService{}, nil
	}

	ordered := cfg.OrderedServiceNames()

	if service == "" && contextRepo == "" {
		res := make([]ResolvedService, 0, len(ordered))
		for _, name := range ordered {
			res = append(res, ResolvedService{Name: name, Config: cfg.Services[name]})
		}
		return res, nil
	}

	if service != "" {
		matched, matchErr := findServiceByName(cfg, ordered, service)
		if matchErr != nil {
			return nil, matchErr
		}
		if matched != nil {
			if contextRepo != "" {
				repoToCheck := matched.Config.Context.Repo
				if repoToCheck == "" {
					repoToCheck = matched.Config.Source.Repository
				}
				if NormalizeRepoSlug(repoToCheck) != NormalizeRepoSlug(contextRepo) {
					return nil, fmt.Errorf("service '%s' has context_repo '%s', which does not match requested context_repo '%s'", matched.Name, repoToCheck, contextRepo)
				}
			}
			return []ResolvedService{*matched}, nil
		}

		if (strings.Contains(service, "/") || strings.Contains(service, ":")) && contextRepo == "" {
			return resolveByContextRepo(cfg, ordered, service)
		}

		return nil, fmt.Errorf("service '%s' not found; available services: %s", service, strings.Join(ordered, ", "))
	}

	return resolveByContextRepo(cfg, ordered, contextRepo)
}

func findServiceByName(cfg *config.Config, ordered []string, service string) (*ResolvedService, error) {
	if svcCfg, ok := cfg.Services[service]; ok {
		return &ResolvedService{Name: service, Config: svcCfg}, nil
	}

	for _, name := range ordered {
		if strings.EqualFold(name, service) {
			return &ResolvedService{Name: name, Config: cfg.Services[name]}, nil
		}
	}

	var exactDisplay []ResolvedService
	var foldDisplay []ResolvedService
	for _, name := range ordered {
		svcCfg := cfg.Services[name]
		if svcCfg == nil || strings.TrimSpace(svcCfg.DisplayName) == "" {
			continue
		}
		if svcCfg.DisplayName == service {
			exactDisplay = append(exactDisplay, ResolvedService{Name: name, Config: svcCfg})
		} else if strings.EqualFold(svcCfg.DisplayName, service) {
			foldDisplay = append(foldDisplay, ResolvedService{Name: name, Config: svcCfg})
		}
	}

	if len(exactDisplay) == 1 {
		return &exactDisplay[0], nil
	}
	if len(exactDisplay) > 1 {
		names := make([]string, 0, len(exactDisplay))
		for _, m := range exactDisplay {
			names = append(names, m.Name)
		}
		return nil, fmt.Errorf("multiple services share display_name '%s' (%s); specify service slug explicitly", service, strings.Join(names, ", "))
	}
	if len(foldDisplay) == 1 {
		return &foldDisplay[0], nil
	}
	if len(foldDisplay) > 1 {
		names := make([]string, 0, len(foldDisplay))
		for _, m := range foldDisplay {
			names = append(names, m.Name)
		}
		return nil, fmt.Errorf("multiple services share display_name '%s' (%s); specify service slug explicitly", service, strings.Join(names, ", "))
	}

	return nil, nil
}

func resolveByContextRepo(cfg *config.Config, ordered []string, contextRepo string) ([]ResolvedService, error) {
	want := NormalizeRepoSlug(contextRepo)
	if want == "" {
		return nil, fmt.Errorf("context_repo cannot be empty")
	}

	var matches []ResolvedService
	for _, name := range ordered {
		svcCfg := cfg.Services[name]
		if svcCfg != nil && svcCfg.Context.Repo != "" && NormalizeRepoSlug(svcCfg.Context.Repo) == want {
			matches = append(matches, ResolvedService{Name: name, Config: svcCfg})
		}
	}

	if len(matches) < 1 {
		for _, name := range ordered {
			svcCfg := cfg.Services[name]
			if svcCfg != nil && svcCfg.Source.Repository != "" && NormalizeRepoSlug(svcCfg.Source.Repository) == want {
				matches = append(matches, ResolvedService{Name: name, Config: svcCfg})
			}
		}
	}

	if len(matches) < 1 {
		return nil, fmt.Errorf("no service found matching context_repo '%s'", contextRepo)
	}

	return matches, nil
}

func ResolveSingleService(cfg *config.Config, service, contextRepo string) (string, *config.ServiceConfig, error) {
	if strings.TrimSpace(service) == "" && strings.TrimSpace(contextRepo) == "" {
		return "", nil, fmt.Errorf("either 'service' or 'context_repo' is required")
	}

	matches, err := ResolveServices(cfg, service, contextRepo)
	if err != nil {
		return "", nil, err
	}
	if len(matches) < 1 {
		return "", nil, fmt.Errorf("no matching service found")
	}
	if len(matches) > 1 {
		names := make([]string, 0, len(matches))
		for _, m := range matches {
			names = append(names, m.Name)
		}
		return "", nil, fmt.Errorf("multiple services match context_repo '%s' (%s); specify 'service' explicitly", contextRepo, strings.Join(names, ", "))
	}

	return matches[0].Name, matches[0].Config, nil
}

func ResolveEnvironment(svcName string, svcCfg *config.ServiceConfig, env string) (string, *config.EnvironmentConfig, error) {
	if svcCfg == nil || len(svcCfg.Environments) < 1 {
		return "", nil, fmt.Errorf("no environments configured for service '%s'", svcName)
	}

	orderedEnvs := config.OrderedEnvironments(svcCfg, nil)
	env = strings.TrimSpace(env)

	if env == "" {
		if len(svcCfg.Environments) == 1 {
			sole := orderedEnvs[0]
			return sole, svcCfg.Environments[sole], nil
		}
		return "", nil, fmt.Errorf("'environment' is required for service '%s' (available: %s)", svcName, strings.Join(orderedEnvs, ", "))
	}

	if envCfg, ok := svcCfg.Environments[env]; ok {
		return env, envCfg, nil
	}

	for _, name := range orderedEnvs {
		if strings.EqualFold(name, env) {
			return name, svcCfg.Environments[name], nil
		}
	}

	return "", nil, fmt.Errorf("environment '%s' not found for service '%s' (available: %s)", env, svcName, strings.Join(orderedEnvs, ", "))
}
