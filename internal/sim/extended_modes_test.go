package sim

import (
	"strings"
	"testing"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

func TestDraftGhostMirrorMode(t *testing.T) {
	req := protocol.CreateRoomRequest{
		RoomID:     "rm_ghost_1",
		RoomCode:   "GH0001",
		Mode:       "draft_ghost",
		DraftRunID: 7,
		GhostOpponent: &protocol.GhostOpponentSpec{
			Nickname:         "云游镜像·清风(3胜)",
			SourcePlayerName: "清风",
			HeroID:           "hero-02",
			Faction:          "f02",
			SealID:           "seal_mirror",
			FormationID:      "form_water",
			DeckCardIDs:      StarterDecks["f02"],
			WinTier:          3,
		},
		Players: []protocol.CreateRoomPlayer{{
			PlayerID: "p1", Nickname: "试剑客", HeroID: "hero-01", Faction: "f01",
			DeckCardIDs: StarterDecks["f01"], BattleToken: "tok1",
		}},
	}
	room, err := NewBattleRoom(req, 42)
	if err != nil {
		t.Fatalf("NewBattleRoom draft_ghost failed: %v", err)
	}
	snap := room.SnapshotFor("p1")
	if len(snap.Players) != 2 {
		t.Fatalf("expected 2 players (human + ghost), got %d", len(snap.Players))
	}
	if snap.GhostOpponentName != "云游镜像·清风(3胜)" || snap.GhostWinTier != 3 {
		t.Fatalf("unexpected ghost metadata: name=%s tier=%d", snap.GhostOpponentName, snap.GhostWinTier)
	}
	if !snap.Players[1].IsAI || snap.Players[1].HeroID != "hero-02" {
		t.Fatalf("expected AI ghost with hero-02, got %+v", snap.Players[1])
	}
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"}); err != nil {
		t.Fatalf("mulligan failed: %v", err)
	}
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}); err != nil {
		t.Fatalf("end_turn failed: %v", err)
	}
	// Concede and confirm DraftRunID flows to settlement
	finished, err := room.ApplyAction("p1", protocol.ClientAction{Type: "concede"})
	if err != nil || !finished {
		t.Fatalf("concede failed: finished=%v err=%v", finished, err)
	}
	settle, ok := room.MarkSettledIfPending()
	if !ok || settle.DraftRunID != 7 || settle.Mode != "draft_ghost" {
		t.Fatalf("unexpected settle payload: %+v ok=%v", settle, ok)
	}
}

func TestTowerRefinedDeckbuilderCards(t *testing.T) {
	baseDef := CardByID["collectible-f01-minion-04"]
	deck := make([]string, 0, 12)
	for i := 0; i < 12; i++ {
		deck = append(deck, "collectible-f01-minion-04")
	}
	room, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:         "rm_tw_ref",
		RoomCode:       "TW0001",
		Mode:           "wuxing_tower",
		TowerFloor:     2,
		TowerRunID:     1,
		RefinedCardIDs: []string{"collectible-f01-minion-04"},
		Players: []protocol.CreateRoomPlayer{{
			PlayerID: "p1", Nickname: "爬塔客", HeroID: "hero-01", Faction: "f01",
			DeckCardIDs: deck, BattleToken: "tok1",
		}},
	}, 99)
	if err != nil {
		t.Fatalf("NewBattleRoom tower refined failed: %v", err)
	}
	snap := room.SnapshotFor("p1")
	foundRefined := false
	for _, c := range snap.Players[0].Hand {
		if c.CardID == "collectible-f01-minion-04" {
			foundRefined = true
			if !c.Refined {
				t.Fatalf("expected refined=true on card %+v", c)
			}
			expectedCost := baseDef.Cost - 1
			if expectedCost < 0 {
				expectedCost = 0
			}
			if c.Cost != expectedCost || c.Attack != baseDef.Attack+1 || c.Health != baseDef.Health+1 {
				t.Fatalf("expected refined stats cost=%d atk=%d hp=%d, got cost=%d atk=%d hp=%d",
					expectedCost, baseDef.Attack+1, baseDef.Health+1, c.Cost, c.Attack, c.Health)
			}
			if !strings.HasPrefix(c.Name, "精炼·") {
				t.Fatalf("expected refined prefix in name, got %s", c.Name)
			}
		}
	}
	if !foundRefined {
		t.Fatalf("expected refined card in opening hand")
	}
}

