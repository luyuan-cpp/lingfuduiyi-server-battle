package sim

import (
	"errors"
	"fmt"
	"math/rand"
	"sync"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

const (
	MaxHandSize      = 10
	MaxBoardMinions  = 7
	MaxBaseMana      = 10
	DefaultHeroHP    = 30
	MinElasticPlayer = 1
	MaxElasticPlayer = 5
)

type CardInstance struct {
	InstanceID string
	Def        CardDef
	Attack     int
	Health     int
	MaxHealth  int
	Durability int
	CanAttack  bool
}

func (c *CardInstance) toView() protocol.CardInstanceView {
	return protocol.CardInstanceView{
		InstanceID: c.InstanceID,
		CardID:     c.Def.ID,
		Name:       c.Def.Name,
		Type:       c.Def.Type,
		Cost:       c.Def.Cost,
		Attack:     c.Attack,
		Health:     c.Health,
		MaxHealth:  c.MaxHealth,
		Durability: c.Durability,
		Taunt:      c.Def.Taunt,
		Rush:       c.Def.Rush,
		CanAttack:  c.CanAttack,
		Effect:     c.Def.Effect,
		ArtPath:    c.Def.ArtPath,
	}
}

type PlayerState struct {
	PlayerID        string
	Nickname        string
	Hero            HeroDef
	BattleToken     string
	IsAI            bool
	Connected       bool
	HP              int
	MaxHP           int
	Armor           int
	Mana            int
	MaxMana         int
	RelicAttack     int
	RelicDurability int
	HeroPowerUsed   bool
	MulliganDone    bool
	TurnEnded       bool
	Alive           bool
	Deck            []*CardInstance
	Hand            []*CardInstance
	Board           []*CardInstance
	Fatigue         int
	DamageDealt     int
	CardsPlayed     int
	FireworksUsed   int
}

type BossState struct {
	Def     BossDef
	HP      int
	MaxHP   int
	Shield  int
	BaseAtk int
	Intent  string
	Minions []*CardInstance
}

type BattleRoom struct {
	mu               sync.Mutex
	RoomID           string
	RoomCode         string
	Mode             string
	Phase            string // mulligan, battle, finished
	BoardID          string
	WeeklyAffixID    string
	WeeklyAffixName  string
	SharedBoardTheme string
	SharedFXSkin     string
	SettleCallback   string
	TurnNumber       int
	ActiveIdx        int
	WinnerTeam       string
	LastEvent        string
	FireworkCount    int
	AdventureActive  bool
	AdventureRerolls int
	AdventureOptions []protocol.AdventureOption
	Boss             *BossState
	Players          []*PlayerState
	nextInstSeq      int
	rng              *rand.Rand
	settledSent      bool
}

func NewBattleRoom(req protocol.CreateRoomRequest, seed int64) (*BattleRoom, error) {
	if req.CombatBonus != 0 {
		return nil, errors.New("redline violation: battle room combat_bonus must be 0")
	}
	if len(req.Players) < MinElasticPlayer || len(req.Players) > MaxElasticPlayer {
		return nil, fmt.Errorf("elastic player count %d outside 1..5 bounds", len(req.Players))
	}
	mode := req.Mode
	if mode == "" {
		mode = "coop_raid"
	}
	boardID := req.BoardID
	if boardID == "" {
		boardID = "board-01"
	}
	r := &BattleRoom{
		RoomID:           req.RoomID,
		RoomCode:         req.RoomCode,
		Mode:             mode,
		Phase:            "mulligan",
		BoardID:          boardID,
		WeeklyAffixID:    req.WeeklyAffixID,
		WeeklyAffixName:  req.WeeklyAffixName,
		SharedBoardTheme: req.SharedBoardTheme,
		SharedFXSkin:     req.SharedFXSkin,
		SettleCallback:   req.SettleCallbackURL,
		TurnNumber:       1,
		AdventureRerolls: 1,
		rng:              rand.New(rand.NewSource(seed)),
	}

	for idx, cp := range req.Players {
		ps := r.initPlayerState(cp, false)
		// Apply Earth Weekly Affix (+3 armor) cleanly at match start
		if req.WeeklyAffixID == "affix_earth_ward" {
			ps.Armor += 3
		}
		opening := 3
		giveCoin := false
		if mode == "coop_raid" || mode == "tutorial" {
			opening = 4
			giveCoin = true
		} else if idx > 0 {
			opening = 4
			giveCoin = true
		}
		for i := 0; i < opening; i++ {
			r.drawOneLocked(ps)
		}
		if giveCoin {
			r.addCardToHandLocked(ps, "system-compensation-01")
		}
		r.Players = append(r.Players, ps)
	}

	// If solo player launches duel_pvp, spawn an authoritative AI sparring Daoist opponent!
	if mode == "duel_pvp" && len(r.Players) == 1 && req.FillAIOpponent {
		ai := r.initPlayerState(protocol.CreateRoomPlayer{
			PlayerID:    "ai_sparring_daoist",
			Nickname:    "云台切磋道友(AI)",
			HeroID:      "hero-02",
			Faction:     "f02",
			DeckCardIDs: StarterDecks["f02"],
		}, true)
		ai.MulliganDone = true
		for i := 0; i < 4; i++ {
			r.drawOneLocked(ai)
		}
		r.addCardToHandLocked(ai, "system-compensation-01")
		r.Players = append(r.Players, ai)
	}

	// Setup Boss for coop_raid & tutorial (scales cleanly for 1..5 players!)
	if mode == "coop_raid" || mode == "tutorial" {
		bDef, ok := BossByID[req.BossID]
		if !ok {
			bDef = AllBosses[0]
		}
		nHumans := len(r.Players)
		scaledHP := bDef.BaseHP + (nHumans-1)*bDef.HPPerExtraPlayer
		r.Boss = &BossState{
			Def:     bDef,
			HP:      scaledHP,
			MaxHP:   scaledHP,
			Shield:  nHumans * 2,
			BaseAtk: bDef.BaseAtk,
			Intent:  fmt.Sprintf("下回合造成 %d 点群体灵压并召唤护卫", bDef.BaseAtk),
		}
	}

	r.LastEvent = fmt.Sprintf("对局已开启（%s · %d人弹性开战），请确认初始换牌。", mode, r.humanCountLocked())
	return r, nil
}

func (r *BattleRoom) initPlayerState(cp protocol.CreateRoomPlayer, isAI bool) *PlayerState {
	hero, ok := HeroByID[cp.HeroID]
	if !ok {
		hero = AllHeroes[0]
	}
	deckIDs := cp.DeckCardIDs
	if len(deckIDs) == 0 {
		deckIDs = StarterDecks[hero.Faction]
	}
	ps := &PlayerState{
		PlayerID:    cp.PlayerID,
		Nickname:    cp.Nickname,
		Hero:        hero,
		BattleToken: cp.BattleToken,
		IsAI:        isAI,
		Connected:   isAI,
		HP:          hero.MaxHP,
		MaxHP:       hero.MaxHP,
		Mana:        1,
		MaxMana:     1,
		Alive:       true,
	}
	for _, cid := range deckIDs {
		if def, exists := CardByID[cid]; exists {
			ps.Deck = append(ps.Deck, r.newInstLocked(def))
		}
	}
	// Deterministic shuffle
	r.rng.Shuffle(len(ps.Deck), func(i, j int) { ps.Deck[i], ps.Deck[j] = ps.Deck[j], ps.Deck[i] })
	return ps
}

func (r *BattleRoom) newInstLocked(def CardDef) *CardInstance {
	r.nextInstSeq++
	return &CardInstance{
		InstanceID: fmt.Sprintf("ci_%d", r.nextInstSeq),
		Def:        def,
		Attack:     def.Attack,
		Health:     def.Health,
		MaxHealth:  def.Health,
		Durability: def.Durability,
		CanAttack:  def.Rush,
	}
}

func (r *BattleRoom) addCardToHandLocked(ps *PlayerState, cardID string) {
	if len(ps.Hand) >= MaxHandSize {
		return
	}
	if def, ok := CardByID[cardID]; ok {
		ps.Hand = append(ps.Hand, r.newInstLocked(def))
	}
}

func (r *BattleRoom) drawOneLocked(ps *PlayerState) {
	if len(ps.Deck) == 0 {
		ps.Fatigue++
		r.damagePlayerLocked(ps, ps.Fatigue)
		return
	}
	top := ps.Deck[0]
	ps.Deck = ps.Deck[1:]
	if len(ps.Hand) >= MaxHandSize {
		if r.WeeklyAffixID == "affix_water_flow" {
			ps.Armor++
		}
		return
	}
	ps.Hand = append(ps.Hand, top)
}

func (r *BattleRoom) findPlayerLocked(playerID string) *PlayerState {
	for _, p := range r.Players {
		if p.PlayerID == playerID {
			return p
		}
	}
	return nil
}

func (r *BattleRoom) humanCountLocked() int {
	n := 0
	for _, p := range r.Players {
		if !p.IsAI {
			n++
		}
	}
	return n
}

func (r *BattleRoom) Authenticate(playerID, token string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.findPlayerLocked(playerID)
	return p != nil && !p.IsAI && p.BattleToken == token && token != ""
}

func (r *BattleRoom) SetConnected(playerID string, connected bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if p := r.findPlayerLocked(playerID); p != nil {
		p.Connected = connected
	}
}

func (r *BattleRoom) IsFinished() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.Phase == "finished"
}

