package sim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// AdvicePlayerBrief contains strictly public board information (never leaks hidden player hands).
type AdvicePlayerBrief struct {
	PlayerID    string `json:"player_id"`
	Nickname    string `json:"nickname"`
	HP          int    `json:"hp"`
	Armor       int    `json:"armor"`
	BoardCount  int    `json:"board_count"`
	DamageDealt int    `json:"damage_dealt"`
	IsAI        bool   `json:"is_ai"`
}

// AdviceRequest is the compact turn-level snapshot passed to the async Slow-Brain advisor.
type AdviceRequest struct {
	RoomID     string              `json:"room_id"`
	Mode       string              `json:"mode"`
	Epoch      uint64              `json:"epoch"`
	TurnNumber int                 `json:"turn_number"`
	Stance     string              `json:"stance,omitempty"`
	Role       string              `json:"role"` // "boss" or "sparring_ai"
	ActorName  string              `json:"actor_name"`
	BossHP     int                 `json:"boss_hp,omitempty"`
	BossMaxHP  int                 `json:"boss_max_hp,omitempty"`
	BossShield int                 `json:"boss_shield,omitempty"`
	Exposed    bool                `json:"exposed,omitempty"`
	Players    []AdvicePlayerBrief `json:"players"`
}

// LLMAdvisor is an optional asynchronous Slow-Brain that suggests high-level
// tactical bias, focus target, and in-character banter without blocking combat.
type LLMAdvisor interface {
	Advise(ctx context.Context, req AdviceRequest) (TacticalAdvice, error)
}

const MaxAdviceTTL = 18 * time.Second

// BuildAdviceRequest captures a lock-free public snapshot for the current turn epoch
// (deduplicated to at most 1 Slow-Brain request per epoch to protect free-tier RPM).
func (r *BattleRoom) BuildAdviceRequest() (AdviceRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != "battle" || r.stateEpoch == 0 || r.lastPrefetchedEpoch == r.stateEpoch {
		return AdviceRequest{}, false
	}
	if r.CustomPVE != nil && !r.CustomPVE.EnableFreeLLMAdvisor {
		return AdviceRequest{}, false
	}
	role := ""
	actorName := ""
	if r.Boss != nil {
		role = "boss"
		actorName = r.Boss.Def.Name
	} else {
		for _, p := range r.Players {
			if p.IsAI && p.Alive {
				role = "sparring_ai"
				actorName = p.Nickname
				break
			}
		}
	}
	if role == "" {
		return AdviceRequest{}, false
	}
	r.lastPrefetchedEpoch = r.stateEpoch
	briefs := make([]AdvicePlayerBrief, 0, len(r.Players))
	for _, p := range r.Players {
		if !p.Alive {
			continue
		}
		briefs = append(briefs, AdvicePlayerBrief{
			PlayerID:    p.PlayerID,
			Nickname:    p.Nickname,
			HP:          p.HP,
			Armor:       p.Armor,
			BoardCount:  len(p.Board),
			DamageDealt: p.DamageDealt,
			IsAI:        p.IsAI,
		})
	}
	req := AdviceRequest{
		RoomID:     r.RoomID,
		Mode:       r.Mode,
		Epoch:      r.stateEpoch,
		TurnNumber: r.TurnNumber,
		Stance:     r.CurrentStance,
		Role:       role,
		ActorName:  actorName,
		Players:    briefs,
	}
	if r.Boss != nil {
		req.BossHP = r.Boss.HP
		req.BossMaxHP = r.Boss.MaxHP
		req.BossShield = r.Boss.Shield
		req.Exposed = r.Boss.Exposed
	}
	return req, true
}

// SubmitTacticalAdvice applies an async Slow-Brain suggestion ONLY after passing
// the Epoch, TTL (<=18s), and Live Situation-Change Interceptors (retargeting dead
// focus seats, downgrading all_in_burst if target healed >=85%, intercepting
// hunt_rescuer if escort is already defeated).
func (r *BattleRoom) SubmitTacticalAdvice(adv TacticalAdvice) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != "battle" || adv.Epoch != r.stateEpoch {
		return false
	}
	now := r.now()
	ttl := adv.TTL
	if ttl <= 0 {
		ttl = MaxAdviceTTL
	}
	if !adv.IssuedAt.IsZero() && now.Sub(adv.IssuedAt) > ttl {
		return false
	}
	clean, ok := r.validateAndInterceptAdviceLocked(adv, now)
	if !ok {
		return false
	}
	r.pendingAdvice = &clean
	return true
}

