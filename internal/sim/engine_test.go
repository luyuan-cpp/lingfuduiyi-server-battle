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