func (r *BattleRoom) MarkSettledIfPending() (protocol.SettlementPayload, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.Phase != "finished" || r.settledSent {
		return protocol.SettlementPayload{}, false
	}
	r.settledSent = true
	return r.buildSettlementLocked(), true
}

func (r *BattleRoom) buildSettlementLocked() protocol.SettlementPayload {
	sp := make([]protocol.SettlementPlayer, 0, len(r.Players))
	for _, p := range r.Players {
		if p.IsAI {
			continue
		}
		won := false
		if r.Mode == "coop_raid" || r.Mode == "tutorial" {
			won = r.WinnerTeam == "players"
		} else {
			won = r.WinnerTeam == p.PlayerID
		}
		sp = append(sp, protocol.SettlementPlayer{
			PlayerID:      p.PlayerID,
			Won:           won,
			DamageDealt:   p.DamageDealt,
			CardsPlayed:   p.CardsPlayed,
			FireworksUsed: p.FireworksUsed,
		})
	}
	return protocol.SettlementPayload{
		RoomID:      r.RoomID,
		Mode:        r.Mode,
		PlayerCount: len(sp),
		Players:     sp,
	}
}

func (r *BattleRoom) SnapshotFor(viewerPlayerID string) protocol.BattleSnapshot {
	r.mu.Lock()
	defer r.mu.Unlock()
	activeID := ""
	if r.ActiveIdx >= 0 && r.ActiveIdx < len(r.Players) {
		activeID = r.Players[r.ActiveIdx].PlayerID
	}
	pViews := make([]protocol.PlayerBattleView, 0, len(r.Players))
	for _, p := range r.Players {
		board := make([]protocol.CardInstanceView, 0, len(p.Board))
		for _, m := range p.Board {
			board = append(board, m.toView())
		}
		hand := []protocol.CardInstanceView{}
		if p.PlayerID == viewerPlayerID {
			hand = make([]protocol.CardInstanceView, 0, len(p.Hand))
			for _, h := range p.Hand {
				hand = append(hand, h.toView())
			}
		}
		pViews = append(pViews, protocol.PlayerBattleView{
			PlayerID:        p.PlayerID,
			Nickname:        p.Nickname,
			HeroID:          p.Hero.ID,
			HeroName:        p.Hero.Name,
			HeroPowerName:   p.Hero.HeroPowerName,
			HeroPowerUsed:   p.HeroPowerUsed,
			IsAI:            p.IsAI,
			Connected:       p.Connected,
			HP:              p.HP,
			MaxHP:           p.MaxHP,
			Armor:           p.Armor,
			Mana:            p.Mana,
			MaxMana:         p.MaxMana,
			RelicAttack:     p.RelicAttack,
			RelicDurability: p.RelicDurability,
			DeckCount:       len(p.Deck),
			HandCount:       len(p.Hand),
			MulliganDone:    p.MulliganDone,
			TurnEnded:       p.TurnEnded,
			Alive:           p.Alive,
			DamageDealt:     p.DamageDealt,
			CardsPlayed:     p.CardsPlayed,
			FireworksUsed:   p.FireworksUsed,
			Hand:            hand,
			Board:           board,
		})
	}
	var bossView *protocol.BossView
	if r.Boss != nil {
		bMinions := make([]protocol.CardInstanceView, 0, len(r.Boss.Minions))
		for _, m := range r.Boss.Minions {
			bMinions = append(bMinions, m.toView())
		}
		bossView = &protocol.BossView{
			BossID:  r.Boss.Def.ID,
			Name:    r.Boss.Def.Name,
			Title:   r.Boss.Def.Title,
			HP:      r.Boss.HP,
			MaxHP:   r.Boss.MaxHP,
			Shield:  r.Boss.Shield,
			BaseAtk: r.Boss.BaseAtk,
			Intent:  r.Boss.Intent,
			Minions: bMinions,
		}
	}
	advOpts := append([]protocol.AdventureOption(nil), r.AdventureOptions...)
	if advOpts == nil {
		advOpts = []protocol.AdventureOption{}
	}
	return protocol.BattleSnapshot{
		Type:             "state_snapshot",
		RoomID:           r.RoomID,
		RoomCode:         r.RoomCode,
		Mode:             r.Mode,
		Phase:            r.Phase,
		BoardID:          r.BoardID,
		SharedBoardTheme: r.SharedBoardTheme,
		SharedFXSkin:     r.SharedFXSkin,
		WeeklyAffixName:  r.WeeklyAffixName,
		TurnNumber:       r.TurnNumber,
		ActivePlayerID:   activeID,
		PlayerCount:      r.humanCountLocked(),
		WinnerTeam:       r.WinnerTeam,
		LastEvent:        r.LastEvent,
		FireworkCount:    r.FireworkCount,
		AdventureActive:  r.AdventureActive,
		AdventureRerolls: r.AdventureRerolls,
		AdventureOptions: advOpts,
		Boss:             bossView,
		Players:          pViews,
		CombatBonus:      0,
	}
}

