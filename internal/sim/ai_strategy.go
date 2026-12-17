package sim

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"strings"
	"time"

	"github.com/luyuan-cpp/lingfuduiyi-server-battle/internal/protocol"
)

// TacticalAdvice is an optional macro directive produced asynchronously by an
// external Slow-Brain (e.g. free local/cloud LLM) during the human turn.
// Fast Brain validates its epoch/turn, TTL (<=18s), and live battlefield state
// before consuming so stale responses after battlefield transitions are discarded.
type TacticalAdvice struct {
	Epoch         uint64
	TurnNumber    int
	IssuedAt      time.Time
	TTL           time.Duration
	Bias          string // "aggressive", "tempo", "defensive", "control"
	IntentTag     string // "", "all_in_burst", "hunt_rescuer"
	FocusPlayerID string // optional alive target hint
	Banter        string // optional concise Daoist in-character line
	Source        string // e.g. "llm:groq/llama-3.3-70b-versatile"
}

type aiWeights struct {
	faceBias    float64
	tradeBias   float64
	defendBias  float64
	valueBias   float64
	noiseMargin float64
}

func weightsForBias(bias string) aiWeights {
	switch bias {
	case "aggressive":
		return aiWeights{faceBias: 1.45, tradeBias: 0.90, defendBias: 0.70, valueBias: 0.95, noiseMargin: 1.1}
	case "defensive":
		return aiWeights{faceBias: 0.85, tradeBias: 1.35, defendBias: 1.50, valueBias: 1.15, noiseMargin: 1.0}
	case "control":
		return aiWeights{faceBias: 0.95, tradeBias: 1.40, defendBias: 1.25, valueBias: 1.30, noiseMargin: 1.2}
	default: // "tempo"
		return aiWeights{faceBias: 1.15, tradeBias: 1.15, defendBias: 1.05, valueBias: 1.10, noiseMargin: 1.25}
	}
}

type sparringProfile struct {
	Nickname    string
	HeroID      string
	Faction     string
	SealID      string
	FormationID string
	Persona     string
	DeckIDs     []string
}

var sparringProfiles = []sparringProfile{
	{
		Nickname:    "云台切磋道友·青风(AI)",
		HeroID:      "hero-01",
		Faction:     "f01",
		SealID:      "seal_pierce",
		FormationID: "form_metal",
		Persona:     "aggressive",
		DeckIDs: []string{
			"collectible-f01-minion-01", "collectible-f01-minion-01",
			"collectible-f01-minion-02", "collectible-f01-minion-02",
			"collectible-f01-minion-03", "collectible-f01-minion-03",
			"collectible-f01-minion-04", "collectible-f01-minion-04",
			"collectible-f01-minion-05", "collectible-f01-minion-05",
			"collectible-f01-minion-06", "collectible-f01-minion-06",
			"collectible-f01-minion-07", "collectible-f01-minion-08",
			"collectible-f01-minion-09", "collectible-f01-minion-10",
			"collectible-f01-spell-01", "collectible-f01-spell-01",
			"collectible-f01-spell-02", "collectible-f01-spell-02",
			"collectible-f01-spell-03", "collectible-f01-spell-03",
			"collectible-f01-spell-04", "collectible-f01-spell-06",
			"collectible-f01-relic-01", "collectible-f01-relic-02",
			"collectible-neutral-minion-01", "collectible-neutral-minion-03",
			"collectible-neutral-minion-05", "collectible-neutral-minion-07",
		},
	},
	{
		Nickname:    "云台切磋道友·星铃(AI)",
		HeroID:      "hero-02",
		Faction:     "f02",
		SealID:      "seal_mirror",
		FormationID: "form_water",
		Persona:     "control",
		DeckIDs: []string{
			"collectible-f02-minion-01", "collectible-f02-minion-01",
			"collectible-f02-minion-02", "collectible-f02-minion-02",
			"collectible-f02-minion-03", "collectible-f02-minion-03",
			"collectible-f02-minion-04", "collectible-f02-minion-04",
			"collectible-f02-minion-05", "collectible-f02-minion-05",
			"collectible-f02-minion-07", "collectible-f02-minion-08",
			"collectible-f02-minion-09", "collectible-f02-minion-10",
			"collectible-f02-spell-01", "collectible-f02-spell-01",
			"collectible-f02-spell-02", "collectible-f02-spell-02",
			"collectible-f02-spell-03", "collectible-f02-spell-03",
			"collectible-f02-spell-04", "collectible-f02-spell-05",
			"collectible-f02-spell-06", "collectible-f02-spell-07",
			"collectible-f02-relic-01", "collectible-f02-relic-02",
			"collectible-neutral-minion-03", "collectible-neutral-minion-05",
			"collectible-neutral-minion-07", "collectible-neutral-minion-08",
		},
	},
	{
		Nickname:    "云台切磋道友·丹青(AI)",
		HeroID:      "hero-03",
		Faction:     "f03",
		SealID:      "seal_ward",
		FormationID: "form_earth",
		Persona:     "tempo",
		DeckIDs: []string{
			"collectible-f03-minion-01", "collectible-f03-minion-01",
			"collectible-f03-minion-03", "collectible-f03-minion-03",
			"collectible-f03-minion-04", "collectible-f03-minion-04",
			"collectible-f03-minion-05", "collectible-f03-minion-05",
			"collectible-f03-minion-06", "collectible-f03-minion-06",
			"collectible-f03-minion-07", "collectible-f03-minion-08",
			"collectible-f03-minion-09", "collectible-f03-minion-10",
			"collectible-f03-spell-01", "collectible-f03-spell-01",
			"collectible-f03-spell-03", "collectible-f03-spell-03",
			"collectible-f03-spell-04", "collectible-f03-spell-04",
			"collectible-f03-spell-05", "collectible-f03-spell-07",
			"collectible-f03-spell-08", "collectible-f03-relic-01",
			"collectible-f03-relic-02", "collectible-neutral-minion-01",
			"collectible-neutral-minion-03", "collectible-neutral-minion-05",
			"collectible-neutral-minion-06", "collectible-neutral-minion-08",
		},
	},
}

