package geministable2

import (
	"fmt"
	"math"
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

func (e *pvpEngine) think(w *World) ([]arena.Order, map[int]string, map[int]int, int, int) {
	origBank := int(w.bank)
	e.syncFromWorld(w)
	if crowdMP && e.players >= 3 && e.crowd == 0 && !e.isRollout {
		applyCrowdOverrides(&e.cfg, e.players, e.contested(w))
	}
	e.planOpen(w)
	e.evalFields(w)
	e.reflex(w)
	e.relayPrep(w)
	e.findRobPosts(w)
	e.findWallBreaks(w)
	e.findSeals(w)
	e.planHive(w)
	e.assign(w)

	spend := 0
	moveDistByBee := e.act(w, &spend)
	earlyOrders, midOrders, lateOrders, postOcc, inlineRelays := e.resolveAndPlanCombat(w, moveDistByBee, &spend)

	usedHives := make([]bool, len(e.hives))
	for i := range e.bees {
		if e.bees[i].act == paHive {
			// New hive doesn't spawn on the same turn it is built; already handled since e.hives has pre-build hives.
		}
	}
	var spawnOrders []arena.Order
	var newbornOrders []arena.Order
	e.spawn(w, postOcc, earlyOrders, midOrders, &spawnOrders, &newbornOrders, usedHives, &spend)

	orders := e.assembleOrders(w, earlyOrders, midOrders, lateOrders, inlineRelays, spawnOrders, newbornOrders)

	// Snapshot end-of-turn state for next turn's deltas & Bayesian tracking.
	e.lastBank = origBank
	e.lastSpend = spend
	e.lastSpawns = len(spawnOrders)
	if !e.openBuilt {
		e.openMade += len(spawnOrders)
	}
	e.prevBees = e.prevBees[:0]
	for i := range e.bees {
		be := &e.bees[i]
		trip := -1
		if be.flower {
			trip = be.memTrip
		}
		forageFi := -1
		if be.foraged {
			forageFi = be.fi
		}
		work := be.memWork
		if !be.flower && be.task == ptHarvest && be.rate > 0 {
			work = be.rate
		}
		waited := 0
		if be.waits && be.act == paStay {
			waited = be.memWaited + 1
		}
		e.prevBees = append(e.prevBees, prevBeeSnap{
			hex:       be.at,
			to:        be.moveTo,
			flower:    be.flower,
			task:      be.task,
			thex:      be.thex,
			rate:      be.rate,
			trip:      trip,
			work:      work,
			forageFi:  forageFi,
			idleLate:  be.idleLate && be.act == paAttack && !be.flower,
			delivered: be.delivered,
			adjE:      e.adjE[be.at],
			stuck:     be.memStuck,
			waited:    waited,
			wanted:    be.wanted || be.moved,
		})
	}

	beeNote := make(map[int]string, len(e.bees))
	beeGoal := make(map[int]int, len(e.bees))
	totalNeed, remFields := 0, 0
	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive {
			continue
		}
		need := max(0, f.stock-f.keep)
		if need > 0 {
			totalNeed += need
			remFields++
		}
	}
	for i := range e.bees {
		be := &e.bees[i]
		beeNote[be.at] = be.note
		if be.thex >= 0 {
			beeGoal[be.at] = be.thex
		}
	}
	return orders, beeNote, beeGoal, totalNeed, remFields
}

