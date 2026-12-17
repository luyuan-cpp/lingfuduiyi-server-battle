package sim

import (
	"errors"
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"sync"
	"time"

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
	Refined    bool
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
		Refined:    c.Refined,
		CanAttack:  c.CanAttack,
		Effect:     c.Def.Effect,
		ArtPath:    c.Def.ArtPath,
		Lore:       c.Def.Lore,
		VoiceLine:  c.Def.VoiceLine,
	}
}

type PlayerState struct {
	PlayerID        string
	Nickname        string
	Hero            HeroDef
	Team            string // "", "A", "B"
	Role            string // "", "landlord", "challenger"
	VowDoubled      bool
	BattleToken     string
	SealID          string
	FormationID     string
	CardFrameID     string
	FinisherID      string
	TablePetID      string
	PrepLocked      bool
	NominatedBans   []string
	GuardActive     bool
	MirrorUsed      bool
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
	Def                BossDef
	HP                 int
	MaxHP              int
	Shield             int
	BaseAtk            int
	Intent             string
	TelegraphKind      string
	TelegraphTargetID  string
	Exposed            bool
	ExposedBonusPct    int
	HealSuppressed     bool
	EscortAlive        bool
	EscortHP           int
	EscortMaxHP        int
	Minions            []*CardInstance
	LastTelegraphKind  string
	ConsecutiveCleaves int
	LastParriedByID    string
	LastHealSuppressed bool
}

type BattleRoom struct {
	mu                    sync.Mutex
	RoomID                string
	RoomCode              string
	Mode                  string
	Phase                 string // prep, mulligan, battle, finished
	BoardID               string
	ActiveFormationID     string
	CurrentStance         string // "", "minion_stance", "spell_stance"
	WuxingSynergyTurn     bool
	BanSlots              int
	BannedCardIDs         []string
	WeeklyAffixID         string
	WeeklyAffixName       string
	CustomPVE             *protocol.CustomPVETemplate
	SharedBoardTheme      string
	SharedFXSkin          string
	TriggeredFinisherID   string
	LastCelebrationBanner string
	LastFXKey             string
	TowerFloor            int
	TowerRunID            int
	TowerWeekBucket       int
	TowerSigilIDs         []string
	RefinedCardIDs        map[string]bool
	DraftRunID            int
	GhostOpponentName     string
	GhostWinTier          int
	VowMultiplier         int
	MaxTurns              int
	PuzzleID              string
	PuzzleTitle           string
	PuzzleHint            string
	LastSpellEffect       string
	LastSpellValue        int
	SettleCallback        string
	TurnNumber            int
	ActiveIdx             int
	WinnerTeam            string
	LastEvent             string
	FireworkCount         int
	AdventureActive       bool
	AdventureRerolls      int
	AdventureOptions      []protocol.AdventureOption
	LastAITurnSteps       []protocol.AITurnStepView
	Boss                  *BossState
	Players               []*PlayerState
	nextInstSeq           int
	Seed                  int64
	rng                   *rand.Rand
	settledSent           bool
	aiPersona             string
	stateEpoch            uint64
	lastPrefetchedEpoch   uint64
	pendingAdvice         *TacticalAdvice
	nowFn                 func() time.Time
}

func (r *BattleRoom) now() time.Time {
	if r.nowFn != nil {
		return r.nowFn()
	}
	return time.Now()
}

func sanitizeCustomPVE(in *protocol.CustomPVETemplate) *protocol.CustomPVETemplate {
	if in == nil {
		return nil
	}
	cp := *in
	if cp.BossHPPct < 60 {
		cp.BossHPPct = 60
	}
	if cp.BossHPPct > 200 {
		cp.BossHPPct = 200
	}
	if cp.BossAtkPct < 70 {
		cp.BossAtkPct = 70
	}
	if cp.BossAtkPct > 160 {
		cp.BossAtkPct = 160
	}
	if cp.FeintRatePct < 0 {
		cp.FeintRatePct = 0
	}
	if cp.FeintRatePct > 50 {
		cp.FeintRatePct = 50
	}
	switch strings.ToLower(strings.TrimSpace(cp.BossPersonality)) {
	case "balanced", "aggressive", "defensive", "control", "feint":
		cp.BossPersonality = strings.ToLower(strings.TrimSpace(cp.BossPersonality))
	default:
		cp.BossPersonality = "balanced"
	}
	return &cp
}

func isValidSeal(id string) bool {
	switch id {
	case "seal_pierce", "seal_ward", "seal_flow", "seal_mirror":
		return true
	}
	return false
}

func isValidFormation(id string) bool {
	switch id {
	case "form_metal", "form_earth", "form_wood", "form_water", "form_fire":
		return true
	}
	return false
}