// ApplyAction validates and applies a player command authoritatively.
func (r *BattleRoom) ApplyAction(playerID string, act protocol.ClientAction) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ps := r.findPlayerLocked(playerID)
	if ps == nil {
		return false, errors.New("player not in room")
	}
	if act.Type == "ping" {
		return false, nil
	}
	if r.Phase == "finished" {
		return false, errors.New("battle already finished")
	}
	if act.Type == "send_firework" {
		ps.FireworksUsed++
		r.FireworkCount++
		r.LastEvent = fmt.Sprintf("%s 燃放了新春招财烟花！（纯视觉同乐，0战斗数值）", ps.Nickname)
		return false, nil
	}
	if act.Type == "concede" {
		ps.Alive = false
		ps.HP = 0
		r.LastEvent = fmt.Sprintf("%s 选择了认输退出本局。", ps.Nickname)
		r.evaluateVictoryLocked()
		return r.Phase == "finished", nil
	}

	if r.Phase == "mulligan" {
		if act.Type != "mulligan" {
			return false, errors.New("must finish mulligan before battle actions")
		}
		if ps.MulliganDone {
			return false, nil
		}
		// Swap selected opening cards back into deck and draw replacements (never swap 借气符)
		for _, idx := range act.ReplaceIndices {
			if idx >= 0 && idx < len(ps.Hand) && ps.Hand[idx].Def.ID != "system-compensation-01" && len(ps.Deck) > 0 {
				old := ps.Hand[idx]
				ps.Hand[idx] = ps.Deck[0]
				ps.Deck = append(ps.Deck[1:], old)
			}
		}
		ps.MulliganDone = true
		allDone := true
		for _, p := range r.Players {
			if !p.MulliganDone {
				allDone = false
				break
			}
		}
		if allDone {
			r.Phase = "battle"
			r.TurnNumber = 1
			r.ActiveIdx = 0
			for _, p := range r.Players {
				p.MaxMana = 1
				p.Mana = 1
				p.TurnEnded = false
				p.HeroPowerUsed = false
				if r.WeeklyAffixID == "affix_water_flow" {
					r.drawOneLocked(p)
				}
			}
			r.LastEvent = "全体换牌完成，正式开弈！第 1 回合开始。"
		} else {
			r.LastEvent = fmt.Sprintf("%s 已完成换牌，等待队友确认。", ps.Nickname)
		}
		return false, nil
	}

	// Turn ownership check: in coop_raid all alive players act simultaneously each round;
	// in duel_pvp / arena_table players take strict alternating turns.
	if r.Mode == "duel_pvp" || r.Mode == "arena_table" {
		if r.Players[r.ActiveIdx].PlayerID != ps.PlayerID {
			return false, errors.New("not your turn")
		}
	} else if !ps.Alive || ps.TurnEnded {
		return false, errors.New("player already ended turn or defeated")
	}

	switch act.Type {
	case "play_card":
		if err := r.playCardLocked(ps, act.HandInstanceID, act.TargetID); err != nil {
			return false, err
		}
	case "hero_power":
		if err := r.useHeroPowerLocked(ps, act.TargetID); err != nil {
			return false, err
		}
	case "attack":
		if err := r.attackLocked(ps, act.AttackerID, act.TargetID); err != nil {
			return false, err
		}
	case "adventure_choice":
		if err := r.handleAdventureLocked(ps, act.OptionID); err != nil {
			return false, err
		}
	case "end_turn":
		r.endTurnLocked(ps)
	default:
		return false, fmt.Errorf("unknown action type: %s", act.Type)
	}

	r.evaluateVictoryLocked()
	return r.Phase == "finished", nil
}