func pickSparringProfile(rng *rand.Rand) sparringProfile {
	return sparringProfiles[rng.Intn(len(sparringProfiles))]
}

type aiCandidate struct {
	kind     string // "play_card", "hero_power", "defend_guard"
	cardID   string // HandInstanceID
	targetID string
	score    float64
}

func (r *BattleRoom) consumeFreshAdviceLocked() *TacticalAdvice {
	if r.pendingAdvice == nil {
		return nil
	}
	adv := *r.pendingAdvice
	r.pendingAdvice = nil
	if adv.Epoch != r.stateEpoch {
		return nil
	}
	clean, ok := r.validateAndInterceptAdviceLocked(adv, r.now())
	if !ok {
		return nil
	}
	return &clean
}

// runAITurnLocked executes the local Fast-Brain Utility AI for sparring/duel AI seats.
// No heavy behavior tree is needed: lethal check + card/target utility scoring +
// Top-2 human-like perturbation + optional Slow-Brain macro bias/banter.
func (r *BattleRoom) runAITurnLocked(ai *PlayerState) {
	advice := r.consumeFreshAdviceLocked()
	bias := r.aiPersona
	if bias == "" {
		bias = "tempo"
	}
	focusID := ""
	banter := ""
	if advice != nil {
		if isValidAIBias(advice.Bias) {
			bias = advice.Bias
		}
		focusID = advice.FocusPlayerID
		banter = advice.Banter
	}
	w := weightsForBias(bias)

	opp := r.findOpponentLocked(ai.PlayerID, focusID)
	if opp == nil {
		r.evaluateVictoryLocked()
		return
	}

	playedNames := make([]string, 0, 4)
	usedPower := false
	usedGuard := false
	aiSteps := make([]protocol.AITurnStepView, 0, 8)
	aiSteps = append(aiSteps, protocol.AITurnStepView{
		ActorName: ai.Nickname,
		Action:    "think",
		Summary:   fmt.Sprintf("%s 正在审视场面思索对策……", ai.Nickname),
		FXKey:     "turn",
		DelayMs:   460,
	})

	// Phase 1: Play cards / hero power / defensive guard via Utility scoring
	for step := 0; step < 16; step++ {
		if r.Phase == "finished" || !opp.Alive {
			break
		}
		lethal := r.aiHasImmediateLethalLocked(ai, opp)

		// Pop 借气符 (temp_mana) only when it genuinely unlocks a higher-cost play or lethal.
		if coin := r.findUsefulCoinLocked(ai, opp, lethal); coin != nil {
			if err := r.playCardLocked(ai, coin.InstanceID, ""); err == nil {
				playedNames = append(playedNames, coin.Def.Name)
				aiSteps = append(aiSteps, protocol.AITurnStepView{
					ActorName: ai.Nickname,
					Action:    "play_card",
					Summary:   fmt.Sprintf("%s 施放「%s」提速抢节奏", ai.Nickname, coin.Def.Name),
					FXKey:     r.LastFXKey,
					DelayMs:   480,
				})
				continue
			}
		}

		cands := r.scoreAICandidatesLocked(ai, opp, lethal, w)
		if len(cands) == 0 {
			break
		}
		chosen := pickHumanLikeCandidate(cands, w.noiseMargin, lethal, r.rng)
		if chosen.score <= 0.05 {
			break
		}

		var err error
		switch chosen.kind {
		case "play_card":
			name := ""
			for _, h := range ai.Hand {
				if h.InstanceID == chosen.cardID {
					name = h.Def.Name
					break
				}
			}
			err = r.playCardLocked(ai, chosen.cardID, chosen.targetID)
			if err == nil && name != "" {
				playedNames = append(playedNames, name)
				aiSteps = append(aiSteps, protocol.AITurnStepView{
					ActorName: ai.Nickname,
					Action:    "play_card",
					Summary:   fmt.Sprintf("%s 打出「%s」", ai.Nickname, name),
					FXKey:     r.LastFXKey,
					DelayMs:   560,
				})
			}
		case "hero_power":
			err = r.useHeroPowerLocked(ai, chosen.targetID)
			if err == nil {
				usedPower = true
				aiSteps = append(aiSteps, protocol.AITurnStepView{
					ActorName: ai.Nickname,
					Action:    "hero_power",
					Summary:   fmt.Sprintf("%s 发动英雄技能「%s」", ai.Nickname, ai.Hero.HeroPowerName),
					FXKey:     "hero_power",
					DelayMs:   520,
				})
			}
		case "defend_guard":
			err = r.defendGuardLocked(ai)
			if err == nil {
				usedGuard = true
				aiSteps = append(aiSteps, protocol.AITurnStepView{
					ActorName: ai.Nickname,
					Action:    "defend_guard",
					Summary:   fmt.Sprintf("%s 运起「化劲守势」稳固防线", ai.Nickname),
					FXKey:     "shield",
					DelayMs:   480,
				})
			}
		}
		if err != nil {
			break
		}
		r.evaluateVictoryLocked()
	}

	// Phase 2: Combat attacks (minions + at most 1 relic swing like a human player)
	attacksDone := 0
	if r.Phase != "finished" && opp.Alive {
		lethal := r.aiHasImmediateLethalLocked(ai, opp)
		ready := make([]*CardInstance, 0, len(ai.Board))
		for _, m := range ai.Board {
			if m.CanAttack {
				ready = append(ready, m)
			}
		}
		// Attack with smaller minions first to pop low-HP taunts cleanly without overkill
		sort.Slice(ready, func(i, j int) bool {
			return ready[i].Attack < ready[j].Attack
		})
		for _, m := range ready {
			if r.Phase == "finished" || !opp.Alive {
				break
			}
			dmg := r.computeDamageModsLocked(ai, m.Attack, false)
			tgt := r.chooseAttackTargetLocked(ai, opp, dmg, lethal, w)
			if err := r.attackLocked(ai, m.InstanceID, tgt); err == nil {
				attacksDone++
				aiSteps = append(aiSteps, protocol.AITurnStepView{
					ActorName: ai.Nickname,
					Action:    "attack",
					Summary:   fmt.Sprintf("%s 指挥「%s」发起进攻（%d伤）", ai.Nickname, m.Def.Name, dmg),
					FXKey:     "attack",
					DelayMs:   500,
				})
				r.evaluateVictoryLocked()
			}
		}
		// At most 1 relic swing per turn so AI respects human turn cadence
		if r.Phase != "finished" && opp.Alive && ai.RelicAttack > 0 && ai.RelicDurability > 0 {
			dmg := r.computeDamageModsLocked(ai, ai.RelicAttack, false)
			tgt := r.chooseAttackTargetLocked(ai, opp, dmg, lethal, w)
			if err := r.attackLocked(ai, "hero", tgt); err == nil {
				attacksDone++
				aiSteps = append(aiSteps, protocol.AITurnStepView{
					ActorName: ai.Nickname,
					Action:    "attack",
					Summary:   fmt.Sprintf("%s 挥动法器顺势补刀（%d伤）", ai.Nickname, dmg),
					FXKey:     "attack",
					DelayMs:   500,
				})
				r.evaluateVictoryLocked()
			}
		}
	}

	r.evaluateVictoryLocked()
	banterLine := pickAIBanterLine(ai, opp, len(playedNames), bias, banter, r.CurrentStance)
	aiSteps = append(aiSteps, protocol.AITurnStepView{
		ActorName: ai.Nickname,
		Action:    "banter",
		Summary:   fmt.Sprintf("%s：%s", ai.Nickname, banterLine),
		FXKey:     "",
		DelayMs:   450,
	})
	r.LastAITurnSteps = aiSteps

	if r.Phase != "finished" && r.Mode != "blitz_sync" {
		summary := buildAITurnSummary(ai, playedNames, usedPower, usedGuard, attacksDone, banterLine)
		r.advanceSeatTurnLocked()
		if summary != "" {
			r.LastEvent = summary + " | " + r.LastEvent
		}
	}
}