func formationCounters(a, b string) bool {
	return (a == "form_metal" && b == "form_earth") ||
		(a == "form_earth" && b == "form_wood") ||
		(a == "form_wood" && b == "form_water") ||
		(a == "form_water" && b == "form_fire") ||
		(a == "form_fire" && b == "form_metal")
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
	hostForm := req.HostFormationID
	if !isValidFormation(hostForm) {
		hostForm = "form_metal"
	}
	banSlots := req.BanSlots
	if banSlots < 0 {
		banSlots = 0
	}
	if banSlots > 3 {
		banSlots = 3
	}
	startPhase := "mulligan"
	if req.EnablePrep || banSlots > 0 {
		startPhase = "prep"
	}

	r := &BattleRoom{
		RoomID:            req.RoomID,
		RoomCode:          req.RoomCode,
		Mode:              mode,
		Phase:             startPhase,
		BoardID:           boardID,
		ActiveFormationID: hostForm,
		BanSlots:          banSlots,
		BannedCardIDs:     []string{},
		WeeklyAffixID:     req.WeeklyAffixID,
		WeeklyAffixName:   req.WeeklyAffixName,
		CustomPVE:         sanitizeCustomPVE(req.CustomPVE),
		SharedBoardTheme:  req.SharedBoardTheme,
		SharedFXSkin:      req.SharedFXSkin,
		TowerFloor:        req.TowerFloor,
		TowerRunID:        req.TowerRunID,
		TowerWeekBucket:   req.TowerWeekBucket,
		TowerSigilIDs:     append([]string(nil), req.TowerSigilIDs...),
		RefinedCardIDs:    make(map[string]bool, len(req.RefinedCardIDs)),
		DraftRunID:        req.DraftRunID,
		VowMultiplier:     1,
		SettleCallback:    req.SettleCallbackURL,
		TurnNumber:        1,
		AdventureRerolls:  1,
		LastFXKey:         "turn",
		Seed:              seed,
		rng:               rand.New(rand.NewSource(seed)),
	}
	for _, rid := range req.RefinedCardIDs {
		r.RefinedCardIDs[rid] = true
	}
	if mode == "stance_shift" {
		r.CurrentStance = "minion_stance"
	}

	// Mode 6: Deterministic zero-stamina Puzzle Lab (skips prep & mulligan straight to battle!)
	if mode == "puzzle_lab" {
		r.initPuzzleLabLocked(req)
		return r, nil
	}

	for idx, cp := range req.Players {
		ps := r.initPlayerState(cp, false)
		if req.WeeklyAffixID == "affix_earth_ward" {
			ps.Armor += 3
		}
		opening := 3
		giveCoin := false
		if mode == "coop_raid" || mode == "tutorial" || mode == "escort_rescue" || mode == "wuxing_tower" || mode == "blitz_sync" {
			opening = 4
			giveCoin = true
		} else if mode == "landlord_1v2" {
			if idx == 0 {
				ps.Team = "A"
				ps.Role = "landlord"
				ps.MaxHP = 45
				ps.HP = 45
				ps.Armor += 5
				opening = 5
				giveCoin = true
			} else {
				ps.Team = "B"
				ps.Role = "challenger"
				opening = 4
				giveCoin = true
			}
		} else if mode == "duo_2v2" {
			if cp.Team == "A" || cp.Team == "B" {
				ps.Team = cp.Team
			} else if idx < 2 {
				ps.Team = "A"
			} else {
				ps.Team = "B"
			}
			if idx > 0 {
				opening = 4
				giveCoin = true
			}
		} else if idx > 0 {
			opening = 4
			giveCoin = true
			ps.Armor += 3 // 后手护气补偿，收窄先/后手胜率差至 <= 10%
		}
		if mode == "blitz_sync" {
			ps.MaxHP = 20
			ps.HP = 20
		}
		for i := 0; i < opening; i++ {
			r.drawOneLocked(ps)
		}
		if giveCoin {
			r.addCardToHandLocked(ps, "system-compensation-01")
		}
		r.Players = append(r.Players, ps)
	}

	if mode == "blitz_sync" {
		r.MaxTurns = 6
		r.VowMultiplier = 1
	}

	if (mode == "draft_ghost" || mode == "async_ghost") && len(r.Players) == 1 {
		r.spawnGhostOpponentLocked(req.GhostOpponent)
	}

	if (mode == "duel_pvp" || mode == "stance_shift" || mode == "blitz_sync") && len(r.Players) == 1 && req.FillAIOpponent {
		prof := pickSparringProfile(r.rng)
		r.aiPersona = prof.Persona
		ai := r.initPlayerState(protocol.CreateRoomPlayer{
			PlayerID:    "ai_sparring_daoist",
			Nickname:    prof.Nickname,
			HeroID:      prof.HeroID,
			Faction:     prof.Faction,
			SealID:      prof.SealID,
			FormationID: prof.FormationID,
			DeckCardIDs: prof.DeckIDs,
		}, true)
		if mode == "blitz_sync" {
			ai.MaxHP = 20
			ai.HP = 20
		}
		ai.PrepLocked = true
		ai.MulliganDone = true
		for i := 0; i < 4; i++ {
			r.drawOneLocked(ai)
		}
		r.addCardToHandLocked(ai, "system-compensation-01")
		r.Players = append(r.Players, ai)
	}

	if mode == "landlord_1v2" && len(r.Players) < 3 {
		for len(r.Players) < 3 {
			prof := pickSparringProfile(r.rng)
			idx := len(r.Players)
			ai := r.initPlayerState(protocol.CreateRoomPlayer{
				PlayerID:    fmt.Sprintf("ai_challenger_%d", idx),
				Nickname:    fmt.Sprintf("联手小道友%d·%s", idx, prof.Nickname),
				HeroID:      prof.HeroID,
				Faction:     prof.Faction,
				Team:        "B",
				Role:        "challenger",
				SealID:      prof.SealID,
				FormationID: prof.FormationID,
				DeckCardIDs: prof.DeckIDs,
			}, true)
			ai.Team = "B"
			ai.Role = "challenger"
			ai.PrepLocked = true
			ai.MulliganDone = true
			for i := 0; i < 4; i++ {
				r.drawOneLocked(ai)
			}
			r.addCardToHandLocked(ai, "system-compensation-01")
			r.Players = append(r.Players, ai)
		}
	}

	if mode == "duo_2v2" && len(r.Players) < 4 {
		countTeam := func(team string) int {
			c := 0
			for _, p := range r.Players {
				if p.Team == team {
					c++
				}
			}
			return c
		}
		for len(r.Players) < 4 {
			team := "B"
			if countTeam("A") < 2 {
				team = "A"
			}
			prof := pickSparringProfile(r.rng)
			idx := len(r.Players)
			ai := r.initPlayerState(protocol.CreateRoomPlayer{
				PlayerID:    fmt.Sprintf("ai_duo_%s_%d", team, idx),
				Nickname:    fmt.Sprintf("双排道友[%s队]·%s", team, prof.Nickname),
				HeroID:      prof.HeroID,
				Faction:     prof.Faction,
				Team:        team,
				SealID:      prof.SealID,
				FormationID: prof.FormationID,
				DeckCardIDs: prof.DeckIDs,
			}, true)
			ai.Team = team
			ai.PrepLocked = true
			ai.MulliganDone = true
			for i := 0; i < 4; i++ {
				r.drawOneLocked(ai)
			}
			r.addCardToHandLocked(ai, "system-compensation-01")
			r.Players = append(r.Players, ai)
		}
	}

	if mode == "coop_raid" || mode == "tutorial" || mode == "escort_rescue" || mode == "wuxing_tower" {
		bDef, ok := BossByID[req.BossID]
		if !ok {
			bDef = AllBosses[0]
		}
		nHumans := len(r.Players)
		scaledHP := bDef.BaseHP + (nHumans-1)*bDef.HPPerExtraPlayer
		scaledAtk := bDef.BaseAtk
		scaledShield := nHumans * 2
		if mode == "wuxing_tower" {
			floor := r.TowerFloor
			if floor < 1 {
				floor = 1
			}
			// Floor 1 starts crisp at 75% HP; +10% per floor up to 165% at Floor 10 (+1 Atk on floors 5..10)
			scaledHP = (bDef.BaseHP * (65 + floor*10)) / 100
			if scaledHP < 14 {
				scaledHP = 14
			}
			if floor >= 5 {
				scaledAtk++
			}
			if floor == 10 {
				scaledAtk++
			}
			scaledShield = floor
		}
		if r.CustomPVE != nil {
			if customBoss, exists := BossByID[r.CustomPVE.BossID]; exists {
				bDef = customBoss
				scaledHP = bDef.BaseHP + (nHumans-1)*bDef.HPPerExtraPlayer
				scaledAtk = bDef.BaseAtk
			}
			scaledHP = (scaledHP * r.CustomPVE.BossHPPct) / 100
			if scaledHP < 12 {
				scaledHP = 12
			}
			scaledAtk = (scaledAtk * r.CustomPVE.BossAtkPct) / 100
			if scaledAtk < 1 {
				scaledAtk = 1
			}
			if r.CustomPVE.EnableSpringEasterEgg {
				r.LastCelebrationBanner = fmt.Sprintf("新春工坊彩蛋「%s」：金元宝福灯高照（0战斗数值）", r.CustomPVE.Name)
			}
		}
		r.Boss = &BossState{
			Def:     bDef,
			HP:      scaledHP,
			MaxHP:   scaledHP,
			Shield:  scaledShield,
			BaseAtk: scaledAtk,
		}
		if mode == "escort_rescue" {
			r.Boss.EscortAlive = true
			r.Boss.EscortHP = 12
			r.Boss.EscortMaxHP = 12
		}
		r.setBossTelegraphLocked()
	}

	if startPhase == "prep" {
		r.LastEvent = fmt.Sprintf("战前 15 秒明牌变阵已开启（可切换免费道印/阵法，禁牌位:%d），全员锁定即刻进换牌。", banSlots)
	} else {
		r.applyOpeningSealsAndFormationsLocked()
		r.LastEvent = fmt.Sprintf("对局已开启（%s · %d人弹性开战），请确认初始换牌。", mode, r.humanCountLocked())
	}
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
	sealID := cp.SealID
	if !isValidSeal(sealID) {
		sealID = "seal_pierce"
	}
	formID := cp.FormationID
	if !isValidFormation(formID) {
		formID = "form_metal"
	}
	ps := &PlayerState{
		PlayerID:    cp.PlayerID,
		Nickname:    cp.Nickname,
		Hero:        hero,
		BattleToken: cp.BattleToken,
		SealID:      sealID,
		FormationID: formID,
		CardFrameID: cp.CardFrameID,
		FinisherID:  cp.FinisherID,
		TablePetID:  cp.TablePetID,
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
	r.rng.Shuffle(len(ps.Deck), func(i, j int) { ps.Deck[i], ps.Deck[j] = ps.Deck[j], ps.Deck[i] })
	return ps
}

func (r *BattleRoom) hasTowerSigilLocked(id string) bool {
	if r.Mode != "wuxing_tower" {
		return false
	}
	for _, s := range r.TowerSigilIDs {
		if s == id {
			return true
		}
	}
	return false
}

func (r *BattleRoom) applyOpeningSealsAndFormationsLocked() {
	for _, p := range r.Players {
		if p.SealID == "seal_ward" {
			p.Armor += 4
		}
		if p.SealID == "seal_flow" {
			r.drawOneLocked(p)
		}
		form := r.ActiveFormationID
		if r.Boss == nil {
			form = p.FormationID
		}
		if form == "form_earth" {
			p.Armor += 2
		}
		if form == "form_water" {
			r.drawOneLocked(p)
		}
		// Run-only 《五行幻境》 Tower sigils (cleared outside tower!)
		if r.hasTowerSigilLocked("sigil_metal_3") {
			p.RelicAttack = 2
			p.RelicDurability = 2
		}
		if r.hasTowerSigilLocked("sigil_water_2") {
			r.drawOneLocked(p)
			p.Armor += 2
		}
		if r.hasTowerSigilLocked("sigil_water_3") {
			r.drawOneLocked(p)
			r.drawOneLocked(p)
		}
		if r.hasTowerSigilLocked("sigil_earth_1") {
			p.Armor += 4
		}
		if r.hasTowerSigilLocked("sigil_earth_2") {
			p.Armor += 6
		}
		if r.hasTowerSigilLocked("sigil_earth_3") {
			p.Armor += 10
		}
	}
}

func (r *BattleRoom) setBossTelegraphLocked() {
	r.chooseBossTelegraphLocked()
}

func (r *BattleRoom) newInstLocked(def CardDef) *CardInstance {
	r.nextInstSeq++
	refined := r.Mode == "wuxing_tower" && r.RefinedCardIDs[def.ID]
	if refined {
		if def.Cost > 0 {
			def.Cost--
		}
		if def.Type == "minion" {
			def.Attack++
			def.Health++
		} else if def.Type == "relic" {
			def.Attack++
		} else if def.Type == "spell" && def.EffectValue > 0 {
			def.EffectValue++
		}
		if !strings.HasPrefix(def.Name, "精炼·") {
			def.Name = "精炼·" + def.Name
		}
	}
	return &CardInstance{
		InstanceID: fmt.Sprintf("ci_%d", r.nextInstSeq),
		Def:        def,
		Attack:     def.Attack,
		Health:     def.Health,
		MaxHealth:  def.Health,
		Durability: def.Durability,
		Refined:    refined,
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
		if r.Boss != nil {
			won = r.WinnerTeam == "players"
		} else if r.hasTeamModeLocked() {
			won = r.WinnerTeam == "team_"+p.Team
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
		RoomID:          r.RoomID,
		Mode:            r.Mode,
		PlayerCount:     len(sp),
		Turns:           r.TurnNumber,
		TowerFloor:      r.TowerFloor,
		TowerRunID:      r.TowerRunID,
		TowerWeekBucket: r.TowerWeekBucket,
		DraftRunID:      r.DraftRunID,
		VowMultiplier:   r.VowMultiplier,
		PuzzleID:        r.PuzzleID,
		Players:         sp,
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
		// Keep opponent's live prep seal choice blind during prep phase in PvP!
		sealVisible := p.SealID
		if r.Phase == "prep" && r.Boss == nil && p.PlayerID != viewerPlayerID {
			sealVisible = "hidden_during_prep"
		}
		pViews = append(pViews, protocol.PlayerBattleView{
			PlayerID:        p.PlayerID,
			Nickname:        p.Nickname,
			HeroID:          p.Hero.ID,
			HeroName:        p.Hero.Name,
			HeroPowerName:   p.Hero.HeroPowerName,
			HeroPowerUsed:   p.HeroPowerUsed,
			Team:            p.Team,
			Role:            p.Role,
			VowDoubled:      p.VowDoubled,
			SealID:          sealVisible,
			FormationID:     p.FormationID,
			CardFrameID:     p.CardFrameID,
			FinisherID:      p.FinisherID,
			TablePetID:      p.TablePetID,
			PrepLocked:      p.PrepLocked,
			GuardActive:     p.GuardActive,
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
			BossID:            r.Boss.Def.ID,
			Name:              r.Boss.Def.Name,
			Title:             r.Boss.Def.Title,
			HP:                r.Boss.HP,
			MaxHP:             r.Boss.MaxHP,
			Shield:            r.Boss.Shield,
			BaseAtk:           r.Boss.BaseAtk,
			Intent:            r.Boss.Intent,
			TelegraphKind:     r.Boss.TelegraphKind,
			TelegraphTargetID: r.Boss.TelegraphTargetID,
			Exposed:           r.Boss.Exposed,
			ExposedBonusPct:   r.Boss.ExposedBonusPct,
			EscortAlive:       r.Boss.EscortAlive,
			EscortHP:          r.Boss.EscortHP,
			EscortMaxHP:       r.Boss.EscortMaxHP,
			Minions:           bMinions,
		}
	}
	advOpts := append([]protocol.AdventureOption(nil), r.AdventureOptions...)
	if advOpts == nil {
		advOpts = []protocol.AdventureOption{}
	}
	banned := append([]string(nil), r.BannedCardIDs...)
	if banned == nil {
		banned = []string{}
	}
	sigils := append([]string(nil), r.TowerSigilIDs...)
	if sigils == nil {
		sigils = []string{}
	}
	aiSteps := append([]protocol.AITurnStepView(nil), r.LastAITurnSteps...)
	if aiSteps == nil {
		aiSteps = []protocol.AITurnStepView{}
	}
	customCode := ""
	customName := ""
	if r.CustomPVE != nil {
		customCode = r.CustomPVE.ShareCode
		customName = r.CustomPVE.Name
	}
	return protocol.BattleSnapshot{
		Type:                  "state_snapshot",
		RoomID:                r.RoomID,
		RoomCode:              r.RoomCode,
		Mode:                  r.Mode,
		Phase:                 r.Phase,
		BoardID:               r.BoardID,
		ActiveFormationID:     r.ActiveFormationID,
		CurrentStance:         r.CurrentStance,
		WuxingSynergyTurn:     r.WuxingSynergyTurn,
		BanSlots:              r.BanSlots,
		BannedCardIDs:         banned,
		SharedBoardTheme:      r.SharedBoardTheme,
		SharedFXSkin:          r.SharedFXSkin,
		TriggeredFinisherID:   r.TriggeredFinisherID,
		LastCelebrationBanner: r.LastCelebrationBanner,
		LastFXKey:             r.LastFXKey,
		TowerFloor:            r.TowerFloor,
		TowerSigilIDs:         sigils,
		WeeklyAffixName:       r.WeeklyAffixName,
		CustomPVECode:         customCode,
		CustomPVEName:         customName,
		VowMultiplier:         r.VowMultiplier,
		MaxTurns:              r.MaxTurns,
		GhostOpponentName:     r.GhostOpponentName,
		GhostWinTier:          r.GhostWinTier,
		PuzzleID:              r.PuzzleID,
		PuzzleTitle:           r.PuzzleTitle,
		PuzzleHint:            r.PuzzleHint,
		TurnNumber:            r.TurnNumber,
		ActivePlayerID:        activeID,
		PlayerCount:           r.humanCountLocked(),
		WinnerTeam:            r.WinnerTeam,
		LastEvent:             r.LastEvent,
		FireworkCount:         r.FireworkCount,
		AdventureActive:       r.AdventureActive,
		AdventureRerolls:      r.AdventureRerolls,
		AdventureOptions:      advOpts,
		AITurnSteps:           aiSteps,
		Boss:                  bossView,
		Players:               pViews,
		CombatBonus:           0,
	}
}

func (r *BattleRoom) finalizePrepLocked() {
	// Deterministic vote-ranked Ban aggregation (exempts 0-1 cost base cards & 借气符 so nobody gets stranded)
	if r.BanSlots > 0 {
		votes := map[string]int{}
		for _, p := range r.Players {
			seen := map[string]bool{}
			for _, cid := range p.NominatedBans {
				def, ok := CardByID[cid]
				if !ok || !def.Collectible || def.Cost <= 1 || seen[cid] {
					continue
				}
				seen[cid] = true
				votes[cid]++
			}
		}
		type kv struct {
			id string
			v  int
		}
		ranked := make([]kv, 0, len(votes))
		for k, v := range votes {
			ranked = append(ranked, kv{id: k, v: v})
		}
		sort.Slice(ranked, func(i, j int) bool {
			if ranked[i].v != ranked[j].v {
				return ranked[i].v > ranked[j].v
			}
			return ranked[i].id < ranked[j].id
		})
		limit := r.BanSlots * 2
		if limit > len(ranked) {
			limit = len(ranked)
		}
		banSet := map[string]bool{}
		r.BannedCardIDs = make([]string, 0, limit)
		for i := 0; i < limit; i++ {
			r.BannedCardIDs = append(r.BannedCardIDs, ranked[i].id)
			banSet[ranked[i].id] = true
		}
		// Remove banned cards symmetrically from decks/hands and replace drawn slots cleanly
		for _, p := range r.Players {
			newDeck := make([]*CardInstance, 0, len(p.Deck))
			for _, c := range p.Deck {
				if !banSet[c.Def.ID] {
					newDeck = append(newDeck, c)
				}
			}
			p.Deck = newDeck
			replaced := 0
			newHand := make([]*CardInstance, 0, len(p.Hand))
			for _, c := range p.Hand {
				if banSet[c.Def.ID] {
					replaced++
				} else {
					newHand = append(newHand, c)
				}
			}
			p.Hand = newHand
			for i := 0; i < replaced; i++ {
				r.drawOneLocked(p)
			}
		}
	}
	if len(r.Players) > 0 {
		r.ActiveFormationID = r.Players[0].FormationID
	}
	r.applyOpeningSealsAndFormationsLocked()
	r.Phase = "mulligan"
	r.LastEvent = fmt.Sprintf("战前变阵亮牌完毕（双边共禁 %d 张牌），进入换牌阶段！", len(r.BannedCardIDs))
}

func (r *BattleRoom) allPrepLocked() bool {
	for _, p := range r.Players {
		if p.Alive && !p.PrepLocked {
			return false
		}
	}
	return true
}

func (r *BattleRoom) allMulliganDoneLocked() bool {
	for _, p := range r.Players {
		if p.Alive && !p.MulliganDone {
			return false
		}
	}
	return true
}

func (r *BattleRoom) startBattleFromMulliganLocked() {
	r.Phase = "battle"
	r.TurnNumber = 1
	r.ActiveIdx = 0
	for i, p := range r.Players {
		if p.Alive {
			r.ActiveIdx = i
			break
		}
	}
	r.stateEpoch++
	for idx, p := range r.Players {
		if !p.Alive {
			continue
		}
		if r.Mode == "blitz_sync" {
			m := blitzManaForTurn(1)
			p.MaxMana = m
			p.Mana = m
		} else if r.Boss == nil && idx != r.ActiveIdx {
			p.MaxMana = 0
			p.Mana = 0
		} else {
			baseMana := 1
			if p.Role == "landlord" {
				baseMana = 2
			}
			p.MaxMana = baseMana
			p.Mana = baseMana
			if r.hasTowerSigilLocked("sigil_water_1") || r.hasTowerSigilLocked("sigil_water_3") {
				p.Mana++
			}
			if r.Boss == nil && idx == r.ActiveIdx {
				r.drawOneLocked(p)
			}
		}
		p.TurnEnded = false
		p.HeroPowerUsed = false
		if r.WeeklyAffixID == "affix_water_flow" {
			r.drawOneLocked(p)
		}
	}
	r.LastFXKey = "turn"
	r.LastEvent = "全体换牌完成，正式开弈！第 1 回合开始。"
}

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
		r.LastFXKey = "reward"
		r.LastEvent = fmt.Sprintf("%s 燃放了新春招财烟花！（纯视觉同乐，0战斗数值）", ps.Nickname)
		return false, nil
	}
	if act.Type == "trigger_celebration" {
		ps.FireworksUsed++
		r.FireworkCount++
		r.LastFXKey = "reward"
		banner := "金元宝红包雨从天而降，全桌道友同乐！（0战斗数值）"
		if act.CelebrationID == "celebrate_spring_tea" {
			banner = "仙茶清香满桌，全队共饮贺岁！（0战斗数值）"
		}
		r.LastCelebrationBanner = fmt.Sprintf("%s：%s", ps.Nickname, banner)
		r.LastEvent = r.LastCelebrationBanner
		return false, nil
	}
	if act.Type == "concede" {
		ps.Alive = false
		ps.HP = 0
		r.LastEvent = fmt.Sprintf("%s 选择了认输退出本局。", ps.Nickname)
		r.evaluateVictoryLocked()
		if r.Phase != "finished" {
			switch r.Phase {
			case "prep":
				ps.PrepLocked = true
				if r.allPrepLocked() {
					r.finalizePrepLocked()
				}
			case "mulligan":
				ps.MulliganDone = true
				if r.allMulliganDoneLocked() {
					r.startBattleFromMulliganLocked()
				}
			case "battle":
				if r.Boss != nil {
					allAliveEnded := true
					for _, p := range r.Players {
						if p.Alive && !p.TurnEnded {
							allAliveEnded = false
							break
						}
					}
					if allAliveEnded {
						r.endTurnLocked(ps)
						r.evaluateVictoryLocked()
					}
				} else if r.ActiveIdx >= 0 && r.ActiveIdx < len(r.Players) && r.Players[r.ActiveIdx].PlayerID == ps.PlayerID {
					r.advanceSeatTurnLocked()
					r.evaluateVictoryLocked()
				}
			}
		}
		return r.Phase == "finished", nil
	}

	// Pre-battle 15-second tactical prep & sync dark ban phase
	if r.Phase == "prep" {
		switch act.Type {
		case "switch_seal":
			if ps.PrepLocked {
				return false, errors.New("prep already locked")
			}
			if !isValidSeal(act.SealID) {
				return false, errors.New("invalid dao seal")
			}
			ps.SealID = act.SealID
			r.LastEvent = fmt.Sprintf("%s 临场调整了免费道印。", ps.Nickname)
			return false, nil
		case "switch_formation":
			if ps.PrepLocked {
				return false, errors.New("prep already locked")
			}
			if !isValidFormation(act.FormationID) {
				return false, errors.New("invalid formation")
			}
			ps.FormationID = act.FormationID
			r.LastEvent = fmt.Sprintf("%s 临场切换了五行阵法。", ps.Nickname)
			return false, nil
		case "nominate_bans":
			if ps.PrepLocked {
				return false, errors.New("prep already locked")
			}
			if len(act.BanCardIDs) > r.BanSlots {
				return false, fmt.Errorf("max %d ban nominations allowed", r.BanSlots)
			}
			ps.NominatedBans = append([]string(nil), act.BanCardIDs...)
			r.LastEvent = fmt.Sprintf("%s 提交了暗禁提名。", ps.Nickname)
			return false, nil
		case "lock_prep":
			ps.PrepLocked = true
			if r.allPrepLocked() {
				r.finalizePrepLocked()
			} else {
				r.LastEvent = fmt.Sprintf("%s 已锁定战前变阵，等待其他道友。", ps.Nickname)
			}
			return false, nil
		default:
			return false, errors.New("finish tactical prep (lock_prep) before mulligan")
		}
	}

	if r.Phase == "mulligan" {
		if act.Type != "mulligan" {
			return false, errors.New("must finish mulligan before battle actions")
		}
		if ps.MulliganDone {
			return false, nil
		}
		replacedIdx := make(map[int]bool, len(act.ReplaceIndices))
		for _, idx := range act.ReplaceIndices {
			if replacedIdx[idx] {
				continue
			}
			replacedIdx[idx] = true
			if idx >= 0 && idx < len(ps.Hand) && ps.Hand[idx].Def.ID != "system-compensation-01" && len(ps.Deck) > 0 {
				old := ps.Hand[idx]
				ps.Hand[idx] = ps.Deck[0]
				ps.Deck = append(ps.Deck[1:], old)
			}
		}
		ps.MulliganDone = true
		if r.allMulliganDoneLocked() {
			r.startBattleFromMulliganLocked()
		} else {
			r.LastEvent = fmt.Sprintf("%s 已完成换牌，等待队友确认。", ps.Nickname)
		}
		return false, nil
	}

	if r.Mode == "duel_pvp" || r.Mode == "arena_table" || r.Mode == "stance_shift" ||
		r.Mode == "draft_ghost" || r.Mode == "async_ghost" || r.Mode == "landlord_1v2" || r.Mode == "duo_2v2" {
		if r.Players[r.ActiveIdx].PlayerID != ps.PlayerID {
			return false, errors.New("not your turn")
		}
	} else if !ps.Alive || ps.TurnEnded {
		return false, errors.New("player already ended turn or defeated")
	}

	switch act.Type {
	case "vow_double":
		if r.Mode != "blitz_sync" {
			return false, errors.New("vow_double is only available in blitz_sync mode")
		}
		if ps.VowDoubled {
			return false, errors.New("player already vowed to double this match")
		}
		if r.VowMultiplier >= 4 {
			return false, errors.New("vow multiplier already at cap (4x)")
		}
		ps.VowDoubled = true
		r.VowMultiplier *= 2
		if r.VowMultiplier > 4 {
			r.VowMultiplier = 4
		}
		r.LastFXKey = "buff"
		r.LastEvent = fmt.Sprintf("%s 发动「立誓倍筹」！本局极速对弈筹码翻倍至 x%d（0氪趣味博弈）！", ps.Nickname, r.VowMultiplier)
		return false, nil
	case "play_card":
		if err := r.playCardLocked(ps, act.HandInstanceID, act.TargetID); err != nil {
			return false, err
		}
		r.LastAITurnSteps = nil
	case "hero_power":
		if err := r.useHeroPowerLocked(ps, act.TargetID); err != nil {
			return false, err
		}
		r.LastAITurnSteps = nil
	case "defend_guard":
		if err := r.defendGuardLocked(ps); err != nil {
			return false, err
		}
		r.LastAITurnSteps = nil
	case "attack":
		if err := r.attackLocked(ps, act.AttackerID, act.TargetID); err != nil {
			return false, err
		}
		r.LastAITurnSteps = nil
	case "adventure_choice":
		if err := r.handleAdventureLocked(ps, act.OptionID); err != nil {
			return false, err
		}
		r.LastAITurnSteps = nil
	case "end_turn":
		r.LastAITurnSteps = nil
		r.endTurnLocked(ps)
	default:
		return false, fmt.Errorf("unknown action type: %s", act.Type)
	}

	r.evaluateVictoryLocked()
	return r.Phase == "finished", nil
}

func (r *BattleRoom) defendGuardLocked(ps *PlayerState) error {
	if ps.GuardActive {
		return errors.New("guard already active this turn")
	}
	if ps.Mana < 1 {
		return errors.New("insufficient mana for defend_guard (need 1)")
	}
	ps.Mana--
	ps.GuardActive = true
	armorGain := 4
	if r.hasTowerSigilLocked("sigil_earth_2") {
		armorGain += 2
	}
	ps.Armor += armorGain
	r.LastFXKey = "shield"
	r.LastEvent = fmt.Sprintf("%s 运起「化劲守势」（+%d护甲，若接下首领点名重劈将触发破绽！）。", ps.Nickname, armorGain)
	return nil
}

func (r *BattleRoom) computeDamageModsLocked(src *PlayerState, raw int, isSpell bool) int {
	dmg := raw
	if dmg <= 0 {
		return 0
	}
	form := r.ActiveFormationID
	if r.Boss == nil {
		form = src.FormationID
	}
	if form == "form_metal" {
		dmg++
	}
	if form == "form_fire" && isSpell {
		dmg++
	}
	if r.WuxingSynergyTurn {
		dmg += 2
	}
	if r.Mode == "stance_shift" {
		if (isSpell && r.CurrentStance == "spell_stance") || (!isSpell && r.CurrentStance == "minion_stance") {
			dmg = (dmg * 120) / 100
			if dmg == raw {
				dmg++
			}
		}
	}
	if r.Boss != nil {
		if r.Boss.Exposed {
			bonusPct := r.Boss.ExposedBonusPct
			if bonusPct <= 0 {
				bonusPct = 25
			}
			dmg = (dmg * (100 + bonusPct)) / 100
		}
		if src.SealID == "seal_pierce" && (r.Boss.Shield > 0 || r.Boss.Exposed) {
			dmg += 2
		}
		// Run-only Tower sigil damage modifiers
		if r.hasTowerSigilLocked("sigil_metal_1") {
			dmg++
		}
		if r.hasTowerSigilLocked("sigil_metal_2") && (r.Boss.Shield > 0 || r.Boss.Exposed) {
			dmg += 2
		}
		if r.hasTowerSigilLocked("sigil_metal_3") {
			dmg += 2
		}
		if r.hasTowerSigilLocked("sigil_wood_2") && !isSpell {
			dmg++
		}
		if isSpell {
			if r.hasTowerSigilLocked("sigil_fire_1") {
				dmg++
			}
			if r.hasTowerSigilLocked("sigil_fire_2") {
				dmg += 2
			}
			if r.hasTowerSigilLocked("sigil_fire_3") {
				dmg += 3
			}
		}
	} else {
		opp := r.findOpponentLocked(src.PlayerID, "")
		if opp != nil && formationCounters(src.FormationID, opp.FormationID) {
			dmg++
		}
	}
	return dmg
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
		r.LastFXKey = "play_minion"
		r.LastEvent = fmt.Sprintf("%s 召唤灵侍「%s」(%d/%d) %s", ps.Nickname, card.Def.Name, card.Attack, card.Health, card.Def.VoiceLine)
		switch card.Def.Effect {
		case "battlecry_draw":
			for i := 0; i < card.Def.EffectValue; i++ {
				r.drawOneLocked(ps)
			}
		case "battlecry_heal":
			r.healPlayerLocked(ps, card.Def.EffectValue)
			r.LastFXKey = "heal"
		case "battlecry_damage":
			r.dealDamageToTargetLocked(ps, targetID, r.computeDamageModsLocked(ps, card.Def.EffectValue, true))
		case "battlecry_summon":
			if len(ps.Board) < MaxBoardMinions && card.Def.SummonToken != "" {
				if tDef, ok := CardByID[card.Def.SummonToken]; ok {
					ps.Board = append(ps.Board, r.newInstLocked(tDef))
					r.LastFXKey = "summon"
				}
			}
		}
	case "spell":
		val := card.Def.EffectValue
		if r.WeeklyAffixID == "affix_fire_forge" && (card.Def.Effect == "damage" || card.Def.Effect == "aoe_damage") {
			val++
		}
		r.resolveSpellEffectLocked(ps, card.Def.Name, card.Def.Effect, val, targetID)
		if card.Def.Effect != "temp_mana" && card.Def.Effect != "copy_last_spell" {
			r.LastSpellEffect = card.Def.Effect
			r.LastSpellValue = val
		}
		// Seal Mirror (玄镜映印): once per match echo non-coin spell bonus!
		if ps.SealID == "seal_mirror" && !ps.MirrorUsed && card.Def.Effect != "temp_mana" {
			ps.MirrorUsed = true
			r.dealDamageToTargetLocked(ps, targetID, 2)
			r.LastEvent += " [玄镜映印触发额外2伤！]"
		}
	case "relic":
		dur := card.Durability
		if r.WeeklyAffixID == "affix_metal_sharp" {
			dur++
		}
		ps.RelicAttack = card.Attack
		ps.RelicDurability = dur
		r.LastFXKey = "buff"
		r.LastEvent = fmt.Sprintf("%s 装备法器「%s」(%d攻/%d耐久) %s", ps.Nickname, card.Def.Name, ps.RelicAttack, ps.RelicDurability, card.Def.VoiceLine)
	}
	return nil
}

