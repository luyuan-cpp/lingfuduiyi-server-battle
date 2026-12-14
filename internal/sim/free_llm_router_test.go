package sim

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

func TestMultiProviderFreeLLMAutoDiscoveryThinkStrip429FailoverAndHotReload(t *testing.T) {
	var p1Hits atomic.Int32
	var p2ChosenModel atomic.Value

	// Provider 1: always returns HTTP 429 to verify automatic cooldown + failover.
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{{"id": "llama-3.3-70b-versatile"}},
			})
			return
		}
		p1Hits.Add(1)
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"rate_limited"}`))
	}))
	defer srv1.Close()

	// Provider 2: enforces :free suffix, returns <think> + markdown fenced JSON!
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": []map[string]string{
					{"id": "deepseek/deepseek-pro-paid"},        // MUST be rejected (no :free suffix)
					{"id": "qwen/qwen2.5-7b:free"},              // lower priority prefix
					{"id": "deepseek/deepseek-r1-v3:free"},      // MUST win!
				},
			})
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		p2ChosenModel.Store(body.Model)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": "<think>analyze board carefully</think>\n```json\n{\"bias\":\"control\",\"intent_tag\":\"none\",\"focus_player_id\":\"p1\",\"banter\":\"阵法已变，且看贫道破局！\"}\n```",
					},
				},
			},
		})
	}))
	defer srv2.Close()

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "free_llm_providers.json")
	writeCfg := func(p2Prefix string) {
		cfg := FreeLLMRegistryConfig{
			Schema:             "lingfuduiyi.free-llm-providers.v1",
			RefreshIntervalSec: 1800,
			DefaultTimeoutMs:   1500,
			DefaultCooldownSec: 60,
			Providers: []FreeLLMProviderSpec{
				{
					Name:                   "prov1_429",
					Enabled:                true,
					BaseURL:                srv1.URL,
					RequireAPIKey:          false,
					Model:                  "auto",
					PreferredModelPrefixes: []string{"llama-3.3"},
				},
				{
					Name:                   "prov2_openrouter",
					Enabled:                true,
					BaseURL:                srv2.URL,
					RequireAPIKey:          false,
					RequireFreeSuffix:      true,
					Model:                  "auto",
					PreferredModelPrefixes: []string{p2Prefix},
				},
			},
		}
		raw, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
	}
	writeCfg("deepseek/")

	now := time.Date(2026, 12, 14, 10, 0, 0, 0, time.UTC)
	router, err := NewMultiProviderFreeLLMAdvisor(cfgPath, srv1.Client())
	if err != nil {
		t.Fatalf("init router: %v", err)
	}
	router.nowFn = func() time.Time { return now }

	adv, err := router.Advise(context.Background(), AdviceRequest{RoomID: "r1", Epoch: 2, TurnNumber: 2})
	if err != nil {
		t.Fatalf("Advise failed: %v", err)
	}
	if p1Hits.Load() != 1 {
		t.Fatalf("expected prov1 hit once before 429 cooldown, got %d", p1Hits.Load())
	}
	if got, _ := p2ChosenModel.Load().(string); got != "deepseek/deepseek-r1-v3:free" {
		t.Fatalf("expected :free auto-discovered model deepseek/deepseek-r1-v3:free, got %q", got)
	}
	if adv.Bias != "control" || adv.Banter == "" || strings.Contains(adv.Banter, "<think>") {
		t.Fatalf("unexpected stripped advice: %+v", adv)
	}

	// Second call while prov1 is cooling down must skip prov1 completely.
	_, err = router.Advise(context.Background(), AdviceRequest{RoomID: "r1", Epoch: 3, TurnNumber: 3})
	if err != nil {
		t.Fatalf("second Advise failed: %v", err)
	}
	if p1Hits.Load() != 1 {
		t.Fatalf("prov1 should be skipped during cooldown, got %d hits", p1Hits.Load())
	}

	// Hot-reload test: change preferred prefix to "qwen/" and bump mtime + advance clock >2s.
	writeCfg("qwen/")
	future := time.Now().Add(5 * time.Second)
	_ = os.Chtimes(cfgPath, future, future)
	now = now.Add(5 * time.Second)

	_, err = router.Advise(context.Background(), AdviceRequest{RoomID: "r1", Epoch: 4, TurnNumber: 4})
	if err != nil {
		t.Fatalf("hot-reload Advise failed: %v", err)
	}
	if got, _ := p2ChosenModel.Load().(string); got != "qwen/qwen2.5-7b:free" {
		t.Fatalf("expected hot-reloaded model qwen/qwen2.5-7b:free, got %q", got)
	}
}