func (r *BattleRoom) validateAndInterceptAdviceLocked(adv TacticalAdvice, now time.Time) (TacticalAdvice, bool) {
	ttl := adv.TTL
	if ttl <= 0 {
		ttl = MaxAdviceTTL
	}
	if !adv.IssuedAt.IsZero() && now.Sub(adv.IssuedAt) > ttl {
		return TacticalAdvice{}, false
	}
	clean := TacticalAdvice{
		Epoch:      adv.Epoch,
		TurnNumber: adv.TurnNumber,
		IssuedAt:   adv.IssuedAt,
		TTL:        ttl,
		IntentTag:  strings.ToLower(strings.TrimSpace(adv.IntentTag)),
		Source:     adv.Source,
	}
	b := strings.ToLower(strings.TrimSpace(adv.Bias))
	if isValidAIBias(b) {
		clean.Bias = b
	}

	// Situation-Change Interceptor 1: dead/missing focus target -> retarget highest-threat alive human.
	var focused *PlayerState
	focus := strings.TrimSpace(adv.FocusPlayerID)
	if focus != "" {
		for _, p := range r.Players {
			if p.Alive && !p.IsAI && p.PlayerID == focus {
				focused = p
				clean.FocusPlayerID = focus
				break
			}
		}
		if focused == nil {
			var best *PlayerState
			for _, p := range r.Players {
				if p.Alive && !p.IsAI {
					if best == nil || p.DamageDealt > best.DamageDealt || (p.DamageDealt == best.DamageDealt && p.HP < best.HP) {
						best = p
					}
				}
			}
			if best != nil {
				focused = best
				clean.FocusPlayerID = best.PlayerID
			}
		}
	}

	// Situation-Change Interceptor 2: hunt_rescuer is invalid once escort/rescuer is gone.
	if clean.IntentTag == "hunt_rescuer" && (r.Boss == nil || !r.Boss.EscortAlive) {
		clean.IntentTag = "intercepted_escort_gone"
		if clean.Bias == "aggressive" || clean.Bias == "" {
			clean.Bias = "tempo"
		}
	}

	// Situation-Change Interceptor 3: all_in_burst / aggressive on a healed-up target (>=85% HP) downgrades to tempo.
	if focused != nil && focused.MaxHP > 0 && focused.HP*100 >= focused.MaxHP*85 {
		if clean.IntentTag == "all_in_burst" || clean.Bias == "aggressive" {
			clean.IntentTag = "intercepted_target_healed"
			clean.Bias = "tempo"
		}
	}

	clean.Banter = sanitizeBanter(adv.Banter)
	if clean.Bias == "" && clean.FocusPlayerID == "" && clean.Banter == "" {
		return TacticalAdvice{}, false
	}
	return clean, true
}