func (r *BattleRoom) resolveSpellEffectLocked(ps *PlayerState, name, eff string, val int, targetID string) {
	factionFX := "spell_talisman"
	switch ps.Hero.Faction {
	case "f01":
		factionFX = "spell_sword"
	case "f03":
		factionFX = "spell_alchemy"
	}
	switch eff {
	case "temp_mana":
		ps.Mana += val
		r.LastFXKey = "resource"
		r.LastEvent = fmt.Sprintf("%s 施放「%s」，获得 %d 点临时灵气。", ps.Nickname, name, val)
	case "copy_last_spell":
		// Xuanming A41 玄镜映法 archetype!
		if r.LastSpellEffect != "" {
			r.resolveSpellEffectLocked(ps, name+"(映法)", r.LastSpellEffect, r.LastSpellValue, targetID)
		} else {
			dmg := r.computeDamageModsLocked(ps, val, true)
			r.dealDamageToTargetLocked(ps, targetID, dmg)
			r.LastFXKey = factionFX
			r.LastEvent = fmt.Sprintf("%s 施放「%s」造成 %d 点映法伤害。", ps.Nickname, name, dmg)
		}
	case "rebirth_blessing":
		if r.Boss != nil || ps.Team != "" {
			for _, mate := range r.Players {
				if mate.Alive && (r.Boss != nil || r.isAlliedLocked(ps, mate)) {
					r.healPlayerLocked(mate, val)
					mate.Armor += 3
				}
			}
		} else {
			r.healPlayerLocked(ps, val)
			ps.Armor += 3
		}
		r.LastFXKey = "heal"
		r.LastEvent = fmt.Sprintf("%s 施放「%s」，全队恢复 %d 元气并获 3 点回生护甲。", ps.Nickname, name, val)
	case "shield_break":
		if r.Boss != nil {
			hadShield := r.Boss.Shield > 0
			r.Boss.Shield = 0
			r.Boss.HealSuppressed = true
			if hadShield {
				r.triggerBossShieldBreakAffixLocked()
			}
		}
		dmg := r.computeDamageModsLocked(ps, val, true)
		r.dealDamageToTargetLocked(ps, targetID, dmg)
		r.LastFXKey = "debuff"
		r.LastEvent = fmt.Sprintf("%s 施放「%s」，击碎护盾并压制回春，造成 %d 伤！", ps.Nickname, name, dmg)
	case "damage":
		dmg := r.computeDamageModsLocked(ps, val, true)
		r.dealDamageToTargetLocked(ps, targetID, dmg)
		r.LastFXKey = factionFX
		r.LastEvent = fmt.Sprintf("%s 施放「%s」造成 %d 点法术伤害。", ps.Nickname, name, dmg)
	case "aoe_damage":
		dmg := r.computeDamageModsLocked(ps, val, true)
		r.dealAoEDamageLocked(ps, dmg)
		r.LastFXKey = factionFX
		r.LastEvent = fmt.Sprintf("%s 施放群体法术「%s」，造成 %d 点伤害。", ps.Nickname, name, dmg)
	case "heal_team":
		if r.Boss != nil || ps.Team != "" {
			for _, mate := range r.Players {
				if mate.Alive && (r.Boss != nil || r.isAlliedLocked(ps, mate)) {
					r.healPlayerLocked(mate, val)
				}
			}
		} else {
			r.healPlayerLocked(ps, val)
		}
		r.LastFXKey = "heal"
		r.LastEvent = fmt.Sprintf("%s 施放「%s」，恢复 %d 点元气。", ps.Nickname, name, val)
	case "armor_and_draw":
		ps.Armor += val
		r.drawOneLocked(ps)
		r.LastFXKey = "shield"
		r.LastEvent = fmt.Sprintf("%s 施放「%s」，获得 %d 点护甲并抽1张牌。", ps.Nickname, name, val)
	case "draw":
		for i := 0; i < val; i++ {
			r.drawOneLocked(ps)
		}
		r.LastFXKey = "draw"
		r.LastEvent = fmt.Sprintf("%s 施放「%s」，抽取 %d 张灵符。", ps.Nickname, name, val)
	}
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
	r.LastFXKey = "hero_power"
	landlordBonus := 0
	if ps.Role == "landlord" {
		landlordBonus = 1
	}
	switch ps.Hero.HeroPowerID {
	case "hp_sword_slash":
		dmg := r.computeDamageModsLocked(ps, 2+landlordBonus, true)
		r.dealDamageToTargetLocked(ps, targetID, dmg)
		r.LastEvent = fmt.Sprintf("%s 发动英雄技能「剑气斩」，造成 %d 点伤害。", ps.Nickname, dmg)
	case "hp_talisman_draw":
		dmg := r.computeDamageModsLocked(ps, 1+landlordBonus, true)
		r.dealDamageToTargetLocked(ps, targetID, dmg)
		ps.Armor++
		r.drawOneLocked(ps)
		r.LastEvent = fmt.Sprintf("%s 发动英雄技能「灵符引」，造成 %d 伤、+1护甲并抽1牌。", ps.Nickname, dmg)
	default:
		healVal := 3 + landlordBonus
		if r.Boss != nil || ps.Team != "" {
			for _, mate := range r.Players {
				if mate.Alive && (r.Boss != nil || r.isAlliedLocked(ps, mate)) {
					r.healPlayerLocked(mate, healVal)
				}
			}
		} else {
			r.healPlayerLocked(ps, healVal)
		}
		r.LastEvent = fmt.Sprintf("%s 发动英雄技能「回春丹」，恢复 %d 点元气。", ps.Nickname, healVal)
	}
	return nil
}