func TestStaleTTLAndSituationChangeInterceptors(t *testing.T) {
	req := protocol.CreateRoomRequest{
		RoomID:      "rm_intercept",
		Mode:        "escort_rescue",
		BossID:      "enemy-02",
		CombatBonus: 0,
		Players: []protocol.CreateRoomPlayer{
			{PlayerID: "p1", Nickname: "甲", HeroID: "hero-01", BattleToken: "t1"},
			{PlayerID: "p2", Nickname: "乙", HeroID: "hero-02", BattleToken: "t2"},
		},
	}
	room, err := NewBattleRoom(req, 42)
	if err != nil {
		t.Fatalf("NewBattleRoom: %v", err)
	}
	_, _ = room.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	_, _ = room.ApplyAction("p2", protocol.ClientAction{Type: "mulligan"})

	baseNow := time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC)
	curNow := baseNow
	room.nowFn = func() time.Time { return curNow }

	// 1. Expired TTL (>18s) must be rejected immediately.
	if ok := room.SubmitTacticalAdvice(TacticalAdvice{
		Epoch:    room.stateEpoch,
		IssuedAt: baseNow.Add(-20 * time.Second),
		TTL:      MaxAdviceTTL,
		Bias:     "aggressive",
		Banter:   "过时指令",
	}); ok {
		t.Fatalf("expected expired TTL advice to be rejected")
	}

	// 2. Focus player dead -> retarget alive player; target >=85% HP -> all_in_burst downgraded to tempo!
	room.Players[0].Alive = false
	room.Players[1].HP = room.Players[1].MaxHP // 100% HP (healed full)
	if ok := room.SubmitTacticalAdvice(TacticalAdvice{
		Epoch:         room.stateEpoch,
		IssuedAt:      baseNow,
		TTL:           MaxAdviceTTL,
		Bias:          "aggressive",
		IntentTag:     "all_in_burst",
		FocusPlayerID: "p1", // dead!
		Banter:        "集火！",
	}); !ok {
		t.Fatalf("expected valid intercepted advice")
	}
	if room.pendingAdvice.FocusPlayerID != "p2" {
		t.Fatalf("expected dead focus p1 retargeted to alive p2, got %q", room.pendingAdvice.FocusPlayerID)
	}
	if room.pendingAdvice.Bias != "tempo" {
		t.Fatalf("expected all_in_burst against full-HP target downgraded to tempo, got %q", room.pendingAdvice.Bias)
	}

	// 3. Escort already dead -> hunt_rescuer intercepted and downgraded to tempo!
	room.Boss.EscortAlive = false
	if ok := room.SubmitTacticalAdvice(TacticalAdvice{
		Epoch:     room.stateEpoch,
		IssuedAt:  baseNow,
		TTL:       MaxAdviceTTL,
		Bias:      "aggressive",
		IntentTag: "hunt_rescuer",
		Banter:    "断救！",
	}); !ok {
		t.Fatalf("expected hunt_rescuer intercepted cleanly")
	}
	if room.pendingAdvice.Bias != "tempo" || room.pendingAdvice.IntentTag != "intercepted_escort_gone" {
		t.Fatalf("expected hunt_rescuer intercepted, got %+v", room.pendingAdvice)
	}
}

func TestCustomPVETemplateBoundsFeint35ExposedAndLLMToggle(t *testing.T) {
	req := protocol.CreateRoomRequest{
		RoomID:      "rm_custom_pve",
		Mode:        "coop_raid",
		BossID:      "enemy-01",
		CombatBonus: 0,
		CustomPVE: &protocol.CustomPVETemplate{
			TemplateID:            "tpl_1",
			ShareCode:             "DAO888",
			Name:                  "新春虚晃试炼",
			BossID:                "enemy-05",
			BossHPPct:             999, // must clamp to 200
			BossAtkPct:            10,  // must clamp to 70
			BossPersonality:       "feint",
			FeintRatePct:          95, // must clamp to 50
			EnableFreeLLMAdvisor:  false,
			EnableSpringEasterEgg: true,
			CreatorNickname:       "青风",
		},
		Players: []protocol.CreateRoomPlayer{
			{PlayerID: "p1", Nickname: "甲", HeroID: "hero-01", BattleToken: "t1"},
		},
	}
	room, err := NewBattleRoom(req, 7)
	if err != nil {
		t.Fatalf("NewBattleRoom: %v", err)
	}
	if room.CustomPVE.BossHPPct != 200 || room.CustomPVE.BossAtkPct != 70 || room.CustomPVE.FeintRatePct != 50 {
		t.Fatalf("custom PVE bounds not clamped: %+v", room.CustomPVE)
	}
	if !strings.Contains(room.LastCelebrationBanner, "新春工坊彩蛋") {
		t.Fatalf("expected spring easter egg banner, got %q", room.LastCelebrationBanner)
	}
	_, _ = room.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})

	// With EnableFreeLLMAdvisor=false, BuildAdviceRequest must refuse prefetch!
	if _, ok := room.BuildAdviceRequest(); ok {
		t.Fatalf("expected BuildAdviceRequest=false when custom template disables free LLM")
	}

	// Simulate feint_cleave parry -> must grant +35% ExposedBonusPct!
	room.Boss.TelegraphKind = "feint_cleave"
	room.Boss.TelegraphTargetID = "p1"
	room.Players[0].Mana = 2
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "defend_guard"}); err != nil {
		t.Fatalf("defend_guard: %v", err)
	}
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}); err != nil {
		t.Fatalf("end_turn: %v", err)
	}
	snap := room.SnapshotFor("p1")
	if !snap.Boss.Exposed || snap.Boss.ExposedBonusPct != 35 {
		t.Fatalf("expected feint parry to trigger +35%% exposed, got exposed=%v bonus=%d", snap.Boss.Exposed, snap.Boss.ExposedBonusPct)
	}
	if snap.CustomPVECode != "DAO888" {
		t.Fatalf("expected custom_pve_code DAO888, got %q", snap.CustomPVECode)
	}
}
