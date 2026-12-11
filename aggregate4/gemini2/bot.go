package geministable2

import (
	"fmt"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/hivehelsinki/hive-arena/arena"
	"team-bot/aggregate4/client"
)

// Config holds tunable economic and routing parameters for gemini-experiment1.
type Config struct {
	MinBeesHive2          int     // minimum bees before saving for hive #2
	BeesPerHive           float64 // minimum bees per existing hive before building next hive
	MaxConcurrentSites    int     // max hive sites being built in parallel
	MinHiveSavedEarly     float64 // min bee-turns saved to justify a hive (early)
	MinHiveSavedLate      float64 // min bee-turns saved to justify a hive (late)
	LocalWorkPerBee       float64 // local work threshold to spawn another bee at a hive
	UrgencyScale          float64 // makespan urgency weight in field assignment
	MinNeedForNewHive     int     // don't start building a new hive when remaining flowers < this
	EarlyDOldCap          int     // cap dOld during waveEarly (Hives #2-#3) so core hubs stay nearby
	CoverHubBoost         float64 // score multiplier for Turn-1 global cover hubs (<=1 off)
	OpeningDHiveW         float64 // dHive weight when numHives == 1 (0 = default 0.65)
	D1Bonus               float64 // bonus pulling idle bees onto genuinely empty d=1 slots within dBee<=8
	AdjFieldWeight        float64 // multiplier on dNew == 1 adjacent-field value in hive placement
	FieldHive2MinGain     int     // if >0, test top field Hive #2 sites requiring >= gain turns faster clear
	UseRollout            bool    // run deterministic Turn-0 full-game rollout on known maps
	OpeningSimTurns       int     // if >0, simulate first X turns with {3,4,5,6} bees before Hive #2
	ForcedHive2Plus1      int     // optional 1-based hex ID to force as Hive #2
	LookaheadDetTurns     int     // if >0, shadow-rollout next D turns per turn to catch backtracking/stalls
	LookaheadEvalTurns    int     // evaluation horizon H for counterfactual overrides (defaults to DetTurns)
	LookaheadMaxTurn      int     // max turn to run receding-horizon lookahead (0 = all turns while fields remain)
	LookaheadMinGain      float64 // strict rollout score margin required to accept a bee override
	LookaheadMinRemFields int     // skip lookahead when remFields <= this (protects lateMakespan endgame)
}

// DefaultConfig returns the tuned default configuration.
func DefaultConfig() Config {
	return Config{
		MinBeesHive2:          4,
		BeesPerHive:           1.85,
		MaxConcurrentSites:    2,
		MinHiveSavedEarly:     45.0,
		MinHiveSavedLate:      32.0,
		LocalWorkPerBee:       4.2,
		UrgencyScale:          0.18,
		MinNeedForNewHive:     25,
		EarlyDOldCap:          9,
		D1Bonus:               4.0,
		AdjFieldWeight:        2.2,
		FieldHive2MinGain:     1,
		UseRollout:            false,
		OpeningSimTurns:       120,
		LookaheadDetTurns:     5,
		LookaheadEvalTurns:    8,
		LookaheadMaxTurn:      160,
		LookaheadMinGain:      0.50,
		LookaheadMinRemFields: 12,
	}
}

// Bot is gemini-experiment1: a deterministic, full-map-aware harvesting bot
// whose goal is to clear all reachable fields to <= 1 flower as fast as possible.
type Bot struct {
	cfg         Config
	w           *World
	mapNames    func() []string
	activeSites []int

	// Persistent bee tracking for viewer debug notes
	beeIDAt   map[int]int
	nextBeeID int
	prevGoal  map[int]int

	traceState bool
	traceTime  bool
	isSim      bool
	pvp        *pvpEngine
}

// New creates a fresh Bot instance with default configuration.
func New() *Bot {
	return NewWithConfig(DefaultConfig())
}

// NewWithConfig creates a fresh Bot instance with custom configuration.
func NewWithConfig(cfg Config) *Bot {
	return &Bot{
		cfg:        cfg,
		w:          newWorld(),
		beeIDAt:    make(map[int]int),
		nextBeeID:  1,
		prevGoal:   make(map[int]int),
		traceState: os.Getenv("STATE_TRACE") == "1",
		traceTime:  os.Getenv("TURN_TIME") == "1",
	}
}

// SetMapNames supplies the map name source ("random:<seed>") for turn-1 map reconstruction.
func (b *Bot) SetMapNames(names func() []string) {
	b.mapNames = names
}

type moveIntent struct {
	from       int
	goal       int
	priority   int // higher = resolved first
	dist       []int
	role       string
	allowWalls bool
	earlyPri   float64
}

type turnOverride struct {
	holdBee     int
	banFieldBee int
	banField    int
	banStepBee  int
	banStepHex  int
	forceMigBee int
}

func newTurnOverride() turnOverride {
	return turnOverride{
		holdBee:     -1,
		banFieldBee: -1,
		banField:    -1,
		banStepBee:  -1,
		banStepHex:  -1,
		forceMigBee: -1,
	}
}

type thinkMeta struct {
	beeGoal   map[int]int
	firstStep map[int]int
	holding   map[int]bool
	totalNeed int
	remFields int
	beeNote   map[int]string
}

