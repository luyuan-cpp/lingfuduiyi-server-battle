package protocol

// Unity JsonUtility-safe flat JSON structs (zero dynamic map keys in client payloads).

type CreateRoomPlayer struct {
	PlayerID    string   `json:"player_id"`
	Nickname    string   `json:"nickname"`
	HeroID      string   `json:"hero_id"`
	Faction     string   `json:"faction"`
	Team        string   `json:"team,omitempty"` // "", "A", "B" (for landlord_1v2 / duo_2v2)
	Role        string   `json:"role,omitempty"` // "", "landlord", "challenger"
	SealID      string   `json:"seal_id"`
	FormationID string   `json:"formation_id"`
	CardFrameID string   `json:"card_frame_id"`
	FinisherID  string   `json:"finisher_id"`
	TablePetID  string   `json:"table_pet_id"`
	DeckCardIDs []string `json:"deck_card_ids"`
	BattleToken string   `json:"battle_token"`
}

// GhostOpponentSpec carries a real-player build snapshot for async ghost mirror runs.
type GhostOpponentSpec struct {
	Nickname         string   `json:"nickname"`
	SourcePlayerName string   `json:"source_player_name"`
	HeroID           string   `json:"hero_id"`
	Faction          string   `json:"faction"`
	SealID           string   `json:"seal_id"`
	FormationID      string   `json:"formation_id"`
	DeckCardIDs      []string `json:"deck_card_ids"`
	WinTier          int      `json:"win_tier"`
}

// PuzzleSpec carries a deterministic puzzle board setup for puzzle_lab mode.
type PuzzleSpec struct {
	PuzzleID           string   `json:"puzzle_id"`
	ShareCode          string   `json:"share_code"`
	Title              string   `json:"title"`
	Hint               string   `json:"hint"`
	HeroID             string   `json:"hero_id"`
	PlayerHP           int      `json:"player_hp"`
	PlayerArmor        int      `json:"player_armor"`
	PlayerMana         int      `json:"player_mana"`
	HandCardIDs        []string `json:"hand_card_ids"`
	PlayerBoardCardIDs []string `json:"player_board_card_ids"`
	EnemyName          string   `json:"enemy_name"`
	EnemyHP            int      `json:"enemy_hp"`
	EnemyShield        int      `json:"enemy_shield"`
	EnemyBoardCardIDs  []string `json:"enemy_board_card_ids"`
	TurnLimit          int      `json:"turn_limit"`
}

// CustomPVETemplate carries player-authored PVE encounter parameters validated server-side.
type CustomPVETemplate struct {
	TemplateID            string `json:"template_id"`
	ShareCode             string `json:"share_code"`
	Name                  string `json:"name"`
	BossID                string `json:"boss_id"`
	BossHPPct             int    `json:"boss_hp_pct"`             // bounded 60..200
	BossAtkPct            int    `json:"boss_atk_pct"`            // bounded 70..160
	BossPersonality       string `json:"boss_personality"`        // balanced, aggressive, defensive, control, feint
	FeintRatePct          int    `json:"feint_rate_pct"`          // bounded 0..50
	EnableFreeLLMAdvisor  bool   `json:"enable_free_llm_advisor"`
	EnableSpringEasterEgg bool   `json:"enable_spring_easter_egg"`
	CreatorNickname       string `json:"creator_nickname"`
}

type CreateRoomRequest struct {
	RoomID            string             `json:"room_id"`
	RoomCode          string             `json:"room_code"`
	Mode              string             `json:"mode"` // coop_raid, duel_pvp, arena_table, tutorial, stance_shift, escort_rescue, wuxing_tower, draft_ghost, async_ghost, landlord_1v2, duo_2v2, blitz_sync, puzzle_lab
	BoardID           string             `json:"board_id"`
	BossID            string             `json:"boss_id"`
	HostFormationID   string             `json:"host_formation_id"`
	EnablePrep        bool               `json:"enable_prep"`
	BanSlots          int                `json:"ban_slots"` // 0..3
	TowerFloor        int                `json:"tower_floor"`
	TowerRunID        int                `json:"tower_run_id"`
	TowerWeekBucket   int                `json:"tower_week_bucket"`
	TowerSigilIDs     []string           `json:"tower_sigil_ids"`
	RefinedCardIDs    []string           `json:"refined_card_ids,omitempty"`
	DraftRunID        int                `json:"draft_run_id,omitempty"`
	GhostOpponent     *GhostOpponentSpec `json:"ghost_opponent,omitempty"`
	Puzzle            *PuzzleSpec        `json:"puzzle,omitempty"`
	WeeklyAffixID     string             `json:"weekly_affix_id"`
	WeeklyAffixName   string             `json:"weekly_affix_name"`
	SharedBoardTheme  string             `json:"shared_board_theme"`
	SharedFXSkin      string             `json:"shared_fx_skin"`
	FillAIOpponent    bool               `json:"fill_ai_opponent"`
	SettleCallbackURL string             `json:"settle_callback_url"`
	CombatBonus       int                `json:"combat_bonus"`
	CustomPVE         *CustomPVETemplate `json:"custom_pve,omitempty"`
	Players           []CreateRoomPlayer `json:"players"`
}

