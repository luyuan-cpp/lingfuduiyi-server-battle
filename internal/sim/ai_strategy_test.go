package sim

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

func TestAISparringLethalHoldHealAndSmartCoin(t *testing.T) {
	// 1. Lethal detection: AI must finish 5-HP opponent instead of trading into a non-taunt minion.
	rm, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:         "rm_ai_lethal",
		Mode:           "duel_pvp",
		FillAIOpponent: true,
		Players:        []protocol.CreateRoomPlayer{makePlayer("p1", "测试道友", "hero-01", "f01")},
	}, 101)
	if err != nil {
		t.Fatalf("NewBattleRoom: %v", err)
	}
	_, _ = rm.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})

	rm.mu.Lock()
	human := rm.Players[0]
	ai := rm.Players[1]
	human.HP = 5
	human.Armor = 0
	human.Board = []*CardInstance{rm.newInstLocked(CardByID["collectible-f01-minion-01"])} // 2/2 non-taunt bait
	ai.MaxMana = 2
	ai.Mana = 2
	ai.Hand = []*CardInstance{rm.newInstLocked(CardByID["collectible-f01-spell-01"])} // 1-cost 3 dmg
	attacker := rm.newInstLocked(CardByID["collectible-f01-minion-03"])               // 3/3
	attacker.CanAttack = true
	ai.Board = []*CardInstance{attacker}
	rm.aiPersona = "control" // even a control persona must take obvious lethal!
	rm.runAITurnLocked(ai)
	rm.mu.Unlock()

	snap := rm.SnapshotFor("p1")
	if snap.Phase != "finished" || snap.WinnerTeam != ai.PlayerID {
		t.Fatalf("expected AI to execute lethal finish, got phase=%s winner=%s humanHP=%d", snap.Phase, snap.WinnerTeam, snap.Players[0].HP)
	}
	if len(snap.AITurnSteps) < 3 || snap.AITurnSteps[0].Action != "think" || snap.AITurnSteps[len(snap.AITurnSteps)-1].Action != "banter" {
		t.Fatalf("expected structured human-paced AITurnSteps (think -> plays -> banter), got %+v", snap.AITurnSteps)
	}

	// 2. Full-HP heal restraint & smart coin conservation:
	//    AI at 30/30 HP with 1 mana, 借气符 (+1 mana), 回春露 (1 mana heal), and a 5-cost card
	//    must NOT waste 回春露 at full HP and must NOT pop 借气符 when it unlocks nothing.
	rm2, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:         "rm_ai_restraint",
		Mode:           "duel_pvp",
		FillAIOpponent: true,
		Players:        []protocol.CreateRoomPlayer{makePlayer("p1", "测试道友", "hero-01", "f01")},
	}, 202)
	_, _ = rm2.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})

	rm2.mu.Lock()
	ai2 := rm2.Players[1]
	ai2.HP = ai2.MaxHP
	ai2.MaxMana = 1
	ai2.Mana = 1
	ai2.Hero = HeroByID["hero-03"]
	ai2.Board = nil
	ai2.Hand = []*CardInstance{
		rm2.newInstLocked(CardByID["system-compensation-01"]),    // 借气符 (0 mana -> +1)
		rm2.newInstLocked(CardByID["collectible-f03-spell-01"]),  // 回春露 (1 mana heal 4)
		rm2.newInstLocked(CardByID["collectible-f03-minion-09"]), // 5 mana minion
	}
	rm2.ActiveIdx = 1
	rm2.runAITurnLocked(ai2)
	hasCoin := false
	hasHeal := false
	for _, c := range ai2.Hand {
		if c.Def.ID == "system-compensation-01" {
			hasCoin = true
		}
		if c.Def.ID == "collectible-f03-spell-01" {
			hasHeal = true
		}
	}
	rm2.mu.Unlock()

	if !hasCoin || !hasHeal {
		t.Fatalf("expected AI to hold 借气符 and 回春露 when full HP and coin unlocks nothing (hasCoin=%v hasHeal=%v)", hasCoin, hasHeal)
	}
}