func (r *BattleRoom) playCardLocked(ps *PlayerState, instID, targetID string) error {
	hIdx := -1
	for i, c := range ps.Hand {
		if c.InstanceID == instID {
			hIdx = i
			break
		}
	}
	if hIdx < 0 {
		return errors.New("card not found in hand")
	}
	card := ps.Hand[hIdx]
	if card.Def.Cost > ps.Mana {
		return fmt.Errorf("insufficient mana: need %d, have %d", card.Def.Cost, ps.Mana)
	}
	if card.Def.Type == "minion" && len(ps.Board) >= MaxBoardMinions {
		return errors.New("board minion limit (7) reached")
	}

	ps.Mana -= card.Def.Cost
	ps.Hand = append(ps.Hand[:hIdx], ps.Hand[hIdx+1:]...)
	ps.CardsPlayed++

	switch card.Def.Type {
	case "minion":
		ps.Board = append(ps.Board, card)
		r.LastEvent = fmt.Sprintf("%s 召唤了灵侍「%s」(%d/%d)。", ps.Nickname, card.Def.Name, card.Attack, card.Health)
		switch card.Def.Effect {
		case "battlecry_draw":
			for i := 0; i < card.Def.EffectValue; i++ {
				r.drawOneLocked(ps)
			}
		case "battlecry_heal":
			r.healPlayerLocked(ps, card.Def.EffectValue)
		case "battlecry_damage":
			r.dealDamageToTargetLocked(ps, targetID, card.Def.EffectValue)
		case "battlecry_summon":
			if len(ps.Board) < MaxBoardMinions && card.Def.SummonToken != "" {
				if tDef, ok := CardByID[card.Def.SummonToken]; ok {
					ps.Board = append(ps.Board, r.newInstLocked(tDef))
				}
			}
		}
	case "spell":
		val := card.Def.EffectValue
		if r.WeeklyAffixID == "affix_fire_forge" && (card.Def.Effect == "damage" || card.Def.Effect == "aoe_damage") {
			val++
		}
		switch card.Def.Effect {
		case "temp_mana":
			ps.Mana += val
			r.LastEvent = fmt.Sprintf("%s 施放了「%s」，获得 %d 点临时灵气。", ps.Nickname, card.Def.Name, val)
		case "damage":
			r.dealDamageToTargetLocked(ps, targetID, val)
			r.LastEvent = fmt.Sprintf("%s 施放「%s」造成 %d 点法术伤害。", ps.Nickname, card.Def.Name, val)
		case "aoe_damage":
			r.dealAoEDamageLocked(ps, val)
			r.LastEvent = fmt.Sprintf("%s 施放群体法术「%s」，造成 %d 点伤害。", ps.Nickname, card.Def.Name, val)
		case "heal_team":
			if r.Mode == "coop_raid" {
				for _, mate := range r.Players {
					if mate.Alive {
						r.healPlayerLocked(mate, val)
					}
				}
			} else {
				r.healPlayerLocked(ps, val)
			}
			r.LastEvent = fmt.Sprintf("%s 施放「%s」，恢复 %d 点元气。", ps.Nickname, card.Def.Name, val)
		case "armor_and_draw":
			ps.Armor += val
			r.drawOneLocked(ps)
			r.LastEvent = fmt.Sprintf("%s 施放「%s」，获得 %d 点护甲并抽1张牌。", ps.Nickname, card.Def.Name, val)
		case "draw":
			for i := 0; i < val; i++ {
				r.drawOneLocked(ps)
			}
			r.LastEvent = fmt.Sprintf("%s 施放「%s」，抽取 %d 张灵符。", ps.Nickname, card.Def.Name, val)
		}
	case "relic":
		dur := card.Durability
		if r.WeeklyAffixID == "affix_metal_sharp" {
			dur++
		}
		ps.RelicAttack = card.Attack
		ps.RelicDurability = dur
		r.LastEvent = fmt.Sprintf("%s 装备法器「%s」(%d攻/%d耐久)。", ps.Nickname, card.Def.Name, ps.RelicAttack, ps.RelicDurability)
	}
	return nil
}

