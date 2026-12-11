package geministable2

import (
	"math"
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

type pvpPlanAlt struct {
	name  string
	rank  int
	worth bool
	bees  int // relative to d[of]: -1 or +1
	of    int
}

var pvpPlanAlts = []pvpPlanAlt{
	{name: "base"},
	{name: "r2", rank: 2},
	{name: "r3", rank: 3},
	{name: "worth", worth: true},
	{name: "early", bees: -1},
	{name: "late", bees: +1},
	{name: "r2+1", rank: 2, bees: +1, of: 1},
	{name: "r2-1", rank: 2, bees: -1, of: 1},
	{name: "r3+1", rank: 3, bees: +1, of: 2},
	{name: "r3-1", rank: 3, bees: -1, of: 2},
	{name: "worth+1", worth: true, bees: +1, of: 3},
	{name: "worth-1", worth: true, bees: -1, of: 3},
	{name: "early2", bees: -2},
}

var pvpPlanOrder = []int{0, 5, 1, 6, 4, 3, 10, 2, 8, 11, 7, 9}

type pvpPlanState struct {
	snap     *arena.GameState
	baseW    *World
	rollSeed int64
	next     int
	d        []int
	best     int
	bestV    int
	chosen   pvpConfig
	site     int
	siteTurn int
}

func (e *pvpEngine) openBees() int {
	if e.cfg.OpenFix {
		return max(0, e.openMade-e.openNoBee)
	}
	return e.openMade
}

func (e *pvpEngine) openForced() bool {
	return (e.cfg.OpenRank > 0 || e.cfg.OpenWorth) && !e.openBuilt && !e.openLost
}

func (e *pvpEngine) openBeesOn() bool {
	return e.cfg.OpenBees >= 0 && !e.openBuilt && e.site >= 0 && e.turn < 150
}

func (e *pvpEngine) siteNetOf(w *World, h int, passing bool) (float64, bool) {
	cfg := &e.cfg
	if h < 0 || h >= e.n || !w.reachable[h] || !e.isPassable(w, h) {
		return 0, false
	}
	if w.terrain[h] != arena.EMPTY && !(cfg.SiteOnField && w.terrain[h] == arena.FIELD) {
		return 0, false
	}
	if ent := w.entity[h]; ent != nil && ent.Player != w.player && !passing {
		return 0, false
	}
	if e.handIn(w, h) || e.home[h] >= pvpInf {
		return 0, false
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
		return 0, false
	}
	gain, adj := e.siteGain(w, h)
	if adj == 0 {
		return 0, false
	}
	net := gain - float64(w.rules.HiveCost+w.rules.BeeCost)
	if fi := e.fieldID[h]; fi >= 0 && e.fields[fi].alive {
		f := &e.fields[fi]
		loose := float64(max(0, f.stock-1))
		net -= f.wUs + loose*(1.0-f.es) + 1.0 - e.denyW()*f.es*(f.wThem+loose)
	}
	return net, true
}

func (e *pvpEngine) openPick(w *World, free []int) int {
	cfg := &e.cfg
	type siteCand struct {
		h   int
		net float64
		pay float64
	}
	var cands []siteCand
	for h := 0; h < e.n; h++ {
		net, ok := e.siteNetOf(w, h, false)
		if !ok {
			continue
		}
		pay := e.sitePayback(w, h, free)
		if pay > cfg.PayMax {
			pay = 1e9
			if net < cfg.HiveLate {
				continue
			}
		} else if net < cfg.HiveMin {
			continue
		}
		cands = append(cands, siteCand{h: h, net: net, pay: pay})
	}
	if len(cands) == 0 {
		return -1
	}
	sort.SliceStable(cands, func(i, j int) bool {
		x, y := cands[i], cands[j]
		if cfg.OpenWorth {
			if math.Abs(x.net-y.net) > 1e-6 {
				return x.net > y.net
			}
			return x.h < y.h
		}
		if math.Abs(x.pay-y.pay) > 1e-6 {
			return x.pay < y.pay
		}
		if math.Abs(x.net-y.net) > 1e-6 {
			return x.net > y.net
		}
		return x.h < y.h
	})
	var kept []siteCand
	for _, c := range cands {
		ok := true
		for _, k := range kept {
			if e.hexDist(w, c.h, k.h) < max(1, cfg.OpenApart) {
				ok = false
				break
			}
		}
		if ok {
			kept = append(kept, c)
		}
	}
	k := max(1, cfg.OpenRank)
	if k > len(kept) {
		k = len(kept)
	}
	return kept[k-1].h
}

func (e *pvpEngine) openPlan(w *World, free []int) bool {
	if !e.openForced() {
		return false
	}
	if e.openSite < 0 {
		e.openSite = e.openPick(w, free)
		if e.openSite < 0 {
			return false
		}
		e.openSiteT = e.turn
	}
	h := e.openSite
	ent := w.entity[h]
	theirs := ent != nil && ent.Player != w.player && e.pillar[h]
	net, ok := e.siteNetOf(w, h, true)
	low := false
	if ok && e.cfg.OpenFix && !theirs {
		if net < e.cfg.SiteKeep {
			low = true
		} else if net < e.cfg.HiveMin {
			committed := false
			for i := range e.bees {
				if e.bees[i].memTask == ptBuild && e.bees[i].memHex == h {
					committed = true
					break
				}
			}
			if !committed {
				low = true
			}
		}
	}
	if theirs || !ok || low {
		e.openLost = true
		return false
	}
	if h != e.site || e.siteVer != e.structVer {
		e.bfsFromHexes(w, e.siteDist, []int{h})
		e.siteVer = e.structVer
	}
	e.site = h
	e.siteNet = net
	e.sitePay = e.sitePayback(w, h, free)
	return true
}

func clonePvPSimGame(w *World, src *arena.GameState, seed int64) *arena.GameState {
	g := arena.NewGame(w.knownMap, src.NumPlayers, src.Rules, seed)
	if g == nil {
		return nil
	}
	g.Turn = src.Turn
	g.GameOver = src.GameOver
	copy(g.PlayerResources, src.PlayerResources)
	for c, sh := range src.Hexes {
		gh := g.Hexes[c]
		if gh == nil || sh == nil {
			continue
		}
		gh.Resources = sh.Resources
		if sh.Entity != nil {
			cp := *sh.Entity
			gh.Entity = &cp
		} else {
			gh.Entity = nil
		}
	}
	return g
}

func (e *pvpEngine) planOpen(w *World) {
	if e.cfg.PlanOpen <= 0 || e.planned || e.isRollout || !w.mapKnown || len(w.ourHives) != 1 || e.turn > 40 || int(w.bank) >= int(w.rules.HiveCost)-4 {
		return
	}
	if e.site >= 0 {
		for i := range e.bees {
			if e.bees[i].memTask == ptBuild && e.bees[i].memHex == e.site {
				e.planned = true
				return
			}
		}
	}
	order := pvpPlanOrder
	p := e.planSt
	if p == nil {
		snap := buildLiveSimGame(w)
		if snap == nil {
			e.planned = true
			return
		}
		baseW := newWorld()
		baseW.cloneStaticFrom(w)
		rollSeed := int64(w.turn+1)*10007 + int64(w.player+1)*101 + int64(w.n)*7 + 13
		p = &pvpPlanState{
			snap:     snap,
			baseW:    baseW,
			rollSeed: rollSeed,
			d:        make([]int, len(pvpPlanAlts)),
			best:     -1,
			site:     -1,
		}
		for i := range p.d {
			p.d[i] = -1
		}
		e.planSt = p
	}

	per := 2
	if e.turn == e.startTurn || w.numPlayers >= 3 {
		per = 1
	}
	last := e.cfg.PlanPer <= 0 || e.turn >= e.startTurn+6 || e.turn >= e.startTurn+e.cfg.PlanBy
	if w.numPlayers >= 3 {
		last = e.turn >= e.startTurn+12
	}
	ran := 0
	allOrders := make([][]*arena.Order, p.snap.NumPlayers)
	for p.next < len(order) {
		if w.numPlayers >= 3 && ran >= 2 {
			break // a fixed count, not the clock: the same game plays the same way
		}
		idx := order[p.next]
		alt := pvpPlanAlts[idx]
		if idx >= 6 && idx < 12 && !e.cfg.PlanCombos {
			p.next++
			continue
		}
		if !last && ran >= per {
			break
		}
		cfg := e.cfg
		cfg.PlanOpen = 0
		cfg.OpenRank = alt.rank
		cfg.OpenWorth = alt.worth
		if alt.bees != 0 {
			d := p.d[alt.of]
			if d < 0 || d+alt.bees < 0 {
				p.next++
				continue
			}
			cfg.OpenBees = d + alt.bees
		}
		p.next++

		simG := clonePvPSimGame(p.baseW, p.snap, p.rollSeed)
		if simG == nil {
			continue
		}
		simW := newWorld()
		simW.cloneStaticFrom(p.baseW)
		simW.update(simG, w.player, nil)
		simW.enemyActive = true

		simEng := newPvPEngine(simW)
		simEng.cfg = cfg
		simEng.isRollout = true
		simEng.startTurn = int(p.snap.Turn)
		simEng.startHives = len(simW.ourHives)

		for int(simG.Turn) < e.cfg.PlanOpen && !simG.GameOver {
			simW.update(simG, w.player, nil)
			simW.enemyActive = true
			if len(simW.ourHives) == 0 && len(simW.ourBees) == 0 {
				break
			}
			raw, _, _, _, _ := simEng.think(simW)
			for pi := range allOrders {
				allOrders[pi] = allOrders[pi][:0]
			}
			for oi := range raw {
				o := raw[oi]
				allOrders[w.player] = append(allOrders[w.player], &o)
			}
			if _, err := simG.ProcessOrders(allOrders); err != nil {
				break
			}
		}
		simW.update(simG, w.player, nil)
		v := int(simG.PlayerResources[w.player]) +
			int(w.rules.BeeCost)*max(0, len(simW.ourBees)-3) +
			int(w.rules.HiveCost)*max(0, len(simW.ourHives)-1)

		if alt.bees == 0 && simEng.openBuilt {
			p.d[idx] = simEng.openBees()
		}
		if p.best < 0 || v > p.bestV || (v == p.bestV && idx < p.best) {
			p.best = idx
			p.bestV = v
			p.chosen = cfg
			p.site = simEng.openSite
			p.siteTurn = simEng.openSiteT
		}
		ran++
	}

	if w.numPlayers >= 3 && e.turn >= e.startTurn+12 {
		p.next = len(order)
	}
	if p.next < len(order) {
		return
	}
	e.planned = true
	e.planSt = nil
	if p.best < 0 {
		return
	}
	e.cfg.OpenRank = p.chosen.OpenRank
	e.cfg.OpenWorth = p.chosen.OpenWorth
	e.cfg.OpenBees = p.chosen.OpenBees
	if (e.cfg.OpenRank > 0 || e.cfg.OpenWorth) && p.site >= 0 && p.siteTurn <= e.turn && !e.openBuilt {
		e.openSite = p.site
		e.openSiteT = p.siteTurn
	}
}
