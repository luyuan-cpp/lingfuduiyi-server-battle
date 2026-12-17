package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// FreeLLMProviderSpec defines one free OpenAI-compatible provider entry in free_llm_providers.json.
// Never store plaintext keys in config files: only reference environment variable names via APIKeyEnv.
type FreeLLMProviderSpec struct {
	Name                   string   `json:"name"`
	Enabled                bool     `json:"enabled"`
	BaseURL                string   `json:"base_url"`
	APIKeyEnv              string   `json:"api_key_env"`
	RequireAPIKey          bool     `json:"require_api_key"`
	RequireFreeSuffix      bool     `json:"require_free_suffix"`
	Model                  string   `json:"model"` // "auto" queries /models and selects the highest-priority free model
	FallbackModel          string   `json:"fallback_model"`
	FreeModelAllowlist     []string `json:"free_model_allowlist"`
	PreferredModelPrefixes []string `json:"preferred_model_prefixes"`
	DenyKeywords           []string `json:"deny_keywords"`
	TimeoutMs              int      `json:"timeout_ms"`
}

type FreeLLMRegistryConfig struct {
	Schema             string                `json:"schema"`
	RefreshIntervalSec int                   `json:"refresh_interval_sec"`
	DefaultTimeoutMs   int                   `json:"default_timeout_ms"`
	DefaultCooldownSec int                   `json:"default_cooldown_sec"`
	Providers          []FreeLLMProviderSpec `json:"providers"`
}

type providerRuntimeState struct {
	cooldownUntil time.Time
	cachedModel   string
	modelCachedAt time.Time
}

// MultiProviderFreeLLMAdvisor cascades across free LLM providers, auto-discovers the
// strongest free model via /v1/models, enforces free-tier guards (:free / allowlist),
// strips <think> blocks and markdown fences, cools down HTTP 429 sources, and
// hot-reloads free_llm_providers.json by file mtime with zero restart.
type MultiProviderFreeLLMAdvisor struct {
	configPath string
	client     *http.Client
	envLookup  func(string) string
	nowFn      func() time.Time

	mu              sync.Mutex
	cfg             FreeLLMRegistryConfig
	lastLoadedMtime time.Time
	lastStatCheck   time.Time
	states          map[string]*providerRuntimeState
	lastUsed        string
}

func NewMultiProviderFreeLLMAdvisor(configPath string, httpClient *http.Client) (*MultiProviderFreeLLMAdvisor, error) {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 3 * time.Second}
	}
	a := &MultiProviderFreeLLMAdvisor{
		configPath: strings.TrimSpace(configPath),
		client:     httpClient,
		envLookup:  os.Getenv,
		nowFn:      time.Now,
		states:     map[string]*providerRuntimeState{},
	}
	if err := a.reloadLocked(true); err != nil {
		return nil, err
	}
	return a, nil
}

func (a *MultiProviderFreeLLMAdvisor) reloadLocked(force bool) error {
	if a.configPath == "" {
		return errors.New("free llm config path is empty")
	}
	now := a.nowFn()
	if !force && !now.Before(a.lastStatCheck) && now.Sub(a.lastStatCheck) < 2*time.Second {
		return nil
	}
	a.lastStatCheck = now
	fi, err := os.Stat(a.configPath)
	if err != nil {
		return err
	}
	if !force && fi.ModTime().Equal(a.lastLoadedMtime) {
		return nil
	}
	raw, err := os.ReadFile(a.configPath)
	if err != nil {
		return err
	}
	var parsed FreeLLMRegistryConfig
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return fmt.Errorf("parse %s: %w", a.configPath, err)
	}
	if parsed.RefreshIntervalSec <= 0 {
		parsed.RefreshIntervalSec = 1800
	}
	if parsed.DefaultTimeoutMs < 300 {
		parsed.DefaultTimeoutMs = 1400
	}
	if parsed.DefaultCooldownSec <= 0 {
		parsed.DefaultCooldownSec = 45
	}
	a.cfg = parsed
	a.lastLoadedMtime = fi.ModTime()
	// Reset cached models on config reload so hot-edited preferences take effect immediately.
	for _, st := range a.states {
		st.cachedModel = ""
		st.modelCachedAt = time.Time{}
	}
	return nil
}

// ActiveSelection returns the last provider/model successfully used (for diagnostics & tests).
func (a *MultiProviderFreeLLMAdvisor) ActiveSelection() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.lastUsed
}