func (r *BattleRoom) useHeroPowerLocked(ps *PlayerState, targetID string) error {
	if ps.HeroPowerUsed {
		return errors.New("hero power already used this turn")
	}
	if ps.Mana < ps.Hero.HeroPowerCost {
		return errors.New("insufficient mana for hero power")
	}
	ps.Mana -= ps.Hero.HeroPowerCost
	ps.HeroPowerUsed = true
	switch ps.Hero.HeroPowerID {
	case "hp_sword_slash":
		r.dealDamageToTargetLocked(ps, targetID, 2)
		r.LastEvent = fmt.Sprintf("%s 发动英雄技能「剑气斩」，造成 2 点伤害。", ps.Nickname)
	case "hp_talisman_draw":
		r.dealDamageToTargetLocked(ps, targetID, 1)
		ps.Armor++
		r.drawOneLocked(ps)
		r.LastEvent = fmt.Sprintf("%s 发动英雄技能「灵符引」，造成 1 伤、+1护甲并抽1牌。", ps.Nickname)
	default:
		if r.Mode == "coop_raid" {
			for _, mate := range r.Players {
				if mate.Alive {
					r.healPlayerLocked(mate, 3)
				}
			}
		} else {
			r.healPlayerLocked(ps, 3)
		}
		r.LastEvent = fmt.Sprintf("%s 发动英雄技能「回春丹」，恢复 3 点元气。", ps.Nickname)
	}
	return nil
}

