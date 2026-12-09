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

// BuildAdviceRequest captures a lock-free public snapshot for the current turn epoch
// (deduplicated to at most 1 Slow-Brain request per epoch to protect free-tier RPM).
func (r *BattleRoom) BuildAdviceRequest() (AdviceRequest, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != "battle" || r.stateEpoch == 0 || r.lastPrefetchedEpoch == r.stateEpoch {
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

// SubmitTacticalAdvice applies an async Slow-Brain suggestion ONLY if the room
// is still in the exact same battle turn/epoch (Stale-State Guard). Stale or
// hallucinated fields are safely discarded without affecting Fast Brain.
func (r *BattleRoom) SubmitTacticalAdvice(adv TacticalAdvice) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != "battle" || adv.Epoch != r.stateEpoch {
		return false
	}
	clean := TacticalAdvice{
		Epoch:      adv.Epoch,
		TurnNumber: adv.TurnNumber,
		Source:     adv.Source,
	}
	b := strings.ToLower(strings.TrimSpace(adv.Bias))
	if isValidAIBias(b) {
		clean.Bias = b
	}
	focus := strings.TrimSpace(adv.FocusPlayerID)
	if focus != "" {
		for _, p := range r.Players {
			if p.Alive && !p.IsAI && p.PlayerID == focus {
				clean.FocusPlayerID = focus
				break
			}
		}
	}
	clean.Banter = sanitizeBanter(adv.Banter)
	if clean.Bias == "" && clean.FocusPlayerID == "" && clean.Banter == "" {
		return false
	}
	r.pendingAdvice = &clean
	return true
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
	parsed.Source = "llm"
	return parsed, nil
}

func parseLLMDirectiveJSON(content string) (TacticalAdvice, error) {
	start := strings.IndexByte(content, '{')
	end := strings.LastIndexByte(content, '}')
	if start < 0 || end <= start {
		return TacticalAdvice{}, errors.New("llm reply missing json object")
	}
	var out struct {
		Bias          string `json:"bias"`
		FocusPlayerID string `json:"focus_player_id"`
		Banter        string `json:"banter"`
	}
	if err := json.Unmarshal([]byte(content[start:end+1]), &out); err != nil {
		return TacticalAdvice{}, err
	}
	return TacticalAdvice{
		Bias:          out.Bias,
		FocusPlayerID: out.FocusPlayerID,
		Banter:        out.Banter,
	}, nil
}