func (a *MultiProviderFreeLLMAdvisor) Advise(ctx context.Context, req AdviceRequest) (TacticalAdvice, error) {
	a.mu.Lock()
	_ = a.reloadLocked(false)
	cfg := a.cfg
	now := a.nowFn()
	candidates := make([]FreeLLMProviderSpec, 0, len(cfg.Providers))
	for _, p := range cfg.Providers {
		if !p.Enabled || strings.TrimSpace(p.BaseURL) == "" {
			continue
		}
		key := ""
		if strings.TrimSpace(p.APIKeyEnv) != "" {
			key = strings.TrimSpace(a.envLookup(p.APIKeyEnv))
		}
		if p.RequireAPIKey && key == "" {
			continue
		}
		st := a.states[p.Name]
		if st != nil && now.Before(st.cooldownUntil) {
			continue
		}
		candidates = append(candidates, p)
	}
	a.mu.Unlock()

	if len(candidates) == 0 {
		return TacticalAdvice{}, errors.New("no enabled free llm providers with credentials available")
	}

	var lastErr error
	for _, prov := range candidates {
		apiKey := ""
		if strings.TrimSpace(prov.APIKeyEnv) != "" {
			apiKey = strings.TrimSpace(a.envLookup(prov.APIKeyEnv))
		}
		timeoutMs := prov.TimeoutMs
		if timeoutMs <= 0 {
			timeoutMs = cfg.DefaultTimeoutMs
		}
		timeout := time.Duration(timeoutMs) * time.Millisecond
		if timeout > 3*time.Second {
			timeout = 3 * time.Second
		}

		model, err := a.resolveModel(ctx, prov, apiKey, time.Duration(cfg.RefreshIntervalSec)*time.Second, timeout)
		if err != nil {
			lastErr = err
			a.markCooldown(prov.Name, time.Duration(cfg.DefaultCooldownSec)*time.Second)
			continue
		}

		adv, statusCode, err := a.callProvider(ctx, prov, apiKey, model, req, timeout)
		if err != nil {
			lastErr = err
			cool := time.Duration(cfg.DefaultCooldownSec) * time.Second
			if statusCode == http.StatusTooManyRequests {
				cool = cool * 2
			}
			a.markCooldown(prov.Name, cool)
			continue
		}
		a.mu.Lock()
		a.lastUsed = prov.Name + "/" + model
		a.mu.Unlock()
		return adv, nil
	}
	if lastErr == nil {
		lastErr = errors.New("all free llm providers failed")
	}
	return TacticalAdvice{}, lastErr
}

func (a *MultiProviderFreeLLMAdvisor) markCooldown(name string, dur time.Duration) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.states[name]
	if st == nil {
		st = &providerRuntimeState{}
		a.states[name] = st
	}
	st.cooldownUntil = a.nowFn().Add(dur)
}

func (a *MultiProviderFreeLLMAdvisor) resolveModel(
	ctx context.Context,
	prov FreeLLMProviderSpec,
	apiKey string,
	refreshTTL time.Duration,
	timeout time.Duration,
) (string, error) {
	if !strings.EqualFold(strings.TrimSpace(prov.Model), "auto") && strings.TrimSpace(prov.Model) != "" {
		chosen := strings.TrimSpace(prov.Model)
		if !isModelAllowedFree(chosen, prov) {
			return "", fmt.Errorf("configured model %q violates free-tier guard for %s", chosen, prov.Name)
		}
		return chosen, nil
	}

	a.mu.Lock()
	st := a.states[prov.Name]
	if st != nil && st.cachedModel != "" && a.nowFn().Sub(st.modelCachedAt) < refreshTTL {
		m := st.cachedModel
		a.mu.Unlock()
		return m, nil
	}
	a.mu.Unlock()

	modelsURL := strings.TrimRight(prov.BaseURL, "/") + "/models"
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, modelsURL, nil)
	if err != nil {
		return a.fallbackFreeModel(prov)
	}
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return a.fallbackFreeModel(prov)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if err != nil || resp.StatusCode >= 300 {
		return a.fallbackFreeModel(prov)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil {
		return a.fallbackFreeModel(prov)
	}
	ids := make([]string, 0, len(list.Data))
	for _, m := range list.Data {
		if id := strings.TrimSpace(m.ID); id != "" && isModelAllowedFree(id, prov) {
			ids = append(ids, id)
		}
	}
	chosen := pickBestFreeModel(ids, prov.PreferredModelPrefixes)
	if chosen == "" {
		return a.fallbackFreeModel(prov)
	}

	a.mu.Lock()
	st = a.states[prov.Name]
	if st == nil {
		st = &providerRuntimeState{}
		a.states[prov.Name] = st
	}
	st.cachedModel = chosen
	st.modelCachedAt = a.nowFn()
	a.mu.Unlock()
	return chosen, nil
}