func (r *BattleRoom) attackLocked(ps *PlayerState, attackerID, targetID string) error {
	if attackerID == "hero" || attackerID == ps.PlayerID {
		if ps.RelicAttack <= 0 || ps.RelicDurability <= 0 {
			return errors.New("no equipped relic with durability")
		}
		r.dealDamageToTargetLocked(ps, targetID, ps.RelicAttack)
		ps.RelicDurability--
		if ps.RelicDurability == 0 {
			ps.RelicAttack = 0
		}
		r.LastEvent = fmt.Sprintf("%s 挥动法器发起攻击。", ps.Nickname)
		return nil
	}
	var attacker *CardInstance
	for _, m := range ps.Board {
		if m.InstanceID == attackerID {
			attacker = m
			break
		}
	}
	if attacker == nil {
		return errors.New("attacker minion not found")
	}
	if !attacker.CanAttack {
		return errors.New("minion cannot attack this turn")
	}
	attacker.CanAttack = false
	r.dealDamageToTargetLocked(ps, targetID, attacker.Attack)
	r.LastEvent = fmt.Sprintf("%s 指挥「%s」发起攻击（%d伤）。", ps.Nickname, attacker.Def.Name, attacker.Attack)
	return nil
}

func (r *BattleRoom) dealDamageToTargetLocked(src *PlayerState, targetID string, dmg int) {
	if dmg <= 0 {
		return
	}
	// Raid / Tutorial: damage hits boss taunt minion first if present, else boss shield + HP
	if r.Boss != nil {
		if len(r.Boss.Minions) > 0 {
			for i, bm := range r.Boss.Minions {
				if bm.Def.Taunt || bm.InstanceID == targetID {
					bm.Health -= dmg
					src.DamageDealt += dmg
					if bm.Health <= 0 {
						r.Boss.Minions = append(r.Boss.Minions[:i], r.Boss.Minions[i+1:]...)
					}
					return
				}
			}
		}
		src.DamageDealt += dmg
		if r.Boss.Shield > 0 {
			if dmg <= r.Boss.Shield {
				r.Boss.Shield -= dmg
				return
			}
			dmg -= r.Boss.Shield
			r.Boss.Shield = 0
		}
		r.Boss.HP -= dmg
		if r.Boss.HP < 0 {
			r.Boss.HP = 0
		}
		return
	}

	// PvP / Arena Table: pick explicit opponent or next alive opponent clockwise
	opp := r.findOpponentLocked(src.PlayerID, targetID)
	if opp == nil {
		return
	}
	// Enforce taunt minion protection
	for i, om := range opp.Board {
		if om.Def.Taunt || om.InstanceID == targetID {
			om.Health -= dmg
			src.DamageDealt += dmg
			if om.Health <= 0 {
				opp.Board = append(opp.Board[:i], opp.Board[i+1:]...)
			}
			return
		}
	}
	src.DamageDealt += dmg
	r.damagePlayerLocked(opp, dmg)
}

func (r *BattleRoom) dealAoEDamageLocked(src *PlayerState, dmg int) {
	if r.Boss != nil {
		kept := make([]*CardInstance, 0, len(r.Boss.Minions))
		for _, bm := range r.Boss.Minions {
			bm.Health -= dmg
			src.DamageDealt += dmg
			if bm.Health > 0 {
				kept = append(kept, bm)
			}
		}
		r.Boss.Minions = kept
		r.dealDamageToTargetLocked(src, "boss", dmg)
		return
	}
	for _, p := range r.Players {
		if p.PlayerID != src.PlayerID && p.Alive {
			r.damagePlayerLocked(p, dmg)
			src.DamageDealt += dmg
		}
	}
}