func (r *BattleRoom) findUsefulCoinLocked(ai, opp *PlayerState, lethal bool) *CardInstance {
	var coin *CardInstance
	for _, c := range ai.Hand {
		if c.Def.Type == "spell" && c.Def.Effect == "temp_mana" && c.Def.Cost <= ai.Mana {
			coin = c
			break
		}
	}
	if coin == nil {
		return nil
	}
	boosted := ai.Mana + coin.Def.EffectValue
	for _, c := range ai.Hand {
		if c.InstanceID == coin.InstanceID {
			continue
		}
		if c.Def.Cost > ai.Mana && c.Def.Cost <= boosted {
			if c.Def.Type == "minion" && len(ai.Board) >= MaxBoardMinions {
				continue
			}
			// Do not burn coin just to play a heal at full HP
			if (c.Def.Effect == "heal_team" || c.Def.Effect == "rebirth_blessing") && ai.HP >= ai.MaxHP-2 {
				continue
			}
			return coin
		}
	}
	if lethal && !ai.HeroPowerUsed && ai.Hero.HeroPowerCost > ai.Mana && ai.Hero.HeroPowerCost <= boosted {
		return coin
	}
	return nil
}

func (r *BattleRoom) aiHasImmediateLethalLocked(ai, opp *PlayerState) bool {
	if opp == nil || !opp.Alive {
		return false
	}
	effOppHP := opp.HP + opp.Armor
	tauntHP := 0
	for _, om := range opp.Board {
		if om.Def.Taunt {
			tauntHP += om.Health
		}
	}

	directDmg := 0
	aoeDmg := 0
	for _, m := range ai.Board {
		if m.CanAttack {
			directDmg += r.computeDamageModsLocked(ai, m.Attack, false)
		}
	}
	if ai.RelicAttack > 0 && ai.RelicDurability > 0 {
		directDmg += r.computeDamageModsLocked(ai, ai.RelicAttack, false)
	}

	// Greedy affordable burst estimate within available mana (+ coin if present)
	availMana := ai.Mana
	for _, c := range ai.Hand {
		if c.Def.Effect == "temp_mana" && c.Def.Cost <= availMana {
			availMana += c.Def.EffectValue
		}
	}
	type burst struct {
		cost   int
		dmg    int
		bypass bool
	}
	bursts := make([]burst, 0, len(ai.Hand)+1)
	for _, c := range ai.Hand {
		eff := c.Def.Effect
		val := c.Def.EffectValue
		if c.Def.Type == "spell" && eff == "copy_last_spell" {
			if r.LastSpellEffect != "" {
				eff = r.LastSpellEffect
				val = r.LastSpellValue
			} else {
				eff = "damage"
			}
		}
		switch {
		case c.Def.Type == "spell" && (eff == "damage" || eff == "shield_break"):
			bursts = append(bursts, burst{cost: c.Def.Cost, dmg: r.computeDamageModsLocked(ai, val, true)})
		case c.Def.Type == "spell" && eff == "aoe_damage":
			// In PvP, dealAoEDamageLocked hits opponent heroes directly bypassing taunts.
			bursts = append(bursts, burst{cost: c.Def.Cost, dmg: r.computeDamageModsLocked(ai, val, true), bypass: true})
		case c.Def.Type == "minion" && c.Def.Rush && len(ai.Board) < MaxBoardMinions:
			bursts = append(bursts, burst{cost: c.Def.Cost, dmg: r.computeDamageModsLocked(ai, c.Attack, false)})
		case c.Def.Type == "minion" && eff == "battlecry_damage" && len(ai.Board) < MaxBoardMinions:
			bursts = append(bursts, burst{cost: c.Def.Cost, dmg: r.computeDamageModsLocked(ai, val, true)})
		}
	}
	if !ai.HeroPowerUsed {
		if ai.Hero.HeroPowerID == "hp_sword_slash" {
			bursts = append(bursts, burst{cost: ai.Hero.HeroPowerCost, dmg: r.computeDamageModsLocked(ai, 2, true)})
		} else if ai.Hero.HeroPowerID == "hp_talisman_draw" {
			bursts = append(bursts, burst{cost: ai.Hero.HeroPowerCost, dmg: r.computeDamageModsLocked(ai, 1, true)})
		}
	}
	sort.Slice(bursts, func(i, j int) bool {
		return float64(bursts[i].dmg)/math.Max(1, float64(bursts[i].cost)) >
			float64(bursts[j].dmg)/math.Max(1, float64(bursts[j].cost))
	})
	remMana := availMana
	for _, b := range bursts {
		if b.cost <= remMana {
			remMana -= b.cost
			if b.bypass {
				aoeDmg += b.dmg
			} else {
				directDmg += b.dmg
			}
		}
	}
	faceAfterTaunt := directDmg - tauntHP
	if faceAfterTaunt < 0 {
		faceAfterTaunt = 0
	}
	return faceAfterTaunt+aoeDmg >= effOppHP
}