func (e *pvpEngine) act(w *World, spend *int) [][]int {
	moveDist := make([][]int, len(e.bees))
	e.hiveAfter = false
	hasActiveBuilder := false
	handIns := 0
	for i := range e.bees {
		if e.bees[i].task == ptBuild {
			hasActiveBuilder = true
		}
		if e.bees[i].act == paDeliver {
			handIns++
		}
	}
	for i := range e.bees {
		be := &e.bees[i]
		if be.act != paStay {
			continue
		}
		threat := e.adjE[be.at] > 0
		switch be.task {
		case ptHome:
			be.act = paMove
			be.goal = -1
			if e.cfg.DangerPath && len(e.enemyBees) > 0 {
				moveDist[i] = e.danger
			} else {
				moveDist[i] = e.home
			}
			if threat {
				be.seg = psEarly
				be.pri = e.cfg.HomePri
			} else {
				be.pri = 4.0
			}
		case ptHarvest:
			f := &e.fields[be.fi]
			if be.at != f.hex {
				be.act = paMove
				be.goal = f.hex
				moveDist[i] = e.fieldDist(w, be.fi)
				if f.eroot && f.keep == 0 && f.stock == 1 && e.hexDist(w, be.at, f.hex) == 1 {
					be.seg = psEarly
					be.pri = e.cfg.GuardPri + 0.5
				} else if threat {
					be.seg = psEarly
					be.pri = e.cfg.EarlyMovePri
				} else {
					be.pri = 2.0 + be.rate
				}
				be.note = fmt.Sprintf("to %d,%d", w.coords[f.hex].Row, w.coords[f.hex].Col)
			} else if f.stock > f.keep {
				skipEarly := len(e.bees) < 8 || (hasActiveBuilder && e.bank < int(w.rules.HiveCost))
				if !skipEarly && f.root && f.keep > 0 && f.stock < int(w.rules.FieldFlowers)-1 && e.turn < e.maxTurn-60 && threat {
					adjEmptyE := false
					for d := 0; d < 6; d++ {
						if nb := w.adj[be.at][d]; nb >= 0 && w.visible[nb] {
							if ne := w.entity[nb]; ne != nil && ne.Player != w.player && ne.Type == arena.BEE && !ne.HasFlower {
								adjEmptyE = true
								break
							}
						}
					}
					if adjEmptyE {
						be.act = paStay
						be.static = true
						be.note = "wait safe"
						break
					}
				}
				be.act = paForage
				be.static = true
				be.foraged = true
				f.took++
				if threat {
					if f.keep == 0 && f.eroot && f.stock == 1 {
						be.seg = psEarly
						be.pri = 13.0
					} else {
						be.seg = psLate
						be.pri = e.cfg.LateForagePri
					}
				}
				be.note = fmt.Sprintf("forage %d,%d", w.coords[f.hex].Row, w.coords[f.hex].Col)
			} else {
				be.static = true
				be.note = "wait regrow"
			}
		case ptHold:
			if be.at != be.thex {
				be.act = paMove
				be.goal = be.thex
				moveDist[i] = e.fieldDist(w, be.fi)
				if be.fi >= 0 && e.fields[be.fi].near > 0 && e.hexDist(w, be.at, be.thex) == 1 {
					be.seg = psEarly
					be.pri = e.cfg.GuardPri
				} else if threat {
					be.seg = psEarly
					be.pri = e.cfg.EarlyMovePri
				} else {
					be.pri = 2.5 + be.rate
				}
				be.note = fmt.Sprintf("guard %d,%d", w.coords[be.thex].Row, w.coords[be.thex].Col)
			} else {
				be.static = true
				be.note = "guard"
			}
		case ptBuild:
			canBuild := e.bank >= int(w.rules.HiveCost) || e.bank+handIns >= int(w.rules.HiveCost)
			if be.at == e.site && canBuild {
				be.act = paHive
				be.static = true
				if e.bank < int(w.rules.HiveCost) {
					e.hiveAfter = true
				}
				e.bank -= int(w.rules.HiveCost)
				*spend += int(w.rules.HiveCost)
				e.pendHive = e.site
				be.note = fmt.Sprintf("build hive %d,%d", w.coords[e.site].Row, w.coords[e.site].Col)
			} else if be.at != e.site {
				be.act = paMove
				be.goal = e.site
				moveDist[i] = e.siteDist
				if threat {
					be.seg = psEarly
					be.pri = e.cfg.EarlyMovePri
				} else {
					be.pri = 3.0
				}
				be.note = fmt.Sprintf("build to %d,%d", w.coords[e.site].Row, w.coords[e.site].Col)
			} else {
				be.static = true
				be.note = "wait bank"
			}
		case ptRob:
			if be.at != be.thex {
				be.act = paMove
				be.goal = be.thex
				moveDist[i] = e.posts[be.fi].dist
				if threat {
					be.seg = psEarly
					be.pri = e.cfg.EarlyMovePri
				} else {
					be.pri = 1.5 + be.rate
				}
				be.note = fmt.Sprintf("rob %d,%d", w.coords[be.thex].Row, w.coords[be.thex].Col)
			} else {
				be.static = true
				be.note = "camp"
			}
		case ptBreak:
			br := &e.breaks[be.fi]
			if dir, ok := w.dirBetween(be.at, br.hex); ok {
				be.act = paAttack
				be.dir = dir
				be.static = true
				be.note = "break wall"
			} else {
				be.act = paMove
				be.goal = br.hex
				be.allowWalls = true
				moveDist[i] = br.dist
				if threat {
					be.seg = psEarly
					be.pri = e.cfg.EarlyMovePri
				} else {
					be.pri = 1.5 + be.rate
				}
				be.note = fmt.Sprintf("to wall %d,%d", w.coords[br.hex].Row, w.coords[br.hex].Col)
			}
		case ptSeal:
			sl := &e.seals[be.fi]
			if dir, ok := w.dirBetween(be.at, sl.hex); ok {
				if e.bank >= int(w.rules.WallCost) && w.entity[sl.hex] == nil {
					be.act = paWall
					be.dir = dir
					be.static = true
					e.bank -= int(w.rules.WallCost)
					*spend += int(w.rules.WallCost)
					e.sealExpo++
					be.note = "seal wall"
				} else {
					be.static = true
					be.note = "wait seal"
				}
			} else if be.at != sl.hex {
				be.act = paMove
				be.goal = sl.hex
				moveDist[i] = sl.dist
				be.pri = 1.0 + be.rate
				be.note = fmt.Sprintf("to seal %d,%d", w.coords[sl.hex].Row, w.coords[sl.hex].Col)
			} else {
				be.static = true
				be.note = "yield seal"
			}
		default:
			if e.handIn(w, be.at) && e.fieldID[be.at] < 0 {
				if park := e.findParking(w, be.at); park >= 0 {
					dmap := make([]int, e.n)
					e.bfsFromHexes(w, dmap, []int{park})
					be.act = paMove
					be.goal = park
					moveDist[i] = dmap
					be.pri = 0.2
					be.note = "park"
					break
				}
			}
			be.static = true
			be.note = "idle"
		}
	}
	return moveDist
}

