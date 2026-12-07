package protocol

// Unity JsonUtility-safe flat JSON structs (zero dynamic map keys in client payloads).

type CreateRoomPlayer struct {
	PlayerID    string   `json:"player_id"`
	Nickname    string   `json:"nickname"`
	HeroID      string   `json:"hero_id"`
	Faction     string   `json:"faction"`
	DeckCardIDs []string `json:"deck_card_ids"`
	BattleToken string   `json:"battle_token"`
}

type CreateRoomRequest struct {
	RoomID            string             `json:"room_id"`
	RoomCode          string             `json:"room_code"`
	Mode              string             `json:"mode"` // coop_raid, duel_pvp, arena_table, tutorial
	BoardID           string             `json:"board_id"`
	BossID            string             `json:"boss_id"`
	WeeklyAffixID     string             `json:"weekly_affix_id"`
	WeeklyAffixName   string             `json:"weekly_affix_name"`
	SharedBoardTheme  string             `json:"shared_board_theme"`
	SharedFXSkin      string             `json:"shared_fx_skin"`
	FillAIOpponent    bool               `json:"fill_ai_opponent"`
	SettleCallbackURL string             `json:"settle_callback_url"`
	CombatBonus       int                `json:"combat_bonus"`
	Players           []CreateRoomPlayer `json:"players"`
}

type ClientAction struct {
	Type           string `json:"type"` // mulligan, play_card, attack, hero_power, end_turn, adventure_choice, send_firework, concede, ping
	ReplaceIndices []int  `json:"replace_indices"`
	HandInstanceID string `json:"hand_instance_id"`
	AttackerID     string `json:"attacker_id"`
	TargetID       string `json:"target_id"` // "boss", player_id, or minion instance_id
	OptionID       string `json:"option_id"` // adventure choice or "reroll" / "skip"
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
	CanAttack  bool   `json:"can_attack"`
	Effect     string `json:"effect"`
	ArtPath    string `json:"art_path"`
}

type PlayerBattleView struct {
	PlayerID        string             `json:"player_id"`
	Nickname        string             `json:"nickname"`
	HeroID          string             `json:"hero_id"`
	HeroName        string             `json:"hero_name"`
	HeroPowerName   string             `json:"hero_power_name"`
	HeroPowerUsed   bool               `json:"hero_power_used"`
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
	BossID   string             `json:"boss_id"`
	Name     string             `json:"name"`
	Title    string             `json:"title"`
	HP       int                `json:"hp"`
	MaxHP    int                `json:"max_hp"`
	Shield   int                `json:"shield"`
	BaseAtk  int                `json:"base_atk"`
	Intent   string             `json:"intent"`
	Minions  []CardInstanceView `json:"minions"`
}

type AdventureOption struct {
	OptionID string `json:"option_id"`
	Title    string `json:"title"`
	Desc     string `json:"desc"`
}

type BattleSnapshot struct {
	Type              string             `json:"type"` // state_snapshot, event, error
	RoomID            string             `json:"room_id"`
	RoomCode          string             `json:"room_code"`
	Mode              string             `json:"mode"`
	Phase             string             `json:"phase"` // mulligan, battle, finished
	BoardID           string             `json:"board_id"`
	SharedBoardTheme  string             `json:"shared_board_theme"`
	SharedFXSkin      string             `json:"shared_fx_skin"`
	WeeklyAffixName   string             `json:"weekly_affix_name"`
	TurnNumber        int                `json:"turn_number"`
	ActivePlayerID    string             `json:"active_player_id"`
	PlayerCount       int                `json:"player_count"`
	WinnerTeam        string             `json:"winner_team"` // "", "players", "boss", or winning player_id
	LastEvent         string             `json:"last_event"`
	FireworkCount     int                `json:"firework_count"`
	AdventureActive   bool               `json:"adventure_active"`
	AdventureRerolls  int                `json:"adventure_rerolls"`
	AdventureOptions  []AdventureOption  `json:"adventure_options"`
	Boss              *BossView          `json:"boss,omitempty"`
	Players           []PlayerBattleView `json:"players"`
	CombatBonus       int                `json:"combat_bonus"`
}

type SettlementPlayer struct {
	PlayerID      string `json:"player_id"`
	Won           bool   `json:"won"`
	DamageDealt   int    `json:"damage_dealt"`
	CardsPlayed   int    `json:"cards_played"`
	FireworksUsed int    `json:"fireworks_used"`
}

type SettlementPayload struct {
	RoomID      string             `json:"room_id"`
	Mode        string             `json:"mode"`
	PlayerCount int                `json:"player_count"`
	Players     []SettlementPlayer `json:"players"`
}