func (r *BattleRoom) scoreAICandidatesLocked(ai, opp *PlayerState, lethal bool, w aiWeights) []aiCandidate {
	cands := make([]aiCandidate, 0, len(ai.Hand)+2)
	aiEffHP := ai.HP + ai.Armor
	oppThreat := 0
	for _, om := range opp.Board {
		oppThreat += om.Attack
	}
	lowHP := aiEffHP <= 14 || oppThreat >= aiEffHP

	for _, c := range ai.Hand {
		if c.Def.Cost > ai.Mana {
			continue
		}
		if c.Def.Type == "spell" && c.Def.Effect == "temp_mana" {
			continue // handled by findUsefulCoinLocked
		}
		if c.Def.Type == "minion" && len(ai.Board) >= MaxBoardMinions {
			continue
		}
		score, tgt := r.evaluateCardUtilityLocked(ai, opp, c, lethal, lowHP, oppThreat, w)
		if score > 0 {
			cands = append(cands, aiCandidate{kind: "play_card", cardID: c.InstanceID, targetID: tgt, score: score})
		}
	}

	// Hero Power utility
	if !ai.HeroPowerUsed && ai.Mana >= ai.Hero.HeroPowerCost {
		hpScore, hpTarget := r.evaluateHeroPowerUtilityLocked(ai, opp, lethal, lowHP, w)
		if hpScore > 0 {
			cands = append(cands, aiCandidate{kind: "hero_power", targetID: hpTarget, score: hpScore})
		}
	}

	// Defend Guard utility when under pressure and leftover mana
	if !ai.GuardActive && ai.Mana >= 1 && !lethal {
		guardScore := 0.0
		if lowHP && oppThreat >= 3 {
			guardScore = (4.5 + float64(oppThreat)*0.4) * w.defendBias
		} else if ai.Mana == 1 && oppThreat >= 4 && aiEffHP <= 20 {
			guardScore = 2.8 * w.defendBias
		}
		if guardScore > 0 {
			cands = append(cands, aiCandidate{kind: "defend_guard", score: guardScore})
		}
	}

	sort.Slice(cands, func(i, j int) bool {
		return cands[i].score > cands[j].score
	})
	return cands
}