func TestAISparringTauntAndSingleRelicSwingPerTurn(t *testing.T) {
	rm, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:         "rm_ai_taunt",
		Mode:           "duel_pvp",
		FillAIOpponent: true,
		Players:        []protocol.CreateRoomPlayer{makePlayer("p1", "测试道友", "hero-01", "f01")},
	}, 303)
	_, _ = rm.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})

	rm.mu.Lock()
	human := rm.Players[0]
	ai := rm.Players[1]
	human.HP = 25
	human.Board = []*CardInstance{rm.newInstLocked(CardByID["collectible-f01-minion-03"])} // 3/3 Taunt
	ai.Hand = nil
	ai.Mana = 0
	ai.RelicAttack = 3
	ai.RelicDurability = 3
	rm.ActiveIdx = 1
	rm.runAITurnLocked(ai)
	remDur := ai.RelicDurability
	tauntLeft := len(human.Board)
	rm.mu.Unlock()

	if remDur != 2 {
		t.Fatalf("expected AI to swing relic at most once per turn (durability 3->2), got %d", remDur)
	}
	if tauntLeft != 0 {
		t.Fatalf("expected AI relic swing to clear 3-HP taunt, remaining minions=%d", tauntLeft)
	}
}

func TestBossArchetypeAdaptiveTargetingAndSuppressionMemory(t *testing.T) {
	p1 := makePlayer("p1", "剑修主C", "hero-01", "f01")
	p2 := makePlayer("p2", "残血符师", "hero-02", "f02")
	p3 := makePlayer("p3", "满血丹修", "hero-03", "f03")

	// 1. enemy-02 (竹影剑客) should hunt low-HP player p2 on Turn 2+
	rmAssn, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_boss_assn",
		Mode:    "coop_raid",
		BossID:  "enemy-02",
		Players: []protocol.CreateRoomPlayer{p1, p2, p3},
	}, 11)
	rmAssn.mu.Lock()
	rmAssn.TurnNumber = 2
	rmAssn.Players[0].HP = 30
	rmAssn.Players[1].HP = 6
	rmAssn.Players[2].HP = 30
	rmAssn.Boss.HP = rmAssn.Boss.MaxHP // full HP -> strongly favors heavy_cleave
	rmAssn.setBossTelegraphLocked()
	kind := rmAssn.Boss.TelegraphKind
	tgt := rmAssn.Boss.TelegraphTargetID
	rmAssn.mu.Unlock()
	if kind != "heavy_cleave" || tgt != "p2" {
		t.Fatalf("expected 竹影剑客 to hunt low-HP p2 with heavy_cleave, got kind=%s tgt=%s", kind, tgt)
	}

	// 2. enemy-05 (雷台守将) focuses top-DPS / parry-grudge player p1
	rmThunder, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_boss_thunder",
		Mode:    "coop_raid",
		BossID:  "enemy-05",
		Players: []protocol.CreateRoomPlayer{p1, p2, p3},
	}, 22)
	rmThunder.mu.Lock()
	rmThunder.TurnNumber = 3
	rmThunder.Players[0].DamageDealt = 24
	rmThunder.Boss.LastParriedByID = "p1"
	rmThunder.Boss.HP = rmThunder.Boss.MaxHP
	rmThunder.setBossTelegraphLocked()
	tKind := rmThunder.Boss.TelegraphKind
	tTgt := rmThunder.Boss.TelegraphTargetID
	rmThunder.mu.Unlock()
	if tKind != "heavy_cleave" || tTgt != "p1" {
		t.Fatalf("expected 雷台守将 to lock onto high-DPS parrier p1, got kind=%s tgt=%s", tKind, tTgt)
	}

	// 3. enemy-04 (赤炉药翁) adapts away from boss_heal right after its heal was suppressed
	rmAlch, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_boss_alch",
		Mode:    "coop_raid",
		BossID:  "enemy-04",
		Players: []protocol.CreateRoomPlayer{p1},
	}, 33)
	rmAlch.mu.Lock()
	rmAlch.TurnNumber = 4
	rmAlch.Boss.HP = rmAlch.Boss.MaxHP - 6
	rmAlch.Boss.LastTelegraphKind = "boss_heal"
	rmAlch.Boss.LastHealSuppressed = true
	rmAlch.setBossTelegraphLocked()
	alchKind := rmAlch.Boss.TelegraphKind
	rmAlch.mu.Unlock()
	if alchKind != "heavy_cleave" {
		t.Fatalf("expected 赤炉药翁 to adapt to heavy_cleave after heal was suppressed, got %s", alchKind)
	}
}

