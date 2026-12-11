package geministable2

import (
	"slices"
	"sort"
	"sync"

	"github.com/hivehelsinki/hive-arena/arena"
)

type beeFlagInfo struct {
	bee0          int
	carrying      bool
	backtracked   bool
	backtrackStep int
	abortedTrip   bool
	stalledTurns  int
	turn0Goal     int
	turn0Step     int
	actedTurn0    bool
}

type rolloutEval struct {
	score           float64
	handins         int
	hivesBuilt      int
	totalBacktracks int
	totalStalls     int
	flagged         []beeFlagInfo
}

// buildLiveSimGame constructs a deterministic arena.GameState snapshot of the current
// live known board state for short-horizon lookahead simulation.
func buildLiveSimGame(w *World) *arena.GameState {
	g := arena.NewGame(w.knownMap, w.numPlayers, w.rules, 1)
	if g == nil {
		return nil
	}
	g.Turn = w.turn
	g.GameOver = false
	if w.player >= 0 && w.player < len(g.PlayerResources) {
		g.PlayerResources[w.player] = w.bank
	}
	for id := 0; id < w.n; id++ {
		h := g.Hexes[w.coords[id]]
		if h == nil {
			continue
		}
		h.Resources = w.resources[id]
		if e := w.entity[id]; e != nil {
			cp := *e
			h.Entity = &cp
		} else {
			h.Entity = nil
		}
	}
	return g
}