type ClientAction struct {
	Type           string   `json:"type"` // switch_seal, switch_formation, nominate_bans, lock_prep, mulligan, play_card, attack, hero_power, defend_guard, vow_double, end_turn, adventure_choice, send_firework, trigger_celebration, concede, ping
	ReplaceIndices []int    `json:"replace_indices"`
	HandInstanceID string   `json:"hand_instance_id"`
	AttackerID     string   `json:"attacker_id"`
	TargetID       string   `json:"target_id"` // "boss", player_id, or minion instance_id
	OptionID       string   `json:"option_id"` // adventure choice or "reroll" / "skip"
	SealID         string   `json:"seal_id"`
	FormationID    string   `json:"formation_id"`
	BanCardIDs     []string `json:"ban_card_ids"`
	CelebrationID  string   `json:"celebration_id"`
}

type CardInstanceView struct {
	InstanceID string `json:"instance_id"`
	CardID     string `json:"card_id"`
	Name       string `json:"name"`
	Type       string `json:"type"`
	Cost       int    `json:"cost"`
	Attack     int    `json:"attack"`
	Health     int    `json:"health"`
	MaxHealth  int    `json:"max_health"`
	Durability int    `json:"durability"`
	Taunt      bool   `json:"taunt"`
	Rush       bool   `json:"rush"`
	Refined    bool   `json:"refined"`
	CanAttack  bool   `json:"can_attack"`
	Effect     string `json:"effect"`
	ArtPath    string `json:"art_path"`
	Lore       string `json:"lore"`
	VoiceLine  string `json:"voice_line"`
}

type PlayerBattleView struct {
	PlayerID        string             `json:"player_id"`
	Nickname        string             `json:"nickname"`
	HeroID          string             `json:"hero_id"`
	HeroName        string             `json:"hero_name"`
	HeroPowerName   string             `json:"hero_power_name"`
	HeroPowerUsed   bool               `json:"hero_power_used"`
	Team            string             `json:"team"`
	Role            string             `json:"role"`
	VowDoubled      bool               `json:"vow_doubled"`
	SealID          string             `json:"seal_id"`
	FormationID     string             `json:"formation_id"`
	CardFrameID     string             `json:"card_frame_id"`
	FinisherID      string             `json:"finisher_id"`
	TablePetID      string             `json:"table_pet_id"`
	PrepLocked      bool               `json:"prep_locked"`
	GuardActive     bool               `json:"guard_active"`
	IsAI            bool               `json:"is_ai"`
	Connected       bool               `json:"connected"`
	HP              int                `json:"hp"`
	MaxHP           int                `json:"max_hp"`
	Armor           int                `json:"armor"`
	Mana            int                `json:"mana"`
	MaxMana         int                `json:"max_mana"`
	RelicAttack     int                `json:"relic_attack"`
	RelicDurability int                `json:"relic_durability"`
	DeckCount       int                `json:"deck_count"`
	HandCount       int                `json:"hand_count"`
	MulliganDone    bool               `json:"mulligan_done"`
	TurnEnded       bool               `json:"turn_ended"`
	Alive           bool               `json:"alive"`
	DamageDealt     int                `json:"damage_dealt"`
	CardsPlayed     int                `json:"cards_played"`
	FireworksUsed   int                `json:"fireworks_used"`
	Hand            []CardInstanceView `json:"hand"`  // Only populated for owning player
	Board           []CardInstanceView `json:"board"` // Max 7 minions per side
}

type BossView struct {
	BossID            string             `json:"boss_id"`
	Name              string             `json:"name"`
	Title             string             `json:"title"`
	HP                int                `json:"hp"`
	MaxHP             int                `json:"max_hp"`
	Shield            int                `json:"shield"`
	BaseAtk           int                `json:"base_atk"`
	Intent            string             `json:"intent"`
	TelegraphKind     string             `json:"telegraph_kind"`      // "", "heavy_cleave", "feint_cleave", "boss_heal"
	TelegraphTargetID string             `json:"telegraph_target_id"` // PlayerID telegraphed 1 full turn ahead
	Exposed           bool               `json:"exposed"`             // True after successful guard parry (+25% or +35% on feint)
	ExposedBonusPct   int                `json:"exposed_bonus_pct"`   // 0, 25, or 35
	EscortAlive       bool               `json:"escort_alive"`        // True in escort_rescue mode while cursed healer lives
	EscortHP          int                `json:"escort_hp"`
	EscortMaxHP       int                `json:"escort_max_hp"`
	Minions           []CardInstanceView `json:"minions"`
}

