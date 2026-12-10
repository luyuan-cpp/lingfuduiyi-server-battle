package sim

import (
	"testing"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

func makePlayer(id, nick, hero, faction string) protocol.CreateRoomPlayer {
	return protocol.CreateRoomPlayer{
		PlayerID:    id,
		Nickname:    nick,
		HeroID:      hero,
		Faction:     faction,
		DeckCardIDs: StarterDecks[faction],
		BattleToken: "tok_" + id,
	}
}

func TestElastic1PlayerSoloInstantCoopAndAdventure(t *testing.T) {
	rm, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_solo_1",
		Mode:    "coop_raid",
		BoardID: "board-01",
		BossID:  "enemy-01",
		Players: []protocol.CreateRoomPlayer{makePlayer("p1", "剑修单刷", "hero-01", "f01")},
	}, 42)
	if err != nil {
		t.Fatalf("NewBattleRoom 1p failed: %v", err)
	}
	if rm.Boss == nil || rm.Boss.HP != BossByID["enemy-01"].BaseHP {
		t.Fatalf("expected 1p boss base HP %d, got %+v", BossByID["enemy-01"].BaseHP, rm.Boss)
	}
	// Mulligan -> battle
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "mulligan", ReplaceIndices: []int{0}}); err != nil {
		t.Fatalf("mulligan failed: %v", err)
	}
	snap := rm.SnapshotFor("p1")
	if snap.Phase != "battle" || snap.PlayerCount != 1 || snap.CombatBonus != 0 {
		t.Fatalf("unexpected post-mulligan snapshot: phase=%s cnt=%d", snap.Phase, snap.PlayerCount)
	}
	// Play 借气符 (0 cost -> +1 temp mana) and cast Hero Power
	var coinID string
	for _, c := range snap.Players[0].Hand {
		if c.CardID == "system-compensation-01" {
			coinID = c.InstanceID
		}
	}
	if coinID == "" {
		t.Fatalf("expected 借气符 in raid opening hand")
	}
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "play_card", HandInstanceID: coinID}); err != nil {
		t.Fatalf("play coin failed: %v", err)
	}
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "hero_power", TargetID: "boss"}); err != nil {
		t.Fatalf("hero power failed: %v", err)
	}
	// End turn -> Turn 2 triggers Realm Adventure -> reroll -> choose
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}); err != nil {
		t.Fatalf("end turn failed: %v", err)
	}
	snap2 := rm.SnapshotFor("p1")
	if snap2.TurnNumber != 2 || !snap2.AdventureActive {
		t.Fatalf("expected turn 2 with adventure active, got turn=%d adv=%v", snap2.TurnNumber, snap2.AdventureActive)
	}
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "adventure_choice", OptionID: "reroll"}); err != nil {
		t.Fatalf("reroll adventure failed: %v", err)
	}
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "adventure_choice", OptionID: "adv_break_shield"}); err != nil {
		t.Fatalf("choose adventure failed: %v", err)
	}
	if rm.SnapshotFor("p1").AdventureActive {
		t.Fatalf("adventure should be resolved")
	}
}

func TestElastic5PlayerCoopBossScalingAndPvPSecondPlayerCoin(t *testing.T) {
	players := []protocol.CreateRoomPlayer{
		makePlayer("p1", "道友1", "hero-01", "f01"),
		makePlayer("p2", "道友2", "hero-02", "f02"),
		makePlayer("p3", "道友3", "hero-03", "f03"),
		makePlayer("p4", "道友4", "hero-01", "f01"),
		makePlayer("p5", "道友5", "hero-02", "f02"),
	}
	rm, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_5p",
		Mode:    "coop_raid",
		BoardID: "board-06",
		BossID:  "enemy-06",
		Players: players,
	}, 99)
	if err != nil {
		t.Fatalf("NewBattleRoom 5p failed: %v", err)
	}
	expectedHP := BossByID["enemy-06"].BaseHP + 4*BossByID["enemy-06"].HPPerExtraPlayer
	if rm.Boss.MaxHP != expectedHP {
		t.Fatalf("expected 5p scaled boss HP %d, got %d", expectedHP, rm.Boss.MaxHP)
	}
	// Reject 6 players (above 1..5 elastic max)
	if _, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_6p", Mode: "coop_raid", Players: append(players, makePlayer("p6", "超员", "hero-01", "f01")),
	}, 1); err == nil {
		t.Fatalf("expected 6-player room to be rejected")
	}

	// PvP 2 players: P1 gets 3 cards, P2 gets 4 + 借气符
	pvp, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_pvp",
		Mode:    "duel_pvp",
		Players: []protocol.CreateRoomPlayer{players[0], players[1]},
	}, 7)
	if err != nil {
		t.Fatalf("NewBattleRoom pvp failed: %v", err)
	}
	s1 := pvp.SnapshotFor("p1")
	s2 := pvp.SnapshotFor("p2")
	if len(s1.Players[0].Hand) != 3 || len(s2.Players[1].Hand) != 5 {
		t.Fatalf("expected P1=3 cards, P2=4+coin(5) cards; got %d and %d", len(s1.Players[0].Hand), len(s2.Players[1].Hand))
	}
	// Verify hand privacy: P1 cannot see P2's cards
	if len(s1.Players[1].Hand) != 0 {
		t.Fatalf("opponent hand leaked in snapshot")
	}
}