func (r *BattleRoom) evaluateCardUtilityLocked(ai, opp *PlayerState, c *CardInstance, lethal, lowHP bool, oppThreat int, w aiWeights) (float64, string) {
	costDenom := math.Max(1.0, float64(c.Def.Cost))
	// Prefer spending available mana efficiently on curve without wasting turn tempo
	curveBonus := 0.0
	if c.Def.Cost == ai.Mana {
		curveBonus = 1.2
	}

	switch c.Def.Type {
	case "minion":
		base := (float64(c.Attack)*1.25 + float64(c.Health)*0.95) / costDenom * 3.2
		score := base + curveBonus
		target := ""
		if c.Def.Taunt {
			if lowHP || oppThreat >= 4 {
				score += 4.5 * w.defendBias
			} else {
				score += 1.4 * w.defendBias
			}
		}
		if c.Def.Rush {
			rushDmg := r.computeDamageModsLocked(ai, c.Attack, false)
			if lethal {
				score += 9.0
			} else if len(opp.Board) > 0 {
				score += 2.6 * w.tradeBias
				for _, om := range opp.Board {
					if om.Health <= rushDmg && om.Attack >= 2 {
						score += 2.2
						break
					}
				}
			}
		}
		switch c.Def.Effect {
		case "battlecry_draw":
			if len(ai.Hand) <= 7 {
				score += float64(c.Def.EffectValue) * 2.4 * w.valueBias
			}
		case "battlecry_heal":
			missing := ai.MaxHP - ai.HP
			if missing > 0 {
				effHeal := math.Min(float64(missing), float64(c.Def.EffectValue))
				score += effHeal * 1.1 * w.defendBias
			}
		case "battlecry_damage":
			dmg := r.computeDamageModsLocked(ai, c.Def.EffectValue, true)
			tgt, bonus := r.bestDamageTargetLocked(opp, dmg, lethal, w)
			target = tgt
			score += bonus
		case "battlecry_summon":
			if len(ai.Board) <= MaxBoardMinions-2 {
				score += 3.0 * w.valueBias
			}
		}
		if r.CurrentStance == "minion_stance" {
			score += 2.0
		}
		if lethal && !c.Def.Rush && c.Def.Effect != "battlecry_damage" {
			score *= 0.25 // don't spend lethal mana on slow minions
		}
		return score, target

	case "spell":
		eff := c.Def.Effect
		val := c.Def.EffectValue
		if eff == "copy_last_spell" {
			if r.LastSpellEffect == "" {
				eff = "damage"
			} else {
				eff = r.LastSpellEffect
				val = r.LastSpellValue
			}
		}
		stanceBonus := 0.0
		if r.CurrentStance == "spell_stance" {
			stanceBonus = 2.0
		}
		switch eff {
		case "damage", "shield_break":
			dmg := r.computeDamageModsLocked(ai, val, true)
			tgt, bonus := r.bestDamageTargetLocked(opp, dmg, lethal, w)
			extra := 0.0
			if eff == "shield_break" && opp.Armor > 0 {
				extra = 2.0
			}
			return bonus + extra + stanceBonus + curveBonus*0.6, tgt
		case "aoe_damage":
			dmg := r.computeDamageModsLocked(ai, val, true)
			if lethal {
				return 16.0 + float64(dmg), opp.PlayerID
			}
			// PvP AoE hits opponent hero directly
			return (float64(dmg)*1.9*w.faceBias + stanceBonus + curveBonus*0.5), opp.PlayerID
		case "heal_team", "rebirth_blessing":
			missing := ai.MaxHP - ai.HP
			if missing <= 1 && eff == "heal_team" {
				return -1.0, "" // human players never waste a pure heal at full HP!
			}
			if missing <= 1 && eff == "rebirth_blessing" && !lowHP {
				return -0.5, ""
			}
			effHeal := math.Min(float64(missing), float64(val))
			armorVal := 0.0
			if eff == "rebirth_blessing" {
				armorVal = 3.0
			}
			urgency := 1.0
			if lowHP {
				urgency = 2.1
			}
			return (effHeal*1.5 + armorVal) * urgency * w.defendBias, ""
		case "armor_and_draw":
			if lethal {
				return -1.0, ""
			}
			drawVal := 2.6
			if len(ai.Hand) >= MaxHandSize-1 {
				drawVal = 0.2
			}
			armorWeight := 0.9
			if lowHP {
				armorWeight = 1.6
			}
			return (float64(val)*armorWeight*w.defendBias + drawVal*w.valueBias + curveBonus*0.5), ""
		case "draw":
			if lethal || len(ai.Hand) >= MaxHandSize-1 {
				return -1.0, ""
			}
			need := 1.0
			if len(ai.Hand) <= 3 {
				need = 1.8
			}
			return float64(val)*3.2*need*w.valueBias + curveBonus*0.4, ""
		}

	case "relic":
		if ai.RelicDurability >= 2 && ai.RelicAttack >= c.Attack && !lethal {
			return -1.0, "" // don't overwrite a fresh equally strong weapon
		}
		score := (float64(c.Attack)*float64(c.Durability))/costDenom*2.4 + curveBonus
		if lethal && c.Attack > ai.RelicAttack {
			score += 8.0
		}
		return score, ""
	}
	return -1.0, ""
}

func (r *BattleRoom) evaluateHeroPowerUtilityLocked(ai, opp *PlayerState, lethal, lowHP bool, w aiWeights) (float64, string) {
	switch ai.Hero.HeroPowerID {
	case "hp_sword_slash":
		dmg := r.computeDamageModsLocked(ai, 2, true)
		tgt, bonus := r.bestDamageTargetLocked(opp, dmg, lethal, w)
		return bonus - 0.5, tgt
	case "hp_talisman_draw":
		if len(ai.Hand) >= MaxHandSize {
			return -1.0, ""
		}
		dmg := r.computeDamageModsLocked(ai, 1, true)
		tgt, bonus := r.bestDamageTargetLocked(opp, dmg, lethal, w)
		return bonus + 2.8*w.valueBias + 0.8*w.defendBias, tgt
	default: // hp_alchemy_heal
		missing := ai.MaxHP - ai.HP
		if missing <= 1 || lethal {
			return -1.0, ""
		}
		urgency := 1.1
		if lowHP {
			urgency = 2.0
		}
		return math.Min(float64(missing), 3.0) * 1.6 * urgency * w.defendBias, ""
	}
}

