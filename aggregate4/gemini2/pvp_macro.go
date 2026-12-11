package geministable2

import (
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/hivehelsinki/hive-arena/arena"
)

func (e *pvpEngine) beeTurn() float64 {
	if e.cfg.BeeTurn > 0 {
		return e.cfg.BeeTurn
	}
	v := e.income / float64(max(1, len(e.bees)))
	return math.Min(0.20, math.Max(0.05, v))
}

func (e *pvpEngine) siteGain(w *World, h int) (gain float64, adj int) {
	cfg := &e.cfg
	ticks := float64(e.ticksLeft(w)) * e.growth()
	lambda := e.beeTurn()
	speed := func(d int) float64 {
		if d >= pvpInf {
			return 1.0
		}
		return math.Min(1.0, 2.0*float64(d)*lambda)
	}
	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive || f.root || f.occ == 2 {
			continue
		}
		d := e.hexDist(w, h, f.hex)
		if d <= 0 || d > 2 {
			continue
		}
		hold := 1.0
		if f.occ != 1 {
			hold = (1.0 - cfg.SiteEs*f.es) * (1.0 - 0.5*math.Min(1.0, 10.0*f.hz))
		}
		if e.players >= 5 && !f.seenNow && len(e.hives) >= 2 {
			hold *= math.Pow(0.996, float64(min(150, max(0, e.turn-f.seen))))
		}
		loose := float64(max(0, f.stock-1))
		if d == 1 {
			gain += hold * (loose*speed(f.dh) + ticks*(cfg.OmegaRoot-e.omega(f.dh))*cfg.StreamW)
			adj++
		} else if f.dh > 1 {
			gain += cfg.HiveNear * hold * (loose*(speed(f.dh)-speed(1)) + ticks*(e.omega(1)-e.omega(f.dh))*cfg.StreamW)
		}
	}
	return gain, adj
}

func (e *pvpEngine) sitePayback(w *World, h int, free []int) float64 {
	var gains, deps [6]float64
	n := 0
	for d := 0; d < 6; d++ {
		nb := w.adj[h][d]
		if nb < 0 {
			continue
		}
		fi := e.fieldID[nb]
		if fi < 0 {
			continue
		}
		f := &e.fields[fi]
		if !f.alive || f.root || f.occ == 2 {
			continue
		}
		loose := float64(f.stock - 1)
		if loose >= 2 {
			trip := 0.0
			if f.dh < pvpInf {
				trip = 1.0 / float64(2*f.dh+2)
			}
			deps[n] = math.Min(1.0, loose/5.0)
			gains[n] = (0.5 - trip) * deps[n]
			n++
		}
	}
	if n == 0 {
		return 1e9
	}
	near := 40
	for _, c := range free {
		if d := e.hexDist(w, h, c); d < near {
			near = d
		}
	}
	cost := float64(w.rules.HiveCost + w.rules.BeeCost)
	g := 0.0
	for i := 0; i < n; i++ {
		if i < len(free)-1 {
			g += gains[i]
		} else {
			g += 0.5 * deps[i]
			cost += float64(w.rules.BeeCost)
		}
	}
	nearF := float64(near) * (1.0 + math.Max(-0.6, math.Min(1.2, 0.243*math.Tanh(float64(near)/8.0-float64(n)/3.0))))
	if e.players >= 3 {
		nearF = float64(near)
	}
	return cost/g + nearF
}

func (e *pvpEngine) canAffordWithout(w *World, d int, own float64) bool {
	need := float64(w.rules.HiveCost)
	for fi := range e.fields {
		f := &e.fields[fi]
		if f.alive && f.root && f.occ == 0 && f.holder < 0 && f.stock >= 4 {
			need += float64(w.rules.BeeCost)
		}
	}
	if e.openBeesOn() && e.openBees() >= e.cfg.OpenBees {
		need = float64(w.rules.HiveCost)
	}
	return float64(e.bank)+math.Max(0, e.income-own)*float64(d) >= need
}