func TestLandlord1v2AsymmetricMode(t *testing.T) {
	room, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:   "rm_ddz_1",
		RoomCode: "DDZ001",
		Mode:     "landlord_1v2",
		Players: []protocol.CreateRoomPlayer{
			{PlayerID: "landlord", Nickname: "太虚掌教", HeroID: "hero-01", Faction: "f01", DeckCardIDs: StarterDecks["f01"], BattleToken: "t1"},
			{PlayerID: "c1", Nickname: "小道士甲", HeroID: "hero-02", Faction: "f02", DeckCardIDs: StarterDecks["f02"], BattleToken: "t2"},
			{PlayerID: "c2", Nickname: "小道士乙", HeroID: "hero-03", Faction: "f03", DeckCardIDs: StarterDecks["f03"], BattleToken: "t3"},
		},
	}, 101)
	if err != nil {
		t.Fatalf("NewBattleRoom landlord_1v2 failed: %v", err)
	}
	snap := room.SnapshotFor("landlord")
	if len(snap.Players) != 3 {
		t.Fatalf("expected 3 players, got %d", len(snap.Players))
	}
	if snap.Players[0].Role != "landlord" || snap.Players[0].Team != "A" || snap.Players[0].HP != 45 || snap.Players[0].Armor < 5 {
		t.Fatalf("unexpected landlord stats: %+v", snap.Players[0])
	}
	if snap.Players[1].Team != "B" || snap.Players[2].Team != "B" {
		t.Fatalf("expected challengers on Team B")
	}
	for _, pid := range []string{"landlord", "c1", "c2"} {
		if _, err := room.ApplyAction(pid, protocol.ClientAction{Type: "mulligan"}); err != nil {
			t.Fatalf("mulligan %s failed: %v", pid, err)
		}
	}
	snap = room.SnapshotFor("landlord")
	if snap.Players[0].Mana != 2 {
		t.Fatalf("expected landlord T1 mana=2, got %d", snap.Players[0].Mana)
	}
	// Landlord hero power deals 3 damage (2 base + 1 landlord bonus + form_metal +1 = 4)
	if _, err := room.ApplyAction("landlord", protocol.ClientAction{Type: "hero_power", TargetID: "c1"}); err != nil {
		t.Fatalf("landlord hero_power failed: %v", err)
	}
	// If landlord concedes, Team B (both challengers) win!
	finished, err := room.ApplyAction("landlord", protocol.ClientAction{Type: "concede"})
	if err != nil || !finished {
		t.Fatalf("landlord concede should finish match: finished=%v err=%v", finished, err)
	}
	settle, ok := room.MarkSettledIfPending()
	if !ok {
		t.Fatalf("expected settlement")
	}
	wins := map[string]bool{}
	for _, p := range settle.Players {
		wins[p.PlayerID] = p.Won
	}
	if wins["landlord"] || !wins["c1"] || !wins["c2"] {
		t.Fatalf("expected Team B challengers to win, got %+v", wins)
	}
}

func TestDuo2v2TeamProtectionAndVictory(t *testing.T) {
	room, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:   "rm_2v2_1",
		RoomCode: "DUO001",
		Mode:     "duo_2v2",
		Players: []protocol.CreateRoomPlayer{
			{PlayerID: "a1", Nickname: "甲一", HeroID: "hero-01", Faction: "f01", Team: "A", DeckCardIDs: StarterDecks["f01"], BattleToken: "ta1"},
			{PlayerID: "a2", Nickname: "甲二", HeroID: "hero-03", Faction: "f03", Team: "A", DeckCardIDs: StarterDecks["f03"], BattleToken: "ta2"},
		},
	}, 202)
	if err != nil {
		t.Fatalf("NewBattleRoom duo_2v2 failed: %v", err)
	}
	snap := room.SnapshotFor("a1")
	if len(snap.Players) != 4 {
		t.Fatalf("expected 4 players (2 human Team A + 2 AI Team B), got %d", len(snap.Players))
	}
	if snap.Players[0].Team != "A" || snap.Players[1].Team != "A" || snap.Players[2].Team != "B" || snap.Players[3].Team != "B" {
		t.Fatalf("unexpected teams: %+v", snap.Players)
	}
	// Verify AoE from a1 does NOT hurt teammate a2
	room.mu.Lock()
	a1 := room.Players[0]
	a2 := room.Players[1]
	b1 := room.Players[2]
	a2HPBefore := a2.HP
	b1HPBefore := b1.HP + b1.Armor
	room.dealAoEDamageLocked(a1, 3)
	a2HPAfter := a2.HP
	b1HPAfter := b1.HP + b1.Armor
	room.mu.Unlock()
	if a2HPAfter != a2HPBefore {
		t.Fatalf("friendly fire! teammate a2 HP changed from %d to %d", a2HPBefore, a2HPAfter)
	}
	if b1HPAfter >= b1HPBefore {
		t.Fatalf("expected enemy b1 to take AoE damage")
	}
}