func (r *BattleRoom) findOpponentLocked(selfID, targetID string) *PlayerState {
	if targetID != "" && targetID != selfID {
		if p := r.findPlayerLocked(targetID); p != nil && p.Alive {
			return p
		}
	}
	// Find next alive seat clockwise
	selfIdx := 0
	for i, p := range r.Players {
		if p.PlayerID == selfID {
			selfIdx = i
			break
		}
	}
	for step := 1; step < len(r.Players); step++ {
		cand := r.Players[(selfIdx+step)%len(r.Players)]
		if cand.Alive {
			return cand
		}
	}
	return nil
}

func (r *BattleRoom) damagePlayerLocked(p *PlayerState, dmg int) {
	if p.Armor > 0 {
		if dmg <= p.Armor {
			p.Armor -= dmg
			return
		}
		dmg -= p.Armor
		p.Armor = 0
	}
	p.HP -= dmg
	if p.HP <= 0 {
		p.HP = 0
		p.Alive = false
	}
}

func (r *BattleRoom) healPlayerLocked(p *PlayerState, amount int) {
	if !p.Alive || amount <= 0 {
		return
	}
	p.HP += amount
	if p.HP > p.MaxHP {
		p.HP = p.MaxHP
	}
}

func (r *BattleRoom) triggerAdventureLocked() {
	r.AdventureActive = true
	r.AdventureOptions = []protocol.AdventureOption{
		{OptionID: "adv_mana_surge", Title: "灵泉涌动", Desc: "全队本回合额外+1灵气并抽1张牌"},
		{OptionID: "adv_jade_ward", Title: "青玉护阵", Desc: "全队英雄获得4点护甲"},
		{OptionID: "adv_break_shield", Title: "破阵剑气", Desc: "立即对秘境首领造成4点穿透伤害"},
	}
}

func (r *BattleRoom) handleAdventureLocked(ps *PlayerState, opt string) error {
	if !r.AdventureActive {
		return errors.New("no active realm adventure")
	}
	if opt == "skip" {
		r.AdventureActive = false
		r.AdventureOptions = nil
		r.LastEvent = fmt.Sprintf("%s 跳过本次秘境奇遇。", ps.Nickname)
		return nil
	}
	if opt == "reroll" {
		if r.AdventureRerolls <= 0 {
			return errors.New("no adventure rerolls left")
		}
		r.AdventureRerolls--
		r.AdventureOptions = []protocol.AdventureOption{
			{OptionID: "adv_team_heal", Title: "百草回春", Desc: "全队英雄恢复5点元气"},
			{OptionID: "adv_summon_guard", Title: "纸人护道", Desc: "全队各召唤1枚护身纸人(嘲讽)"},
			{OptionID: "adv_break_shield", Title: "太清雷诀", Desc: "对首领造成5点穿透伤害"},
		}
		r.LastEvent = fmt.Sprintf("%s 重随了秘境奇遇选项！", ps.Nickname)
		return nil
	}
	switch opt {
	case "adv_mana_surge":
		for _, p := range r.Players {
			if p.Alive {
				p.Mana++
				r.drawOneLocked(p)
			}
		}
	case "adv_jade_ward":
		for _, p := range r.Players {
			if p.Alive {
				p.Armor += 4
			}
		}
	case "adv_team_heal":
		for _, p := range r.Players {
			r.healPlayerLocked(p, 5)
		}
	case "adv_summon_guard":
		if tDef, ok := CardByID["token-02"]; ok {
			for _, p := range r.Players {
				if p.Alive && len(p.Board) < MaxBoardMinions {
					p.Board = append(p.Board, r.newInstLocked(tDef))
				}
			}
		}
	case "adv_break_shield":
		r.dealDamageToTargetLocked(ps, "boss", 5)
	default:
		return errors.New("unknown adventure option")
	}
	r.AdventureActive = false
	r.AdventureOptions = nil
	r.LastEvent = fmt.Sprintf("%s 触发了秘境奇遇「%s」！", ps.Nickname, opt)
	return nil
}