func (e *pvpEngine) planHive(w *World) {
	e.pendHive = -1
	e.siteTaken = false
	cfg := &e.cfg
	if len(e.hives) >= cfg.MaxHives || len(e.bees) < 2 {
		e.site = -1
		return
	}

	var free []int
	committed := false
	for i := range e.bees {
		be := &e.bees[i]
		if be.memRate < 0.30 || (be.memTask == ptBuild && be.memHex == e.site) {
			free = append(free, be.at)
		}
		if e.site >= 0 && be.memTask == ptBuild && be.memHex == e.site {
			committed = true
		}
	}
	if e.openPlan(w, free) {
		return
	}

	cost := float64(w.rules.HiveCost + w.rules.BeeCost)
	if e.players >= 3 && cfg.MPSiteStall > 0 && e.site >= 0 && committed && len(e.siteDist) == e.n {
		bd := pvpInf
		for i := range e.bees {
			if be := &e.bees[i]; be.memTask == ptBuild && be.memHex == e.site && e.siteDist[be.at] < bd {
				bd = e.siteDist[be.at]
			}
		}
		if e.stallSite != e.site || bd < e.stallBest {
			e.stallSite, e.stallBest, e.stallT = e.site, bd, e.turn
		} else if e.turn-e.stallT > cfg.MPSiteStall {
			if e.siteBan == nil {
				e.siteBan = make(map[int]int)
			}
			e.siteBan[e.site] = e.turn + cfg.MPSiteBan
			e.stallSite = -1
			committed = false
		}
	}
	if spawnTrace > 0 && !e.isRollout && e.site >= 0 {
		old := e.site
		defer func() {
			if e.site != old {
				h := old
				ent := w.entity[h]
				gain, adj := e.siteGain(w, h)
				fmt.Fprintf(os.Stderr, "SITEMOVE p%d t%d %d->%d committed %t passable %t ent %v adj %d oldnet %.1f newnet %.1f bank %d\n", w.player, e.turn, old, e.site, committed, e.isPassable(w, h), ent != nil, adj, gain-cost, e.siteNet, e.bank)
			}
		}()
	}
	if h := e.site; h >= 0 && cfg.SiteKeep > -1e8 && committed && e.siteBan[h] <= e.turn {
		ent := w.entity[h]
		enemyOcc := ent != nil && ent.Player != w.player && e.pillar[h]
		if e.isPassable(w, h) && !enemyOcc && !e.handIn(w, h) {
			gain, adj := e.siteGain(w, h)
			keep := cfg.SiteKeep
			if e.players >= 3 && cfg.MPFundedKeep != 0 && e.bank >= int(w.rules.HiveCost) && cfg.MPFundedKeep < keep {
				keep = cfg.MPFundedKeep
			}
			if adj > 0 && gain-cost >= keep {
				if e.siteVer != e.structVer {
					e.bfsFromHexes(w, e.siteDist, []int{h})
					e.siteVer = e.structVer
				}
				e.siteNet = gain - cost
				e.sitePay = e.sitePayback(w, h, free)
				return
			}
		}
	}

	nNear, nAdj, nPen, nThr := 0, 0, 0, 0
	topNet := -1e9
	topHex := -1
	if spawnTrace > 0 && !e.isRollout && e.turn%spawnTrace == 0 {
		defer func() {
			fmt.Fprintf(os.Stderr, "SITE p%d t%d near %d adj %d pen %d belowthr %d topnet %.1f site %d\n", w.player, e.turn, nNear, nAdj, nPen, nThr, topNet, e.site)
			if topHex >= 0 {
				e.traceSite(w, topHex)
			}
		}()
	}
	// hoard (MPHoardMin): a hive and two bees in the bank
	hoard := e.players >= 3 && cfg.MPHoardMin != 0 && e.bank >= int(w.rules.HiveCost+2*w.rules.BeeCost)
	best := -1
	bestNet := 0.0
	bestPay := 1e9
	prevNet := -1e9
	prevPay := 1e9

	for h := 0; h < e.n; h++ {
		if !w.reachable[h] || !e.isPassable(w, h) || e.siteBan[h] > e.turn {
			continue
		}
		if w.terrain[h] != arena.EMPTY && !(cfg.SiteOnField && w.terrain[h] == arena.FIELD) {
			continue
		}
		if ent := w.entity[h]; ent != nil && ent.Player != w.player {
			continue
		}
		if e.handIn(w, h) || e.home[h] >= pvpInf {
			continue
		}
		near := false
		for d := 0; d < 6; d++ {
			if nb := w.adj[h][d]; nb >= 0 {
				if fi := e.fieldID[nb]; fi >= 0 && e.fields[fi].alive {
					near = true
					break
				}
			}
		}
		if !near {
			continue
		}
		nNear++
		gain, adj := e.siteGain(w, h)
		if adj == 0 {
			continue
		}
		nAdj++
		net := gain - cost
		if fi := e.fieldID[h]; fi >= 0 && e.fields[fi].alive {
			f := &e.fields[fi]
			loose := float64(max(0, f.stock-1))
			net -= f.wUs + loose*(1.0-f.es) + 1.0 - e.denyW()*f.es*(f.wThem+loose)
		}
		if e.players >= 3 && cfg.MPSiteWalk > 0 {
			// the builder's walk: rivals take the site's flowers meanwhile
			net -= cfg.MPSiteWalk * float64(max(0, e.home[h]-cfg.MPSiteWalkFree))
		}
		if e.players >= 4 && len(e.hives) >= 2 && e.ehome[h] < e.home[h] {
			net *= cfg.ContestPen
			nPen++
		}
		if net > topNet {
			topHex = h
		}
		topNet = math.Max(topNet, net)
		pay := e.sitePayback(w, h, free)
		hiveMin, hiveLate := cfg.HiveMin, cfg.HiveLate
		if hoard {
			hiveMin, hiveLate = math.Min(hiveMin, cfg.MPHoardMin), math.Min(hiveLate, cfg.MPHoardMin)
		}
		if cfg.MPRichHiveMin != 0 && e.players >= 3 && cfg.MPRichFrom > 0 && float64(len(e.fields)) >= cfg.MPRichFrom*float64(e.players) {
			hiveMin, hiveLate = math.Min(hiveMin, cfg.MPRichHiveMin), math.Min(hiveLate, cfg.MPRichHiveMin)
		}
		if pay > cfg.PayMax {
			pay = 1e9
			if net < hiveLate {
				nThr++
				continue
			}
		} else if net < hiveMin {
			nThr++
			continue
		}
		if h == e.site {
			prevNet, prevPay = net, pay
		}
		if pay < bestPay-1e-6 || (math.Abs(pay-bestPay) <= 1e-6 && (net > bestNet+1e-6 || (math.Abs(net-bestNet) <= 1e-6 && (best < 0 || h < best)))) {
			best, bestNet, bestPay = h, net, pay
		}
	}

	if e.site >= 0 && prevNet > -1e9 {
		if (prevPay < 1e9 && prevPay <= bestPay+3.0) || (prevPay >= 1e9 && bestPay >= 1e9 && prevNet >= 0.85*bestNet) {
			best, bestNet, bestPay = e.site, prevNet, prevPay
		}
	}
	if best >= 0 && (best != e.site || e.siteVer != e.structVer) {
		e.bfsFromHexes(w, e.siteDist, []int{best})
		e.siteVer = e.structVer
	}
	e.site, e.siteNet, e.sitePay = best, bestNet, bestPay
}

