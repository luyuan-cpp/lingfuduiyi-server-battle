package sim

import (
	"testing"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

func TestPrepDarkBanAndBossTelegraphGuardParryExposed(t *testing.T) {
	// 1. PvP with prep + 2 ban slots: verify opponent seal is hidden during prep & bans aggregate symmetrically
	p1 := makePlayer("p1", "剑修", "hero-01", "f01")
	p1.SealID = "seal_pierce"
	p2 := makePlayer("p2", "符师", "hero-02", "f02")
	p2.SealID = "seal_ward"

	rm, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:     "rm_prep_ban",
		Mode:       "duel_pvp",
		EnablePrep: true,
		BanSlots:   2,
		Players:    []protocol.CreateRoomPlayer{p1, p2},
	}, 11)
	if err != nil {
		t.Fatalf("NewBattleRoom prep failed: %v", err)
	}
	s1 := rm.SnapshotFor("p1")
	if s1.Phase != "prep" || s1.Players[1].SealID != "hidden_during_prep" {
		t.Fatalf("expected hidden opponent seal during prep, got phase=%s seal=%s", s1.Phase, s1.Players[1].SealID)
	}
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "switch_seal", SealID: "seal_flow"}); err != nil {
		t.Fatalf("switch_seal failed: %v", err)
	}
	if _, err := rm.ApplyAction("p1", protocol.ClientAction{Type: "nominate_bans", BanCardIDs: []string{"collectible-f02-spell-07", "collectible-f01-minion-14"}}); err != nil {
		t.Fatalf("nominate_bans p1 failed: %v", err)
	}
	if _, err := rm.ApplyAction("p2", protocol.ClientAction{Type: "nominate_bans", BanCardIDs: []string{"collectible-f01-minion-14"}}); err != nil {
		t.Fatalf("nominate_bans p2 failed: %v", err)
	}
	_, _ = rm.ApplyAction("p1", protocol.ClientAction{Type: "lock_prep"})
	_, _ = rm.ApplyAction("p2", protocol.ClientAction{Type: "lock_prep"})
	sAfter := rm.SnapshotFor("p1")
	if sAfter.Phase != "mulligan" || len(sAfter.BannedCardIDs) != 2 || sAfter.BannedCardIDs[0] != "collectible-f01-minion-14" {
		t.Fatalf("expected mulligan + vote-ordered bans, got phase=%s bans=%v", sAfter.Phase, sAfter.BannedCardIDs)
	}

	// 2. Boss 1-turn ahead telegraph -> defend_guard -> parry triggers Boss.Exposed!
	pRaid := makePlayer("p1", "剑修单刷", "hero-01", "f01")
	pRaid.SealID = "seal_pierce"
	pRaid.FinisherID = "finisher_gold_toad"
	raid, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_telegraph",
		Mode:    "coop_raid",
		BossID:  "enemy-01",
		Players: []protocol.CreateRoomPlayer{pRaid},
	}, 42)
	if err != nil {
		t.Fatalf("NewBattleRoom raid: %v", err)
	}
	_, _ = raid.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	sr1 := raid.SnapshotFor("p1")
	if sr1.Boss.TelegraphKind != "heavy_cleave" || sr1.Boss.TelegraphTargetID != "p1" {
		t.Fatalf("expected Turn 1 heavy_cleave telegraph on p1, got %+v", sr1.Boss)
	}
	if _, err := raid.ApplyAction("p1", protocol.ClientAction{Type: "defend_guard"}); err != nil {
		t.Fatalf("defend_guard failed: %v", err)
	}
	if _, err := raid.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}); err != nil {
		t.Fatalf("end_turn failed: %v", err)
	}
	sr2 := raid.SnapshotFor("p1")
	if !sr2.Boss.Exposed {
		t.Fatalf("expected Boss.Exposed=true after successful guard parry of heavy_cleave")
	}
}

func TestFairRotationModesStanceShiftAndEscortRescue(t *testing.T) {
	// 1. Stance Shift flips every 2 turns (T1-2 minion_stance -> T3-4 spell_stance) + Turn 3 Wuxing Synergy
	stRm, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:         "rm_stance",
		Mode:           "stance_shift",
		FillAIOpponent: true,
		Players:        []protocol.CreateRoomPlayer{makePlayer("p1", "符师", "hero-02", "f02")},
	}, 21)
	if err != nil {
		t.Fatalf("NewBattleRoom stance_shift: %v", err)
	}
	_, _ = stRm.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	if stRm.SnapshotFor("p1").CurrentStance != "minion_stance" {
		t.Fatalf("expected T1 minion_stance")
	}
	_, _ = stRm.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}) // -> T2 (AI auto-plays)
	_, _ = stRm.ApplyAction("p1", protocol.ClientAction{Type: "end_turn"}) // -> T3
	s3 := stRm.SnapshotFor("p1")
	if s3.TurnNumber != 3 || s3.CurrentStance != "spell_stance" || !s3.WuxingSynergyTurn {
		t.Fatalf("expected T3 spell_stance + wuxing synergy, got turn=%d stance=%s syn=%v", s3.TurnNumber, s3.CurrentStance, s3.WuxingSynergyTurn)
	}

	// 2. Escort Rescue: killing cursed escort via reckless targeting fails immediately; killing boss with escort alive wins & triggers finisher!
	pEsc := makePlayer("p1", "剑修救援", "hero-01", "f01")
	pEsc.FinisherID = "finisher_gold_toad"
	escFail, err := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_esc_fail",
		Mode:    "escort_rescue",
		BossID:  "enemy-01",
		Players: []protocol.CreateRoomPlayer{pEsc},
	}, 5)
	if err != nil {
		t.Fatalf("NewBattleRoom escort_rescue: %v", err)
	}
	_, _ = escFail.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	escFail.mu.Lock()
	escFail.Boss.EscortHP = 2
	escFail.dealAoEDamageLocked(escFail.Players[0], 3)
	escFail.evaluateVictoryLocked()
	escFail.mu.Unlock()
	sf := escFail.SnapshotFor("p1")
	if sf.Phase != "finished" || sf.WinnerTeam != "boss" || sf.Boss.EscortAlive {
		t.Fatalf("expected rescue failure when AoE kills cursed escort, got %+v", sf)
	}

	escWin, _ := NewBattleRoom(protocol.CreateRoomRequest{
		RoomID:  "rm_esc_win",
		Mode:    "escort_rescue",
		BossID:  "enemy-01",
		Players: []protocol.CreateRoomPlayer{pEsc},
	}, 5)
	_, _ = escWin.ApplyAction("p1", protocol.ClientAction{Type: "mulligan"})
	escWin.mu.Lock()
	escWin.Boss.Shield = 0
	escWin.Boss.HP = 2
	escWin.dealDamageToTargetLocked(escWin.Players[0], "boss", 3)
	escWin.evaluateVictoryLocked()
	escWin.mu.Unlock()
	sw := escWin.SnapshotFor("p1")
	if sw.Phase != "finished" || sw.WinnerTeam != "players" || !sw.Boss.EscortAlive || sw.TriggeredFinisherID != "finisher_gold_toad" {
		t.Fatalf("expected rescue win with escort alive & gold toad finisher, got phase=%s win=%s escort=%v fin=%s",
			sw.Phase, sw.WinnerTeam, sw.Boss.EscortAlive, sw.TriggeredFinisherID)
	}
}