func (e *pvpEngine) findParking(w *World, from int) int {
	best, bd := -1, 10
	for i := 0; i < e.n; i++ {
		if i == from || e.isBlocked(w, i) || e.fieldID[i] >= 0 || e.handIn(w, i) || w.entity[i] != nil {
			continue
		}
		if d := e.hexDist(w, from, i); d < bd && d <= 3 {
			best, bd = i, d
		}
	}
	return best
}

func (e *pvpEngine) resolveAndPlanCombat(w *World, moveDist [][]int, spend *int) (
	early []taggedOrder,
	mid []arena.Order,
	late []taggedOrder,
	postOcc []bool,
	inlineRelays map[int]arena.Order,
) {
	n := e.n
	postBuildDelivers := make([]bool, len(e.bees))
	if e.pendHive >= 0 {
		for i := range e.bees {
			be := &e.bees[i]
			if be.act == paMove && be.flower && e.hexDist(w, be.at, e.pendHive) == 1 {
				be.act = paDeliver
				be.moved = false
				be.static = true
				be.delivered = true
				be.seg = psMid
				postBuildDelivers[i] = true
			}
		}
	}

	staticBlock := make([]bool, n)
	for _, eb := range e.enemyBees {
		staticBlock[eb] = true
	}
	for i := range e.bees {
		if e.bees[i].act != paMove {
			staticBlock[e.bees[i].at] = true
		}
	}

	hazardPen := 0
	if e.cfg.DangerPath && len(e.enemyBees) > 0 {
		hazardPen = int(math.Round(e.cfg.Danger * math.Min(2.0, e.robRate()/0.25) * 4.0))
		if e.cfg.Danger > 0 && hazardPen < 1 {
			hazardPen = 1
		}
	}
	if len(e.hives) > 0 {
		var seeds [][2]int
		for _, h := range e.hives {
			for d := 0; d < 6; d++ {
				nb := w.adj[h][d]
				if nb >= 0 && e.isPassable(w, nb) && !staticBlock[nb] && (w.entity[nb] == nil || w.entity[nb].Player == w.player) {
					seeds = append(seeds, [2]int{nb, 0})
				}
			}
		}
		if len(seeds) == 0 {
			for _, h := range e.hives {
				for d := 0; d < 6; d++ {
					nb := w.adj[h][d]
					if nb >= 0 && e.isPassable(w, nb) {
						seeds = append(seeds, [2]int{nb, 0})
					}
				}
			}
		}
		if e.cfg.Relay > 0 && e.cfg.RelayWalk {
			p := math.Max(0.05, e.relayP(w))
			relayWait := max(0, int(math.Round(4.0*((1.0-p)/p-1.0))))
			for i := range e.bees {
				be := &e.bees[i]
				if !be.flower && be.act == paStay && be.task != ptBuild && e.adjE[be.at] == 0 && e.handIn(w, be.at) {
					for d := 0; d < 6; d++ {
						x := w.adj[be.at][d]
						if x >= 0 && !e.isBlocked(w, x) && !e.handIn(w, x) && !staticBlock[x] {
							seeds = append(seeds, [2]int{x, relayWait})
						}
					}
				}
			}
		}
		e.bfsWeightedBlockedDest(w, e.dangerRel, seeds, false, e.cfg.WallSteps, hazardPen, staticBlock, true)
		for i := range e.bees {
			if e.bees[i].act == paMove && e.bees[i].task == ptHome && e.dangerRel[e.bees[i].at] < pvpInf {
				moveDist[i] = e.dangerRel
			}
		}
	}

	claimed := make([]int, n)
	for i := range claimed {
		claimed[i] = -1
	}
	moveTo := make([]int, len(e.bees))
	for i := range moveTo {
		moveTo[i] = -1
	}
	postOcc = make([]bool, n)

	// Claim cells of all static/acting bees first.
	var movers []int
	for i := range e.bees {
		be := &e.bees[i]
		if be.act == paMove {
			movers = append(movers, i)
		} else {
			claimed[be.at] = i
			be.state = 2
		}
	}

	// Sort movers by priority: urgent/carriers/guards first, parkers last.
	taskWeight := func(t pvpTask) int {
		switch t {
		case ptHome:
			return 7
		case ptHold:
			return 6
		case ptBuild:
			return 5
		case ptHarvest:
			return 4
		case ptBreak:
			return 3
		case ptRob:
			return 2
		case ptSeal:
			return 1
		default:
			return 0
		}
	}
	sort.Slice(movers, func(a, b int) bool {
		ia, ib := movers[a], movers[b]
		wa, wb := taskWeight(e.bees[ia].task), taskWeight(e.bees[ib].task)
		if wa != wb {
			return wa > wb
		}
		if math.Abs(e.bees[ia].pri-e.bees[ib].pri) > 1e-9 {
			return e.bees[ia].pri > e.bees[ib].pri
		}
		return e.bees[ia].at < e.bees[ib].at
	})

	orderedMovers := e.resolveMovesV2(w, staticBlock, moveDist, hazardPen, claimed, moveTo, movers)

	// Compute post-move occupancy after all yields and rollbacks are finalized.
	for i := 0; i < n; i++ {
		postOcc[i] = e.isBlocked(w, i)
	}
	for bi := range e.bees {
		if e.bees[bi].act == paMove && moveTo[bi] >= 0 {
			e.bees[bi].moveTo = moveTo[bi]
			postOcc[moveTo[bi]] = true
		} else {
			e.bees[bi].moveTo = -1
			postOcc[e.bees[bi].at] = true
		}
	}

	// Emit non-move mid/early orders first (deliver, attack, hive, post-build deposits, forage, wall seal).
	var deferredHives []arena.Order
	for i := range e.bees {
		if postBuildDelivers[i] {
			continue
		}
		be := &e.bees[i]
		switch be.act {
		case paDeliver:
			ord := arena.Order{Type: arena.FORAGE, Coords: w.coords[be.at]}
			if be.seg == psEarly {
				early = append(early, taggedOrder{pri: be.pri, order: ord})
			} else {
				mid = append(mid, ord)
			}
		case paAttack:
			ord := arena.Order{Type: arena.ATTACK, Coords: w.coords[be.at], Direction: be.dir}
			if be.seg == psEarly {
				early = append(early, taggedOrder{pri: be.pri, order: ord})
			} else if be.seg == psLate {
				late = append(late, taggedOrder{pri: be.pri, order: ord})
			} else {
				mid = append(mid, ord)
			}
		case paHive:
			ord := arena.Order{Type: arena.BUILD_HIVE, Coords: w.coords[be.at]}
			if e.hiveAfter {
				deferredHives = append(deferredHives, ord)
			} else {
				mid = append(mid, ord)
			}
		case paForage:
			ord := arena.Order{Type: arena.FORAGE, Coords: w.coords[be.at]}
			if be.seg == psLate {
				late = append(late, taggedOrder{pri: be.pri, order: ord})
			} else {
				mid = append(mid, ord)
			}
		case paWall:
			mid = append(mid, arena.Order{Type: arena.BUILD_WALL, Coords: w.coords[be.at], Direction: be.dir})
		}
	}
	mid = append(mid, deferredHives...)
	for i, isPost := range postBuildDelivers {
		if isPost {
			mid = append(mid, arena.Order{Type: arena.FORAGE, Coords: w.coords[e.bees[i].at]})
		}
	}

	// Emit ordered moves (excluding any canceled for postBuildDeposit).
	for _, bi := range orderedMovers {
		be := &e.bees[bi]
		if be.act != paMove || moveTo[bi] < 0 {
			continue
		}
		ord := arena.Order{
			Type:      arena.MOVE,
			Coords:    w.coords[be.at],
			Direction: be.dir,
		}
		if be.seg == psEarly {
			early = append(early, taggedOrder{pri: be.pri, order: ord})
		} else {
			mid = append(mid, ord)
		}
	}

	// Friendly relays on remaining stationary empty bees (up to 3-hop chains), BEFORE idleAttacks.
	e.prevRelays = e.prevRelays[:0]
	type relDonor struct {
		from   int
		endHex int
		kind   int // 0=moved carrier, 1=foraged bee, 2=waiting carrier, 3=chained relayer
		work   float64
	}
	var relayers []int
	var donors []relDonor
	for i := range e.bees {
		be := &e.bees[i]
		if be.act == paStay && !be.flower && e.home[be.at] >= 1 && be.task != ptBuild && (e.handIn(w, be.at) || e.adjE[be.at] == 0 || be.task == ptIdle) {
			relayers = append(relayers, i)
			continue
		}
		if be.delivered {
			continue
		}
		if be.moved && be.flower && moveTo[i] >= 0 {
			donors = append(donors, relDonor{from: be.at, endHex: moveTo[i], kind: 0, work: math.Max(e.beeTurn(), be.memWork)})
		} else if be.foraged {
			donors = append(donors, relDonor{from: be.at, endHex: be.at, kind: 1, work: math.Max(e.beeTurn(), be.rate)})
		} else if !be.moved && be.flower && e.home[be.at] >= 2 {
			donors = append(donors, relDonor{from: be.at, endHex: be.at, kind: 2, work: math.Max(e.beeTurn(), be.memWork)})
		}
	}
	if e.cfg.Relay > 0 && len(relayers) > 0 && len(donors) > 0 {
		relP := math.Max(0.05, e.relayP(w))
		rob := e.robRate()
		deny := e.denyW()
		usedR := make(map[int]bool, len(relayers))
		usedD := make(map[int]bool, len(donors))
		curDonors := donors
		type relPair struct {
			ri    int
			donor relDonor
			dir   arena.Direction
			val   float64
		}
		for hop := 0; hop < 3 && len(curDonors) > 0; hop++ {
			var pairs []relPair
			for _, ri := range relayers {
				rHex := e.bees[ri].at
				if usedR[rHex] {
					continue
				}
				dhR := e.home[rHex]
				if dhR < 1 || dhR >= pvpInf {
					continue
				}
				idleCost := e.idleWorth(w, ri)
				for _, dn := range curDonors {
					if dn.from == rHex || usedD[dn.from] {
						continue
					}
					dhX := e.home[dn.endHex]
					if dhX <= dhR {
						continue
					}
					dir, ok := w.dirBetween(rHex, dn.endHex)
					if !ok {
						continue
					}
					var save float64
					if dhR == 1 {
						d := min(dhX, 6)
						there := float64(d)
						if e.cfg.DangerPath && len(e.enemyBees) > 0 && e.danger[dn.endHex] < pvpInf {
							there = math.Max(there, math.Min(12.0, float64(e.danger[dn.endHex])/4.0))
						}
						save = there + 1.0 + float64(d) + 2.0
					} else {
						save = float64(2 * (dhX - dhR))
					}
					risk := relP * rob * float64(e.adjE[rHex]-e.adjE[dn.endHex]) * (1.0 + deny*e.cfg.RobCost)
					val := e.cfg.Relay*relP*save*dn.work - risk - idleCost
					if val > 0 {
						pairs = append(pairs, relPair{ri: ri, donor: dn, dir: dir, val: val})
					}
				}
			}
			if len(pairs) == 0 {
				break
			}
			sort.Slice(pairs, func(i, j int) bool {
				if math.Abs(pairs[i].val-pairs[j].val) > 1e-9 {
					return pairs[i].val > pairs[j].val
				}
				if e.bees[pairs[i].ri].at != e.bees[pairs[j].ri].at {
					return e.bees[pairs[i].ri].at < e.bees[pairs[j].ri].at
				}
				return pairs[i].donor.from < pairs[j].donor.from
			})
			var nextDonors []relDonor
			for _, p := range pairs {
				rHex := e.bees[p.ri].at
				if usedR[rHex] || usedD[p.donor.from] {
					continue
				}
				usedR[rHex] = true
				usedD[p.donor.from] = true
				e.bees[p.ri].act = paAttack
				e.bees[p.ri].dir = p.dir
				e.bees[p.ri].note = "relay"
				ord := arena.Order{Type: arena.ATTACK, Coords: w.coords[rHex], Direction: p.dir}
				if p.donor.kind == 2 {
					early = append(early, taggedOrder{pri: 4.5, order: ord})
				} else {
					if inlineRelays == nil {
						inlineRelays = make(map[int]arena.Order)
					}
					inlineRelays[p.donor.from] = ord
				}
				e.prevRelays = append(e.prevRelays, pendingRelay{relayer: rHex, donor: p.donor.from})
				if e.home[rHex] >= 2 {
					nextDonors = append(nextDonors, relDonor{from: rHex, endHex: rHex, kind: 3, work: p.donor.work})
				}
			}
			curDonors = nextDonors
		}
	}

	// Defensive anti-rob walls after relays (before idleAttacks consumes turns).
	e.buildAntiRobWalls(w, postOcc, &mid, spend)

	// Idle attacks on remaining stationary bees with adjacent enemies.
	for i := range e.bees {
		be := &e.bees[i]
		if be.act != paStay || e.adjE[be.at] == 0 {
			continue
		}
		bestDir, bestKind, isLate := e.idleChoice(w, be)
		if bestKind == 0 {
			continue
		}
		be.act = paAttack
		be.dir = bestDir
		ord := arena.Order{Type: arena.ATTACK, Coords: w.coords[be.at], Direction: bestDir}
		if isLate {
			be.seg = psLate
			be.idleLate = true
			late = append(late, taggedOrder{pri: e.cfg.LateAmbushPri, order: ord})
			be.note = "ambush steal"
		} else {
			be.seg = psEarly
			pri := e.cfg.IdleEarlyPri
			if bestKind >= 4 {
				pri = 8.0
			} else if bestKind == 3 {
				pri = 7.0
			}
			early = append(early, taggedOrder{pri: pri, order: ord})
			be.note = "harass"
		}
	}

	return early, mid, late, postOcc, inlineRelays
}