func (e *pvpEngine) workLeft(w *World) float64 {
	sum := 0.0
	reg := float64(max(1, int(w.rules.RegrowInterval)))
	ticks := float64(e.ticksLeft(w))
	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive || f.occ == 2 || f.dh >= pvpInf {
			continue
		}
		if rem := f.stock - f.keep - f.claims; rem > 0 {
			sum += float64(rem) * (1.0 - e.cfg.WorkEs*f.es)
		}
		if f.keep > 0 {
			sum += e.omega(f.dh) * math.Min(ticks, e.cfg.SpawnHorizon/reg)
		}
		if f.holder < 0 && f.occ == 0 {
			sum += math.Min(f.protect*e.cfg.SpawnHorizon, f.stake) + (f.holdVal-f.protect)*e.cfg.SpawnHorizon
		}
	}
	return sum
}

func (e *pvpEngine) spawn(w *World, postOcc []bool, earlyOrders []taggedOrder, midOrders []arena.Order, spawnOrders *[]arena.Order, newbornOrders *[]arena.Order, usedHives []bool, totalCost *int) {
	cfg := &e.cfg
	why := ""
	if spawnTrace > 0 && !e.isRollout && e.turn%spawnTrace == 0 {
		defer func() { e.traceSpawn(w, fmt.Sprintf("%s eta%d", why, e.traceETA(w))) }()
	}
	left := e.maxTurn - e.turn
	if left < cfg.SpawnUntil {
		why = "until"
		return
	}
	beeCost := int(w.rules.BeeCost)
	forced, held := false, false
	if e.openBeesOn() {
		if e.openBees() >= cfg.OpenBees {
			if !cfg.OpenFix || e.bank-beeCost < int(w.rules.HiveCost) {
				why = "open"
				return
			}
			held = true
		} else {
			forced = true
		}
	}
	idle, workers := 0, 0
	for i := range e.bees {
		if e.bees[i].task == ptIdle && e.bees[i].act == paStay {
			boxed := true
			for d := 0; d < 6; d++ {
				if nb := w.adj[e.bees[i].at][d]; nb >= 0 && !e.isBlocked(w, nb) {
					boxed = false
					break
				}
			}
			if boxed {
				continue
			}
			idle++
		} else if e.bees[i].task != ptHold {
			workers++
		}
	}

	horizon := math.Min(cfg.SpawnHorizon, float64(max(1, left-20)))
	payHive := e.sitePay
	if e.site < 0 {
		payHive = 1e9
	}
	builderETA := -1
	for i := range e.bees {
		if e.bees[i].task == ptBuild && e.site >= 0 {
			builderETA = e.siteDist[e.bees[i].at]
		}
	}

	spawnPref := 1.50

	made := 0
	if idle > 0 {
		why = fmt.Sprintf("idle %d", idle)
	} else if e.bank < beeCost {
		why = "bank"
	}
	for idle == 0 && e.bank >= beeCost && len(e.bees)+made < cfg.MaxBees {
		bestHive := -1
		bestDir := arena.E
		bestHex := -1
		bestRate := 0.0
		var bestOpt pvpOpt

		for hi, h := range e.hives {
			if usedHives[hi] {
				continue
			}
			for d := 0; d < 6; d++ {
				nb := w.adj[h][d]
				if nb < 0 || postOcc[nb] || !e.isPassable(w, nb) || (w.entity[nb] != nil && w.entity[nb].Player != w.player) {
					continue
				}
				o := e.bestOption(w, nb, ptIdle, -1, true, 0)
				effRate := o.rate
				if effRate > bestRate+1e-9 {
					bestHive = hi
					bestDir = allDirs[d]
					bestHex = nb
					bestRate = effRate
					bestOpt = o
				}
			}
		}
		if bestHive < 0 || bestRate <= 0.005 {
			why = fmt.Sprintf("norate %.3f", bestRate)
			break
		}

		value := bestRate * horizon
		if bestOpt.task == ptRob && bestOpt.fi >= 0 && bestOpt.fi < len(e.posts) && cfg.PostLife > 0 {
			life := math.Min(cfg.PostLife, float64(max(1, left-20)))
			if s := cfg.PostStable; s > 0 {
				life = horizon + (life-horizon)*(1.0-s+s*e.posts[bestOpt.fi].stable)
			}
			value = bestRate * life
		}
		if bestOpt.task == ptHarvest {
			wk := e.workLeft(w) / float64(workers+made+1)
			if value > wk {
				value = wk
			}
		}
		if bestOpt.task == ptBreak && bestOpt.fi >= 0 && bestOpt.fi < len(e.breaks) {
			if bv := e.breaks[bestOpt.fi].val; value > bv {
				value = bv
			}
		}
		if bestOpt.task == ptHold && bestOpt.fi >= 0 && bestOpt.fi < len(e.fields) {
			f := &e.fields[bestOpt.fi]
			if hw := f.stake + (f.holdVal-f.protect)*horizon; value > hw {
				value = hw
			}
		}

		if forced && e.openBees()+made >= cfg.OpenBees {
			why = "openbees"
			break
		}
		if held && e.bank-beeCost < int(w.rules.HiveCost) {
			why = "held"
			break
		}
		spawnMargin := cfg.SpawnMargin
		if e.players >= 3 {
			if e.turn >= 400 && spawnMargin < cfg.MPLate400 {
				spawnMargin = cfg.MPLate400
			} else if e.turn >= 250 && spawnMargin < cfg.MPLate250 {
				spawnMargin = cfg.MPLate250
			}
		} else {
			if e.turn >= 400 && spawnMargin < 1.50 {
				spawnMargin = 1.50
			} else if e.turn >= 250 && spawnMargin < 1.25 {
				spawnMargin = 1.25
			}
		}
		if !forced && value < float64(beeCost)*spawnMargin {
			why = fmt.Sprintf("value %.1f<%.1f task%d rate%.3f", value, float64(beeCost)*spawnMargin, bestOpt.task, bestRate)
			break
		}
		// beesFirst (3+ players, MPBeesPerHive): too few bees to work the
		// hives we have; the hive funding does not hold spawning back
		beesFirst := e.players >= 3 && float64(len(e.bees)+made) < cfg.MPBeesPerHive*float64(len(e.hives))
		if !forced && !beesFirst && builderETA >= 0 && builderETA <= cfg.BuildWait && e.bank-beeCost < int(w.rules.HiveCost) {
			why = "buildwait"
			break
		}
		if !forced && !beesFirst && builderETA >= 0 && float64(e.bank-beeCost)+e.income*float64(builderETA) < float64(w.rules.HiveCost) {
			why = "builderfund"
			break
		}
		if !forced && !beesFirst && builderETA < 0 && e.site >= 0 && e.bank-beeCost < int(w.rules.HiveCost) {
			if pay := float64(beeCost) / bestRate; pay > payHive*spawnPref {
				why = fmt.Sprintf("sitepay %.0f>%.0f", pay, payHive*spawnPref)
				break
			}
			if bestOpt.task == ptHold && e.turn < 180 {
				why = "hold<180"
				break
			}
		}

		e.emitSpawnAndNewborn(w, bestHive, bestHex, bestDir, bestOpt, postOcc, earlyOrders, midOrders, spawnOrders, newbornOrders, usedHives, totalCost)
		made++
	}

	// Order-Limit Dominance spawning: ensure more order slots (2*(B+H)+16) than contested opponents
	// so sLate FORAGE orders execute safely after all opponent sLate ambushes.
	if cfg.OrderDomMargin > 0 && e.turn >= 200 && left >= 360 && e.estEnemyUnits > 0 {
		campedFields := 0
		for fi := range e.fields {
			f := &e.fields[fi]
			if f.alive && ((f.root && (e.adjE[f.hex] > 0 || e.heatAt(f.hex) > 0.35)) || (f.occ == 1 && e.adjE[f.hex] > 0)) {
				campedFields++
			}
		}
		enemyCamped := 0
		for fi := range e.fields {
			f := &e.fields[fi]
			if !f.alive || f.occ != 2 {
				continue
			}
			for d := 0; d < 6; d++ {
				if nb := w.adj[f.hex][d]; nb >= 0 && e.beeAt[nb] >= 0 {
					enemyCamped++
					break
				}
			}
		}
		if campedFields >= 2 || enemyCamped >= 2 {
			margin := cfg.OrderDomMargin
			targetUnits := e.estEnemyUnits + margin
			hivePlanned := builderETA >= 0 || e.site >= 0
			for e.bank >= beeCost && len(e.bees)+made < cfg.MaxBees && len(e.bees)+made+len(e.hives) < targetUnits {
				if hivePlanned && e.bank-beeCost < int(w.rules.HiveCost) {
					break
				}
				bestHive, bestHex := -1, -1
				bestDir := arena.E
				bestScore := -1e9
				var bestOpt pvpOpt
				for hi, h := range e.hives {
					if usedHives[hi] {
						continue
					}
					for d := 0; d < 6; d++ {
						nb := w.adj[h][d]
						if nb < 0 || postOcc[nb] || !e.isPassable(w, nb) || (w.entity[nb] != nil && w.entity[nb].Player != w.player) {
							continue
						}
						o := e.bestOption(w, nb, ptIdle, -1, true, 0)
						sc := o.rate
						if e.adjE[nb] == 0 {
							sc += 0.02
						}
						if bestHive < 0 || sc > bestScore+1e-9 || (math.Abs(sc-bestScore) <= 1e-9 && nb < bestHex) {
							bestHive, bestHex, bestDir, bestScore, bestOpt = hi, nb, allDirs[d], sc, o
						}
					}
				}
				if bestHive < 0 {
					break
				}
				e.emitSpawnAndNewborn(w, bestHive, bestHex, bestDir, bestOpt, postOcc, earlyOrders, midOrders, spawnOrders, newbornOrders, usedHives, totalCost)
				made++
			}
		}
	}
}

