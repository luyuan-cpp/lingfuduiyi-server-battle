package sim

import (
	"fmt"
	"strings"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

func (r *BattleRoom) isAlliedLocked(a, b *PlayerState) bool {
	if a == nil || b == nil {
		return false
	}
	if a.PlayerID == b.PlayerID {
		return true
	}
	return a.Team != "" && a.Team == b.Team
}

func (r *BattleRoom) hasTeamModeLocked() bool {
	return r.Mode == "landlord_1v2" || r.Mode == "duo_2v2"
}

func blitzManaForTurn(turn int) int {
	switch {
	case turn <= 1:
		return 2
	case turn == 2:
		return 4
	case turn == 3:
		return 6
	case turn == 4:
		return 8
	case turn == 5:
		return 9
	default:
		return MaxBaseMana
	}
}

func (r *BattleRoom) spawnGhostOpponentLocked(spec *protocol.GhostOpponentSpec) {
	prof := pickSparringProfile(r.rng)
	r.aiPersona = prof.Persona
	nick := "云游镜像·" + prof.Nickname
	heroID := prof.HeroID
	faction := prof.Faction
	sealID := prof.SealID
	formID := prof.FormationID
	deckIDs := prof.DeckIDs
	winTier := 0
	if spec != nil {
		if strings.TrimSpace(spec.Nickname) != "" {
			nick = spec.Nickname
		} else if strings.TrimSpace(spec.SourcePlayerName) != "" {
			nick = fmt.Sprintf("云游镜像·%s(%d胜)", spec.SourcePlayerName, spec.WinTier)
		}
		if _, ok := HeroByID[spec.HeroID]; ok {
			heroID = spec.HeroID
		}
		if spec.Faction != "" {
			faction = spec.Faction
		}
		if isValidSeal(spec.SealID) {
			sealID = spec.SealID
		}
		if isValidFormation(spec.FormationID) {
			formID = spec.FormationID
		}
		if len(spec.DeckCardIDs) >= 10 {
			deckIDs = spec.DeckCardIDs
		}
		if spec.WinTier >= 0 {
			winTier = spec.WinTier
		}
	}
	r.GhostOpponentName = nick
	r.GhostWinTier = winTier

	ghost := r.initPlayerState(protocol.CreateRoomPlayer{
		PlayerID:    "ghost_mirror_opponent",
		Nickname:    nick,
		HeroID:      heroID,
		Faction:     faction,
		SealID:      sealID,
		FormationID: formID,
		DeckCardIDs: deckIDs,
	}, true)
	ghost.PrepLocked = true
	ghost.MulliganDone = true
	for i := 0; i < 4; i++ {
		r.drawOneLocked(ghost)
	}
	r.addCardToHandLocked(ghost, "system-compensation-01")
	r.Players = append(r.Players, ghost)
}

func (r *BattleRoom) endBlitzTurnLocked(ps *PlayerState) {
	// Execute AI opponents immediately when human finishes simultaneous window
	for _, p := range r.Players {
		if p.Alive && p.IsAI && !p.TurnEnded {
			r.runAITurnLocked(p)
			p.TurnEnded = true
		}
	}
	r.evaluateVictoryLocked()
	if r.Phase == "finished" {
		return
	}
	for _, p := range r.Players {
		if p.Alive && !p.TurnEnded {
			r.LastEvent = fmt.Sprintf("%s 已锁定第 %d 回合同步出招，等待对手确认。", ps.Nickname, r.TurnNumber)
			return
		}
	}
	if r.MaxTurns > 0 && r.TurnNumber >= r.MaxTurns {
		r.resolveBlitzTiebreakerLocked()
		return
	}
	r.TurnNumber++
	r.WuxingSynergyTurn = (r.TurnNumber%3 == 0)
	mana := blitzManaForTurn(r.TurnNumber)
	for _, p := range r.Players {
		if !p.Alive {
			continue
		}
		p.GuardActive = false
		p.MaxMana = mana
		p.Mana = mana
		p.TurnEnded = false
		p.HeroPowerUsed = false
		for _, m := range p.Board {
			m.CanAttack = true
		}
		r.drawOneLocked(p)
	}
	r.stateEpoch++
	r.LastFXKey = "turn"
	r.LastEvent = fmt.Sprintf("3分钟极速同步第 %d/%d 回合开启（双方灵气 %d，筹码 x%d）！", r.TurnNumber, r.MaxTurns, mana, r.VowMultiplier)
}

func (r *BattleRoom) resolveBlitzTiebreakerLocked() {
	r.Phase = "finished"
	r.pendingAdvice = nil
	r.stateEpoch++
	bestScore := -1
	var winner *PlayerState
	tied := false
	for _, p := range r.Players {
		if !p.Alive {
			continue
		}
		boardAtk := 0
		for _, m := range p.Board {
			boardAtk += m.Attack
		}
		score := p.HP + p.Armor + boardAtk
		if score > bestScore {
			bestScore = score
			winner = p
			tied = false
		} else if score == bestScore {
			tied = true
		}
	}
	if winner != nil && !tied {
		r.WinnerTeam = winner.PlayerID
		r.LastFXKey = "victory"
		r.LastEvent = fmt.Sprintf("6回合极速裁决！%s 以综合战力 %d 夺胜（筹码 x%d）！", winner.Nickname, bestScore, r.VowMultiplier)
	} else {
		r.WinnerTeam = "draw"
		r.LastFXKey = "defeat"
		r.LastEvent = fmt.Sprintf("6回合极速裁决！双方战力同为 %d，握手言和。", bestScore)
	}
}

func (r *BattleRoom) initPuzzleLabLocked(req protocol.CreateRoomRequest) {
	spec := req.Puzzle
	if spec == nil {
		spec = &protocol.PuzzleSpec{
			PuzzleID:           "puzzle_default",
			Title:              "一剑破阵·残局试炼",
			Hint:               "先用借气符补足灵气，打出法术并配合剑气斩与场上灵侍完成斩杀。",
			HeroID:             "hero-01",
			PlayerHP:           10,
			PlayerMana:         3,
			HandCardIDs:        []string{"system-compensation-01", "collectible-f01-spell-01", "collectible-f01-spell-02"},
			PlayerBoardCardIDs: []string{"collectible-f01-minion-02"},
			EnemyName:          "残局木人桩",
			EnemyHP:            8,
			EnemyShield:        0,
			TurnLimit:          1,
		}
	}
	turnLimit := spec.TurnLimit
	if turnLimit < 1 {
		turnLimit = 1
	}
	if turnLimit > 3 {
		turnLimit = 3
	}
	r.Phase = "battle"
	r.TurnNumber = 1
	r.MaxTurns = turnLimit
	r.PuzzleID = spec.PuzzleID
	r.PuzzleTitle = spec.Title
	r.PuzzleHint = spec.Hint

	cp := req.Players[0]
	if spec.HeroID != "" {
		cp.HeroID = spec.HeroID
	}
	ps := r.initPlayerState(cp, false)
	ps.PrepLocked = true
	ps.MulliganDone = true
	ps.Deck = nil // Deterministic puzzle hand only
	if spec.PlayerHP > 0 {
		ps.HP = spec.PlayerHP
		if ps.HP > ps.MaxHP {
			ps.MaxHP = ps.HP
		}
	}
	ps.Armor = spec.PlayerArmor
	mana := spec.PlayerMana
	if mana < 1 {
		mana = 3
	}
	if mana > MaxBaseMana {
		mana = MaxBaseMana
	}
	ps.Mana = mana
	ps.MaxMana = mana
	for _, cid := range spec.HandCardIDs {
		if def, ok := CardByID[cid]; ok && len(ps.Hand) < MaxHandSize {
			ps.Hand = append(ps.Hand, r.newInstLocked(def))
		}
	}
	for _, cid := range spec.PlayerBoardCardIDs {
		if def, ok := CardByID[cid]; ok && len(ps.Board) < MaxBoardMinions {
			inst := r.newInstLocked(def)
			inst.CanAttack = true // Board minions in puzzles start ready to attack
			ps.Board = append(ps.Board, inst)
		}
	}
	r.Players = []*PlayerState{ps}

	bDef := AllBosses[0]
	if spec.EnemyName != "" {
		bDef.Name = spec.EnemyName
	}
	enemyHP := spec.EnemyHP
	if enemyHP < 1 {
		enemyHP = 6
	}
	r.Boss = &BossState{
		Def:     bDef,
		HP:      enemyHP,
		MaxHP:   enemyHP,
		Shield:  spec.EnemyShield,
		BaseAtk: 2,
		Intent:  fmt.Sprintf("残局限时 %d 回合：请将敌方元气归零！", turnLimit),
	}
	for _, cid := range spec.EnemyBoardCardIDs {
		if def, ok := CardByID[cid]; ok && len(r.Boss.Minions) < 5 {
			r.Boss.Minions = append(r.Boss.Minions, r.newInstLocked(def))
		}
	}
	r.LastFXKey = "turn"
	r.LastEvent = fmt.Sprintf("残局破阵「%s」开启！限时 %d 回合破局（无限免费重试）。提示：%s", r.PuzzleTitle, turnLimit, r.PuzzleHint)
}