// runLookaheadRollout simulates evalTurns forward from the current live state,
// detects per-bee backtracking/stalls/aborted trips within detTurns, and scores
// the resulting state at T + evalTurns.
func runLookaheadRollout(
	w *World,
	cfg Config,
	origSites []int,
	origPrevGoal map[int]int,
	firstOv *turnOverride,
	detTurns, evalTurns int,
) rolloutEval {
	g := buildLiveSimGame(w)
	if g == nil {
		return rolloutEval{score: -1e9}
	}

	simCfg := cfg
	simCfg.LookaheadDetTurns = 0
	simCfg.LookaheadEvalTurns = 0
	simCfg.OpeningSimTurns = 0
	simCfg.UseRollout = false

	simW := newWorld()
	simW.cloneStaticFrom(w)
	simBot := &Bot{
		cfg:         simCfg,
		w:           simW,
		activeSites: slices.Clone(origSites),
		prevGoal:    cloneIntMap(origPrevGoal),
		beeIDAt:     make(map[int]int),
		nextBeeID:   1,
		isSim:       true,
	}

	type simBeeTrack struct {
		bee0          int
		carrying0     bool
		pos           arena.Coords
		carry         bool
		visited       []arena.Coords
		backtracked   bool
		backtrackStep int
		stalledTurns  int
		abortedTrip   bool
		turn0Goal     int
		turn0Step     int
		actedTurn0    bool
		foraged       bool
		built         bool
	}

	tracks := make([]*simBeeTrack, len(w.ourBees))
	byCoord := make(map[arena.Coords]*simBeeTrack, len(w.ourBees))
	carryAt := make(map[arena.Coords]bool, len(w.ourBees))
	for i, bee0 := range w.ourBees {
		pos := w.coords[bee0]
		e := w.entity[bee0]
		carry := e != nil && e.HasFlower
		tr := &simBeeTrack{
			bee0:          bee0,
			carrying0:     carry,
			pos:           pos,
			carry:         carry,
			visited:       []arena.Coords{pos},
			backtrackStep: 999,
			turn0Goal:     -1,
			turn0Step:     -1,
		}
		tracks[i] = tr
		byCoord[pos] = tr
		carryAt[pos] = carry
	}

	handins := 0
	hivesBuilt := 0
	buildBonus := 0.0
	totalBacktracks := 0
	totalStalls := 0

	orders := make([][]*arena.Order, w.numPlayers)

	for k := 0; k < evalTurns && !g.GameOver; k++ {
		simW.update(g, w.player, nil)
		if len(simW.ourHives) == 0 && len(simW.ourBees) == 0 {
			break
		}
		var ov *turnOverride
		if k == 0 {
			ov = firstOv
		}
		raw, meta := simBot.thinkCore(ov)
		if k == 0 {
			for _, bt := range tracks {
				if g0, okG := meta.beeGoal[bt.bee0]; okG {
					bt.turn0Goal = g0
				}
			}
		}

		acted := make(map[*simBeeTrack]bool, len(tracks))
		for _, o := range raw {
			switch o.Type {
			case arena.SPAWN:
				carryAt[o.Coords.Neighbour(o.Direction)] = false
			case arena.BUILD_HIVE:
				hivesBuilt++
				buildBonus += float64(evalTurns - k)
				delete(carryAt, o.Coords)
				if bt := byCoord[o.Coords]; bt != nil {
					acted[bt] = true
					bt.built = true
					delete(byCoord, o.Coords)
				}
			case arena.FORAGE:
				if carryAt[o.Coords] {
					handins++
					carryAt[o.Coords] = false
				} else {
					carryAt[o.Coords] = true
				}
				if bt := byCoord[o.Coords]; bt != nil {
					acted[bt] = true
					if bt.carry {
						bt.carry = false
					} else {
						bt.foraged = true
						bt.carry = true
					}
					bt.visited = append(bt.visited[:0], bt.pos)
				}
			case arena.MOVE:
				dst := o.Coords.Neighbour(o.Direction)
				cv := carryAt[o.Coords]
				delete(carryAt, o.Coords)
				carryAt[dst] = cv
				if bt := byCoord[o.Coords]; bt != nil {
					acted[bt] = true
					srcID, okSrc := w.coordID[o.Coords]
					dstID, okDst := w.coordID[dst]
					if k == 0 {
						bt.actedTurn0 = true
						if okDst {
							bt.turn0Step = dstID
						}
					}
					revisited := false
					for _, prevPos := range bt.visited {
						if prevPos == dst {
							revisited = true
							break
						}
					}
					if revisited {
						totalBacktracks++
						if k < detTurns && !bt.backtracked {
							bt.backtracked = true
							bt.backtrackStep = k
						}
					}
					if k > 0 && k < detTurns && !bt.carry && !bt.foraged && bt.turn0Goal >= 0 && okSrc && okDst {
						if g2, okG2 := meta.beeGoal[srcID]; okG2 && g2 != bt.turn0Goal {
							dBefore := w.distStatic(srcID, bt.turn0Goal)
							dAfter := w.distStatic(dstID, bt.turn0Goal)
							if dBefore >= 0 && (dAfter < 0 || dAfter > dBefore) {
								bt.abortedTrip = true
							}
						}
					}
					delete(byCoord, bt.pos)
					bt.pos = dst
					byCoord[dst] = bt
					bt.visited = append(bt.visited, dst)
				}
			}
		}

		for _, bt := range tracks {
			if bt.built {
				continue
			}
			curID, okID := simW.coordID[bt.pos]
			if k == 0 && acted[bt] {
				bt.actedTurn0 = true
			}
			if !acted[bt] {
				if !okID || !meta.holding[curID] {
					totalStalls++
					if k < detTurns {
						bt.stalledTurns++
					}
				}
			}
		}

		for pi := range orders {
			orders[pi] = orders[pi][:0]
		}
		if len(raw) > 0 {
			for oi := range raw {
				o := raw[oi]
				orders[w.player] = append(orders[w.player], &o)
			}
		}
		if _, err := g.ProcessOrders(orders); err != nil {
			break
		}
	}

	// Evaluate resulting state at T + evalTurns.
	simW.update(g, w.player, nil)
	endHiveDist := simW.multiSourceBFS(simW.ourHives)
	remNeed := make([]int, simW.n)
	var activeF []int
	remFl := 0
	for _, fid := range simW.fields {
		need := simW.fieldNeed(fid)
		if need > 0 {
			remNeed[fid] = need
			remFl += need
			activeF = append(activeF, fid)
		}
	}

	score := 10.0*float64(handins) + 25.0*float64(hivesBuilt) + 2.0*buildBonus
	for _, bee := range simW.ourBees {
		e := simW.entity[bee]
		if e == nil {
			continue
		}
		dH := endHiveDist[bee]
		if e.HasFlower {
			if dH >= 1 {
				score += 10.0 * (1.0 - 0.12*float64(min(max(dH-1, 0), 8)))
			} else {
				score += 2.0
			}
		} else {
			if remNeed[bee] > 0 && dH >= 1 {
				score += 5.0 * (1.0 - 0.10*float64(min(max(dH-1, 0), 8)))
			} else if len(activeF) > 0 {
				bestF := 99
				for _, fid := range activeF {
					d := simW.distStatic(bee, fid)
					if d >= 0 && d < bestF {
						bestF = d
					}
				}
				score += 3.0 / float64(1+bestF)
			}
		}
	}
	score -= 0.5*float64(totalBacktracks) + 0.25*float64(totalStalls)
	if remFl == 0 {
		score += 50.0
	}

	var flagged []beeFlagInfo
	for _, bt := range tracks {
		if bt.backtracked || bt.abortedTrip || bt.stalledTurns >= 2 {
			flagged = append(flagged, beeFlagInfo{
				bee0:          bt.bee0,
				carrying:      bt.carrying0,
				backtracked:   bt.backtracked,
				backtrackStep: bt.backtrackStep,
				abortedTrip:   bt.abortedTrip,
				stalledTurns:  bt.stalledTurns,
				turn0Goal:     bt.turn0Goal,
				turn0Step:     bt.turn0Step,
				actedTurn0:    bt.actedTurn0,
			})
		}
	}

	return rolloutEval{
		score:           score,
		handins:         handins,
		hivesBuilt:      hivesBuilt,
		totalBacktracks: totalBacktracks,
		totalStalls:     totalStalls,
		flagged:         flagged,
	}
}