func (e *pvpEngine) emitSpawnAndNewborn(
	w *World,
	bestHive, bestHex int,
	bestDir arena.Direction,
	bestOpt pvpOpt,
	postOcc []bool,
	earlyOrders []taggedOrder,
	midOrders []arena.Order,
	spawnOrders *[]arena.Order,
	newbornOrders *[]arena.Order,
	usedHives []bool,
	totalCost *int,
) {
	beeCost := int(w.rules.BeeCost)
	hiveHex := e.hives[bestHive]
	usedHives[bestHive] = true
	postOcc[bestHex] = true
	e.bank -= beeCost
	*totalCost += beeCost
	*spawnOrders = append(*spawnOrders, arena.Order{
		Type:      arena.SPAWN,
		Coords:    w.coords[hiveHex],
		Direction: bestDir,
	})

	nbField := e.fieldID[bestHex]
	didClaim := false
	if bestOpt.task == ptHarvest && nbField >= 0 && e.fields[nbField].alive &&
		e.fields[nbField].stock-e.fields[nbField].claims > e.fields[nbField].keep && e.adjE[bestHex] == 0 {
		e.fields[nbField].claims++
		if nbField == bestOpt.fi {
			didClaim = true
		}
		*newbornOrders = append(*newbornOrders, arena.Order{
			Type:   arena.FORAGE,
			Coords: w.coords[bestHex],
		})
	} else if bestOpt.hex >= 0 && bestOpt.hex != bestHex {
		var stepDist []int
		switch bestOpt.task {
		case ptHarvest, ptHold:
			if bestOpt.fi >= 0 && bestOpt.fi < len(e.fields) {
				stepDist = e.fieldDist(w, bestOpt.fi)
			}
		case ptBuild:
			stepDist = e.siteDist
		case ptRob:
			if bestOpt.fi >= 0 && bestOpt.fi < len(e.posts) {
				stepDist = e.posts[bestOpt.fi].dist
			}
		case ptBreak:
			if bestOpt.fi >= 0 && bestOpt.fi < len(e.breaks) {
				stepDist = e.breaks[bestOpt.fi].dist
			}
		case ptSeal:
			if bestOpt.fi >= 0 && bestOpt.fi < len(e.seals) {
				stepDist = e.seals[bestOpt.fi].dist
			}
		}
		if stepDist != nil {
			bestNext := -1
			bestMoveD := stepDist[bestHex]
			var moveDir arena.Direction
			for d := 0; d < 6; d++ {
				nx := w.adj[bestHex][d]
				if nx >= 0 && !postOcc[nx] && e.isPassable(w, nx) && stepDist[nx] < bestMoveD {
					bestMoveD = stepDist[nx]
					bestNext = nx
					moveDir = allDirs[d]
				}
			}
			if bestNext >= 0 {
				postOcc[bestNext] = true
				*newbornOrders = append(*newbornOrders, arena.Order{
					Type:      arena.MOVE,
					Coords:    w.coords[bestHex],
					Direction: moveDir,
				})
			}
		}
	}

	switch bestOpt.task {
	case ptHarvest:
		if !didClaim && bestOpt.fi >= 0 && bestOpt.fi < len(e.fields) {
			e.fields[bestOpt.fi].claims++
		}
		if bestOpt.fi >= 0 && bestOpt.fi < len(e.fields) && e.fields[bestOpt.fi].root {
			e.fields[bestOpt.fi].holder = -2
		}
	case ptHold:
		if bestOpt.fi >= 0 && bestOpt.fi < len(e.fields) {
			e.fields[bestOpt.fi].holder = -2
		}
	case ptRob:
		if bestOpt.fi >= 0 && bestOpt.fi < len(e.posts) {
			e.posts[bestOpt.fi].taken = true
		}
	case ptBreak:
		if bestOpt.fi >= 0 && bestOpt.fi < len(e.breaks) {
			e.breaks[bestOpt.fi].taken = true
		}
	case ptSeal:
		if bestOpt.fi >= 0 && bestOpt.fi < len(e.seals) {
			e.seals[bestOpt.fi].taken = true
		}
	}
}