func cloneIntMap(m map[int]int) map[int]int {
	if m == nil {
		return nil
	}
	out := make(map[int]int, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Think computes the turn's orders.
func (b *Bot) Think(state *arena.GameState, player int) []arena.Order {
	start := time.Now()
	w := b.w
	w.update(state, player, b.mapNames)

	if len(w.ourHives) == 0 && len(w.ourBees) == 0 {
		return nil
	}

	if !b.isSim && state.Turn == 0 && w.mapKnown && w.numPlayers < 3 {
		if b.cfg.OpeningSimTurns > 0 {
			b.selectOpeningWorkersOnTurn0(player)
		} else if b.cfg.UseRollout {
			b.selectBestConfigOnTurn0(player)
		}
	}

	debugging := !b.isSim && client.Debugging()
	if debugging {
		b.syncBeeIDs()
	}

	if (w.enemyActive || w.numPlayers >= 2) && !b.isSim {
		if b.pvp == nil {
			b.pvp = newPvPEngine(w)
			b.pvp.inheritFromSolo(w, b.activeSites, b.prevGoal)
		}
		orders, beeNote, beeGoal, totalNeed, remFields := b.pvp.think(w)
		if debugging {
			b.emitDebug(beeNote, beeGoal, totalNeed, remFields)
		}
		if b.traceState {
			b.emitStateTrace(orders, totalNeed, remFields)
		}
		if b.traceTime {
			fmt.Fprintf(os.Stderr, "TURN %d (pvp): bees=%d hives=%d fields=%d orders=%d dur=%s\n",
				w.turn, len(w.ourBees), len(w.ourHives), remFields, len(orders), time.Since(start))
		}
		return orders
	}

	var origSites []int
	var origPrevGoal map[int]int
	useLookahead := !b.isSim && b.cfg.LookaheadDetTurns > 0 && w.mapKnown && w.turn > 0 &&
		!w.enemyActive &&
		(b.cfg.LookaheadMaxTurn == 0 || int(w.turn) <= b.cfg.LookaheadMaxTurn)
	if useLookahead {
		origSites = slices.Clone(b.activeSites)
		origPrevGoal = cloneIntMap(b.prevGoal)
	}

	orders, meta := b.thinkCore(nil)
	if useLookahead && meta.totalNeed > 0 && meta.remFields > b.cfg.LookaheadMinRemFields {
		if ov := b.findLookaheadOverride(origSites, origPrevGoal); ov != nil {
			b.activeSites = slices.Clone(origSites)
			b.prevGoal = cloneIntMap(origPrevGoal)
			orders, meta = b.thinkCore(ov)
		}
	}

	if debugging {
		b.emitDebug(meta.beeNote, meta.beeGoal, meta.totalNeed, meta.remFields)
	}
	if b.traceState {
		b.emitStateTrace(orders, meta.totalNeed, meta.remFields)
	}
	if b.traceTime {
		fmt.Fprintf(os.Stderr, "TURN %d: bees=%d hives=%d fields=%d orders=%d dur=%s\n",
			w.turn, len(w.ourBees), len(w.ourHives), meta.remFields, len(orders), time.Since(start))
	}
	return orders
}

func (b *Bot) thinkCore(ov *turnOverride) ([]arena.Order, thinkMeta) {
	w := b.w

	// Dynamic distances from our current hives (rocks, hives, walls, enemy entities blocked).
	hiveDist := w.multiSourceBFS(w.ourHives)

	var ctx *pvpContext
	var ticksLeft int
	if w.enemyActive {
		ctx = computePvPContext(w, hiveDist)
		ticksLeft = ctx.ticksLeft
	} else if w.rules.RegrowInterval > 0 && w.rules.MaxTurns > 0 {
		ticksLeft = int((w.rules.MaxTurns-1)/w.rules.RegrowInterval) - int(w.turn/w.rules.RegrowInterval)
		if ticksLeft < 0 {
			ticksLeft = 0
		}
	}
	var wallPlan *wallBreakPlan
	if len(w.enemyWalls) > 0 {
		wallPlan = findWallBreaks(w, w.ourHives, hiveDist, ticksLeft, ctx)
	}

	// Remaining flowers needed per field (resources - 1 for keep=1, full resources when keep=0).
	remNeed := make([]int, w.n)
	totalNeed := 0
	remFields := 0
	unmannedAdjFields := 0
	for _, fid := range w.fields {
		need := w.fieldNeed(fid)
		if ctx != nil && ctx.fieldKeep[fid] == 0 {
			if e := w.entity[fid]; e == nil || e.Type != arena.HIVE {
				need = int(w.resources[fid])
			}
		}
		if need > 0 {
			remNeed[fid] = need
			totalNeed += need
			remFields++
			if hiveDist[fid] == 1 {
				e := w.entity[fid]
				if e == nil || e.Player != w.player || e.Type != arena.BEE {
					unmannedAdjFields++
				}
			}
		}
	}

	assigned := make([]bool, w.n)
	locked := make([]bool, w.n) // true if bee is foraging/depositing/building this turn (cannot move/yield)
	deposited := make([]bool, w.n)
	var earlyOrders []taggedOrder
	var lateOrders []taggedOrder
	var depositOrders []arena.Order
	var buildOrders []arena.Order
	var postBuildDeposits []arena.Order
	var pickupOrders []arena.Order
	var intents []moveIntent
	beeNote := make(map[int]string)
	beeGoal := make(map[int]int)

	// 1. Deposits: any carrying bee adjacent to a friendly hive deposits immediately.
	// Deposits run FIRST (sEarly if threatened by adjacent enemy) so their flowers fund BUILD_HIVE and SPAWN.
	for _, bee := range w.ourBees {
		e := w.entity[bee]
		if e != nil && e.HasFlower && w.isAdjacentToOurHive(bee) {
			assigned[bee] = true
			locked[bee] = true
			deposited[bee] = true
			ord := arena.Order{
				Type:   arena.FORAGE,
				Coords: w.coords[bee],
			}
			if w.enemyActive && w.adjEnemy[bee] > 0 {
				earlyOrders = append(earlyOrders, taggedOrder{pri: 15.0, order: ord})
			} else {
				depositOrders = append(depositOrders, ord)
			}
			beeNote[bee] = "deposit"
		}
	}

	effectiveBank := int(w.bank) + len(depositOrders)
	for _, eo := range earlyOrders {
		if eo.order.Type == arena.FORAGE {
			effectiveBank++
		}
	}
	if w.enemyActive && len(w.enemyCarriers) > 0 {
		var ehDist []int
		if ctx != nil {
			ehDist = ctx.enemyHiveDist
		}
		earlyOrders = append(earlyOrders, planReflexAttacks(w, ehDist, assigned, locked, beeNote)...)
	}
	numHives := len(w.ourHives)
	numBees := len(w.ourBees)

	// Real-time income estimate (flowers/turn) from current bee positions & nearest hive distances.
	realIncome := 0.0
	for _, bee := range w.ourBees {
		if w.isField[bee] && remNeed[bee] > 0 && hiveDist[bee] == 1 {
			realIncome += 0.50
		} else if hiveDist[bee] > 0 {
			realIncome += 0.50 / float64(max(2, hiveDist[bee]))
		}
	}
	if realIncome < 0.45 {
		realIncome = 0.45
	}

	// 2. Hive expansion planning (supports parallel builders when funds allow).
	hiveReserve := 0
	validSites := b.activeSites[:0]
	for _, s := range b.activeSites {
		if s < 0 || s >= w.n || !w.reachable[s] || w.terrain[s] == arena.ROCK || hiveDist[s] < 2 {
			continue
		}
		if e := w.entity[s]; e != nil {
			if e.Type == arena.HIVE || e.Type == arena.WALL || e.Player != w.player {
				continue
			}
		}
		if w.wouldDisconnect(s) {
			continue
		}
		if w.enemyActive && len(w.enemyAllHives) > 0 && w.minEnemyAllDist(s) <= 3 {
			continue
		}
		if !w.enemyActive && totalNeed < b.cfg.MinNeedForNewHive/2 && effectiveBank < int(w.rules.HiveCost) {
			continue
		}
		if w.enemyActive && ((ctx != nil && ctx.ticksLeft < 4) || (ctx != nil && ctx.ownLiveFields+remFields < 4 && effectiveBank < int(w.rules.HiveCost))) {
			continue
		}
		saved := 0.0
		for _, fid := range w.fields {
			dOld := hiveDist[fid]
			dNew := w.distStatic(s, fid)
			if remNeed[fid] > 0 {
				if fid == s && dOld > 0 {
					saved += 0.35 * float64(remNeed[fid]*2*min(dOld, 6))
				} else if dNew > 0 && dNew < dOld && dNew <= 4 {
					wt := float64(remNeed[fid] * 2 * (dOld - dNew))
					if dNew == 4 {
						wt *= 0.25
					}
					saved += wt
				}
			} else if w.enemyActive && ctx != nil && w.isField[fid] && w.resources[fid] >= 1 && dOld > 1 && dNew > 0 && dNew < dOld {
				if dNew == 1 {
					saved += 1.60 * float64(ctx.ticksLeft)
				} else if dNew == 2 {
					saved += 0.45 * float64(ctx.ticksLeft)
				}
			}
		}
		if saved < 30.0 {
			continue
		}
		validSites = append(validSites, s)
	}
	b.activeSites = validSites

	unworkedRichRoots := 0
	if w.enemyActive && numHives >= 2 {
		for _, fid := range w.fields {
			if hiveDist[fid] == 1 && remNeed[fid] >= 3 {
				fe := w.entity[fid]
				if fe == nil || fe.Player != w.player || fe.Type != arena.BEE {
					unworkedRichRoots++
				}
			}
		}
	}

	// Decide how many concurrent hive sites we want active right now.
	maxSites := 0
	pvpStopHives := w.enemyActive && (numHives >= 10 || (ctx != nil && ctx.ticksLeft < 5) || (numBees < numHives*2+1 && effectiveBank < int(w.rules.HiveCost)))
	canExpandPvP := w.enemyActive && !pvpStopHives && (remFields >= 4 || (ctx != nil && len(w.fields) >= 6 && totalNeed+ctx.ownLiveFields >= 4))
	canExpandSolo := !w.enemyActive && totalNeed >= b.cfg.MinNeedForNewHive && remFields >= 5
	if canExpandPvP || canExpandSolo {
		if w.enemyActive {
			minBeesNext := 4
			if numHives >= 2 {
				minBeesNext = numHives*2 + 2
			}
			canBuildPvP := (numHives == 1 && (numBees >= minBeesNext || effectiveBank >= int(w.rules.HiveCost))) ||
				(numHives >= 2 && ((numBees >= minBeesNext && (unworkedRichRoots == 0 || effectiveBank >= int(w.rules.HiveCost+w.rules.BeeCost))) ||
					(numBees >= numHives*2+1 && effectiveBank >= int(w.rules.HiveCost+w.rules.BeeCost*2))))
			if canBuildPvP {
				maxSites = 1
				if b.cfg.MaxConcurrentSites >= 2 && numHives >= 2 &&
					effectiveBank >= int(w.rules.HiveCost)*2+int(w.rules.BeeCost)*2 &&
					(totalNeed >= 40 || (ctx != nil && ctx.ticksLeft >= 10)) {
					maxSites = b.cfg.MaxConcurrentSites
				}
			}
		} else {
			minBeesNext := b.cfg.MinBeesHive2
			if numHives >= 2 {
				minBeesNext = int(math.Round(b.cfg.BeesPerHive*float64(numHives))) + 1
			}
			if (numBees >= minBeesNext && (unmannedAdjFields == 0 || effectiveBank >= int(w.rules.HiveCost) || numHives == 1)) ||
				(numBees >= 4 && effectiveBank >= int(w.rules.HiveCost+w.rules.BeeCost)) {
				maxSites = 1
				if b.cfg.MaxConcurrentSites >= 2 && numHives >= 2 && (numBees >= numHives*3+6 || effectiveBank >= int(w.rules.HiveCost)*2) && totalNeed >= b.cfg.MinNeedForNewHive+60 {
					maxSites = b.cfg.MaxConcurrentSites
				}
			}
		}
	}

	// Pick new sites up to maxSites.
	if !w.enemyActive && maxSites > 0 && numHives == 1 && len(b.activeSites) == 0 && b.cfg.ForcedHive2Plus1 > 0 {
		fs := b.cfg.ForcedHive2Plus1 - 1
		if fs >= 0 && fs < w.n && w.reachable[fs] && w.terrain[fs] != arena.ROCK && hiveDist[fs] >= 2 && !w.wouldDisconnect(fs) {
			e := w.entity[fs]
			if e == nil || (e.Type != arena.HIVE && e.Type != arena.WALL && e.Player == w.player) {
				b.activeSites = append(b.activeSites, fs)
			}
		}
	}
	for len(b.activeSites) < maxSites {
		cand := w.chooseNextHiveSite(hiveDist, b.activeSites, b.cfg)
		if cand.hex < 0 {
			break
		}
		b.activeSites = append(b.activeSites, cand.hex)
	}
	if maxSites > 0 && len(b.activeSites) > maxSites {
		b.activeSites = b.activeSites[:maxSites]
	} else if maxSites == 0 && ((!w.enemyActive && totalNeed < b.cfg.MinNeedForNewHive/2) || pvpStopHives) {
		b.activeSites = b.activeSites[:0]
	}

	// Assign builders to active sites and build if standing on site with enough bank.
	var builtSites []int
	siteDBuild := make(map[int]int, len(b.activeSites))
	siteEstBuild := make(map[int]int, len(b.activeSites))
	isBuilder := make([]bool, w.n)
	remainingSites := make([]int, 0, len(b.activeSites))
	for _, site := range b.activeSites {
		distToSite := w.distFromSource(site)

		builderBee := -1
		bestScore := math.MaxInt
		for _, bee := range w.ourBees {
			if assigned[bee] {
				continue
			}
			e := w.entity[bee]
			if e != nil && e.HasFlower {
				continue
			}
			d := distToSite[bee]
			if d < 0 {
				continue
			}
			adjPenalty := 0
			if w.isField[bee] && remNeed[bee] > 0 && hiveDist[bee] == 1 {
				adjPenalty = 4
			}
			sc := d*2 + adjPenalty
			if sc < bestScore || (sc == bestScore && (builderBee < 0 || bee < builderBee)) {
				bestScore = sc
				builderBee = bee
			}
		}

		if builderBee < 0 {
			hiveReserve += int(w.rules.HiveCost)
			remainingSites = append(remainingSites, site)
			continue
		}

		d := distToSite[builderBee]
		if d == 0 && effectiveBank >= int(w.rules.HiveCost) {
			assigned[builderBee] = true
			locked[builderBee] = true
			isBuilder[builderBee] = true
			buildOrders = append(buildOrders, arena.Order{
				Type:   arena.BUILD_HIVE,
				Coords: w.coords[builderBee],
			})
			effectiveBank -= int(w.rules.HiveCost)
			builtSites = append(builtSites, site)
			remNeed[site] = 0
			beeNote[builderBee] = fmt.Sprintf("build hive %d,%d", w.coords[site].Row, w.coords[site].Col)
			continue
		}
		neededBank := hiveReserve + int(w.rules.HiveCost)

		// Compute income & exact in-flight drop turns from bees OTHER than builderBee.
		otherIncome := 0.0
		var dropTurns []int
		for _, other := range w.ourBees {
			if other == builderBee || isBuilder[other] {
				continue
			}
			if oe := w.entity[other]; oe != nil && oe.HasFlower && !assigned[other] && hiveDist[other] >= 2 {
				dropTurns = append(dropTurns, hiveDist[other]-1)
			}
			if w.isField[other] && remNeed[other] > 0 && hiveDist[other] == 1 {
				otherIncome += 0.50
			} else if hiveDist[other] >= 1 && hiveDist[other] <= 2 {
				otherIncome += 0.25
			} else if hiveDist[other] >= 3 {
				otherIncome += 0.50 / float64(hiveDist[other])
			}
		}
		if otherIncome < 0.30 {
			otherIncome = 0.30
		}
		sort.Ints(dropTurns)

		needFl := neededBank - effectiveBank
		turnsToAfford := 0.0
		if needFl > 0 {
			if len(dropTurns) >= needFl {
				turnsToAfford = float64(dropTurns[needFl-1])
			} else {
				turnsToAfford = float64(needFl) / otherIncome
			}
		}
		estBuild := d
		if tCeil := int(math.Ceil(turnsToAfford)); tCeil > estBuild {
			estBuild = tCeil
		}

		needNow := int(w.rules.HiveCost)
		if w.enemyActive {
			if d > 4 && !(effectiveBank >= 10 && d <= 8) {
				needNow = int(w.rules.HiveCost) - int(math.Floor(float64(d-2)*realIncome*0.45))
				if needNow < 0 {
					needNow = 0
				}
			}
			if numHives >= 2 && unworkedRichRoots > 0 && effectiveBank < int(w.rules.HiveCost)+unworkedRichRoots*int(w.rules.BeeCost) {
				capRes := effectiveBank - int(w.rules.BeeCost)
				if capRes < 0 {
					capRes = 0
				}
				if needNow > capRes {
					needNow = capRes
				}
			}
			if turnsToAfford <= 10.0 || effectiveBank >= int(w.rules.HiveCost) || numBees >= numHives*2+3 {
				hiveReserve += needNow
			}
		} else {
			if !(numHives == 1 && numBees >= b.cfg.MinBeesHive2) && d > 3 {
				needNow = int(w.rules.HiveCost) - int(math.Floor(float64(d-1)*realIncome*0.75))
				if needNow < 0 {
					needNow = 0
				}
				if unmannedAdjFields > 0 && effectiveBank-int(w.rules.BeeCost)+int(math.Floor(float64(d-1)*realIncome*0.85)) >= int(w.rules.HiveCost) {
					capRes := effectiveBank - int(w.rules.BeeCost)
					if capRes < 0 {
						capRes = 0
					}
					if needNow > capRes {
						needNow = capRes
					}
				}
			}
			hiveReserve += needNow
		}

		if (d == 0 && turnsToAfford <= 3.5) || (d > 0 && float64(d) >= turnsToAfford-1.0) || effectiveBank >= neededBank {
			siteDBuild[site] = d
			siteEstBuild[site] = estBuild
			assigned[builderBee] = true
			isBuilder[builderBee] = true
			if d > 0 {
				intents = append(intents, moveIntent{
					from:     builderBee,
					goal:     site,
					priority: 300 - d,
					dist:     distToSite,
					role:     "build",
				})
				beeGoal[builderBee] = site
				beeNote[builderBee] = fmt.Sprintf("to hive %d,%d (d=%d)", w.coords[site].Row, w.coords[site].Col, d)
			} else {
				locked[builderBee] = true
				beeNote[builderBee] = fmt.Sprintf("wait hive %d,%d ($%d/%d)", w.coords[site].Row, w.coords[site].Col, effectiveBank, w.rules.HiveCost)
			}
		}
		remainingSites = append(remainingSites, site)
	}
	b.activeSites = remainingSites

	allHivesNow := w.ourHives
	if len(builtSites) > 0 {
		allHivesNow = append(slices.Clone(w.ourHives), builtSites...)
		for _, bs := range builtSites {
			if remNeed[bs] > 0 {
				totalNeed -= remNeed[bs]
				remFields--
				remNeed[bs] = 0
			}
		}
		hiveDist = w.multiSourceBFS(allHivesNow)
		if len(w.enemyWalls) > 0 {
			wallPlan = findWallBreaks(w, allHivesNow, hiveDist, ticksLeft, ctx)
		}
	}

	// Post-build deposits: carrying bees adjacent to a newly built hive deposit on this same turn.
	if len(builtSites) > 0 {
		for _, bee := range w.ourBees {
			if assigned[bee] {
				continue
			}
			e := w.entity[bee]
			if e == nil || !e.HasFlower {
				continue
			}
			adjNew := false
			for d := 0; d < 6; d++ {
				nb := w.adj[bee][d]
				if nb < 0 {
					continue
				}
				for _, bs := range builtSites {
					if nb == bs {
						adjNew = true
						break
					}
				}
				if adjNew {
					break
				}
			}
			if adjNew {
				assigned[bee] = true
				locked[bee] = true
				deposited[bee] = true
				effectiveBank++
				postBuildDeposits = append(postBuildDeposits, arena.Order{
					Type:   arena.FORAGE,
					Coords: w.coords[bee],
				})
				beeNote[bee] = "deposit (new hive)"
			}
		}
	}

	// Lookahead hold override: keep flagged bee stationary for 1 turn.
	if ov != nil && ov.holdBee >= 0 && ov.holdBee < w.n && !assigned[ov.holdBee] {
		assigned[ov.holdBee] = true
		locked[ov.holdBee] = true
		beeNote[ov.holdBee] = "lookahead hold"
	}

	// 3. Pickups: any unassigned empty bee already standing on a needed field forages immediately
	// (deferred to sLate if adjacent to a visible enemy bee so enemy cannot steal on the same turn).
	justPickedUp := make([]bool, w.n)
	for _, bee := range w.ourBees {
		if assigned[bee] {
			continue
		}
		e := w.entity[bee]
		if e == nil || e.HasFlower {
			continue
		}
		if remNeed[bee] > 0 {
			assigned[bee] = true
			locked[bee] = true
			justPickedUp[bee] = true
			remNeed[bee]--
			ord := arena.Order{
				Type:   arena.FORAGE,
				Coords: w.coords[bee],
			}
			if w.enemyActive && w.adjEnemy[bee] > 0 {
				lateOrders = append(lateOrders, taggedOrder{pri: 20.0, order: ord})
			} else {
				pickupOrders = append(pickupOrders, ord)
			}
			beeNote[bee] = fmt.Sprintf("forage %d,%d", w.coords[bee].Row, w.coords[bee].Col)
		}
	}

	// Pre-regrowth foresight: empty bee on a d=1 field at resources==1 holds 1 turn before regrowth.
	if w.rules.RegrowInterval > 0 && (w.turn+1)%w.rules.RegrowInterval == 0 {
		for _, bee := range w.ourBees {
			if assigned[bee] {
				continue
			}
			e := w.entity[bee]
			if e == nil || e.HasFlower {
				continue
			}
			if hiveDist[bee] == 1 && w.isField[bee] && w.resources[bee] == 1 {
				assigned[bee] = true
				locked[bee] = true
				beeNote[bee] = "wait regrow"
			}
		}
	}

	// Immediate snipe keeper in PvP: hard-lock an empty bee on an own d=1 res==1 field ONLY
	// if an enemy empty bee is within 2 steps; unthreatened anchoring uses Step 5 Kind 2 after loose sweep.
	if w.enemyActive && ctx != nil && ctx.ticksLeft > 0 && ctx.enemyEmptyDist != nil {
		for _, bee := range w.ourBees {
			if assigned[bee] {
				continue
			}
			e := w.entity[bee]
			if e == nil || e.HasFlower {
				continue
			}
			if hiveDist[bee] == 1 && w.isField[bee] && w.resources[bee] == 1 && ctx.isOwnField[bee] && ctx.enemyEmptyDist[bee] <= 2 {
				assigned[bee] = true
				locked[bee] = true
				beeNote[bee] = "keep root"
			}
		}
	}

	// Persistent d=1 harvester-aware return distance to prevent dock ping-pong.
	const (
		returnDetourCap    = 6
		minPersistentTurns = 3
		carryToSchedMaxEst = 5
		goalStickyBonus    = 0.65
	)
	var returnDist []int
	persistentBlock := make([]bool, w.n)
	hasPersistent := false
	for _, bee := range w.ourBees {
		if w.enemyActive && w.ourStay[bee] >= 2 {
			persistentBlock[bee] = true
			hasPersistent = true
			continue
		}
		if !locked[bee] || hiveDist[bee] != 1 {
			continue
		}
		turnsLocked := 0
		if justPickedUp[bee] {
			turnsLocked = 1 + 2*remNeed[bee]
		} else if remNeed[bee] > 0 {
			turnsLocked = 2 * remNeed[bee]
		}
		reqTurns := minPersistentTurns
		if w.enemyActive {
			reqTurns = 2
		}
		if turnsLocked >= reqTurns {
			persistentBlock[bee] = true
			hasPersistent = true
		}
	}
	if hasPersistent {
		returnDist = w.multiSourceBFSBlocked(allHivesNow, persistentBlock)
	}
	var dangerDist []int
	if w.enemyActive && len(w.enemyBees) > 0 {
		wallCost := 0
		if len(w.enemyWalls) > 0 {
			wallCost = 7
		}
		dangerDist = w.dangerReturnDist(allHivesNow, persistentBlock, wallCost)
	}
	retDistFor := func(bee int) ([]int, int, bool) {
		d := hiveDist[bee]
		distMap := hiveDist
		allowWalls := false
		if returnDist != nil {
			rd := returnDist[bee]
			if rd > 0 && (d < 0 || rd <= d+returnDetourCap) {
				distMap = returnDist
				d = rd
			}
		}
		if dangerDist != nil {
			dd := dangerDist[bee]
			baseD := d
			if baseD < 0 {
				baseD = 999
			}
			if dd > 0 && dd <= (baseD+4)*4 {
				distMap = dangerDist
				d = (dd + 3) / 4
				allowWalls = len(w.enemyWalls) > 0
			}
		}
		if d < 0 && wallPlan != nil && wallPlan.wallDist != nil && wallPlan.wallDist[bee] > 0 {
			distMap = wallPlan.wallDist
			d = wallPlan.wallDist[bee]
			allowWalls = true
		}
		return distMap, d, allowWalls
	}

	// Identify scheduled imminent hive sites for pre-migration & carrier hold/routing.
	type schedInfo struct {
		estBuild         int
		extraTripsNeeded int
		needForSite      int
	}
	scheduledSites := make(map[int]schedInfo, len(b.activeSites))
	var scheduledList []int
	reservedFunder := make(map[int]bool)
	if len(b.activeSites) > 0 {
		for k, s := range b.activeSites {
			estBuild, ok := siteEstBuild[s]
			if !ok || estBuild > 8 {
				continue
			}
			needForSite := (k+1)*int(w.rules.HiveCost) - effectiveBank
			if needForSite < 0 {
				needForSite = 0
			}
			type fundCand struct {
				bee int
				d   int
			}
			var inTime []fundCand
			for _, bee := range w.ourBees {
				if !assigned[bee] {
					if e := w.entity[bee]; e != nil && e.HasFlower {
						_, rd, _ := retDistFor(bee)
						if rd >= 2 && rd-1 <= estBuild {
							inTime = append(inTime, fundCand{bee: bee, d: rd})
						}
					}
				}
			}
			extra := needForSite - len(inTime)
			if extra < 0 {
				extra = 0
			}
			scheduledSites[s] = schedInfo{estBuild: estBuild, extraTripsNeeded: extra, needForSite: needForSite}
			scheduledList = append(scheduledList, s)
			if extra == 0 && needForSite > 0 && len(inTime) > 0 {
				sort.Slice(inTime, func(i, j int) bool {
					if inTime[i].d != inTime[j].d {
						return inTime[i].d < inTime[j].d
					}
					return inTime[i].bee < inTime[j].bee
				})
				limit := needForSite
				if limit > len(inTime) {
					limit = len(inTime)
				}
				for i := 0; i < limit; i++ {
					reservedFunder[inTime[i].bee] = true
				}
			}
		}
	}

	isDockRelayer := make([]bool, w.n)
	if w.enemyActive {
		for _, rb := range w.ourBees {
			re := w.entity[rb]
			if re == nil || re.HasFlower || hiveDist[rb] != 1 || assigned[rb] || justPickedUp[rb] || deposited[rb] || isBuilder[rb] || w.adjEnemy[rb] != 0 {
				continue
			}
			if w.isField[rb] && w.resources[rb] == 1 {
				isDockRelayer[rb] = true
			}
		}
	}
	claimedRelayer := make([]bool, w.n)

	// 4. Carrying bees (not adjacent to hive): hold adjacent to funded imminent hive,
	// route surplus carriers toward imminent funded hive if strictly faster, else return.
	var schedDistCache map[int][]int
	for _, bee := range w.ourBees {
		if assigned[bee] {
			continue
		}
		e := w.entity[bee]
		if e == nil || !e.HasFlower {
			continue
		}
		retDist, retD, allowW := retDistFor(bee)
		earlyPri := 0.0
		if w.enemyActive && w.adjEnemy[bee] > 0 {
			earlyPri = 9.0
		}
		if len(scheduledList) > 0 && !reservedFunder[bee] {
			hold := false
			for _, s := range scheduledList {
				info := scheduledSites[s]
				if info.extraTripsNeeded == 0 && info.estBuild <= 3 && (retD < 0 || retD > info.estBuild+2) {
					for d := 0; d < 6; d++ {
						if w.adj[bee][d] == s {
							hold = true
							break
						}
					}
					if hold {
						break
					}
				}
			}
			if hold {
				assigned[bee] = true
				locked[bee] = true
				beeNote[bee] = "wait new hive"
				continue
			}

			arrOld := 999
			if retD > 0 {
				arrOld = retD - 1
			}
			bestSite := -1
			bestArr := arrOld
			bestDSite := 999
			for _, s := range scheduledList {
				info := scheduledSites[s]
				if info.extraTripsNeeded != 0 || info.estBuild > carryToSchedMaxEst {
					continue
				}
				if schedDistCache == nil {
					schedDistCache = make(map[int][]int, len(scheduledList))
				}
				sd, ok := schedDistCache[s]
				if !ok {
					sd = w.distFromSource(s)
					schedDistCache[s] = sd
				}
				ds := sd[bee]
				if ds < 2 {
					continue
				}
				arrNew := ds - 1
				if info.estBuild > arrNew {
					arrNew = info.estBuild
				}
				if arrNew < bestArr || (arrNew == bestArr && bestSite >= 0 && (ds < bestDSite || (ds == bestDSite && s < bestSite))) {
					bestArr = arrNew
					bestSite = s
					bestDSite = ds
				}
			}
			if bestSite >= 0 {
				assigned[bee] = true
				intents = append(intents, moveIntent{
					from:     bee,
					goal:     -1,
					priority: 450 - bestDSite,
					dist:     schedDistCache[bestSite],
					role:     "return",
					earlyPri: earlyPri,
				})
				beeNote[bee] = fmt.Sprintf("to new hive %d,%d (d=%d)", w.coords[bestSite].Row, w.coords[bestSite].Col, bestDSite-1)
				continue
			}
		}
		if hiveDist[bee] == 2 && w.enemyActive && w.adjEnemy[bee] == 0 {
			hasFreeDock := false
			relayHex := -1
			for d := 0; d < 6; d++ {
				nb := w.adj[bee][d]
				if nb < 0 {
					continue
				}
				if hiveDist[nb] == 1 && !w.isBlockedForMove(nb) {
					ne := w.entity[nb]
					if ne == nil || (!locked[nb] && ne.Player == w.player) {
						hasFreeDock = true
						break
					}
				}
				if isDockRelayer[nb] && !claimedRelayer[nb] && relayHex < 0 {
					relayHex = nb
				}
			}
			if !hasFreeDock && relayHex >= 0 {
				assigned[bee] = true
				claimedRelayer[relayHex] = true
				beeNote[bee] = "relay wait"
				continue
			}
		}
		assigned[bee] = true
		intents = append(intents, moveIntent{
			from:       bee,
			goal:       -1,
			priority:   450 - retD,
			dist:       retDist,
			role:       "return",
			allowWalls: allowW,
			earlyPri:   earlyPri,
		})
		beeNote[bee] = fmt.Sprintf("return (d=%d)", retD-1)
	}

	// 5. Remaining empty bees: global assignment to needed fields.
	var idleBees []int
	for _, bee := range w.ourBees {
		if !assigned[bee] {
			idleBees = append(idleBees, bee)
		}
	}

	var activeFields []int
	fieldCap := make([]int, w.n)
	for _, fid := range w.fields {
		if remNeed[fid] > 0 {
			activeFields = append(activeFields, fid)
			dh := hiveDist[fid]
			if dh < 1 {
				dh = 1
			}
			capN := 1
			if dh == 2 {
				capN = 2
			} else if dh >= 3 {
				capN = min(3, (dh+1)/2+1)
			}
			if remNeed[fid] < capN {
				capN = remNeed[fid]
			}
			fieldCap[fid] = capN
		}
	}

	effHiveDist := hiveDist
	var imminentD1 []int
	if len(scheduledList) > 0 {
		effHiveDist = slices.Clone(hiveDist)
		imminentD1 = make([]int, w.n)
		for i := range imminentD1 {
			imminentD1[i] = -1
		}
		for _, s := range scheduledList {
			estBuild := scheduledSites[s].estBuild
			for _, fid := range activeFields {
				ds := w.distStatic(s, fid)
				if ds == 1 && (effHiveDist[fid] < 0 || ds < effHiveDist[fid]) {
					effHiveDist[fid] = 1
					imminentD1[fid] = estBuild
					if fieldCap[fid] > 1 {
						fieldCap[fid] = 1
					}
				} else if ds == 2 && estBuild <= 3 && (effHiveDist[fid] < 0 || ds < effHiveDist[fid]) {
					effHiveDist[fid] = 2
				}
			}
		}
	}

	var rawFromCache map[int][]int
	distForSource := func(src int) []int {
		if w.enemyActive && hasPersistent {
			return w.multiSourceBFSBlocked([]int{src}, persistentBlock)
		}
		return w.distFromSource(src)
	}
	getRawFromSource := func(src int) []int {
		if rawFromCache == nil {
			rawFromCache = make(map[int][]int)
		}
		if d, ok := rawFromCache[src]; ok {
			return d
		}
		d := w.distFromSource(src)
		rawFromCache[src] = d
		return d
	}

	useFieldDists := len(activeFields) <= len(idleBees)
	var fieldDists map[int][]int
	var beeDists [][]int
	if useFieldDists {
		fieldDists = make(map[int][]int, len(activeFields))
		for _, fid := range activeFields {
			fieldDists[fid] = distForSource(fid)
		}
	} else {
		beeDists = make([][]int, len(idleBees))
		for i, bee := range idleBees {
			beeDists[i] = distForSource(bee)
		}
	}

	migratingBee := make([]bool, len(idleBees))
	if len(scheduledList) > 0 && len(idleBees) > 0 {
		primaryInfo := scheduledSites[scheduledList[0]]
		if primaryInfo.extraTripsNeeded == 0 {
			for bi := range idleBees {
				migratingBee[bi] = true
			}
		} else {
			type fundCand struct {
				bi      int
				bee     int
				oldDrop int
			}
			cands := make([]fundCand, 0, len(idleBees))
			for bi, bee := range idleBees {
				bestDrop := 999
				for _, fid := range activeFields {
					if hiveDist[fid] < 1 {
						continue
					}
					var db int
					if useFieldDists {
						if !w.isBlockedForMove(fid) {
							db = fieldDists[fid][bee]
						}
					} else {
						db = beeDists[bi][fid]
					}
					if db > 0 {
						dt := db + hiveDist[fid] + 1
						if dt < bestDrop {
							bestDrop = dt
						}
					}
				}
				cands = append(cands, fundCand{bi: bi, bee: bee, oldDrop: bestDrop})
			}
			sort.Slice(cands, func(i, j int) bool {
				if cands[i].oldDrop != cands[j].oldDrop {
					return cands[i].oldDrop < cands[j].oldDrop
				}
				return cands[i].bee < cands[j].bee
			})
			keep := primaryInfo.extraTripsNeeded
			if keep > len(cands) {
				keep = len(cands)
			}
			for i := keep; i < len(cands); i++ {
				migratingBee[cands[i].bi] = true
			}
		}
	}
	if ov != nil && ov.forceMigBee >= 0 {
		for bi, bee := range idleBees {
			if bee == ov.forceMigBee {
				migratingBee[bi] = true
			}
		}
	}

	assignedToField := make([]int, w.n)
	for _, fid := range activeFields {
		if hiveDist[fid] == 1 && locked[fid] {
			assignedToField[fid] = fieldCap[fid]
		}
	}
	beeDone := make([]bool, len(idleBees))

	if ctx != nil {
		var guardFields []int
		for _, fid := range w.fields {
			if remNeed[fid] == 0 && ctx.guardVal[fid] > 0 {
				guardFields = append(guardFields, fid)
			}
		}
		guardDists := make(map[int][]int, len(guardFields))
		for _, fid := range guardFields {
			if !w.isBlockedForMove(fid) {
				guardDists[fid] = distForSource(fid)
			}
		}
		assignedGuard := make([]bool, w.n)
		assignedPost := make([]int, len(ctx.robPosts))
		assignedWall := make([]int, 0)
		if wallPlan != nil {
			assignedWall = make([]int, len(wallPlan.targets))
		}

		for range idleBees {
			bestBeeIdx := -1
			bestKind := 0 // 1=harvest, 2=guard, 3=rob, 4=wall
			bestTarget := -1
			bestRate := 0.015 // minimum useful task threshold

			for bi, bee := range idleBees {
				if beeDone[bi] {
					continue
				}
				// Kind 1: Harvest (loose own/neutral fields or strip enemy fields)
				for _, fid := range activeFields {
					if assignedToField[fid] >= fieldCap[fid] {
						continue
					}
					if ov != nil && ov.banFieldBee == bee && ov.banField == fid {
						continue
					}
					var dBee int
					if useFieldDists {
						if w.isBlockedForMove(fid) {
							continue
						}
						dBee = fieldDists[fid][bee]
						if dBee < 0 && w.enemyActive && hasPersistent {
							dBee = getRawFromSource(fid)[bee]
						}
					} else {
						dBee = beeDists[bi][fid]
						if dBee < 0 && w.enemyActive && hasPersistent {
							dBee = getRawFromSource(bee)[fid]
						}
					}
					if dBee <= 0 {
						continue
					}
					dHive := hiveDist[fid]
					estImm := -1
					if migratingBee[bi] {
						dHive = effHiveDist[fid]
						if imminentD1 != nil && imminentD1[fid] >= 0 {
							estImm = imminentD1[fid]
						}
					}
					if dHive < 0 {
						dHive = 20
					}
					flVal := 1.0
					if assignedToField[fid] == 0 && ctx.guardVal[fid] > 0 {
						flVal += math.Min(1.5, ctx.guardVal[fid]*2.0)
					}
					rt := float64(dBee + dHive + 1)
					if dHive == 1 {
						rt = float64(dBee + 2)
					}
					rate := flVal / math.Max(2.0, rt)
					if ctx.stripVal[fid] > 0 {
						denom := float64((dBee + 3) * (dBee + 3))
						rate += math.Min(1.2, (ctx.stripVal[fid]/denom)*math.Exp(-float64(dBee)*0.15))
					}
					if assignedToField[fid] > 0 {
						rate -= 0.14 * float64(assignedToField[fid])
					}
					if dHive == 1 && ctx.isOwnField[fid] && dBee <= 2 {
						rate += 0.06
					}
					if dHive == 2 && ctx.isOwnField[fid] {
						for d := 0; d < 6; d++ {
							if nb := w.adj[fid][d]; nb >= 0 && isDockRelayer[nb] {
								rate += 0.04
								break
							}
						}
					}
					if estImm >= 0 && dBee <= estImm+1 && assignedToField[fid] == 0 {
						rate += 0.25
					}
					if dBee == 1 && locked[fid] {
						rate -= 0.20
					}
					if b.prevGoal != nil {
						if prevF, ok := b.prevGoal[bee]; ok && prevF == fid {
							rate += 0.04
						}
					}
					if rate > bestRate+1e-9 || (math.Abs(rate-bestRate) <= 1e-9 && (bestBeeIdx < 0 || bee < idleBees[bestBeeIdx] || (bee == idleBees[bestBeeIdx] && bestKind == 1 && fid < bestTarget))) {
						bestRate = rate
						bestBeeIdx = bi
						bestKind = 1
						bestTarget = fid
					}
				}

				// Kind 2: Guard / anchor own live fields (including resources==1 root fields)
				for _, fid := range guardFields {
					if assignedGuard[fid] {
						continue
					}
					gd := guardDists[fid]
					if gd == nil {
						continue
					}
					dBee := gd[bee]
					if dBee < 0 && w.enemyActive && hasPersistent {
						dBee = getRawFromSource(fid)[bee]
					}
					if dBee < 0 {
						continue
					}
					rate := math.Min(1.5, ctx.guardVal[fid]*30.0/(30.0+float64(dBee)))
					if dBee == 0 {
						rate += 0.012
					}
					if rate > bestRate+1e-9 {
						bestRate = rate
						bestBeeIdx = bi
						bestKind = 2
						bestTarget = fid
					}
				}

				// Kind 3: Rob-camp enemy carrier lanes / parked enemy farmers
				for pi, rp := range ctx.robPosts {
					if assignedPost[pi] >= 2 {
						continue
					}
					dBee := rp.dist[bee]
					if dBee < 0 {
						continue
					}
					rate := (rp.val * math.Pow(0.45, float64(assignedPost[pi]))) / (1.0 + 0.14*float64(dBee))
					if dBee == 0 {
						rate += 0.04
					}
					if rate > bestRate+1e-9 {
						bestRate = rate
						bestBeeIdx = bi
						bestKind = 3
						bestTarget = pi
					}
				}

				// Kind 4: Break blocking enemy walls
				if wallPlan != nil {
					for wi, wb := range wallPlan.targets {
						if assignedWall[wi] >= 2 {
							continue
						}
						dBee := wb.dist[bee]
						if dBee <= 0 {
							continue
						}
						rate := (wb.val * math.Pow(0.55, float64(assignedWall[wi]))) / float64(max(3, dBee+6))
						if wb.urgent {
							rate += 2.0
						}
						if rate > bestRate+1e-9 {
							bestRate = rate
							bestBeeIdx = bi
							bestKind = 4
							bestTarget = wi
						}
					}
				}
			}

			if bestBeeIdx < 0 {
				break
			}
			beeDone[bestBeeIdx] = true
			bee := idleBees[bestBeeIdx]
			switch bestKind {
			case 1:
				fid := bestTarget
				assignedToField[fid]++
				assigned[bee] = true
				var dBest int
				if useFieldDists {
					dBest = fieldDists[fid][bee]
					if dBest < 0 && w.enemyActive && hasPersistent {
						dBest = getRawFromSource(fid)[bee]
					}
				} else {
					dBest = beeDists[bestBeeIdx][fid]
					if dBest < 0 && w.enemyActive && hasPersistent {
						dBest = getRawFromSource(bee)[fid]
					}
				}
				ep := 0.0
				if ctx.urgentGuard[fid] && dBest == 1 {
					ep = 11.0
				}
				if w.enemyActive && w.adjEnemy[bee] > 0 && ep < 4.0 {
					ep = 4.0
				}
				intents = append(intents, moveIntent{
					from:     bee,
					goal:     fid,
					priority: 200 - dBest,
					role:     "harvest",
					earlyPri: ep,
				})
				beeGoal[bee] = fid
				beeNote[bee] = fmt.Sprintf("to %d,%d (d=%d)", w.coords[fid].Row, w.coords[fid].Col, dBest)
			case 2:
				fid := bestTarget
				assignedGuard[fid] = true
				dBest := guardDists[fid][bee]
				if dBest < 0 && w.enemyActive && hasPersistent {
					dBest = getRawFromSource(fid)[bee]
				}
				if dBest == 0 {
					// Stay put to anchor/guard so idle attacks and relays can still fire.
					beeNote[bee] = "guard"
				} else {
					assigned[bee] = true
					ep := 0.0
					if ctx.urgentGuard[fid] && dBest == 1 {
						ep = 11.0
					}
					if w.enemyActive && w.adjEnemy[bee] > 0 && ep < 4.0 {
						ep = 4.0
					}
					intents = append(intents, moveIntent{
						from:     bee,
						goal:     fid,
						priority: 220 - dBest,
						dist:     guardDists[fid],
						role:     "harvest",
						earlyPri: ep,
					})
					beeGoal[bee] = fid
					beeNote[bee] = fmt.Sprintf("guard %d,%d (d=%d)", w.coords[fid].Row, w.coords[fid].Col, dBest)
				}
			case 3:
				pi := bestTarget
				rp := ctx.robPosts[pi]
				assignedPost[pi]++
				dBest := rp.dist[bee]
				if dBest == 0 {
					beeNote[bee] = "camp"
				} else {
					assigned[bee] = true
					ep := 0.0
					if w.enemyActive && w.adjEnemy[bee] > 0 {
						ep = 4.0
					}
					intents = append(intents, moveIntent{
						from:     bee,
						goal:     rp.hex,
						priority: 180 - dBest,
						dist:     rp.dist,
						role:     "harvest",
						earlyPri: ep,
					})
					beeGoal[bee] = rp.hex
					beeNote[bee] = fmt.Sprintf("rob %d,%d (d=%d)", w.coords[rp.hex].Row, w.coords[rp.hex].Col, dBest)
				}
			case 4:
				wi := bestTarget
				wb := wallPlan.targets[wi]
				assignedWall[wi]++
				assigned[bee] = true
				dBest := wb.dist[bee]
				ep := 0.0
				if w.enemyActive && w.adjEnemy[bee] > 0 {
					ep = 4.0
				}
				intents = append(intents, moveIntent{
					from:       bee,
					goal:       wb.hex,
					priority:   260 - dBest,
					dist:       wb.dist,
					role:       "break",
					allowWalls: true,
					earlyPri:   ep,
				})
				beeGoal[bee] = wb.hex
				beeNote[bee] = fmt.Sprintf("break %d,%d (d=%d)", w.coords[wb.hex].Row, w.coords[wb.hex].Col, dBest)
			}
		}
	} else {
		urgencyScale := 0.0
		if numBees >= 8 {
			urgencyScale = b.cfg.UrgencyScale * 0.5
		}
		if numBees >= 14 {
			urgencyScale = b.cfg.UrgencyScale
		}
		lateMakespan := remFields > 0 && remFields <= len(idleBees)+2 && numBees >= 8

		for range idleBees {
			bestBeeIdx := -1
			bestField := -1
			bestCost := math.Inf(1)

			for bi, bee := range idleBees {
				if beeDone[bi] {
					continue
				}
				for _, fid := range activeFields {
					if assignedToField[fid] >= fieldCap[fid] {
						continue
					}
					if ov != nil && ov.banFieldBee == bee && ov.banField == fid {
						continue
					}
					var dBee int
					if useFieldDists {
						if w.isBlockedForMove(fid) {
							continue
						}
						dBee = fieldDists[fid][bee]
						if dBee < 0 && w.enemyActive && hasPersistent {
							dBee = getRawFromSource(fid)[bee]
						}
					} else {
						dBee = beeDists[bi][fid]
						if dBee < 0 && w.enemyActive && hasPersistent {
							dBee = getRawFromSource(bee)[fid]
						}
					}
					if dBee <= 0 {
						continue
					}
					dHive := hiveDist[fid]
					isImminentD1 := false
					estImminent := -1
					if migratingBee[bi] {
						dHive = effHiveDist[fid]
						if imminentD1 != nil && imminentD1[fid] >= 0 {
							isImminentD1 = true
							estImminent = imminentD1[fid]
						}
					}
					if dHive < 0 {
						dHive = 20
					}
					remAfter := remNeed[fid] - assignedToField[fid]

					var cost float64
					if lateMakespan {
						// Prioritize hardest/farthest straggler fields first so closest bees take them!
						work := float64(remAfter*dHive) + 0.5*float64(dHive)
						cost = float64(dBee) - 0.85*math.Min(work, 30.0) + 3.0*float64(assignedToField[fid])
					} else {
						dhw := 0.65
						if numHives == 1 && b.cfg.OpeningDHiveW > 0 {
							dhw = b.cfg.OpeningDHiveW
						}
						cost = float64(dBee) + dhw*float64(dHive)
						if assignedToField[fid] > 0 {
							cost += 2.5 * float64(assignedToField[fid])
						}
						if b.cfg.D1Bonus > 0 && dHive == 1 && assignedToField[fid] == 0 && !locked[fid] && dBee <= 8 && remNeed[fid] >= 3 {
							cost -= b.cfg.D1Bonus
						}
						if isImminentD1 && dBee <= estImminent+1 && assignedToField[fid] == 0 {
							cost -= 6.0
						}
						if urgencyScale > 0 && remAfter > 0 {
							work := float64(remAfter * dHive)
							cost -= urgencyScale * math.Min(work, 45.0)
						}
						if w.rules.RegrowInterval > 0 && w.turn < w.rules.RegrowInterval &&
							w.resources[fid] == w.rules.FieldFlowers && dBee <= 4 {
							cost -= 0.8
						}
					}

					if dBee == 1 && locked[fid] {
						cost += 3.5
					}
					if isImminentD1 {
						if waitDelay := estImminent - 1 - dBee; waitDelay > 0 {
							cost += 0.6 * float64(waitDelay)
						}
					}
					if b.prevGoal != nil {
						if prevF, ok := b.prevGoal[bee]; ok && prevF == fid {
							cost -= goalStickyBonus
						}
					}

					if cost < bestCost-1e-9 ||
						(math.Abs(cost-bestCost) <= 1e-9 && (bestBeeIdx < 0 || bee < idleBees[bestBeeIdx] || (bee == idleBees[bestBeeIdx] && fid < bestField))) {
						bestCost = cost
						bestBeeIdx = bi
						bestField = fid
					}
				}
			}

			if bestBeeIdx < 0 {
				break
			}
			beeDone[bestBeeIdx] = true
			assignedToField[bestField]++
			bee := idleBees[bestBeeIdx]
			assigned[bee] = true

			var dBest int
			if useFieldDists {
				dBest = fieldDists[bestField][bee]
			} else {
				dBest = beeDists[bestBeeIdx][bestField]
			}

			intents = append(intents, moveIntent{
				from:     bee,
				goal:     bestField,
				priority: 200 - dBest,
				role:     "harvest",
			})
			beeGoal[bee] = bestField
			beeNote[bee] = fmt.Sprintf("to %d,%d (d=%d)", w.coords[bestField].Row, w.coords[bestField].Col, dBest)
		}
	}

	// Surplus unassigned bees: step off hive docks and needed fields so they never block traffic!
	for bi, bee := range idleBees {
		if !beeDone[bi] {
			if hiveDist[bee] == 1 || remNeed[bee] > 0 {
				intents = append(intents, moveIntent{
					from:     bee,
					goal:     -2,
					priority: 10,
					dist:     hiveDist,
					role:     "park",
				})
				beeNote[bee] = "clear dock"
			} else {
				beeNote[bee] = "idle"
			}
		}
	}

	// Fill in goal distance maps for harvest intents (cached per goal hex).
	var goalDistCache map[int][]int
	if useFieldDists {
		goalDistCache = fieldDists
	} else {
		goalDistCache = make(map[int][]int)
	}
	for i := range intents {
		if intents[i].dist == nil && intents[i].goal >= 0 {
			g := intents[i].goal
			d, ok := goalDistCache[g]
			if !ok {
				d = distForSource(g)
				goalDistCache[g] = d
			}
			if d[intents[i].from] < 0 {
				d = getRawFromSource(g)
			}
			intents[i].dist = d
		} else if intents[i].dist != nil && intents[i].goal >= 0 && intents[i].dist[intents[i].from] < 0 && w.enemyActive && hasPersistent {
			intents[i].dist = getRawFromSource(intents[i].goal)
		}
	}

	// 6. Cooperative push-based collision-free move resolution & topological sorting.
	banStepBee, banStepHex := -1, -1
	if ov != nil {
		banStepBee = ov.banStepBee
		banStepHex = ov.banStepHex
	}
	normalMoveOrders, postOccupied, chosenTarget, earlyMoveTagged := b.resolveMoves(intents, locked, remNeed, banStepBee, banStepHex)
	earlyOrders = append(earlyOrders, earlyMoveTagged...)

	moved := make([]bool, w.n)
	attackedWall := make([]bool, w.n)
	destHex := make([]int, w.n)
	for i := range destHex {
		destHex[i] = -1
	}
	for from, to := range chosenTarget {
		if te := w.entity[to]; te != nil && te.Type == arena.WALL && te.Player != w.player {
			attackedWall[from] = true
			continue // wall attack leaves bee stationary on from
		}
		moved[from] = true
		destHex[from] = to
	}

	holding := make([]bool, w.n)
	acted := make([]bool, w.n)
	for _, bee := range w.ourBees {
		n := beeNote[bee]
		if locked[bee] && (strings.HasPrefix(n, "wait") || n == "lookahead hold") {
			holding[bee] = true
		}
		if deposited[bee] || justPickedUp[bee] || moved[bee] || attackedWall[bee] || n == "steal" || strings.HasPrefix(n, "build hive") {
			acted[bee] = true
		}
	}

	var inlineRelays map[int]arena.Order
	if w.enemyActive {
		var earlyRelays []taggedOrder
		earlyRelays, inlineRelays = planRelays(w, hiveDist, acted, moved, justPickedUp, deposited, holding, isBuilder, destHex, beeNote)
		earlyOrders = append(earlyOrders, earlyRelays...)

		idleEarly, idleLate := planIdleAttacks(w, acted, locked, beeNote)
		earlyOrders = append(earlyOrders, idleEarly...)
		lateOrders = append(lateOrders, idleLate...)
	}

	for _, s := range builtSites {
		postOccupied[s] = true
	}
	nextPrevGoal := make(map[int]int, len(beeGoal))
	for _, bee := range w.ourBees {
		if g, ok := beeGoal[bee]; ok && g >= 0 && !isBuilder[bee] {
			destPos := bee
			if to := destHex[bee]; to >= 0 {
				destPos = to
			}
			nextPrevGoal[destPos] = g
		}
	}
	b.prevGoal = nextPrevGoal

	// 7. Spawning: runs AFTER moves so vacated adjacent hexes can be spawned onto THIS SAME TURN.
	var spawnOrders []arena.Order
	var spawnedHexes []int
	availBank := effectiveBank - hiveReserve
	turnsLeftSpawn := 1000 - int(w.turn)
	if w.rules.MaxTurns > 0 {
		turnsLeftSpawn = int(w.rules.MaxTurns) - int(w.turn)
	}
	pvpSpawnOK := w.enemyActive && ctx != nil && turnsLeftSpawn > 120 &&
		(totalNeed > 0 || ctx.ownLiveFields > 0 || len(ctx.robPosts) > 0 || (wallPlan != nil && len(wallPlan.targets) > 0))
	if ((!w.enemyActive && totalNeed > 0) || pvpSpawnOK) && availBank >= int(w.rules.BeeCost) {
		spawnOrders, spawnedHexes = b.planSpawns(availBank, hiveDist, remNeed, postOccupied, totalNeed, remFields, builtSites, ctx, wallPlan)
	}

	// 8. Newborn same-turn actions: newly spawned bees have not acted yet in ProcessOrders.
	var newbornOrders []arena.Order
	orderLimit := 2*(len(w.ourBees)+len(w.ourHives)) + 16
	if len(spawnedHexes) > 0 {
		isBuiltSite := make(map[int]bool, len(builtSites))
		for _, bs := range builtSites {
			isBuiltSite[bs] = true
		}
		curOrders := len(earlyOrders) + len(depositOrders) + len(buildOrders) + len(postBuildDeposits) + len(pickupOrders) + len(normalMoveOrders) + len(spawnOrders) + len(inlineRelays) + len(lateOrders)
		for _, nb := range spawnedHexes {
			if curOrders >= orderLimit {
				break
			}
			if remNeed[nb] > 0 {
				newbornOrders = append(newbornOrders, arena.Order{
					Type:   arena.FORAGE,
					Coords: w.coords[nb],
				})
				remNeed[nb]--
				curOrders++
				continue
			}

			curMinF := 1000
			for _, fid := range w.fields {
				if remNeed[fid] <= 0 {
					continue
				}
				df := w.distStatic(nb, fid)
				if df > 0 && df < curMinF {
					curMinF = df
				}
			}

			bestNext := -1
			bestDir := arena.E
			bestMinF := 1000
			bestExits := 0
			bestScore := math.Inf(-1)
			for d := 0; d < 6; d++ {
				next := w.adj[nb][d]
				if next < 0 || postOccupied[next] || w.isBlockedForMove(next) || isBuiltSite[next] {
					continue
				}
				exits := 0
				for d2 := 0; d2 < 6; d2++ {
					v := w.adj[next][d2]
					if v >= 0 && !w.isBlockedForMove(v) && !isBuiltSite[v] {
						exits++
					}
				}
				minF := 1000
				invSum := 0.0
				for _, fid := range w.fields {
					if remNeed[fid] <= 0 {
						continue
					}
					if fid == next {
						minF = 0
						invSum += float64(remNeed[fid]) * 2.0
						continue
					}
					df := w.distStatic(next, fid)
					if df > 0 {
						if df < minF {
							minF = df
						}
						invSum += float64(remNeed[fid]) / float64(df*df)
					}
				}
				if !(minF < curMinF || (minF == curMinF && remNeed[next] > 0) || (exits >= 2 && hiveDist[nb] == 1 && hiveDist[next] > 1)) {
					continue
				}
				sc := -float64(minF) + 0.02*invSum
				if remNeed[next] > 0 {
					sc += 1.5
				}
				if exits == 0 {
					sc -= 500.0
				} else if exits == 1 {
					sc -= 2.0
				}
				if sc > bestScore+1e-9 || (math.Abs(sc-bestScore) <= 1e-9 && (bestNext < 0 || next < bestNext)) {
					bestScore = sc
					bestNext = next
					bestDir = allDirs[d]
					bestMinF = minF
					bestExits = exits
				}
			}
			_ = bestMinF
			_ = bestExits
			if bestNext >= 0 {
				postOccupied[nb] = false
				postOccupied[bestNext] = true
				newbornOrders = append(newbornOrders, arena.Order{
					Type:      arena.MOVE,
					Coords:    w.coords[nb],
					Direction: bestDir,
				})
				curOrders++
			}
		}
	}

	// Assemble orders in 3-band execution order:
	// [sEarly (desc pri) -> Deposits -> BuildHive -> PostBuildDeposits -> Pickups -> NormalMoves -> Spawns -> Newborns]
	//   (+ inline relay ATTACK right after each donor's MOVE/FORAGE)
	// -> Padding (only if len(lateOrders)>0) -> sLate (asc pri).
	sort.SliceStable(earlyOrders, func(i, j int) bool {
		if earlyOrders[i].pri != earlyOrders[j].pri {
			return earlyOrders[i].pri > earlyOrders[j].pri
		}
		return false
	})
	sort.SliceStable(lateOrders, func(i, j int) bool {
		if lateOrders[i].pri != lateOrders[j].pri {
			return lateOrders[i].pri < lateOrders[j].pri
		}
		return false
	})

	orders := make([]arena.Order, 0, orderLimit)
	appendWithRelay := func(o arena.Order) {
		if len(orders) >= orderLimit {
			return
		}
		orders = append(orders, o)
		cur := o
		for len(inlineRelays) > 0 && len(orders) < orderLimit {
			if id, ok := w.coordID[cur.Coords]; ok {
				if rel, hasR := inlineRelays[id]; hasR {
					delete(inlineRelays, id)
					orders = append(orders, rel)
					cur = rel
					continue
				}
			}
			break
		}
	}
	for _, eo := range earlyOrders {
		appendWithRelay(eo.order)
	}
	for _, o := range depositOrders {
		appendWithRelay(o)
	}
	for _, o := range buildOrders {
		appendWithRelay(o)
	}
	for _, o := range postBuildDeposits {
		appendWithRelay(o)
	}
	for _, o := range pickupOrders {
		appendWithRelay(o)
	}
	for _, o := range normalMoveOrders {
		appendWithRelay(o)
	}
	for _, o := range spawnOrders {
		appendWithRelay(o)
	}
	for _, o := range newbornOrders {
		appendWithRelay(o)
	}
	if len(lateOrders) > 0 && len(w.ourHives) > 0 {
		keepLate := len(lateOrders)
		if len(orders)+keepLate > orderLimit {
			keepLate = orderLimit - len(orders)
		}
		if keepLate > 0 {
			pad := orderLimit - len(orders) - keepLate
			if pad > 0 {
				dummy := arena.Order{Type: arena.MOVE, Coords: w.coords[w.ourHives[0]], Direction: arena.E}
				for i := 0; i < pad; i++ {
					orders = append(orders, dummy)
				}
			}
			for i := 0; i < keepLate; i++ {
				orders = append(orders, lateOrders[i].order)
			}
		}
	}

	holdingMap := make(map[int]bool)
	for _, bee := range w.ourBees {
		if holding[bee] {
			holdingMap[bee] = true
		}
	}
	return orders, thinkMeta{
		beeGoal:   beeGoal,
		firstStep: chosenTarget,
		holding:   holdingMap,
		totalNeed: totalNeed,
		remFields: remFields,
		beeNote:   beeNote,
	}
}

// resolveMoves resolves all bee movements cooperatively with push-aside and a fallback
// detour BFS whenever the shortest path is blocked by an unpushable/locked bee (such as
// a bee trapped in a dead-end pocket), then topologically sorts MOVE orders (and wall attacks).
func (b *Bot) resolveMoves(intents []moveIntent, locked []bool, remNeed []int, banStepBee, banStepHex int) ([]arena.Order, []bool, map[int]int, []taggedOrder) {
	w := b.w

	sort.Slice(intents, func(i, j int) bool {
		if intents[i].priority != intents[j].priority {
			return intents[i].priority > intents[j].priority
		}
		return intents[i].from < intents[j].from
	})

	intentByHex := make(map[int]moveIntent, len(intents))
	for _, it := range intents {
		intentByHex[it.from] = it
	}

	occupant := make([]bool, w.n)
	for _, bee := range w.ourBees {
		occupant[bee] = true
	}

	resolved := make([]bool, w.n)
	dest := make([]int, w.n)
	claimed := make([]int, w.n)
	unpushable := make([]bool, w.n)
	for i := 0; i < w.n; i++ {
		dest[i] = -1
		claimed[i] = -1
	}

	for _, bee := range w.ourBees {
		if locked[bee] {
			resolved[bee] = true
			dest[bee] = bee
			claimed[bee] = bee
			unpushable[bee] = true
		}
	}

	var pushOut func(u int, avoidHex int, inStack []bool) bool
	pushOut = func(u int, avoidHex int, inStack []bool) bool {
		if locked[u] || inStack[u] || unpushable[u] {
			return false
		}
		if resolved[u] {
			return dest[u] != u
		}
		inStack[u] = true
		defer func() { inStack[u] = false }()

		it, hasIntent := intentByHex[u]

		type cand struct {
			to       int
			distRank int
			occRank  int // 0=empty, 1=already leaving, 2=pushable bee
		}
		var cands []cand
		for d := 0; d < 6; d++ {
			v := w.adj[u][d]
			if v < 0 || v == avoidHex || (u == banStepBee && v == banStepHex) || w.isBlockedForMove(v) || claimed[v] >= 0 {
				continue
			}
			occRank := 0
			if occupant[v] {
				if locked[v] || inStack[v] || unpushable[v] {
					continue
				}
				if resolved[v] {
					if dest[v] == v {
						continue
					}
					occRank = 1
				} else {
					occRank = 2
				}
			}
			dr := 0
			if hasIntent && it.dist != nil && it.goal != -2 {
				if it.dist[v] >= 0 {
					dr = it.dist[v]
				} else {
					dr = 999
				}
			} else if hasIntent && it.goal == -2 {
				if it.dist[v] > 1 {
					dr = 0
				} else {
					dr = 5
				}
			}
			cands = append(cands, cand{to: v, distRank: dr, occRank: occRank})
		}

		sort.Slice(cands, func(i, j int) bool {
			if cands[i].occRank != cands[j].occRank {
				return cands[i].occRank < cands[j].occRank
			}
			if cands[i].distRank != cands[j].distRank {
				return cands[i].distRank < cands[j].distRank
			}
			return cands[i].to < cands[j].to
		})

		for _, c := range cands {
			if c.occRank == 2 {
				if !pushOut(c.to, u, inStack) {
					continue
				}
			}
			if claimed[c.to] >= 0 {
				continue
			}
			resolved[u] = true
			dest[u] = c.to
			claimed[c.to] = u
			return true
		}
		return false
	}

	distBuf := w.bfsDistBuf
	distBufInited := false
	ensureDistBuf := func() {
		if !distBufInited {
			for i := 0; i < w.n; i++ {
				distBuf[i] = -1
			}
			distBufInited = true
		}
	}

	fallbackNextStep := func(u int, it moveIntent) int {
		if it.goal >= 0 && (locked[it.goal] || unpushable[it.goal] || (resolved[it.goal] && dest[it.goal] == it.goal)) {
			return -1
		}
		ensureDistBuf()
		dist := distBuf
		parent := w.bfsParentBuf
		q := w.bfsQueueBuf
		head, tail := 0, 0
		dist[u] = 0
		parent[u] = -1
		q[tail] = u
		tail++

		hasZeroNb := func(distArr []int, hex int) bool {
			for d := 0; d < 6; d++ {
				nb := w.adj[hex][d]
				if nb >= 0 && distArr[nb] == 0 {
					return true
				}
			}
			return false
		}
		targetHit := -1
		for head < tail {
			cur := q[head]
			head++
			if cur != u {
				if (it.goal == -1 && hasZeroNb(it.dist, cur)) || cur == it.goal {
					targetHit = cur
					break
				}
			}
			du := dist[cur] + 1
			for d := 0; d < 6; d++ {
				v := w.adj[cur][d]
				if v < 0 || dist[v] >= 0 {
					continue
				}
				isEnemyWall := w.entity[v] != nil && w.entity[v].Type == arena.WALL && w.entity[v].Player != w.player
				if w.isBlockedForMove(v) && !(it.allowWalls && isEnemyWall) {
					continue
				}
				if cur == u {
					if (cur == banStepBee && v == banStepHex) || claimed[v] >= 0 || locked[v] || unpushable[v] {
						continue
					}
					if resolved[v] && dest[v] == v {
						continue
					}
				} else {
					if locked[v] || unpushable[v] || (resolved[v] && dest[v] == v) {
						continue
					}
				}
				dist[v] = du
				parent[v] = cur
				q[tail] = v
				tail++
			}
		}
		step := -1
		if targetHit >= 0 {
			s := targetHit
			for parent[s] != u && parent[s] >= 0 {
				s = parent[s]
			}
			if parent[s] == u {
				step = s
			}
		}
		for i := 0; i < tail; i++ {
			dist[q[i]] = -1
		}
		return step
	}

	inStack := make([]bool, w.n)

	for _, it := range intents {
		u := it.from
		if resolved[u] {
			continue
		}

		if it.goal == -2 {
			bestV := -1
			for d := 0; d < 6; d++ {
				v := w.adj[u][d]
				if v < 0 || w.isBlockedForMove(v) || claimed[v] >= 0 || occupant[v] {
					continue
				}
				if it.dist[v] > 1 && (bestV < 0 || v < bestV) {
					bestV = v
				}
			}
			resolved[u] = true
			if bestV >= 0 {
				dest[u] = bestV
				claimed[bestV] = u
			} else {
				dest[u] = u
				claimed[u] = u
			}
			continue
		}

		curD := it.dist[u]
		if curD < 0 {
			resolved[u] = true
			dest[u] = u
			claimed[u] = u
			continue
		}

		type stepCand struct {
			to       int
			newD     int
			occRank  int
			fieldTie int
		}
		waitOnLockedGoal := it.role == "harvest" && curD == 1 && it.goal >= 0 && locked[it.goal]
		var cands []stepCand
		for d := 0; d < 6; d++ {
			v := w.adj[u][d]
			if v < 0 || (u == banStepBee && v == banStepHex) {
				continue
			}
			isEnemyWall := w.entity[v] != nil && w.entity[v].Type == arena.WALL && w.entity[v].Player != w.player
			if (w.isBlockedForMove(v) && !(it.allowWalls && isEnemyWall)) || claimed[v] >= 0 {
				continue
			}
			nd := it.dist[v]
			if nd < 0 || nd > curD || (waitOnLockedGoal && nd == curD) {
				continue
			}
			occRank := 0
			if occupant[v] {
				if locked[v] || unpushable[v] {
					continue
				}
				if resolved[v] {
					if dest[v] == v || dest[v] == u {
						continue
					}
					occRank = 1
				} else {
					occRank = 2
				}
			} else if isEnemyWall {
				occRank = 1
			}
			ft := 1
			if it.goal == -1 && nd > 0 && remNeed[v] > 0 {
				isDock := false
				for d2 := 0; d2 < 6; d2++ {
					if nb2 := w.adj[v][d2]; nb2 >= 0 && it.dist[nb2] == 0 {
						isDock = true
						break
					}
				}
				if isDock {
					ft = 0
				}
			}
			cands = append(cands, stepCand{to: v, newD: nd, occRank: occRank, fieldTie: ft})
		}

		sort.Slice(cands, func(i, j int) bool {
			if cands[i].newD != cands[j].newD {
				return cands[i].newD < cands[j].newD
			}
			if cands[i].fieldTie != cands[j].fieldTie {
				return cands[i].fieldTie < cands[j].fieldTie
			}
			if cands[i].occRank != cands[j].occRank {
				return cands[i].occRank < cands[j].occRank
			}
			return cands[i].to < cands[j].to
		})

		picked := -1
		inStack[u] = true
		tryCands := func(maxD int) {
			for _, c := range cands {
				if c.newD > maxD {
					break
				}
				if c.occRank == 2 {
					if !pushOut(c.to, u, inStack) {
						unpushable[c.to] = true
						continue
					}
				}
				if claimed[c.to] >= 0 {
					continue
				}
				picked = c.to
				return
			}
		}
		useBFSFirst := !waitOnLockedGoal && (it.role == "return" || it.role == "build" || it.role == "harvest")
		if useBFSFirst {
			tryCands(curD - 1)
			if picked < 0 {
				if step := fallbackNextStep(u, it); step >= 0 && claimed[step] < 0 {
					if !occupant[step] || (resolved[step] && dest[step] != step && dest[step] != u) {
						picked = step
					} else if occupant[step] && !resolved[step] && pushOut(step, u, inStack) && claimed[step] < 0 {
						picked = step
					}
				}
			}
			if picked < 0 {
				tryCands(curD)
			}
		} else {
			tryCands(curD)
		}
		inStack[u] = false

		resolved[u] = true
		if picked >= 0 {
			dest[u] = picked
			claimed[picked] = u
		} else {
			dest[u] = u
			claimed[u] = u
			unpushable[u] = true
		}
	}

	chosenTarget := make(map[int]int, len(intents))
	for _, bee := range w.ourBees {
		if resolved[bee] && dest[bee] >= 0 && dest[bee] != bee {
			chosenTarget[bee] = dest[bee]
		}
	}

	state := make(map[int]int, len(chosenTarget))
	movers := make([]int, 0, len(chosenTarget))
	for u := range chosenTarget {
		movers = append(movers, u)
	}
	sort.Ints(movers)

	var ordered []int
	var dfs func(u int) bool
	dfs = func(u int) bool {
		state[u] = 1
		to, ok := chosenTarget[u]
		if !ok {
			state[u] = 2
			return true
		}
		if _, toMoves := chosenTarget[to]; toMoves {
			if state[to] == 1 {
				delete(chosenTarget, u)
				state[u] = 2
				return false
			}
			if state[to] == 0 {
				if !dfs(to) {
					if _, stillMoves := chosenTarget[to]; !stillMoves {
						delete(chosenTarget, u)
						state[u] = 2
						return false
					}
				}
			}
		}
		state[u] = 2
		ordered = append(ordered, u)
		return true
	}

	for _, u := range movers {
		if state[u] == 0 {
			dfs(u)
		}
	}

	// Propagate sEarly move priority downstream through dependency chains so blockers vacate first.
	earlyPri := make(map[int]float64)
	for _, u := range ordered {
		if it, ok := intentByHex[u]; ok && it.earlyPri > 0 {
			earlyPri[u] = it.earlyPri
		}
	}
	if len(earlyPri) > 0 {
		for i := len(ordered) - 1; i >= 0; i-- {
			u := ordered[i]
			if p := earlyPri[u]; p > 0 {
				if to, ok := chosenTarget[u]; ok {
					if _, toMoves := chosenTarget[to]; toMoves && earlyPri[to] < p+0.01 {
						earlyPri[to] = p + 0.01
					}
				}
			}
		}
	}

	orders := make([]arena.Order, 0, len(ordered))
	var earlyMoves []taggedOrder
	for _, u := range ordered {
		to, ok := chosenTarget[u]
		if !ok {
			continue
		}
		dir, ok := w.dirBetween(u, to)
		if !ok {
			continue
		}
		if te := w.entity[to]; te != nil && te.Type == arena.WALL && te.Player != w.player {
			orders = append(orders, arena.Order{
				Type:      arena.ATTACK,
				Coords:    w.coords[u],
				Direction: dir,
			})
			continue
		}
		ord := arena.Order{
			Type:      arena.MOVE,
			Coords:    w.coords[u],
			Direction: dir,
		}
		if ep := earlyPri[u]; ep > 0 {
			earlyMoves = append(earlyMoves, taggedOrder{pri: ep, order: ord})
		} else {
			orders = append(orders, ord)
		}
	}

	postOcc := make([]bool, w.n)
	for i := 0; i < w.n; i++ {
		if w.isBlockedForMove(i) {
			postOcc[i] = true
		}
	}
	for _, bee := range w.ourBees {
		if to, ok := chosenTarget[bee]; ok {
			if te := w.entity[to]; te != nil && te.Type == arena.WALL && te.Player != w.player {
				postOcc[bee] = true
			} else {
				postOcc[to] = true
			}
		} else {
			postOcc[bee] = true
		}
	}

	return orders, postOcc, chosenTarget, earlyMoves
}

// planSpawns chooses which hives spawn bees and onto which adjacent hexes,
// avoiding spawning into dead-end empty pockets and capping spawns by local demand.
func (b *Bot) planSpawns(availBank int, hiveDist []int, remNeed []int, postOcc []bool, totalNeed int, remFields int, builtSites []int, ctx *pvpContext, wallPlan *wallBreakPlan) ([]arena.Order, []int) {
	w := b.w
	beeCost := int(w.rules.BeeCost)

	allHives := w.ourHives
	isBuiltSite := make(map[int]bool)
	if len(builtSites) > 0 {
		allHives = append(slices.Clone(w.ourHives), builtSites...)
		for _, bs := range builtSites {
			isBuiltSite[bs] = true
		}
	}

	if availBank < beeCost || len(allHives) == 0 {
		return nil, nil
	}

	maxTotalBees := min(len(w.fields)+12, max(12, remFields*2+5))
	turnsLeft := 1000 - int(w.turn)
	if w.rules.MaxTurns > 0 {
		turnsLeft = int(w.rules.MaxTurns) - int(w.turn)
	}
	isThreatenedRoot := func(fid int) bool {
		if ctx == nil {
			return false
		}
		if ctx.enemyEmptyDist != nil && ctx.enemyEmptyDist[fid] <= 7 {
			return true
		}
		return ctx.enemyHiveDist != nil && ctx.enemyHiveDist[fid] >= 0 && ctx.enemyHiveDist[fid] <= 6
	}

	if ctx == nil {
		if totalNeed < maxTotalBees {
			maxTotalBees = totalNeed
		}
	} else {
		ownRootLive := 0
		threatenedRoots := 0
		for _, fid := range w.fields {
			if !ctx.isOwnField[fid] || w.resources[fid] == 0 {
				continue
			}
			isRoot := false
			for _, h := range allHives {
				if w.distStatic(h, fid) == 1 {
					isRoot = true
					break
				}
			}
			if isRoot {
				ownRootLive++
				if isThreatenedRoot(fid) {
					threatenedRoots++
				}
			}
		}
		rootKeepNeed := min(ownRootLive, len(allHives)+(ownRootLive+3)/4)
		if ctx.ticksLeft >= 8 {
			rootKeepNeed = ownRootLive
		}
		_ = isThreatenedRoot
		looseWorkers := 0
		if totalNeed > 0 {
			looseWorkers = min(22, (totalNeed+9)/10+min(4, remFields/4))
		}
		raidSlots := 0
		paybackWin := float64(min(300, max(0, turnsLeft-20)))
		for _, rp := range ctx.robPosts {
			if rp.val*paybackWin >= 7.2 {
				raidSlots++
				if raidSlots >= 8 {
					break
				}
			}
		}
		wallSlots := 0
		if wallPlan != nil && len(wallPlan.targets) > 0 {
			wallSlots = min(2, len(wallPlan.targets))
		}
		pvpCap := rootKeepNeed + looseWorkers + raidSlots + wallSlots
		maxCap := min(44, len(w.fields)+8)
		if pvpCap > maxCap {
			pvpCap = maxCap
		}
		maxTotalBees = pvpCap
	}
	curBees := len(w.ourBees)

	localBees := make([]int, len(allHives))
	for _, bee := range w.ourBees {
		bestH := -1
		bestD := math.MaxInt
		for hi, h := range allHives {
			d := w.distStatic(h, bee)
			if d >= 0 && d < bestD {
				bestD = d
				bestH = hi
			}
		}
		if bestH >= 0 {
			localBees[bestH]++
		}
	}

	localWork := make([]float64, len(allHives))
	localNeed := make([]int, len(allHives))
	hasFreeAdjField := make([]bool, len(allHives))

	for _, fid := range w.fields {
		hasPvPDemand := ctx != nil && ((ctx.isOwnField[fid] && w.resources[fid] >= 1 && ctx.ticksLeft >= 8) || ctx.stripVal[fid] > 0)
		if remNeed[fid] <= 0 && !hasPvPDemand {
			continue
		}
		bestH := -1
		bestD := math.MaxInt
		for hi, h := range allHives {
			d := w.distStatic(h, fid)
			if d >= 0 && d < bestD {
				bestD = d
				bestH = hi
			}
		}
		if bestH >= 0 && bestD > 0 {
			localWork[bestH] += float64(remNeed[fid] * bestD)
			localNeed[bestH] += remNeed[fid]
			if ctx != nil && remNeed[fid] == 0 && ctx.isOwnField[fid] && w.resources[fid] >= 1 && ctx.ticksLeft >= 8 && bestD == 1 {
				localWork[bestH] += b.cfg.LocalWorkPerBee * 1.05
				localNeed[bestH]++
			}
		}
	}
	if ctx != nil && len(ctx.robPosts) > 0 {
		for _, rp := range ctx.robPosts {
			if rp.val*float64(min(300, max(0, turnsLeft-20))) < 7.2 {
				continue
			}
			bestH := -1
			bestD := math.MaxInt
			for hi, h := range allHives {
				d := w.distStatic(h, rp.hex)
				if d >= 0 && d < bestD {
					bestD = d
					bestH = hi
				}
			}
			if bestH >= 0 {
				localWork[bestH] += b.cfg.LocalWorkPerBee * 1.05
				localNeed[bestH]++
			}
		}
	}
	if wallPlan != nil && len(wallPlan.targets) > 0 && len(allHives) > 0 {
		localWork[0] += b.cfg.LocalWorkPerBee * 1.1
		localNeed[0]++
	}

	for hi, h := range allHives {
		for d := 0; d < 6; d++ {
			nb := w.adj[h][d]
			if nb < 0 || postOcc[nb] {
				continue
			}
			if ctx != nil {
				if w.adjEnemy[nb] == 0 && curBees < maxTotalBees && (remNeed[nb] >= 2 || (ctx.isOwnField[nb] && w.resources[nb] >= 1 && ctx.ticksLeft >= 8)) {
					hasFreeAdjField[hi] = true
					break
				}
				continue
			}
			if remNeed[nb] > 0 {
				hasFreeAdjField[hi] = true
				break
			}
		}
	}

	hiveScore := make([]float64, len(allHives))
	for hi := range allHives {
		if hasFreeAdjField[hi] {
			hiveScore[hi] = 1000.0 + localWork[hi]
		} else if localNeed[hi] > 0 {
			hiveScore[hi] = localWork[hi] / float64(localBees[hi]+1)
		} else {
			hiveScore[hi] = -1.0
		}
	}

	hiveOrder := make([]int, len(allHives))
	for i := range hiveOrder {
		hiveOrder[i] = i
	}
	sort.Slice(hiveOrder, func(i, j int) bool {
		si, sj := hiveScore[hiveOrder[i]], hiveScore[hiveOrder[j]]
		if math.Abs(si-sj) > 1e-9 {
			return si > sj
		}
		return allHives[hiveOrder[i]] < allHives[hiveOrder[j]]
	})

	var orders []arena.Order
	var spawnedHexes []int
	for _, hi := range hiveOrder {
		if availBank < beeCost {
			break
		}
		if ctx != nil && curBees >= maxTotalBees {
			continue
		}
		if !hasFreeAdjField[hi] {
			if curBees >= maxTotalBees {
				continue
			}
			if localWork[hi] <= float64(localBees[hi])*b.cfg.LocalWorkPerBee {
				continue
			}
		}

		h := allHives[hi]
		bestHex := -1
		bestDir := arena.E
		bestScore := math.Inf(-1)

		for d := 0; d < 6; d++ {
			nb := w.adj[h][d]
			if nb < 0 || postOcc[nb] || isBuiltSite[nb] {
				continue
			}
			exits := 0
			for d2 := 0; d2 < 6; d2++ {
				v := w.adj[nb][d2]
				if v >= 0 && v != h && !w.isBlockedForMove(v) && !isBuiltSite[v] {
					exits++
				}
			}

			sc := 0.0
			if remNeed[nb] > 0 {
				sc = 100.0 + float64(remNeed[nb])
			} else if ctx != nil && ctx.isOwnField[nb] && w.resources[nb] >= 1 {
				sc = 90.0
			} else {
				minF := 100
				invSum := 0.0
				for _, fid := range w.fields {
					if remNeed[fid] <= 0 {
						continue
					}
					df := w.distStatic(nb, fid)
					if df > 0 {
						if df < minF {
							minF = df
						}
						invSum += float64(remNeed[fid]) / float64(df*df)
					}
				}
				sc = -float64(minF) + 0.02*invSum
				if exits == 0 {
					sc -= 500.0
				} else if exits == 1 {
					sc -= 3.0
				}
			}
			if ctx != nil && w.adjEnemy[nb] > 0 {
				if remNeed[nb] == 0 && !ctx.isOwnField[nb] {
					sc -= 150.0
				} else {
					sc -= 40.0
				}
			}
			if sc > bestScore+1e-9 || (math.Abs(sc-bestScore) <= 1e-9 && (bestHex < 0 || nb < bestHex)) {
				bestScore = sc
				bestHex = nb
				bestDir = allDirs[d]
			}
		}

		if bestHex >= 0 {
			postOcc[bestHex] = true
			availBank -= beeCost
			curBees++
			orders = append(orders, arena.Order{
				Type:      arena.SPAWN,
				Coords:    w.coords[h],
				Direction: bestDir,
			})
			spawnedHexes = append(spawnedHexes, bestHex)
		}
	}

	return orders, spawnedHexes
}

// syncBeeIDs tracks persistent bee IDs across turns for viewer debug notes.
func (b *Bot) syncBeeIDs() {
	w := b.w
	newIDs := make(map[int]int, len(w.ourBees))
	usedOld := make(map[int]bool, len(b.beeIDAt))

	for _, bee := range w.ourBees {
		if id, ok := b.beeIDAt[bee]; ok {
			newIDs[bee] = id
			usedOld[bee] = true
		}
	}
	for _, bee := range w.ourBees {
		if _, ok := newIDs[bee]; ok {
			continue
		}
		for d := 0; d < 6; d++ {
			nb := w.adj[bee][d]
			if nb >= 0 && !usedOld[nb] {
				if id, ok := b.beeIDAt[nb]; ok {
					newIDs[bee] = id
					usedOld[nb] = true
					break
				}
			}
		}
	}
	for _, bee := range w.ourBees {
		if _, ok := newIDs[bee]; !ok {
			newIDs[bee] = b.nextBeeID
			b.nextBeeID++
		}
	}
	b.beeIDAt = newIDs
}

func (b *Bot) emitDebug(beeNote map[int]string, beeGoal map[int]int, totalNeed, remFields int) {
	w := b.w
	siteStr := "none"
	if len(b.activeSites) > 0 {
		parts := make([]string, len(b.activeSites))
		for i, s := range b.activeSites {
			c := w.coords[s]
			parts[i] = fmt.Sprintf("%d,%d", c.Row, c.Col)
		}
		siteStr = strings.Join(parts, ";")
	}
	client.Note(fmt.Sprintf("bank=%d bees=%d hives=%d remFields=%d remFlowers=%d nextHives=%s",
		w.bank, len(w.ourBees), len(w.ourHives), remFields, totalNeed, siteStr))

	for _, bee := range w.ourBees {
		c := w.coords[bee]
		key := fmt.Sprintf("%d,%d", c.Row, c.Col)
		u := client.Unit{
			ID:   b.beeIDAt[bee],
			Note: beeNote[bee],
		}
		if g, ok := beeGoal[bee]; ok && g >= 0 {
			gc := w.coords[g]
			u.Route = []string{fmt.Sprintf("%d,%d", gc.Row, gc.Col)}
		}
		client.Describe(key, u)
	}
}

func (b *Bot) emitStateTrace(orders []arena.Order, totalNeed, remFields int) {
	w := b.w
	var sb strings.Builder
	fmt.Fprintf(&sb, "STATE t=%d bank=%d bees=%d hives=%d rf=%d rn=%d sites=%v orders=[",
		w.turn, w.bank, len(w.ourBees), len(w.ourHives), remFields, totalNeed, b.activeSites)
	for i, o := range orders {
		if i > 0 {
			sb.WriteByte(' ')
		}
		fmt.Fprintf(&sb, "%s@%d,%d", o.Type, o.Coords.Row, o.Coords.Col)
		if o.Direction != "" {
			fmt.Fprintf(&sb, ":%s", o.Direction)
		}
	}
	sb.WriteByte(']')
	fmt.Fprintln(os.Stderr, sb.String())
}