func (r *BattleRoom) bestDamageTargetLocked(opp *PlayerState, dmg int, lethal bool, w aiWeights) (string, float64) {
	// Respect Taunt minions first (matches dealDamageToTargetLocked rule)
	var bestTaunt *CardInstance
	bestTauntScore := -1.0
	for _, om := range opp.Board {
		if !om.Def.Taunt {
			continue
		}
		sc := float64(om.Attack)*1.6 + float64(dmg)
		if om.Health <= dmg {
			overkill := dmg - om.Health
			sc += 5.5 - float64(overkill)*0.5
		}
		if sc > bestTauntScore {
			bestTauntScore = sc
			bestTaunt = om
		}
	}
	if bestTaunt != nil {
		if lethal {
			return bestTaunt.InstanceID, 15.0 + bestTauntScore
		}
		return bestTaunt.InstanceID, bestTauntScore * w.tradeBias
	}

	if lethal {
		return opp.PlayerID, 18.0 + float64(dmg)*2.0
	}

	// Compare best minion removal vs face damage
	faceScore := float64(dmg) * 1.75 * w.faceBias
	if opp.HP+opp.Armor <= 12 {
		faceScore += 3.0
	}

	bestMinionID := ""
	bestMinionScore := -1.0
	for _, om := range opp.Board {
		sc := float64(om.Attack) * 1.4
		if om.Health <= dmg {
			overkill := dmg - om.Health
			sc = float64(om.Attack)*2.8 + float64(om.Health)*0.8 + 3.0 - float64(overkill)*0.55
		}
		sc *= w.tradeBias
		if sc > bestMinionScore {
			bestMinionScore = sc
			bestMinionID = om.InstanceID
		}
	}
	if bestMinionID != "" && bestMinionScore > faceScore {
		return bestMinionID, bestMinionScore
	}
	return opp.PlayerID, faceScore
}

func (r *BattleRoom) chooseAttackTargetLocked(ai, opp *PlayerState, dmg int, lethal bool, w aiWeights) string {
	// 1. Must clear Taunt first
	var bestTaunt *CardInstance
	bestTauntScore := -999.0
	for _, om := range opp.Board {
		if !om.Def.Taunt {
			continue
		}
		sc := float64(om.Attack) * 1.5
		if om.Health <= dmg {
			sc += 10.0 - float64(dmg-om.Health)*0.8 // prefer exact kill
		}
		if sc > bestTauntScore {
			bestTauntScore = sc
			bestTaunt = om
		}
	}
	if bestTaunt != nil {
		return bestTaunt.InstanceID
	}

	// 2. Lethal goes straight to face
	if lethal || opp.HP+opp.Armor <= dmg {
		return opp.PlayerID
	}

	// 3. Value trade vs face (since attacking minions takes no counter-damage in lingfuduiyi rules,
	//    eliminating high-attack threats cleanly is strong human play)
	faceScore := float64(dmg) * 1.85 * w.faceBias
	if opp.HP+opp.Armor <= 10 {
		faceScore += 4.5
	}
	bestID := opp.PlayerID
	bestScore := faceScore
	aiLow := ai.HP+ai.Armor <= 15
	for _, om := range opp.Board {
		sc := float64(om.Attack) * 1.1
		if om.Health <= dmg {
			sc = float64(om.Attack)*2.6 + float64(om.Health)*0.7 + 2.5 - float64(dmg-om.Health)*0.4
		}
		if aiLow {
			sc *= 1.35
		}
		sc *= w.tradeBias
		if sc > bestScore {
			bestScore = sc
			bestID = om.InstanceID
		}
	}
	return bestID
}

// pickHumanLikeCandidate chooses the top action, or probabilistically samples between
// top-2 when their scores are very close (non-lethal), giving natural human-like variety.
func pickHumanLikeCandidate(cands []aiCandidate, noiseMargin float64, lethal bool, rng *rand.Rand) aiCandidate {
	if len(cands) == 1 || lethal {
		return cands[0]
	}
	diff := cands[0].score - cands[1].score
	if diff <= noiseMargin && cands[1].score > 0.5 && rng != nil {
		// Softmax-like 2-way pick (~65% top-1, ~35% top-2 when close)
		p1 := 1.0 / (1.0 + math.Exp(-diff))
		if rng.Float64() > p1 {
			return cands[1]
		}
	}
	return cands[0]
}

func pickAIBanterLine(ai, opp *PlayerState, playedCount int, bias, llmBanter, stance string) string {
	line := strings.TrimSpace(llmBanter)
	if line != "" {
		return line
	}
	switch {
	case opp.HP+opp.Armor <= 10:
		return "“胜势已成，道友小心这一波！”"
	case ai.HP <= 12:
		return "“险些失守，且稳住阵脚再寻反击。”"
	case stance == "spell_stance" && playedCount > 0:
		return "“顺应法术易势，正好借灵一击！”"
	case bias == "aggressive":
		return "“先手抢攻，不给喘息之机！”"
	case bias == "control" || bias == "defensive":
		return "“先清阵脚再图后手，稳扎稳打。”"
	default:
		return "“步步为营，请道友拆招！”"
	}
}

func buildAITurnSummary(ai *PlayerState, played []string, usedPower, usedGuard bool, attacks int, banterLine string) string {
	parts := make([]string, 0, 4)
	if len(played) > 0 {
		parts = append(parts, "打出「"+strings.Join(played, "、")+"」")
	}
	if usedPower {
		parts = append(parts, "发动"+ai.Hero.HeroPowerName)
	}
	if usedGuard {
		parts = append(parts, "运起化劲守势")
	}
	if attacks > 0 {
		parts = append(parts, fmt.Sprintf("发起%d次进攻", attacks))
	}
	actionText := "蓄势观望"
	if len(parts) > 0 {
		actionText = strings.Join(parts, "，")
	}
	return fmt.Sprintf("%s %s %s", ai.Nickname, actionText, banterLine)
}