func (e *pvpEngine) wallSafe(w *World, hx int) bool {
	for _, h := range e.hives {
		free := 0
		for d := 0; d < 6; d++ {
			if nb := w.adj[h][d]; nb >= 0 && nb != hx && e.isPassable(w, nb) && w.terrain[nb] != arena.FIELD {
				free++
			}
		}
		if free < 2 {
			return false
		}
	}
	e.avoid[hx] = true
	e.bfs(w, e.tmpD, e.hives, e.avoid)
	e.avoid[hx] = false

	for i := range e.bees {
		at := e.bees[i].at
		if e.home[at] < pvpInf && e.tmpD[at] > e.home[at] {
			return false
		}
	}
	for fi := range e.fields {
		f := &e.fields[fi]
		if f.alive && e.home[f.hex] < pvpInf && e.tmpD[f.hex] > e.home[f.hex] {
			return false
		}
	}
	for _, eh := range e.enemyHives {
		ok := false
		for d := 0; d < 6; d++ {
			if nb := w.adj[eh][d]; nb >= 0 && (e.tmpD[nb] < pvpInf || e.home[nb] >= pvpInf) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func (e *pvpEngine) buildAntiRobWalls(w *World, postOcc []bool, mid *[]arena.Order, spend *int) {
	if e.cfg.WallsW <= 0 || e.turn < 120 || len(e.enemyBees) == 0 {
		return
	}
	wallCost := int(w.rules.WallCost)
	beeCost := int(w.rules.BeeCost)
	hiveCost := int(w.rules.HiveCost)
	reserve := beeCost
	hasBuilder := false
	for i := range e.bees {
		if e.bees[i].task == ptBuild {
			hasBuilder = true
			break
		}
	}
	if hasBuilder || (e.site >= 0 && e.sitePay < 60) {
		if hiveCost > reserve {
			reserve = hiveCost
		}
	}
	if e.bank < wallCost+reserve {
		return
	}

	rob := e.robRate()
	ticks := float64(e.ticksLeft(w))
	rootStake := func(c int) float64 {
		fi := e.fieldID[c]
		if fi < 0 {
			return 0
		}
		f := &e.fields[fi]
		if !f.alive || !f.root {
			return 0
		}
		return 0.5*float64(max(0, f.stock-1)) + ticks
	}

	for i := range e.bees {
		be := &e.bees[i]
		if be.act != paStay || be.flower || e.bank < wallCost+reserve {
			continue
		}
		bestD, bestHx := -1, -1
		bestV := 0.0
		for d := 0; d < 6; d++ {
			hx := w.adj[be.at][d]
			if hx < 0 || postOcc[hx] || w.terrain[hx] != arena.EMPTY || w.entity[hx] != nil || e.handIn(w, hx) {
				continue
			}
			visits := math.Max(e.enemyVisit[hx], e.cfg.WallHeat*e.heatAt(hx))
			if visits < 0.08 {
				continue
			}
			atStake := 0.0
			for d2 := 0; d2 < 6; d2++ {
				if nb := w.adj[hx][d2]; nb >= 0 {
					atStake += rootStake(nb)
				}
			}
			if atStake <= 0 {
				continue
			}
			v := e.cfg.WallsW*rob*(1.0+e.cfg.RobCost)*visits*atStake - float64(wallCost)
			if v > bestV && e.wallSafe(w, hx) {
				bestD, bestHx, bestV = d, hx, v
			}
		}
		if bestD >= 0 {
			be.act = paWall
			be.dir = allDirs[bestD]
			be.note = "anti-rob wall"
			postOcc[bestHx] = true
			e.bank -= wallCost
			*spend += wallCost
			*mid = append(*mid, arena.Order{
				Type:      arena.BUILD_WALL,
				Coords:    w.coords[be.at],
				Direction: be.dir,
			})
		}
	}
}

// spawnTrace: GEM_SPAWN_TRACE=N traces every N turns (1: every 25).
var spawnTrace = func() int {
	n, _ := strconv.Atoi(os.Getenv("GEM_SPAWN_TRACE"))
	if n == 1 {
		return 25
	}
	return n
}()

// traceSpawn (test switch GEM_SPAWN_TRACE=1): why spawning stopped this turn.
func (e *pvpEngine) traceSpawn(w *World, why string) {
	e.traceNear(w)
	fmt.Fprintf(os.Stderr, "SPAWN p%d t%d bees %d hives %d bank %d site %d why %s\n", w.player, e.turn, len(e.bees), len(e.hives), e.bank, e.site, why)
}

// traceSite (GEM_SPAWN_TRACE): the fields within 2 of hex h and how siteGain sees them.
func (e *pvpEngine) traceSite(w *World, h int) {
	ticks := float64(e.ticksLeft(w)) * e.growth()
	var line string
	for fi := range e.fields {
		f := &e.fields[fi]
		d := e.hexDist(w, h, f.hex)
		if d <= 0 || d > 2 {
			continue
		}
		st := "ok"
		switch {
		case !f.alive:
			st = "dead"
		case f.root:
			st = "root"
		case f.occ == 2:
			st = "enemy"
		}
		line += fmt.Sprintf(" [d%d %s stock%d dh%d es%.2f hz%.2f]", d, st, f.stock, f.dh, f.es, f.hz)
	}
	fmt.Fprintf(os.Stderr, "  top %d ticks %.0f omegaRoot %.2f%s\n", h, ticks, e.cfg.OmegaRoot, line)
}

// traceNear (GEM_SPAWN_TRACE): our near fields (dh <= 3) holding 4+ flowers, and who works them.
func (e *pvpEngine) traceNear(w *World) {
	var line string
	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive || f.dh > 3 || f.stock < 4 {
			continue
		}
		on := ""
		if bi := e.beeAt[f.hex]; bi >= 0 {
			be := &e.bees[bi]
			on = fmt.Sprintf(" bee task%d act%d fl%t", be.task, be.act, be.flower)
		}
		line += fmt.Sprintf(" [hex%d stock%d dh%d occ%d holder%d keep%d claims%d root%t es%.2f%s]", f.hex, f.stock, f.dh, f.occ, f.holder, f.keep, f.claims, f.root, f.es, on)
	}
	tasks := map[pvpTask]int{}
	for i := range e.bees {
		tasks[e.bees[i].task]++
	}
	fmt.Fprintf(os.Stderr, "  near%s | tasks idle%d home%d harv%d hold%d build%d rob%d break%d seal%d\n", line, tasks[ptIdle], tasks[ptHome], tasks[ptHarvest], tasks[ptHold], tasks[ptBuild], tasks[ptRob], tasks[ptBreak], tasks[ptSeal])
}

// traceETA (GEM_SPAWN_TRACE): the builder's steps to the site, -1: none.
func (e *pvpEngine) traceETA(w *World) int {
	if e.site < 0 || e.siteDist == nil {
		return -1
	}
	for i := range e.bees {
		if e.bees[i].task == ptBuild {
			be := &e.bees[i]
			fmt.Fprintf(os.Stderr, "  builder id%d at %d dist %d flower %t mem %d/%d stuck %d waited %d act %d\n", be.id, be.at, e.siteDist[be.at], be.flower, be.memTask, be.memHex, be.memStuck, be.memWaited, be.act)
			return e.siteDist[be.at]
		}
	}
	return -1
}

// contested: whether the map is contested (MPSafeFrom), worked out once from
// the start hives' walking distances to the fields
func (e *pvpEngine) contested(w *World) bool {
	if e.crowd == 0 && w.mapKnown && len(w.ourHives) > 0 && len(w.enemyHives) > 0 && len(e.fields) > 0 {
		us, them := make([]int, e.n), make([]int, e.n)
		e.bfsPassable(w, us, w.ourHives[:1], false)
		e.bfsPassable(w, them, w.enemyHives, false)
		safe := 0
		for _, f := range e.fields {
			if us[f.hex] < pvpInf && us[f.hex]+4 <= them[f.hex] {
				safe++
			}
		}
		fair := float64(len(e.fields)) / float64(e.players)
		e.crowd = 2
		safeFrom := e.cfg.MPSafeFrom
		if safeFrom <= 0 {
			safeFrom = 0.357 // mapclass's 6p edge
		}
		if float64(safe) >= safeFrom*fair {
			e.crowd = 1
		}
		if spawnTrace > 0 && !e.isRollout {
			fmt.Fprintf(os.Stderr, "CROWD p%d t%d safe %d fair %.1f share %.3f contested %t\n", w.player, e.turn, safe, fair, float64(safe)/fair, e.crowd == 2)
		}
	}
	return e.crowd == 2
}