// findLookaheadOverride detects flagged bees in the next D turns and evaluates
// targeted Turn-T overrides over H turns, returning the winning override if any.
func (b *Bot) findLookaheadOverride(origSites []int, origPrevGoal map[int]int) *turnOverride {
	w := b.w
	detTurns := b.cfg.LookaheadDetTurns
	evalTurns := b.cfg.LookaheadEvalTurns
	if evalTurns < detTurns {
		evalTurns = detTurns
	}
	if detTurns <= 0 || len(w.ourBees) == 0 {
		return nil
	}

	base := runLookaheadRollout(w, b.cfg, origSites, origPrevGoal, nil, detTurns, evalTurns)
	if len(base.flagged) == 0 {
		return nil
	}

	// Deterministic priority sort on flagged bees; test at most top 2 per turn.
	sort.Slice(base.flagged, func(i, j int) bool {
		a, c := base.flagged[i], base.flagged[j]
		if a.carrying != c.carrying {
			return a.carrying
		}
		if a.backtracked != c.backtracked {
			return a.backtracked
		}
		if a.backtrackStep != c.backtrackStep {
			return a.backtrackStep < c.backtrackStep
		}
		return a.bee0 < c.bee0
	})
	limit := 2
	if len(base.flagged) < limit {
		limit = len(base.flagged)
	}

	var cands []turnOverride
	for i := 0; i < limit; i++ {
		fb := base.flagged[i]
		if fb.turn0Step >= 0 {
			ov := newTurnOverride()
			ov.banStepBee = fb.bee0
			ov.banStepHex = fb.turn0Step
			cands = append(cands, ov)
		}
		if fb.actedTurn0 {
			ov := newTurnOverride()
			ov.holdBee = fb.bee0
			cands = append(cands, ov)
		}
		if !fb.carrying && fb.turn0Goal >= 0 {
			ov := newTurnOverride()
			ov.banFieldBee = fb.bee0
			ov.banField = fb.turn0Goal
			cands = append(cands, ov)
		}
		if !fb.carrying && len(origSites) > 0 {
			ov := newTurnOverride()
			ov.forceMigBee = fb.bee0
			cands = append(cands, ov)
		}
	}
	if len(cands) == 0 {
		return nil
	}

	results := make([]rolloutEval, len(cands))
	var wg sync.WaitGroup
	wg.Add(len(cands))
	for i := range cands {
		go func(idx int) {
			defer wg.Done()
			ov := cands[idx]
			results[idx] = runLookaheadRollout(w, b.cfg, origSites, origPrevGoal, &ov, detTurns, evalTurns)
		}(i)
	}
	wg.Wait()

	minGain := b.cfg.LookaheadMinGain
	if minGain <= 0 {
		minGain = 0.75
	}
	bestIdx := -1
	bestScore := base.score + minGain
	for i, res := range results {
		if res.totalBacktracks > base.totalBacktracks || res.hivesBuilt < base.hivesBuilt {
			continue
		}
		if (bestIdx < 0 && res.score >= bestScore-1e-9) || (bestIdx >= 0 && res.score > bestScore+1e-9) {
			bestScore = res.score
			bestIdx = i
		}
	}
	if bestIdx < 0 {
		return nil
	}
	chosen := cands[bestIdx]
	return &chosen
}