func (e *pvpEngine) idleChoice(w *World, be *pBee) (arena.Direction, int, bool) {
	bestDir := arena.E
	bestKind := 0
	isLate := false
	for d := 0; d < 6; d++ {
		nb := w.adj[be.at][d]
		if nb < 0 || !w.visible[nb] {
			continue
		}
		ent := w.entity[nb]
		if ent == nil || ent.Player == w.player || ent.Type != arena.BEE {
			continue
		}
		kind, l := 1, false
		if fi := e.fieldID[nb]; fi >= 0 && e.fields[fi].stock > 0 && !ent.HasFlower && !be.flower {
			kind, l = 2, true
		}
		for d2 := 0; d2 < 6; d2++ {
			if nb2 := w.adj[nb][d2]; nb2 >= 0 {
				if bi2 := e.beeAt[nb2]; bi2 >= 0 && (e.bees[bi2].flower || e.bees[bi2].foraged) {
					if kind < 3 {
						kind, l = 3, false
					}
				}
			}
		}
		if be.flower && ent.HasFlower {
			kind, l = 4, false
		}
		if kind > bestKind {
			bestKind = kind
			bestDir = allDirs[d]
			isLate = l
		}
	}
	return bestDir, bestKind, isLate
}

func (e *pvpEngine) idleWorth(w *World, bi int) float64 {
	be := &e.bees[bi]
	if e.adjE[be.at] == 0 || be.flower {
		return 0
	}
	_, bestKind, isLate := e.idleChoice(w, be)
	if bestKind == 0 {
		return 0
	}
	wt := 1.0 + e.denyW()*e.cfg.RobCost
	switch {
	case isLate:
		return wt * (e.idleGot + e.cfg.IdlePrior*e.cfg.IdleWeight) / (e.idleTries + e.cfg.IdleWeight)
	case bestKind >= 3:
		stun := w.rules.StunChance
		if stun <= 0 {
			stun = 0.5
		}
		return wt * stun * e.robRate()
	}
	return 0
}