type AdventureOption struct {
	OptionID string `json:"option_id"`
	Title    string `json:"title"`
	Desc     string `json:"desc"`
}

// AITurnStepView carries an ordered, human-paced replay step for the client
// (so the server stays non-blocking while Unity animates AI thinking & plays).
type AITurnStepView struct {
	ActorName string `json:"actor_name"`
	Action    string `json:"action"` // think, play_card, hero_power, defend_guard, attack, boss_act, telegraph, banter
	Summary   string `json:"summary"`
	FXKey     string `json:"fx_key"`
	DelayMs   int    `json:"delay_ms"`
}

type BattleSnapshot struct {
	Type                  string             `json:"type"` // state_snapshot, event, error
	RoomID                string             `json:"room_id"`
	RoomCode              string             `json:"room_code"`
	Mode                  string             `json:"mode"`
	Phase                 string             `json:"phase"` // prep, mulligan, battle, finished
	BoardID               string             `json:"board_id"`
	ActiveFormationID     string             `json:"active_formation_id"`
	CurrentStance         string             `json:"current_stance"` // "", "minion_stance", "spell_stance"
	WuxingSynergyTurn     bool               `json:"wuxing_synergy_turn"`
	BanSlots              int                `json:"ban_slots"`
	BannedCardIDs         []string           `json:"banned_card_ids"`
	SharedBoardTheme      string             `json:"shared_board_theme"`
	SharedFXSkin          string             `json:"shared_fx_skin"`
	TriggeredFinisherID   string             `json:"triggered_finisher_id"`
	LastCelebrationBanner string             `json:"last_celebration_banner"`
	LastFXKey             string             `json:"last_fx_key"`
	TowerFloor            int                `json:"tower_floor"`
	TowerSigilIDs         []string           `json:"tower_sigil_ids"`
	WeeklyAffixName       string             `json:"weekly_affix_name"`
	CustomPVECode         string             `json:"custom_pve_code"`
	CustomPVEName         string             `json:"custom_pve_name"`
	VowMultiplier         int                `json:"vow_multiplier"`
	MaxTurns              int                `json:"max_turns"`
	GhostOpponentName     string             `json:"ghost_opponent_name"`
	GhostWinTier          int                `json:"ghost_win_tier"`
	PuzzleID              string             `json:"puzzle_id"`
	PuzzleTitle           string             `json:"puzzle_title"`
	PuzzleHint            string             `json:"puzzle_hint"`
	TurnNumber            int                `json:"turn_number"`
	ActivePlayerID        string             `json:"active_player_id"`
	PlayerCount           int                `json:"player_count"`
	WinnerTeam            string             `json:"winner_team"` // "", "players", "boss", or winning player_id
	LastEvent             string             `json:"last_event"`
	FireworkCount         int                `json:"firework_count"`
	AdventureActive       bool               `json:"adventure_active"`
	AdventureRerolls      int                `json:"adventure_rerolls"`
	AdventureOptions      []AdventureOption  `json:"adventure_options"`
	AITurnSteps           []AITurnStepView   `json:"ai_turn_steps"`
	Boss                  *BossView          `json:"boss,omitempty"`
	Players               []PlayerBattleView `json:"players"`
	CombatBonus           int                `json:"combat_bonus"`
}

type SettlementPlayer struct {
	PlayerID      string `json:"player_id"`
	Won           bool   `json:"won"`
	DamageDealt   int    `json:"damage_dealt"`
	CardsPlayed   int    `json:"cards_played"`
	FireworksUsed int    `json:"fireworks_used"`
}

type SettlementPayload struct {
	RoomID          string             `json:"room_id"`
	Mode            string             `json:"mode"`
	PlayerCount     int                `json:"player_count"`
	Turns           int                `json:"turns"`
	TowerFloor      int                `json:"tower_floor"`
	TowerRunID      int                `json:"tower_run_id"`
	TowerWeekBucket int                `json:"tower_week_bucket"`
	DraftRunID      int                `json:"draft_run_id,omitempty"`
	VowMultiplier   int                `json:"vow_multiplier,omitempty"`
	PuzzleID        string             `json:"puzzle_id,omitempty"`
	Players         []SettlementPlayer `json:"players"`
}