func (r *BattleRoom) attackLocked(ps *PlayerState, attackerID, targetID string) error {
	if attackerID == "hero" || attackerID == ps.PlayerID {
		if ps.RelicAttack <= 0 || ps.RelicDurability <= 0 {
			return errors.New("no equipped relic with durability")
		}
		dmg := r.computeDamageModsLocked(ps, ps.RelicAttack, false)
		r.dealDamageToTargetLocked(ps, targetID, dmg)
		ps.RelicDurability--
		if ps.RelicDurability == 0 {
			ps.RelicAttack = 0
		}
		r.LastFXKey = "attack"
		r.LastEvent = fmt.Sprintf("%s 挥动法器发起攻击（%d伤）。", ps.Nickname, dmg)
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
	dmg := r.computeDamageModsLocked(ps, attacker.Attack, false)
	r.dealDamageToTargetLocked(ps, targetID, dmg)
	r.LastFXKey = "attack"
	r.LastEvent = fmt.Sprintf("%s 指挥「%s」发起攻击（%d伤）。", ps.Nickname, attacker.Def.Name, dmg)
	return nil
}

func (r *BattleRoom) dealDamageToTargetLocked(src *PlayerState, targetID string, dmg int) {
	if dmg <= 0 {
		return
	}
	if r.Boss != nil {
		// Escort rescue: explicitly targeting "escort" damages cursed escort!
		if r.Mode == "escort_rescue" && r.Boss.EscortAlive && targetID == "escort" {
			r.Boss.EscortHP -= dmg
			if r.Boss.EscortHP <= 0 {
				r.Boss.EscortHP = 0
				r.Boss.EscortAlive = false
			}
			return
		}
		if hitIdx := pickBoardTargetLocked(r.Boss.Minions, targetID); hitIdx >= 0 {
			bm := r.Boss.Minions[hitIdx]
			bm.Health -= dmg
			src.DamageDealt += dmg
			if bm.Health <= 0 {
				r.Boss.Minions = append(r.Boss.Minions[:hitIdx], r.Boss.Minions[hitIdx+1:]...)
			}
			return
		}
		src.DamageDealt += dmg
		if r.Boss.Shield > 0 {
			if dmg <= r.Boss.Shield {
				r.Boss.Shield -= dmg
				if r.Boss.Shield == 0 {
					r.triggerBossShieldBreakAffixLocked()
				}
				return
			}
			dmg -= r.Boss.Shield
			r.Boss.Shield = 0
			r.triggerBossShieldBreakAffixLocked()
		}
		r.Boss.HP -= dmg
		if r.Boss.HP <= 0 {
			r.Boss.HP = 0
			if src.FinisherID != "" {
				r.TriggeredFinisherID = src.FinisherID
			}
		}
		return
	}

	opp := r.findOpponentLocked(src.PlayerID, targetID)
	if opp == nil {
		return
	}
	if hitIdx := pickBoardTargetLocked(opp.Board, targetID); hitIdx >= 0 {
		om := opp.Board[hitIdx]
		om.Health -= dmg
		src.DamageDealt += dmg
		if om.Health <= 0 {
			opp.Board = append(opp.Board[:hitIdx], opp.Board[hitIdx+1:]...)
		}
		return
	}
	src.DamageDealt += dmg
	r.damagePlayerLocked(opp, dmg)
	if !opp.Alive && src.FinisherID != "" {
		r.TriggeredFinisherID = src.FinisherID
	}
}

// pickBoardTargetLocked enforces Taunt priority before non-Taunt targeting.
func pickBoardTargetLocked(board []*CardInstance, targetID string) int {
	if len(board) == 0 {
		return -1
	}
	firstTaunt := -1
	matchedTarget := -1
	for i, m := range board {
		if m.Def.Taunt && firstTaunt < 0 {
			firstTaunt = i
		}
		if m.InstanceID == targetID {
			matchedTarget = i
		}
	}
	if firstTaunt >= 0 {
		if matchedTarget >= 0 && board[matchedTarget].Def.Taunt {
			return matchedTarget
		}
		return firstTaunt
	}
	return matchedTarget
}

func (r *BattleRoom) triggerBossShieldBreakAffixLocked() {
	if r.Boss == nil || r.WeeklyAffixID != "affix_fire_forge" {
		return
	}
	for _, p := range r.Players {
		if p.Alive {
			r.damagePlayerLocked(p, 1)
		}
	}
}

func (r *BattleRoom) dealAoEDamageLocked(src *PlayerState, dmg int) {
	if r.Boss != nil {
		// Escort Rescue mode: reckless AoE hits the cursed healer!
		if r.Mode == "escort_rescue" && r.Boss.EscortAlive {
			r.Boss.EscortHP -= dmg
			if r.Boss.EscortHP <= 0 {
				r.Boss.EscortHP = 0
				r.Boss.EscortAlive = false
			}
		}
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
		if !r.isAlliedLocked(src, p) && p.Alive {
			kept := make([]*CardInstance, 0, len(p.Board))
			for _, m := range p.Board {
				m.Health -= dmg
				src.DamageDealt += dmg
				if m.Health > 0 {
					kept = append(kept, m)
				}
			}
			p.Board = kept
			r.damagePlayerLocked(p, dmg)
			src.DamageDealt += dmg
		}
	}
}

func (r *BattleRoom) findOpponentLocked(selfID, targetID string) *PlayerState {
	self := r.findPlayerLocked(selfID)
	if targetID != "" && targetID != selfID {
		if p := r.findPlayerLocked(targetID); p != nil && p.Alive && (self == nil || !r.isAlliedLocked(self, p)) {
			return p
		}
	}
	selfIdx := 0
	for i, p := range r.Players {
		if p.PlayerID == selfID {
			selfIdx = i
			break
		}
	}
	for step := 1; step < len(r.Players); step++ {
		cand := r.Players[(selfIdx+step)%len(r.Players)]
		if cand.Alive && (self == nil || !r.isAlliedLocked(self, cand)) {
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
	if r.Mode == "puzzle_lab" && r.Boss != nil {
		if r.Boss.HP > 0 && r.MaxTurns > 0 && r.TurnNumber >= r.MaxTurns {
			r.Phase = "finished"
			r.WinnerTeam = "boss"
			r.LastFXKey = "defeat"
			r.LastEvent = fmt.Sprintf("残局「%s」限定 %d 回合已尽，破阵未成！（无限免费即刻重试）", r.PuzzleTitle, r.MaxTurns)
			return
		}
	}
	if r.Mode == "blitz_sync" {
		r.endBlitzTurnLocked(ps)
		return
	}
	if r.Boss != nil {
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
		// Resolve telegraphed Boss action (heavy_cleave / feint_cleave parry triggers Exposed!)
		parryNote := ""
		r.Boss.Exposed = false
		r.Boss.ExposedBonusPct = 0
		r.Boss.LastTelegraphKind = r.Boss.TelegraphKind
		if r.Boss.HP > 0 {
			if (r.Boss.TelegraphKind == "heavy_cleave" || r.Boss.TelegraphKind == "feint_cleave") && r.Boss.TelegraphTargetID != "" {
				r.Boss.ConsecutiveCleaves++
				r.Boss.LastHealSuppressed = false
				isFeint := r.Boss.TelegraphKind == "feint_cleave"
				tgt := r.findPlayerLocked(r.Boss.TelegraphTargetID)
				if tgt != nil && tgt.Alive {
					cleaveDmg := r.Boss.BaseAtk * 2
					if tgt.GuardActive {
						cleaveDmg = cleaveDmg / 2
						r.Boss.Exposed = true
						r.Boss.ExposedBonusPct = 25
						if isFeint {
							r.Boss.ExposedBonusPct = 35
							parryNote = fmt.Sprintf("「%s」识破虚晃突进并化劲反制，首领进入大破绽(+35%%暴击易伤)！", tgt.Nickname)
						} else {
							parryNote = fmt.Sprintf("「%s」化劲成功化解重劈，首领露出破绽(+25%%易伤)！", tgt.Nickname)
						}
						r.Boss.LastParriedByID = tgt.PlayerID
					} else {
						r.Boss.LastParriedByID = ""
					}
					r.damagePlayerLocked(tgt, cleaveDmg)
				}
			} else {
				r.Boss.ConsecutiveCleaves = 0
				r.Boss.LastHealSuppressed = r.Boss.HealSuppressed
				if !r.Boss.HealSuppressed {
					r.Boss.HP += 4
					if r.Boss.HP > r.Boss.MaxHP {
						r.Boss.HP = r.Boss.MaxHP
					}
				}
				for _, p := range r.Players {
					if p.Alive {
						r.damagePlayerLocked(p, r.Boss.BaseAtk)
					}
				}
			}
			// Escort Rescue cursed healer heals boss +3/turn while alive
			if r.Mode == "escort_rescue" && r.Boss.EscortAlive && !r.Boss.HealSuppressed {
				r.Boss.HP += 3
				if r.Boss.HP > r.Boss.MaxHP {
					r.Boss.HP = r.Boss.MaxHP
				}
			}
			r.Boss.HealSuppressed = false
			if r.TurnNumber%2 == 0 && len(r.Boss.Minions) < 3 {
				if tDef, ok := CardByID["token-09"]; ok {
					r.Boss.Minions = append(r.Boss.Minions, r.newInstLocked(tDef))
				}
			}
			if r.WeeklyAffixID == "affix_metal_sharp" && r.TurnNumber%3 == 0 {
				r.Boss.Shield += 2
			}
			r.applyBossAdaptiveExtrasLocked()
		}
		r.TurnNumber++
		r.WuxingSynergyTurn = (r.TurnNumber%3 == 0)
		for _, p := range r.Players {
			p.GuardActive = false
			if !p.Alive {
				continue
			}
			if p.MaxMana < MaxBaseMana {
				p.MaxMana++
			}
			p.Mana = p.MaxMana
			if r.TurnNumber == 3 && p.SealID == "seal_flow" {
				p.Mana++
			}
			p.TurnEnded = false
			p.HeroPowerUsed = false
			for _, m := range p.Board {
				m.CanAttack = true
				if (r.WeeklyAffixID == "affix_wood_bloom" || r.ActiveFormationID == "form_wood" || r.hasTowerSigilLocked("sigil_wood_3")) && m.Health < m.MaxHealth {
					m.Health++
				}
			}
			if r.hasTowerSigilLocked("sigil_wood_1") {
				r.healPlayerLocked(p, 2)
			}
			if r.hasTowerSigilLocked("sigil_wood_3") {
				r.healPlayerLocked(p, 3)
			}
			if r.WuxingSynergyTurn {
				r.healPlayerLocked(p, 2)
			}
			r.drawOneLocked(p)
		}
		r.setBossTelegraphLocked()
		r.stateEpoch++
		bossFX := "attack"
		bossActSummary := fmt.Sprintf("「%s」施展重劈压阵！", r.Boss.Def.Name)
		if parryNote != "" {
			bossFX = "shield"
			bossActSummary = parryNote
		} else if r.Boss.LastTelegraphKind == "boss_heal" {
			bossFX = "heal"
			bossActSummary = fmt.Sprintf("「%s」运元回春并释放群攻！", r.Boss.Def.Name)
		}
		r.LastAITurnSteps = []protocol.AITurnStepView{
			{ActorName: r.Boss.Def.Name, Action: "boss_act", Summary: bossActSummary, FXKey: bossFX, DelayMs: 480},
			{ActorName: r.Boss.Def.Name, Action: "telegraph", Summary: r.Boss.Intent, FXKey: "turn", DelayMs: 450},
		}
		if r.TurnNumber == 2 || r.TurnNumber == 4 {
			r.triggerAdventureLocked()
		}
		r.LastFXKey = "turn"
		r.LastEvent = fmt.Sprintf("进入第 %d 回合！%s %s", r.TurnNumber, parryNote, r.Boss.Intent)
		return
	}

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
				r.WuxingSynergyTurn = (r.TurnNumber%3 == 0)
				if r.Mode == "stance_shift" {
					// Flip every 2 turns: T1-2 minion_stance, T3-4 spell_stance, T5-6 minion_stance...
					if ((r.TurnNumber-1)/2)%2 == 0 {
						r.CurrentStance = "minion_stance"
					} else {
						r.CurrentStance = "spell_stance"
					}
				}
			}
			cur := r.Players[nextIdx]
			cur.GuardActive = false
			if cur.MaxMana < MaxBaseMana {
				cur.MaxMana++
			}
			cur.Mana = cur.MaxMana
			if cur.Role == "landlord" && cur.Mana < MaxBaseMana {
				cur.Mana++
			}
			if r.TurnNumber == 3 && cur.SealID == "seal_flow" {
				cur.Mana++
			}
			cur.TurnEnded = false
			cur.HeroPowerUsed = false
			for _, m := range cur.Board {
				m.CanAttack = true
				if (r.WeeklyAffixID == "affix_wood_bloom" || r.ActiveFormationID == "form_wood") && m.Health < m.MaxHealth {
					m.Health++
				}
			}
			r.drawOneLocked(cur)
			stanceNote := ""
			if r.CurrentStance != "" {
				stanceNote = " | 当前易势:" + r.CurrentStance
			}
			r.LastEvent = fmt.Sprintf("轮到 %s 行动（第 %d 回合，灵气 %d%s）。", cur.Nickname, r.TurnNumber, cur.Mana, stanceNote)
			if cur.IsAI {
				r.runAITurnLocked(cur)
			} else {
				r.stateEpoch++
			}
			return
		}
	}
}