func TestBlitzSyncSimultaneousVowAndTiebreaker(t *testing.T) {
	room, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:         "rm_blitz_1",
		RoomCode:       "BLZ001",
		Mode:           "blitz_sync",
		FillAIOpponent: true,
		Players: []protocol.CreateRoomPlayer{{
			PlayerID: "p1", Nickname: "极速剑客", HeroID: "hero-01", Faction: "f01",
			DeckCardIDs: StarterDecks["f01"], BattleToken: "tb1",
		}},
	}, 303)
	if err != nil {
		t.Fatalf("NewBattleRoom blitz_sync failed: %v", err)
	}
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"}); err != nil {
		t.Fatalf("mulligan failed: %v", err)
	}
	snap := room.SnapshotFor("p1")
	if snap.MaxTurns != 6 || snap.VowMultiplier != 1 || snap.Players[0].HP != 20 || snap.Players[0].Mana != 2 {
		t.Fatalf("unexpected blitz start state: maxTurns=%d vow=%d hp=%d mana=%d",
			snap.MaxTurns, snap.VowMultiplier, snap.Players[0].HP, snap.Players[0].Mana)
	}
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "vow_double"}); err != nil {
		t.Fatalf("vow_double failed: %v", err)
	}
	if _, err := room.ApplyAction("p1", protocol.ClientAction{Type: "vow_double"}); err == nil {
		t.Fatalf("expected duplicate vow_double to fail")
	}
	snap = room.SnapshotFor("p1")
	if snap.VowMultiplier != 2 {
		t.Fatalf("expected vow_multiplier=2, got %d", snap.VowMultiplier)
	}
	// Advance turns until finished (at most 6 turns!)
	finished := false
	for turn := 1; turn <= 6 && !finished; turn++ {
		finished, err = room.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"})
		if err != nil {
			t.Fatalf("blitz end_turn %d failed: %v", turn, err)
		}
	}
	if !finished {
		t.Fatalf("expected blitz_sync to finish by Turn 6 tiebreaker")
	}
	settle, ok := room.MarkSettledIfPending()
	if !ok || settle.VowMultiplier != 2 {
		t.Fatalf("expected settlement with VowMultiplier=2, got %+v ok=%v", settle, ok)
	}
}

func TestPuzzleLabDeterministicWinAndTurnLimitLoss(t *testing.T) {
	spec := &protocol.PuzzleSpec{
		PuzzleID:           "puzzle_test_01",
		Title:              "一剑破阵",
		Hint:               "先打灵侍攻击，再用剑气斩补刀。",
		HeroID:             "hero-01",
		PlayerHP:           10,
		PlayerMana:         4,
		HandCardIDs:        []string{"collectible-f01-spell-01"},
		PlayerBoardCardIDs: []string{"collectible-f01-minion-02"},
		EnemyName:          "试炼稻草人",
		EnemyHP:            4,
		EnemyShield:        0,
		TurnLimit:          1,
	}
	// Case A: Lose when ending turn without lethal
	roomFail, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_pz_fail", RoomCode: "PZ0001", Mode: "puzzle_lab", Puzzle: spec,
		Players: []protocol.CreateRoomPlayer{{PlayerID: "p1", Nickname: "解谜客", BattleToken: "tp1"}},
	}, 404)
	if err != nil {
		t.Fatalf("puzzle fail room error: %v", err)
	}
	if roomFail.SnapshotFor("p1").Phase != "battle" {
		t.Fatalf("expected puzzle_lab to skip mulligan and start in battle phase")
	}
	fin, err := roomFail.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"})
	if err != nil || !fin || roomFail.SnapshotFor("p1").WinnerTeam != "boss" {
		t.Fatalf("expected defeat after exceeding turn_limit=1, fin=%v winner=%s err=%v", fin, roomFail.SnapshotFor("p1").WinnerTeam, err)
	}

	// Case B: Win by executing lethal on Turn 1
	roomWin, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID: "rm_pz_win", RoomCode: "PZ0002", Mode: "puzzle_lab", Puzzle: spec,
		Players: []protocol.CreateRoomPlayer{{PlayerID: "p1", Nickname: "解谜客", BattleToken: "tp2"}},
	}, 405)
	if err != nil {
		t.Fatalf("puzzle win room error: %v", err)
	}
	snap := roomWin.SnapshotFor("p1")
	boardMinionID := snap.Players[0].Board[0].InstanceID
	handSpellID := snap.Players[0].Hand[0].InstanceID
	_, _ = roomWin.ApplyAction("p1", protocol.ClientAction{Type: "attack", AttackerID: boardMinionID, TargetID: "boss"})
	fin, err = roomWin.ApplyAction("p1", protocol.ClientAction{Type: "play_card", HandInstanceID: handSpellID, TargetID: "boss"})
	if err != nil || !fin || roomWin.SnapshotFor("p1").WinnerTeam != "players" {
		t.Fatalf("expected puzzle victory! fin=%v winner=%s err=%v", fin, roomWin.SnapshotFor("p1").WinnerTeam, err)
	}
	settle, ok := roomWin.MarkSettledIfPending()
	if !ok || settle.PuzzleID != "puzzle_test_01" || len(settle.Players) != 1 || !settle.Players[0].Won {
		t.Fatalf("unexpected puzzle settlement: %+v ok=%v", settle, ok)
	}
}