// --- Boss Archetype PvE Strategy (6 distinct Daoist Bosses, zero heavy BT) ---

type bossArchetype struct {
	cleaveBase       float64
	healBase         float64
	lowHPHuntWeight  float64 // targets low-HP player
	threatWeight     float64 // targets top DamageDealt carry
	boardWeight      float64 // targets player with widest board
	grudgeOnParry    float64 // positive = retaliate against parrier, negative = switch away from parrier
	shieldOnWideTeam bool
}

func archetypeForBoss(bossID string) bossArchetype {
	switch bossID {
	case "enemy-01": // 守门小道：守序教学，稳健轮换
		return bossArchetype{cleaveBase: 1.0, healBase: 1.0, lowHPHuntWeight: 0.4, threatWeight: 0.5, boardWeight: 0.3, grudgeOnParry: -0.5}
	case "enemy-02": // 竹影剑客：疾风刺客，善抓残血与强攻
		return bossArchetype{cleaveBase: 2.3, healBase: 0.6, lowHPHuntWeight: 2.6, threatWeight: 1.2, boardWeight: 0.4, grudgeOnParry: 0.5}
	case "enemy-03": // 云铃符师：符阵控场，针对铺场并擅补护盾
		return bossArchetype{cleaveBase: 1.1, healBase: 1.8, lowHPHuntWeight: 0.6, threatWeight: 0.8, boardWeight: 2.4, grudgeOnParry: -1.2, shieldOnWideTeam: true}
	case "enemy-04": // 赤炉药翁：丹火续航，半血积极回春与群攻
		return bossArchetype{cleaveBase: 1.0, healBase: 2.3, lowHPHuntWeight: 0.8, threatWeight: 1.3, boardWeight: 0.9, grudgeOnParry: 0.0}
	case "enemy-05": // 雷台守将：惩戒重劈，盯死高输出核心与弹反者
		return bossArchetype{cleaveBase: 2.1, healBase: 0.9, lowHPHuntWeight: 0.9, threatWeight: 2.8, boardWeight: 0.7, grudgeOnParry: 2.4}
	case "enemy-06": // 星坛掌教：太虚变阵，读局切目标、避开重复破绽
		return bossArchetype{cleaveBase: 1.6, healBase: 1.6, lowHPHuntWeight: 1.8, threatWeight: 1.9, boardWeight: 1.4, grudgeOnParry: -2.2, shieldOnWideTeam: true}
	default:
		return bossArchetype{cleaveBase: 1.2, healBase: 1.2, lowHPHuntWeight: 1.0, threatWeight: 1.0, boardWeight: 0.8}
	}
}

func (r *BattleRoom) chooseBossTelegraphLocked() {
	if r.Boss == nil {
		return
	}
	alive := make([]*PlayerState, 0, len(r.Players))
	for _, p := range r.Players {
		if p.Alive {
			alive = append(alive, p)
		}
	}
	if len(alive) == 0 {
		return
	}

	advice := r.consumeFreshAdviceLocked()
	arch := archetypeForBoss(r.Boss.Def.ID)

	// Turn 1 always opens with a clear, fair heavy_cleave telegraph on alive[0]
	// so beginners and existing parry workflows have a clean opening rhythm.
	if r.TurnNumber <= 1 {
		target := alive[0]
		r.Boss.TelegraphKind = "heavy_cleave"
		r.Boss.TelegraphTargetID = target.PlayerID
		r.Boss.Intent = fmt.Sprintf("下回合重劈点名「%s」（%d伤，化劲守势可减半并触发破绽！）", target.Nickname, r.Boss.BaseAtk*2)
		return
	}

	hpPct := float64(r.Boss.HP) / math.Max(1, float64(r.Boss.MaxHP))
	totalPlayerMinions := 0
	for _, p := range alive {
		totalPlayerMinions += len(p.Board)
	}

	cleaveScore := arch.cleaveBase
	healScore := arch.healBase

	// Read battlefield state like a smart opponent
	if hpPct < 0.70 {
		healScore += (0.75 - hpPct) * 4.0
	} else if hpPct >= 0.95 {
		healScore -= 1.8 // don't blindly heal when nearly full HP
	}
	if len(alive) >= 3 {
		healScore += 0.9 // AoE gains value against wider squads
	}
	if r.Boss.LastHealSuppressed {
		healScore -= 2.2 // adapts after player suppressed heal!
		cleaveScore += 1.0
	}
	if r.Boss.ConsecutiveCleaves >= 2 {
		cleaveScore -= 2.8 // avoid monotonous cleave spam
		healScore += 1.8
	}
	if r.Boss.LastTelegraphKind == "boss_heal" {
		cleaveScore += 1.2
	}
	if r.Boss.Exposed {
		if arch.cleaveBase >= arch.healBase {
			cleaveScore += 0.8
		} else {
			healScore += 1.1
		}
	}
	if r.WuxingSynergyTurn && r.Boss.Def.ID == "enemy-06" {
		cleaveScore += 1.0 // 星坛掌教 pressures synergy turns
	}

	// Apply custom PVE personality bias when active
	feintRatePct := 0
	if r.CustomPVE != nil {
		feintRatePct = r.CustomPVE.FeintRatePct
		switch r.CustomPVE.BossPersonality {
		case "aggressive":
			cleaveScore += 1.5
		case "defensive":
			healScore += 1.5
		case "control":
			healScore += 0.9
			cleaveScore += 0.4
		case "feint":
			cleaveScore += 1.1
			if feintRatePct < 30 {
				feintRatePct = 30
			}
		}
	}

	// Apply optional fresh Slow-Brain macro bias
	focusHint := ""
	banter := ""
	if advice != nil {
		switch advice.Bias {
		case "aggressive":
			cleaveScore += 1.6
		case "defensive", "control":
			healScore += 1.6
		}
		focusHint = advice.FocusPlayerID
		banter = advice.Banter
	}

	// Small human-like variation
	if r.rng != nil {
		cleaveScore += (r.rng.Float64() - 0.5) * 0.9
		healScore += (r.rng.Float64() - 0.5) * 0.9
	}

	if cleaveScore >= healScore {
		target, reason := r.pickBossCleaveTargetLocked(alive, arch, focusHint)
		isFeint := feintRatePct > 0 && r.rng != nil && r.rng.Intn(100) < feintRatePct
		suffix := ""
		if banter != "" {
			suffix = " " + banter
		}
		if isFeint {
			r.Boss.TelegraphKind = "feint_cleave"
			r.Boss.TelegraphTargetID = target.PlayerID
			r.Boss.Intent = fmt.Sprintf("「%s」虚晃突进点名「%s」（%d伤，识破化劲反制可触发 +35%% 暴击破绽！）%s",
				r.Boss.Def.Name, target.Nickname, r.Boss.BaseAtk*2, suffix)
		} else {
			r.Boss.TelegraphKind = "heavy_cleave"
			r.Boss.TelegraphTargetID = target.PlayerID
			r.Boss.Intent = fmt.Sprintf("「%s」%s，下回合重劈点名「%s」（%d伤，化劲守势可减半并触发破绽！）%s",
				r.Boss.Def.Name, reason, target.Nickname, r.Boss.BaseAtk*2, suffix)
		}
	} else {
		r.Boss.TelegraphKind = "boss_heal"
		r.Boss.TelegraphTargetID = ""
		reason := "见诸位攻势渐盛，转入蓄力回春"
		if hpPct < 0.55 {
			reason = "气血受创，急运丹元蓄力回春"
		} else if totalPlayerMinions >= 3 {
			reason = "见阵前灵侍林立，蓄力群攻压阵"
		}
		suffix := ""
		if banter != "" {
			suffix = " " + banter
		}
		r.Boss.Intent = fmt.Sprintf("「%s」%s（+4血并群攻 %d 伤；可用破盾/断脉压制）%s",
			r.Boss.Def.Name, reason, r.Boss.BaseAtk, suffix)
	}
}