func (e *pvpEngine) assembleOrders(
	w *World,
	early []taggedOrder,
	mid []arena.Order,
	late []taggedOrder,
	inlineRelays map[int]arena.Order,
	spawnOrders, newbornOrders []arena.Order,
) []arena.Order {
	orderLimit := 2*(len(w.ourBees)+len(w.ourHives)) + 16
	sort.SliceStable(early, func(i, j int) bool {
		return early[i].pri > early[j].pri
	})
	estOppLimit := 2*e.estEnemyUnits + 16
	nLateForage := 0
	for i := range late {
		if late[i].order.Type == arena.FORAGE {
			nLateForage++
		}
	}
	forageLast := e.estEnemyUnits > 0 && nLateForage > 0 && orderLimit > estOppLimit
	sort.SliceStable(late, func(i, j int) bool {
		if forageLast {
			fi := late[i].order.Type == arena.FORAGE
			fj := late[j].order.Type == arena.FORAGE
			if fi != fj {
				return !fi // place LateAmbush before LateForage so LateForage lands past estOppLimit
			}
		}
		return late[i].pri < late[j].pri
	})

	countWithRelays := func(o arena.Order) int {
		cnt := 1
		if len(inlineRelays) == 0 {
			return cnt
		}
		cur := o
		for cnt <= 4 {
			id, ok := w.coordID[cur.Coords]
			if !ok {
				break
			}
			rel, hasR := inlineRelays[id]
			if !hasR {
				break
			}
			cnt++
			cur = rel
		}
		return cnt
	}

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

	for _, eo := range early {
		appendWithRelay(eo.order)
	}
	for _, o := range mid {
		appendWithRelay(o)
	}
	for _, o := range spawnOrders {
		appendWithRelay(o)
	}
	for _, o := range newbornOrders {
		appendWithRelay(o)
	}

	if len(late) > 0 && len(e.hives) > 0 {
		keepLate := 0
		lateSlots := 0
		for i := range late {
			c := countWithRelays(late[i].order)
			if len(orders)+lateSlots+c > orderLimit {
				break
			}
			keepLate++
			lateSlots += c
		}
		if keepLate > 0 {
			pad := orderLimit - len(orders) - lateSlots
			if pad > 0 {
				dummy := arena.Order{
					Type:      arena.MOVE,
					Coords:    w.coords[e.hives[0]],
					Direction: arena.E,
				}
				for i := 0; i < pad; i++ {
					orders = append(orders, dummy)
				}
			}
			for i := 0; i < keepLate; i++ {
				appendWithRelay(late[i].order)
			}
		}
	}
	return orders
}