func (a *MultiProviderFreeLLMAdvisor) fallbackFreeModel(prov FreeLLMProviderSpec) (string, error) {
	fb := strings.TrimSpace(prov.FallbackModel)
	if fb == "" || !isModelAllowedFree(fb, prov) {
		return "", fmt.Errorf("no eligible free model found for provider %s", prov.Name)
	}
	return fb, nil
}

func isModelAllowedFree(modelID string, prov FreeLLMProviderSpec) bool {
	lower := strings.ToLower(strings.TrimSpace(modelID))
	if lower == "" {
		return false
	}
	if prov.RequireFreeSuffix && !strings.HasSuffix(lower, ":free") {
		return false
	}
	for _, deny := range prov.DenyKeywords {
		if d := strings.ToLower(strings.TrimSpace(deny)); d != "" && strings.Contains(lower, d) {
			return false
		}
	}
	if len(prov.FreeModelAllowlist) > 0 {
		ok := false
		for _, allowed := range prov.FreeModelAllowlist {
			if strings.EqualFold(strings.TrimSpace(allowed), modelID) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func pickBestFreeModel(ids []string, preferredPrefixes []string) string {
	if len(ids) == 0 {
		return ""
	}
	// Sort descending so newer version numbers (e.g. v3 > v2, 2.5 > 2.0) win within a prefix tier.
	sorted := append([]string(nil), ids...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] > sorted[j] })
	for _, pref := range preferredPrefixes {
		lp := strings.ToLower(strings.TrimSpace(pref))
		if lp == "" {
			continue
		}
		for _, id := range sorted {
			if strings.HasPrefix(strings.ToLower(id), lp) {
				return id
			}
		}
	}
	return sorted[0]
}

func (a *MultiProviderFreeLLMAdvisor) callProvider(
	ctx context.Context,
	prov FreeLLMProviderSpec,
	apiKey string,
	model string,
	req AdviceRequest,
	timeout time.Duration,
) (TacticalAdvice, int, error) {
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	stateJSON, err := json.Marshal(req)
	if err != nil {
		return TacticalAdvice{}, 0, err
	}
	payload := map[string]any{
		"model":       model,
		"temperature": 0.55,
		"max_tokens":  110,
		"messages": []map[string]string{
			{
				"role": "system",
				"content": "You are a Daoist card-game macro tactician. Reply ONLY with compact JSON: " +
					`{"bias":"aggressive|tempo|defensive|control","intent_tag":"none|all_in_burst|hunt_rescuer","focus_player_id":"","banter":"<=20 Chinese chars in-character line"}.`,
			},
			{
				"role":    "user",
				"content": string(stateJSON),
			},
		},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return TacticalAdvice{}, 0, err
	}
	endpoint := strings.TrimRight(prov.BaseURL, "/") + "/chat/completions"
	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return TacticalAdvice{}, 0, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+apiKey)
	}
	resp, err := a.client.Do(httpReq)
	if err != nil {
		return TacticalAdvice{}, 0, err
	}
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return TacticalAdvice{}, resp.StatusCode, err
	}
	if resp.StatusCode >= 300 {
		return TacticalAdvice{}, resp.StatusCode, fmt.Errorf("provider %s http %d", prov.Name, resp.StatusCode)
	}
	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(bodyBytes, &completion); err != nil {
		return TacticalAdvice{}, resp.StatusCode, err
	}
	if len(completion.Choices) == 0 {
		return TacticalAdvice{}, resp.StatusCode, errors.New("llm empty choices")
	}
	parsed, err := parseLLMDirectiveJSON(completion.Choices[0].Message.Content)
	if err != nil {
		return TacticalAdvice{}, resp.StatusCode, err
	}
	parsed.Epoch = req.Epoch
	parsed.TurnNumber = req.TurnNumber
	parsed.IssuedAt = a.nowFn()
	parsed.TTL = MaxAdviceTTL
	parsed.Source = "llm:" + prov.Name + "/" + model
	return parsed, resp.StatusCode, nil
}