func (r *BattleRoom) pickBossCleaveTargetLocked(alive []*PlayerState, arch bossArchetype, focusHint string) (*PlayerState, string) {
	if len(alive) == 1 {
		return alive[0], "凝神锁敌"
	}
	maxDmg := 1
	for _, p := range alive {
		if p.DamageDealt > maxDmg {
			maxDmg = p.DamageDealt
		}
	}
	best := alive[0]
	bestScore := -999.0
	bestReason := "识破阵脚"
	for _, p := range alive {
		effHP := float64(p.HP + p.Armor)
		lowScore := math.Max(0, (30.0-effHP)/10.0) * arch.lowHPHuntWeight
		threatScore := (float64(p.DamageDealt) / float64(maxDmg)) * 2.5 * arch.threatWeight
		boardScore := float64(len(p.Board)) * 0.75 * arch.boardWeight
		parryScore := 0.0
		if r.Boss.LastParriedByID != "" && r.Boss.LastParriedByID == p.PlayerID {
			parryScore = arch.grudgeOnParry
		}
		hintScore := 0.0
		if focusHint != "" && focusHint == p.PlayerID {
			hintScore = 2.0
		}
		noise := 0.0
		if r.rng != nil {
			noise = r.rng.Float64() * 0.6
		}
		total := lowScore + threatScore + boardScore + parryScore + hintScore + noise
		if total > bestScore {
			bestScore = total
			best = p
			switch {
			case hintScore > 0 && total == lowScore+threatScore+boardScore+parryScore+hintScore+noise && focusHint == p.PlayerID:
				bestReason = "顺势变招盯紧破绽"
			case parryScore > 1.0:
				bestReason = "记恨上回合化劲反制"
			case threatScore >= lowScore && threatScore >= boardScore && p.DamageDealt > 0:
				bestReason = "盯上输出最高的核心道友"
			case lowScore >= boardScore && effHP <= 18:
				bestReason = "瞅准元气偏低之机欲施斩杀"
			case boardScore > 0.8:
				bestReason = "欲压制铺场最盛的道友"
			default:
				bestReason = "审时度势换点施压"
			}
		}
	}
	return best, bestReason
}

func (r *BattleRoom) applyBossAdaptiveExtrasLocked() {
	if r.Boss == nil || r.Boss.HP <= 0 {
		return
	}
	arch := archetypeForBoss(r.Boss.Def.ID)
	totalPlayerMinions := 0
	for _, p := range r.Players {
		if p.Alive {
			totalPlayerMinions += len(p.Board)
		}
	}
	// Archetype-reactive shield fortification when squad swarms the board
	if arch.shieldOnWideTeam && totalPlayerMinions >= 3 && r.Boss.Shield < 6 {
		r.Boss.Shield += 2
	}
	// Star Altar Grandmaster Phase 2 (< 50% HP) reinforces shield on Wuxing synergy turns
	if r.Boss.Def.ID == "enemy-06" && r.Boss.HP*2 <= r.Boss.MaxHP && r.TurnNumber%3 == 0 && r.Boss.Shield < 8 {
		r.Boss.Shield += 2
	}
}

func isValidAIBias(b string) bool {
	switch b {
	case "aggressive", "tempo", "defensive", "control":
		return true
	}
	return false
}