type pMoveCand struct {
	hex    int
	dir    arena.Direction
	cost   float64
	way    int
	isWall bool
}

func (e *pvpEngine) resolveMovesV2(w *World, staticBlock []bool, moveDist [][]int, hazardPen int, claimed, moveTo, movers []int) []int {
	n := e.n
	goalMaps := make(map[int][]int)
	goalMap := func(goal int, plain bool) []int {
		key := goal * 2
		if plain {
			key++
		}
		if m, ok := goalMaps[key]; ok {
			return m
		}
		m := make([]int, n)
		var srcs []int
		var avoid []bool
		if !plain {
			avoid = staticBlock
		}
		if goal < 0 {
			for _, h := range e.hives {
				for d := 0; d < 6; d++ {
					nb := w.adj[h][d]
					if nb >= 0 && e.isPassable(w, nb) && !e.pillar[nb] && (plain || !staticBlock[nb]) && (w.entity[nb] == nil || w.entity[nb].Player == w.player) {
						srcs = append(srcs, nb)
					}
				}
			}
			if len(srcs) == 0 {
				for _, h := range e.hives {
					for d := 0; d < 6; d++ {
						nb := w.adj[h][d]
						if nb >= 0 && e.isPassable(w, nb) {
							srcs = append(srcs, nb)
						}
					}
				}
			}
		} else {
			srcs = []int{goal}
		}
		e.bfs(w, m, srcs, avoid)
		goalMaps[key] = m
		return m
	}

	steps := func(bi int, cs *[6]pMoveCand) ([]pMoveCand, float64, bool) {
		be := &e.bees[bi]
		waited := be.memStuck >= e.cfg.MoveSlack
		cnt := 0
		if be.flower && e.cfg.DangerPath && e.dangerRel[be.at] < pvpInf {
			cur := e.dangerRel[be.at]
			if cur == 0 {
				return nil, 0, false
			}
			for d := 0; d < 6; d++ {
				h := w.adj[be.at][d]
				if h < 0 || !e.isPassable(w, h) || staticBlock[h] || e.dangerRel[h] >= pvpInf {
					continue
				}
				sc := 4 + e.adjE[h]*hazardPen
				if sc > 120 {
					sc = 120
				}
				cs[cnt] = pMoveCand{hex: h, dir: allDirs[d], cost: float64(e.dangerRel[h] + sc)}
				cnt++
			}
			limit := float64(cur)
			if waited {
				limit += 4
			}
			return cs[:cnt], limit, true
		}
		if be.allowWalls && moveDist[bi] != nil {
			dmap := moveDist[bi]
			cur := dmap[be.at]
			if cur >= pvpInf || cur == 0 {
				return nil, 0, false
			}
			for d := 0; d < 6; d++ {
				h := w.adj[be.at][d]
				if h < 0 {
					continue
				}
				isWall := false
				if ent := w.entity[h]; ent != nil && ent.Type == arena.WALL && ent.Player != w.player {
					isWall = true
				} else if !e.isPassable(w, h) || staticBlock[h] {
					continue
				}
				if dmap[h] >= pvpInf {
					continue
				}
				cs[cnt] = pMoveCand{hex: h, dir: allDirs[d], cost: float64(dmap[h]), isWall: isWall}
				cnt++
			}
			limit := float64(cur)
			if waited {
				limit += 4
			}
			return cs[:cnt], limit, true
		}
		g := goalMap(be.goal, false)
		if g[be.at] >= pvpInf {
			g = goalMap(be.goal, true)
		}
		cur := g[be.at]
		be.waits = false
		if !waited && !be.flower && be.memWaited < 3 {
			if p := goalMap(be.goal, true); p[be.at] < pvpInf && (cur >= pvpInf || cur-p[be.at] > 2) {
				g, cur, be.waits = p, p[be.at], true
			}
		}
		if cur >= pvpInf || cur == 0 {
			return nil, 0, false
		}
		danger := 0.0
		if be.flower && !waited {
			danger = e.cfg.Danger * math.Min(2.0, e.robRate()/0.25)
		}
		for d := 0; d < 6; d++ {
			h := w.adj[be.at][d]
			if h < 0 || !e.isPassable(w, h) || staticBlock[h] || g[h] >= pvpInf {
				continue
			}
			cs[cnt] = pMoveCand{hex: h, dir: allDirs[d], cost: float64(g[h]) + 1.0 + danger*float64(e.adjE[h])}
			cnt++
		}
		limit := float64(cur) + 1.0 + danger*float64(e.adjE[be.at])
		if waited {
			limit += 1.0
		}
		return cs[:cnt], limit, true
	}

	sole := make([]int8, n)
	for _, bi := range movers {
		be := &e.bees[bi]
		be.nfw = 0
		var cs [6]pMoveCand
		list, limit, ok := steps(bi, &cs)
		if !ok || len(list) == 0 {
			continue
		}
		best := math.Inf(1)
		for _, c := range list {
			if c.cost < best {
				best = c.cost
			}
		}
		if best > limit+1e-9 {
			continue
		}
		for _, c := range list {
			if math.Abs(c.cost-best) <= 1e-9 {
				be.fw[be.nfw] = c.hex
				be.nfw++
			}
		}
		if be.nfw == 1 {
			sole[be.fw[0]]++
		}
	}

	inWay := func(bi, h int) int {
		be := &e.bees[bi]
		k := 2 * int(sole[h])
		if be.nfw == 1 && be.fw[0] == h {
			k -= 2
		}
		if o := e.beeAt[h]; o >= 0 && o != bi {
			ob := &e.bees[o]
			for f := int8(0); f < ob.nfw; f++ {
				if ob.fw[f] == be.at {
					k++
					if ob.nfw == 1 {
						k += 2
					}
				}
			}
		}
		return k
	}

	var resolve func(bi int)
	take := func(bi int, list []pMoveCand, limit float64) bool {
		be := &e.bees[bi]
		for k := range list {
			list[k].way = inWay(bi, list[k].hex)
		}
		sort.SliceStable(list, func(x, y int) bool {
			if math.Abs(list[x].cost-list[y].cost) > 1e-9 {
				return list[x].cost < list[y].cost
			}
			if list[x].way != list[y].way {
				return list[x].way < list[y].way
			}
			return list[x].hex < list[y].hex
		})
		for _, c := range list {
			if c.cost > limit+1e-9 {
				break
			}
			if c.isWall {
				be.act = paAttack
				be.dir = c.dir
				be.static = true
				be.moved = false
				be.state = 2
				return true
			}
			if claimed[c.hex] >= 0 {
				continue
			}
			dep := -1
			if o := e.beeAt[c.hex]; o >= 0 {
				ob := &e.bees[o]
				if ob.state == 0 {
					resolve(o)
				}
				if ob.state == 1 || ob.act != paMove {
					continue
				}
				dep = o
			}
			claimed[c.hex] = bi
			moveTo[bi] = c.hex
			be.dir = c.dir
			be.moved = true
			be.dep = dep
			if dep >= 0 {
				be.depth = e.bees[dep].depth + 1
			}
			be.state = 2
			return true
		}
		return false
	}

	resolve = func(bi int) {
		be := &e.bees[bi]
		if be.state != 0 {
			return
		}
		if be.act != paMove {
			be.state = 2
			return
		}
		be.state = 1
		be.wanted = true
		var cs [6]pMoveCand
		if list, limit, ok := steps(bi, &cs); ok && len(list) > 0 {
			if take(bi, list, limit) {
				return
			}
		}
		be.act = paStay
		be.static = true
		be.moved = false
		be.seg = psMid
		moveTo[bi] = -1
		be.state = 2
	}

	for _, bi := range movers {
		resolve(bi)
	}
	for _, bi := range movers {
		be := &e.bees[bi]
		if be.act == paMove && moveTo[bi] >= 0 && (e.adjE[be.at] > 0 || e.adjE[moveTo[bi]] > 0) {
			if be.seg != psEarly {
				be.seg = psEarly
				if be.pri < e.cfg.EarlyMovePri {
					be.pri = e.cfg.EarlyMovePri
				}
			}
		}
	}
	for _, bi := range movers {
		be := &e.bees[bi]
		if be.act == paMove && be.seg == psEarly {
			for d, p := be.dep, be.pri; d >= 0; d = e.bees[d].dep {
				p += 0.01
				if e.bees[d].seg != psEarly || e.bees[d].pri < p {
					e.bees[d].seg = psEarly
					e.bees[d].pri = p
				}
			}
		}
	}

	orderedMovers := make([]int, 0, len(movers))
	for _, bi := range movers {
		if e.bees[bi].act == paMove && moveTo[bi] >= 0 {
			orderedMovers = append(orderedMovers, bi)
		}
	}
	sort.SliceStable(orderedMovers, func(i, j int) bool {
		return e.bees[orderedMovers[i]].depth < e.bees[orderedMovers[j]].depth
	})
	return orderedMovers
}