func sanitizeBanter(raw string) string {
	s := strings.ReplaceAll(raw, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	const maxRunes = 28
	if utf8.RuneCountInString(s) > maxRunes {
		runes := []rune(s)
		s = string(runes[:maxRunes])
	}
	return s
}

// OpenAICompatConfig configures any OpenAI-compatible free LLM endpoint
// (local Ollama, llama.cpp, Groq, Gemini OpenAI-compat, SiliconFlow, OpenRouter :free).
type OpenAICompatConfig struct {
	Endpoint string
	Model    string
	APIKey   string
	Timeout  time.Duration
}

// OpenAICompatAdvisor calls an OpenAI-compatible /chat/completions endpoint using Go stdlib only.
// shortcut: no response streaming or retry loop; upgrade only if non-prefetch turn-blocking calls are ever added.
type OpenAICompatAdvisor struct {
	cfg    OpenAICompatConfig
	client *http.Client
}

func NewOpenAICompatAdvisor(cfg OpenAICompatConfig) *OpenAICompatAdvisor {
	timeout := cfg.Timeout
	if timeout < 200*time.Millisecond {
		timeout = 900 * time.Millisecond
	}
	if timeout > 3*time.Second {
		timeout = 3 * time.Second
	}
	cfg.Timeout = timeout
	if strings.TrimSpace(cfg.Model) == "" {
		cfg.Model = "qwen2.5:3b"
	}
	return &OpenAICompatAdvisor{
		cfg:    cfg,
		client: &http.Client{Timeout: timeout},
	}
}

func (a *OpenAICompatAdvisor) Advise(ctx context.Context, req AdviceRequest) (TacticalAdvice, error) {
	if strings.TrimSpace(a.cfg.Endpoint) == "" {
		return TacticalAdvice{}, errors.New("llm endpoint not configured")
	}
	ctx, cancel := context.WithTimeout(ctx, a.cfg.Timeout)
	defer cancel()

	stateJSON, err := json.Marshal(req)
	if err != nil {
		return TacticalAdvice{}, err
	}

	payload := map[string]any{
		"model":       a.cfg.Model,
		"temperature": 0.6,
		"max_tokens":  96,
		"messages": []map[string]string{
			{
				"role": "system",
				"content": "You are a Daoist card-game tactician. Reply ONLY with compact JSON: " +
					`{"bias":"aggressive|tempo|defensive|control","focus_player_id":"","banter":"<=20 Chinese chars in-character line"}.`,
			},
			{
				"role":    "user",
				"content": string(stateJSON),
			},
		},
	}
	rawBody, err := json.Marshal(payload)
	if err != nil {
		return TacticalAdvice{}, err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.cfg.Endpoint, bytes.NewReader(rawBody))
	if err != nil {
		return TacticalAdvice{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	if key := strings.TrimSpace(a.cfg.APIKey); key != "" {
		httpReq.Header.Set("Authorization", "Bearer "+key)
	}

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return TacticalAdvice{}, err
	}
	defer resp.Body.Close()
	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return TacticalAdvice{}, err
	}
	if resp.StatusCode >= 300 {
		return TacticalAdvice{}, fmt.Errorf("llm http %d", resp.StatusCode)
	}

	var completion struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(bodyBytes, &completion); err != nil {
		return TacticalAdvice{}, err
	}
	if len(completion.Choices) == 0 {
		return TacticalAdvice{}, errors.New("llm empty choices")
	}

	parsed, err := parseLLMDirectiveJSON(completion.Choices[0].Message.Content)
	if err != nil {
		return TacticalAdvice{}, err
	}
	parsed.Epoch = req.Epoch
	parsed.TurnNumber = req.TurnNumber
	parsed.IssuedAt = time.Now()
	parsed.TTL = MaxAdviceTTL
	parsed.Source = "llm"
	return parsed, nil
}

// stripLLMWrapper removes <think>...</think> reasoning blocks and markdown code fences.
func stripLLMWrapper(content string) string {
	s := content
	for {
		lo := strings.Index(strings.ToLower(s), "<think>")
		if lo < 0 {
			break
		}
		hi := strings.Index(strings.ToLower(s[lo:]), "</think>")
		if hi < 0 {
			s = s[:lo]
			break
		}
		s = s[:lo] + s[lo+hi+len("</think>"):]
	}
	s = strings.ReplaceAll(s, "```json", "")
	s = strings.ReplaceAll(s, "```JSON", "")
	s = strings.ReplaceAll(s, "```", "")
	return strings.TrimSpace(s)
}

func parseLLMDirectiveJSON(content string) (TacticalAdvice, error) {
	cleaned := stripLLMWrapper(content)
	start := strings.IndexByte(cleaned, '{')
	end := strings.LastIndexByte(cleaned, '}')
	if start < 0 || end <= start {
		return TacticalAdvice{}, errors.New("llm reply missing json object")
	}
	var out struct {
		Bias          string `json:"bias"`
		IntentTag     string `json:"intent_tag"`
		FocusPlayerID string `json:"focus_player_id"`
		Banter        string `json:"banter"`
	}
	if err := json.Unmarshal([]byte(cleaned[start:end+1]), &out); err != nil {
		return TacticalAdvice{}, err
	}
	return TacticalAdvice{
		Bias:          out.Bias,
		IntentTag:     out.IntentTag,
		FocusPlayerID: out.FocusPlayerID,
		Banter:        out.Banter,
	}, nil
}