func TestSecurityAndRuleFixesMulliganDedupPvPManaTauntAndConcede(t *testing.T) {
	// 1. Mulligan duplicate ReplaceIndices must not cycle multiple cards out of slot 0.
	p1 := makePlayer("p1", "道友甲", "hero-01", "f01")
	p2 := makePlayer("p2", "道友乙", "hero-02", "f02")
	rmDedup, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_dedup", Mode: "duel_pvp", Players: []protocol.CreateRoomPlayer{p1, p2},
	}, 123)
	if err != nil {
		t.Fatalf("NewBattleRoom dedup: %v", err)
	}
	rmDedup.mu.Lock()
	topDeckAfterOne := rmDedup.Players[0].Deck[1].InstanceID
	rmDedup.mu.Unlock()
	if _, err := rmDedup.ApplyAction("p1", protocol.ClientAction{Type: "mulligan", ReplaceIndices: []int{0, 0, 0}}); err != nil {
		t.Fatalf("mulligan dedup failed: %v", err)
	}
	rmDedup.mu.Lock()
	if rmDedup.Players[0].Deck[0].InstanceID != topDeckAfterOne {
		t.Fatalf("duplicate mulligan indices cycled extra cards from deck")
	}
	rmDedup.mu.Unlock()

	// 2. PvP Turn-1 mana fairness: both P1 and P2 must start Turn 1 with MaxMana == 1.
	if _, err := rmDedup.ApplyAction("p2", protocol.ClientAction{Type: "mulligan"}); err != nil {
		t.Fatalf("p2 mulligan: %v", err)
	}
	sT1P1 := rmDedup.SnapshotFor("p1")
	if sT1P1.Players[0].MaxMana != 1 || sT1P1.Players[0].Mana != 1 {
		t.Fatalf("expected P1 Turn 1 MaxMana=1 Mana=1, got %+v", sT1P1.Players[0])
	}
	if _, err := rmDedup.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}); err != nil {
		t.Fatalf("p1 end_turn: %v", err)
	}
	sT1P2 := rmDedup.SnapshotFor("p2")
	if sT1P2.TurnNumber != 1 || sT1P2.ActivePlayerID != "p2" || sT1P2.Players[1].MaxMana != 1 || sT1P2.Players[1].Mana != 1 {
		t.Fatalf("expected P2 Turn 1 MaxMana=1 Mana=1, got turn=%d active=%s mana=%d/%d",
			sT1P2.TurnNumber, sT1P2.ActivePlayerID, sT1P2.Players[1].Mana, sT1P2.Players[1].MaxMana)
	}

	// 3. Taunt priority cannot be bypassed even when a non-Taunt minion appears earlier in board slice.
	rmDedup.mu.Lock()
	nonTaunt := rmDedup.newInstLocked(CardByID["collectible-f01-minion-01"])
	tauntUnit := rmDedup.newInstLocked(CardByID["token-02"])
	p1State := rmDedup.Players[0]
	p1State.Board = []*CardInstance{nonTaunt, tauntUnit}
	ntBefore := nonTaunt.Health
	tBefore := tauntUnit.Health
	rmDedup.dealDamageToTargetLocked(rmDedup.Players[1], nonTaunt.InstanceID, 1)
	if nonTaunt.Health != ntBefore || tauntUnit.Health != tBefore-1 {
		rmDedup.mu.Unlock()
		t.Fatalf("taunt bypass detected: nonTauntHP %d->%d tauntHP %d->%d", ntBefore, nonTaunt.Health, tBefore, tauntUnit.Health)
	}
	rmDedup.mu.Unlock()

	// 4. Concede in coop_raid advances turn when remaining alive teammate already ended turn.
	coop, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_coop_conc", Mode: "coop_raid", BossID: "enemy-01", Players: []protocol.CreateRoomPlayer{p1, p2},
	}, 55)
	_, _ = coop.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	_, _ = coop.ApplyAction("p2", protocol.ClientAction{Type: "mulligan"})
	_, _ = coop.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"})
	_, _ = coop.ApplyAction("p2", protocol.ClientAction{Type: "concede"})
	sc := coop.SnapshotFor("p1")
	if sc.Phase != "battle" || sc.TurnNumber != 2 {
		t.Fatalf("expected coop_raid to advance to turn 2 when p2 conceded after p1 end_turn, got phase=%s turn=%d", sc.Phase, sc.TurnNumber)
	}

	// 5. Concede by active player in 3p arena_table advances turn to next alive player.
	p3 := makePlayer("p3", "道友丙", "hero-03", "f03")
	arena, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_arena_conc", Mode: "arena_table", Players: []protocol.CreateRoomPlayer{p1, p2, p3},
	}, 88)
	_, _ = arena.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	_, _ = arena.ApplyAction("p2", protocol.ClientAction{Type: "mulligan"})
	_, _ = arena.ApplyAction("p3", protocol.ClientAction{Type: "mulligan"})
	_, _ = arena.ApplyAction("p1", protocol.ClientAction{Type: "concede"})
	sa := arena.SnapshotFor("p2")
	if sa.Phase != "battle" || sa.ActivePlayerID != "p2" {
		t.Fatalf("expected active p1 concede in 3p arena_table to pass turn to p2, got phase=%s active=%s", sa.Phase, sa.ActivePlayerID)
	}
}