func TestAsyncSlowBrainOpenAICompatAndStaleEpochGuard(t *testing.T) {
	// Mock OpenAI-compatible free LLM (e.g. Ollama / Groq / Gemini) returning fenced JSON
	var seenAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{
				{
					"message": map[string]string{
						"content": "```json\n{\"bias\":\"aggressive\",\"focus_player_id\":\"p2\",\"banter\":\"贫道看穿你后排破绽！\"}\n```",
					},
				},
			},
		})
	}))
	defer srv.Close()

	advisor := NewOpenAICompatAdvisor(OpenAICompatConfig{
		Endpoint: srv.URL,
		Model:    "qwen2.5:3b",
		APIKey:   "free-tier-token",
		Timeout:  800 * time.Millisecond,
	})

	rm, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_llm_01",
		Mode:   "coop_raid",
		BossID: "enemy-06",
		Players: []protocol.CreateRoomPlayer{
			makePlayer("p1", "道友甲", "hero-01", "f01"),
			makePlayer("p2", "道友乙", "hero-02", "f02"),
		},
	}, 77)
	_, _ = rm.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	_, _ = rm.ApplyAction("p2", protocol.ClientAction{Type: "mulligan"})

	// 1. BuildAdviceRequest captures Turn 1 epoch once (deduplicated)
	req, ok := rm.BuildAdviceRequest()
	if !ok || req.Epoch != 1 || req.Role != "boss" {
		t.Fatalf("expected valid Turn 1 epoch=1 boss advice request, got ok=%v %+v", ok, req)
	}
	if _, dup := rm.BuildAdviceRequest(); dup {
		t.Fatalf("expected BuildAdviceRequest to deduplicate within the same epoch")
	}

	adv, err := advisor.Advise(context.Background(), req)
	if err != nil {
		t.Fatalf("advisor.Advise failed: %v", err)
	}
	if seenAuth != "Bearer free-tier-token" {
		t.Fatalf("expected Bearer auth header, got %q", seenAuth)
	}
	if !rm.SubmitTacticalAdvice(adv) {
		t.Fatalf("expected fresh epoch=%d advice to be accepted", req.Epoch)
	}

	// End Turn 1 for both players -> Boss consumes fresh Slow-Brain advice for Turn 2 telegraph!
	_, _ = rm.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"})
	_, _ = rm.ApplyAction("p2", protocol.ClientAction{Type: "end_turn"})
	snap2 := rm.SnapshotFor("p1")
	if !strings.Contains(snap2.Boss.Intent, "贫道看穿你后排破绽！") {
		t.Fatalf("expected Turn 2 boss intent to include fresh LLM banter, got: %s", snap2.Boss.Intent)
	}

	// 2. STALE-STATE GUARD: simulate a slow async coroutine returning Turn 1 advice AFTER room moved to Turn 2 (epoch=2)!
	staleAdv := TacticalAdvice{
		Epoch:         req.Epoch, // old epoch 1!
		TurnNumber:    1,
		Bias:          "defensive",
		FocusPlayerID: "p1",
		Banter:        "过期废话不应生效",
		Source:        "llm",
	}
	if rm.SubmitTacticalAdvice(staleAdv) {
		t.Fatalf("STALE GUARD FAILED: old-epoch LLM advice must be rejected after battlefield moved on")
	}

	// 3. Timeout / Rate-Limit (429) graceful fallback
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(350 * time.Millisecond)
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer slowSrv.Close()

	tightAdvisor := NewOpenAICompatAdvisor(OpenAICompatConfig{
		Endpoint: slowSrv.URL,
		Model:    "free-model",
		Timeout:  200 * time.Millisecond,
	})
	if _, err := tightAdvisor.Advise(context.Background(), req); err == nil {
		t.Fatalf("expected timeout error from slow LLM endpoint")
	}
}