func (r *BattleRoom) endTurnLocked(ps *PlayerState) {
	ps.TurnEnded = true
	if r.Mode == "coop_raid" || r.Mode == "tutorial" {
		allEnded := true
		for _, p := range r.Players {
			if p.Alive && !p.TurnEnded {
				allEnded = false
				break
			}
		}
		if !allEnded {
			r.LastEvent = fmt.Sprintf("%s 结束了本回合，等待队友行动。", ps.Nickname)
			return
		}
		// Boss resolves counter-attack against alive squad members
		if r.Boss != nil && r.Boss.HP > 0 {
			for _, p := range r.Players {
				if p.Alive {
					r.damagePlayerLocked(p, r.Boss.BaseAtk)
				}
			}
			if r.TurnNumber%2 == 0 && len(r.Boss.Minions) < 3 {
				if tDef, ok := CardByID["token-09"]; ok {
					r.Boss.Minions = append(r.Boss.Minions, r.newInstLocked(tDef))
				}
			}
			if r.WeeklyAffixID == "affix_metal_sharp" && r.TurnNumber%3 == 0 {
				r.Boss.Shield += 2
			}
		}
		r.TurnNumber++
		for _, p := range r.Players {
			if !p.Alive {
				continue
			}
			if p.MaxMana < MaxBaseMana {
				p.MaxMana++
			}
			p.Mana = p.MaxMana
			p.TurnEnded = false
			p.HeroPowerUsed = false
			for _, m := range p.Board {
				m.CanAttack = true
				if r.WeeklyAffixID == "affix_wood_bloom" && m.Health < m.MaxHealth {
					m.Health++
				}
			}
			r.drawOneLocked(p)
		}
		if r.TurnNumber == 2 || r.TurnNumber == 4 {
			r.triggerAdventureLocked()
		}
		r.LastEvent = fmt.Sprintf("首领反击结束，进入第 %d 回合！全队灵气成长至 %d。", r.TurnNumber, r.Players[0].MaxMana)
		return
	}

	// PvP / Arena Table turn rotation
	r.advanceSeatTurnLocked()
}

func (r *BattleRoom) advanceSeatTurnLocked() {
	n := len(r.Players)
	for step := 1; step <= n; step++ {
		nextIdx := (r.ActiveIdx + step) % n
		if r.Players[nextIdx].Alive {
			r.ActiveIdx = nextIdx
			if nextIdx == 0 {
				r.TurnNumber++
			}
			cur := r.Players[nextIdx]
			if cur.MaxMana < MaxBaseMana {
				cur.MaxMana++
			}
			cur.Mana = cur.MaxMana
			cur.TurnEnded = false
			cur.HeroPowerUsed = false
			for _, m := range cur.Board {
				m.CanAttack = true
			}
			r.drawOneLocked(cur)
			r.LastEvent = fmt.Sprintf("轮到 %s 行动（第 %d 回合，灵气 %d）。", cur.Nickname, r.TurnNumber, cur.Mana)
			if cur.IsAI {
				r.runAITurnLocked(cur)
			}
			return
		}
	}
}

func (r *BattleRoom) runAITurnLocked(ai *PlayerState) {
	// Play first affordable card, attack with ready minions, then pass turn back cleanly.
	for _, c := range append([]*CardInstance(nil), ai.Hand...) {
		if c.Def.Cost <= ai.Mana && (c.Def.Type != "minion" || len(ai.Board) < MaxBoardMinions) {
			_ = r.playCardLocked(ai, c.InstanceID, "")
		}
	}
	for _, m := range ai.Board {
		if m.CanAttack {
			_ = r.attackLocked(ai, m.InstanceID, "")
		}
	}
	r.evaluateVictoryLocked()
	if r.Phase != "finished" {
		r.advanceSeatTurnLocked()
	}
}

func (r *BattleRoom) evaluateVictoryLocked() {
	if r.Phase == "finished" {
		return
	}
	if r.Boss != nil {
		if r.Boss.HP <= 0 {
			r.Phase = "finished"
			r.WinnerTeam = "players"
			r.LastEvent = fmt.Sprintf("秘境首领「%s」已伏诛！全队胜利！", r.Boss.Def.Name)
			return
		}
		anyAlive := false
		for _, p := range r.Players {
			if p.Alive {
				anyAlive = true
				break
			}
		}
		if !anyAlive {
			r.Phase = "finished"
			r.WinnerTeam = "boss"
			r.LastEvent = "全队元气耗尽，挑战暂败。"
		}
		return
	}
	alive := []*PlayerState{}
	for _, p := range r.Players {
		if p.Alive {
			alive = append(alive, p)
		}
	}
	if len(alive) <= 1 {
		r.Phase = "finished"
		if len(alive) == 1 {
			r.WinnerTeam = alive[0].PlayerID
			r.LastEvent = fmt.Sprintf("对弈结束！%s 夺得本局胜果！", alive[0].Nickname)
		} else {
			r.WinnerTeam = "draw"
			r.LastEvent = "双方元气同尽，握手言和。"
		}
	}
}