func TestDeterministicShuffleUniformityAndBalanceTelemetry(t *testing.T) {
	// Verify Seed is recorded cleanly and Fisher-Yates seeded shuffle distributes positions uniformly across distinct seeds.
	pos0Counts := map[string]int{}
	const samples = 600
	for s := int64(1); s <= samples; s++ {
		rm, err := NewBattleRoom(protocol.CreateRoomRequest{
			RoomID: "rm_chi", Mode: "duel_pvp",
			Players: []protocol.CreateRoomPlayer{
				makePlayer("p1", "剑修", "hero-01", "f01"),
				makePlayer("p2", "符师", "hero-02", "f02"),
			},
		}, s)
		if err != nil {
			t.Fatalf("NewBattleRoom seed %d: %v", s, err)
		}
		if rm.Seed != s {
			t.Fatalf("expected stored Seed=%d, got %d", s, rm.Seed)
		}
		topID := rm.Players[0].Hand[0].Def.ID
		pos0Counts[topID]++
	}
	if len(pos0Counts) < 10 {
		t.Fatalf("shuffle entropy too low: only %d distinct opening top-cards over %d seeds", len(pos0Counts), samples)
	}
	for id, cnt := range pos0Counts {
		if cnt > samples/4 {
			t.Fatalf("bias detected on card %s appearing %d/%d times at slot 0", id, cnt, samples)
		}
	}

	// Simulate AI vs AI turns to verify battle reaches terminal victory cleanly without deadlock or turn runaway.
	wins := map[string]int{}
	totalTurns := 0
	const sims = 40
	for g := int64(1); g <= sims; g++ {
		rm, _ := NewBattleRoom(protocol.CreateRoomRequest{
			RoomID: "rm_sim", Mode: "duel_pvp", FillAIOpponent: true,
			Players: []protocol.CreateRoomPlayer{makePlayer("p1", "剑修", "hero-01", "f01")},
		}, 1000+g)
		_, _ = rm.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
		for step := 0; step < 30; step++ {
			snap := rm.SnapshotFor("p1")
			if snap.Phase == "finished" {
				break
			}
			rm.mu.Lock()
			if rm.Phase == "battle" && rm.ActiveIdx == 0 {
				rm.runAITurnLocked(rm.Players[0])
				rm.endTurnLocked(rm.Players[0])
				rm.evaluateVictoryLocked()
			}
			rm.mu.Unlock()
		}
		snap := rm.SnapshotFor("p1")
		if snap.Phase != "finished" {
			t.Fatalf("AI mirror simulation %d stalled after 30 turns at phase=%s turn=%d", g, snap.Phase, snap.TurnNumber)
		}
		wins[snap.WinnerTeam]++
		totalTurns += snap.TurnNumber
	}
	avgTurns := float64(totalTurns) / float64(sims)
	if avgTurns < 3.0 || avgTurns > 25.0 {
		t.Fatalf("unhealthy average PvP game length %.2f turns (wins=%v)", avgTurns, wins)
	}
}