func (r *BattleRoom) evaluateVictoryLocked() {
	if r.Phase == "finished" {
		return
	}
	finish := func() {
		r.Phase = "finished"
		r.pendingAdvice = nil
		r.stateEpoch++
	}
	if r.Boss != nil {
		// Escort Rescue failure check: if cursed healer died from reckless AoE/targeting -> immediate defeat!
		if r.Mode == "escort_rescue" && !r.Boss.EscortAlive {
			finish()
			r.WinnerTeam = "boss"
			r.LastFXKey = "defeat"
			r.LastEvent = "被诅咒的回春护卫已阵亡，护卫救援失败！（请避免无差别群攻误伤护卫）"
			return
		}
		if r.Boss.HP <= 0 {
			finish()
			r.WinnerTeam = "players"
			r.LastFXKey = "victory"
			finNote := ""
			if r.TriggeredFinisherID != "" {
				finNote = " [触发终结演出:" + r.TriggeredFinisherID + "]"
			}
			r.LastEvent = fmt.Sprintf("秘境首领「%s」已伏诛！全队胜利！%s", r.Boss.Def.Name, finNote)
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
			finish()
			r.WinnerTeam = "boss"
			r.LastFXKey = "defeat"
			r.LastEvent = "全队元气耗尽，挑战暂败。"
		}
		return
	}
	if r.hasTeamModeLocked() {
		aliveTeams := map[string]bool{}
		lastTeam := ""
		for _, p := range r.Players {
			if p.Alive && p.Team != "" {
				aliveTeams[p.Team] = true
				lastTeam = p.Team
			}
		}
		if len(aliveTeams) <= 1 {
			finish()
			if len(aliveTeams) == 1 {
				r.WinnerTeam = "team_" + lastTeam
				r.LastFXKey = "victory"
				r.LastEvent = fmt.Sprintf("团战对弈结束！%s 队夺得本局胜果！", lastTeam)
			} else {
				r.WinnerTeam = "draw"
				r.LastFXKey = "defeat"
				r.LastEvent = "双方阵营元气同尽，握手言和。"
			}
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
		finish()
		if len(alive) == 1 {
			r.WinnerTeam = alive[0].PlayerID
			r.LastFXKey = "victory"
			r.LastEvent = fmt.Sprintf("对弈结束！%s 夺得本局胜果！", alive[0].Nickname)
		} else {
			r.WinnerTeam = "draw"
			r.LastFXKey = "defeat"
			r.LastEvent = "双方元气同尽，握手言和。"
		}
	}
}
