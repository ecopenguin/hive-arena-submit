package geministable2

import (
	"math"
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

func (e *pvpEngine) ticksLeft(w *World) int {
	reg := int(w.rules.RegrowInterval)
	if reg <= 0 {
		return 0
	}
	rem := (e.maxTurn-1)/reg - e.turn/reg
	if rem < 0 {
		return 0
	}
	return rem
}

func (e *pvpEngine) denyW() float64 {
	return e.cfg.Deny / float64(max(1, e.players-1))
}

func (e *pvpEngine) growth() float64 {
	if e.turn >= e.cfg.GrowEnd {
		return 1.0
	}
	if e.turn <= e.cfg.GrowStart {
		return e.cfg.GrowMin
	}
	return e.cfg.GrowMin + (1.0-e.cfg.GrowMin)*float64(e.turn-e.cfg.GrowStart)/float64(e.cfg.GrowEnd-e.cfg.GrowStart)
}

func (e *pvpEngine) omega(d int) float64 {
	switch {
	case d <= 0:
		return e.cfg.OmegaRoot
	case d >= pvpInf:
		return 0
	}
	return e.cfg.OmegaTrip * math.Max(0, 1.0-float64(d)/e.cfg.OmegaRange)
}

func (e *pvpEngine) contact(h int) float64 {
	return math.Min(1.5, math.Max(0, (e.heatAt(h)-0.45)*2.5))
}

func (e *pvpEngine) vuln(stock int) float64 {
	switch {
	case stock <= 1:
		return 1.0
	case stock == 2:
		return e.cfg.Vuln2
	case stock == 3:
		return e.cfg.Vuln3
	}
	return 0.02
}

func (e *pvpEngine) hazRate() float64 {
	return (e.taken + e.cfg.HazPrior*e.cfg.HazWeight) / (e.expoLow + e.cfg.HazWeight)
}

func (e *pvpEngine) robRate() float64 {
	return (e.robbed + e.cfg.RobPrior*e.cfg.RobWeight) / (e.carryExpo + e.cfg.RobWeight)
}

func (e *pvpEngine) grabRate() float64 {
	return (e.grabbed + e.cfg.GrabPrior*e.cfg.GrabWeight) / (e.expo + e.cfg.GrabWeight)
}

func (e *pvpEngine) guardRate() float64 {
	if e.cfg.GuardHaz <= 0 {
		return 0
	}
	return (e.gEnter + e.cfg.GuardHaz*e.cfg.GuardWeight) / (e.gExpo + e.cfg.GuardWeight)
}

func (e *pvpEngine) relayP(w *World) float64 {
	stun := w.rules.StunChance
	if stun <= 0 {
		stun = 0.5
	}
	return (e.relGot + stun*e.cfg.RelayWeight) / (e.relTries + e.cfg.RelayWeight)
}

func (e *pvpEngine) sealRisk() float64 {
	return (e.sealHit + e.cfg.SealRisk*e.cfg.SealWeight) / (e.sealExpo + e.cfg.SealWeight)
}

func (e *pvpEngine) handIn(w *World, h int) bool {
	return w.isAdjacentToOurHive(h)
}

func (e *pvpEngine) nextToEnemyHive(w *World, h int) bool {
	for d := 0; d < 6; d++ {
		if nb := w.adj[h][d]; nb >= 0 {
			if ent := w.entity[nb]; ent != nil && ent.Type == arena.HIVE && ent.Player != w.player {
				return true
			}
		}
	}
	return false
}

func (e *pvpEngine) evalFields(w *World) {
	cfg := &e.cfg
	ticks := float64(e.ticksLeft(w))
	deny := e.denyW()
	haz, rob := e.hazRate(), e.robRate()
	grow := e.growth()
	guard := 0.0
	if cfg.GuardHaz > 0 && cfg.GrowEnd > cfg.GrowStart {
		g := math.Min(1.0, math.Max(0.0, float64(e.turn-cfg.GrowStart)/float64(cfg.GrowEnd-cfg.GrowStart)))
		guard = e.guardRate() * math.Pow(g, cfg.GuardGrow)
	}
	grab := e.grabRate()

	for fi := range e.fields {
		f := &e.fields[fi]
		ent := w.entity[f.hex]
		f.alive = f.stock > 0 && (ent == nil || (ent.Type != arena.HIVE && ent.Type != arena.WALL))
		f.claims, f.holder, f.queued = 0, -1, 0
		f.near, f.stake, f.learned, f.learnedHold = 0, 0, 0, 0
		if !f.alive {
			f.cared = false
			f.holdVal = 0
			f.protect = 0
			f.deny = 0
			continue
		}
		f.root = e.handIn(w, f.hex)
		f.eroot = e.nextToEnemyHive(w, f.hex)
		f.dh = e.home[f.hex]
		if f.root {
			f.dh = 0
		} else if f.dh < pvpInf {
			f.dh = max(0, f.dh-1)
		}
		f.de = e.ehome[f.hex]
		if f.eroot {
			f.de = 0
		} else if f.de < pvpInf {
			f.de = max(0, f.de-1)
		}
		f.heat = e.heatAt(f.hex)
		f.wUs = grow * ticks * e.omega(f.dh)
		f.wThem = grow * ticks * e.omega(f.de)
		f.hz = math.Min(1.0, haz*f.heat)

		raid := pvpInf
		if cfg.GuardHaz > 0 && f.occ != 2 {
			if r := e.raid[f.hex]; r >= 1 && r <= cfg.GuardRange {
				raid = r
				f.near = math.Min(1.0, guard*math.Pow(cfg.GuardFall, float64(raid-1)))
			}
		}

		switch {
		case f.de >= pvpInf:
			f.es = 0
		case f.dh >= pvpInf:
			f.es = 1
		default:
			f.es = math.Min(1.0, math.Max(0.0, 0.5+float64(f.dh-f.de)/(2.0*cfg.ShareRange)))
		}
		f.es = math.Min(1.0, f.es+math.Min(0.5, cfg.EsHaz*f.hz))

		back := float64(min(f.dh, 12))
		f.pSafe = math.Exp(-rob * e.contact(f.hex) * (2.0 + 0.3*back))
		f.keep = cfg.Keep
		if f.pSafe+deny*f.wThem-f.wUs > cfg.KillMargin || ticks == 0 {
			f.keep = 0
		}

		loose := float64(max(0, f.stock-1))
		f.cared = f.keep > 0
		f.protect, f.deny = 0, 0
		fieldGrab := math.Min(1.0, grab*f.heat)
		if f.keep > 0 {
			stake := f.wUs + 1.0
			if f.root {
				stake += loose * (1.0 - f.es)
			}
			nearThreat := f.near
			if f.root && f.occ != 2 && e.turn >= 100 && (e.adjE[f.hex] > 0 || raid == 1) {
				if f.stock == 1 {
					nearThreat = math.Max(nearThreat, 0.22)
					f.near = nearThreat
				} else if f.stock == 2 && e.turn >= 140 {
					nearThreat = math.Max(nearThreat, 0.10)
					f.near = nearThreat
				}
			}
			f.protect = (f.hz*e.vuln(f.stock) + fieldGrab + nearThreat*e.vuln(f.stock)) * stake
			f.stake = stake
			f.gExp = raid == 1 && f.occ == 0 && f.stock == 1 && f.seenNow
			if f.occ != 1 {
				e.expo += f.heat
				if f.stock <= cfg.HazLow {
					e.expoLow += f.heat
				}
			}
		}
		their := f.wThem + loose
		f.deny = cfg.DenyW * deny * f.es * their / math.Max(cfg.DenyHorizon, float64(e.maxTurn-e.turn))
		if f.root && f.eroot && f.occ != 2 {
			f.deny = math.Max(f.deny, cfg.DenyW*deny*their/60.0)
		}
		f.holdVal = f.protect + f.deny
		if f.root {
			f.holdVal += cfg.RootBias
		}

		// Nonlinear phase-aware tactical shaping (dock access, contest urgency, holding balance).
		if e.players < 3 {
			phase := math.Min(1.0, float64(e.turn)/240.0)
			stockNorm := float64(f.stock) / float64(max(1, int(w.rules.FieldFlowers)))
			dock := 1.0 / float64(1+min(15, f.dh))
			f.learned = math.Max(-0.6, math.Min(0.6,
				0.2712*math.Tanh(2*dock+stockNorm-phase-0.7)-
					0.2035*math.Tanh(2*f.es-stockNorm+f.pSafe-0.8)+
					0.2185*math.Tanh(2*phase+stockNorm-dock-0.8)-
					0.2135*math.Tanh(2*f.pSafe-2*f.es+dock-0.8)))
			f.learnedHold = math.Max(-0.6, math.Min(0.6,
				-0.1965*math.Tanh(2*dock-stockNorm+f.es-0.5)-
					0.2661*math.Tanh(phase+2*f.es-f.pSafe-0.7)))
		}
	}
}

func (e *pvpEngine) relayPrep(w *World) {
	for i := range e.relStand {
		e.relStand[i] = -1
	}
	if e.cfg.Relay <= 0 {
		return
	}
	for bi := range e.bees {
		be := &e.bees[bi]
		if be.flower || be.done || e.adjE[be.at] > 0 || !e.handIn(w, be.at) || be.memLastAt != be.at {
			continue
		}
		fi := e.fieldID[be.at]
		if fi < 0 {
			continue
		}
		if f := &e.fields[fi]; f.alive && f.stock <= f.keep {
			e.relStand[be.at] = bi
		}
	}
}

func (e *pvpEngine) relayNeighbor(w *World, fhex int) int {
	if e.cfg.Relay <= 0 || e.cfg.RelayHome <= 0 {
		return -1
	}
	bestR := -1
	for d := 0; d < 6; d++ {
		nb := w.adj[fhex][d]
		if nb >= 0 && e.relStand[nb] >= 0 && (len(e.relBook) == 0 || !e.relBook[e.relStand[nb]]) {
			bestR = nb
			break
		}
	}
	return bestR
}

func (e *pvpEngine) relayPace(w *World, beeHex, fi, tgo, walk int) (rh int, fdur float64) {
	f := &e.fields[fi]
	if walk >= pvpInf {
		return -1, float64(pvpInf)
	}
	if f.root {
		return -1, float64(tgo + 2)
	}
	walkDur := math.Max(2.0, float64(tgo+walk+2))
	if rh = e.relayNeighbor(w, f.hex); rh >= 0 {
		rp := math.Max(0.25, e.relayP(w))
		relDur := float64(tgo) + 1.0 + 1.0/rp
		if relDur < walkDur {
			return rh, relDur
		}
	}
	_ = beeHex
	return -1, walkDur
}

func (e *pvpEngine) findRobPosts(w *World) {
	for i := range e.posts {
		e.posts[i].taken = false
	}
	e.posts = e.posts[:0]
	cfg := &e.cfg
	if cfg.Rob <= 0 {
		return
	}
	deny := e.denyW()
	per := math.Max(0.05, 1.0-cfg.PreyDecay)
	reg := float64(max(1, int(w.rules.RegrowInterval)))

	passing := make([]float64, e.n)
	stable := make([]float64, e.n)
	hasAny := false
	for i := 0; i < e.n; i++ {
		p := e.prey[i] * per
		st := 0.0
		if cfg.RootPrey > 0 {
			if fi := e.fieldID[i]; fi >= 0 && e.fields[fi].alive && e.fields[fi].occ == 2 {
				r := cfg.RootPrey / reg
				if r > p {
					p = r
					st = r
				}
			}
		}
		if p >= 0.004 {
			passing[i] = p
			stable[i] = st
			hasAny = true
		}
	}
	if !hasAny {
		return
	}

	type cand struct {
		hex int
		v   float64
	}
	var cs []cand
	for c := 0; c < e.n; c++ {
		if e.isBlocked(w, c) || e.home[c] == 0 {
			continue
		}
		sum := 0.0
		for d := 0; d < 6; d++ {
			if nb := w.adj[c][d]; nb >= 0 {
				sum += passing[nb]
			}
		}
		if sum < 0.004 {
			continue
		}
		home := 0.0
		if dh := e.home[c]; dh < pvpInf {
			home = math.Exp(-float64(dh) * 0.08)
		}
		v := cfg.Rob * sum * cfg.StealP * (deny*cfg.EnemyBank + home) * e.growth()
		if !(e.adjE[c] >= 2 && v < 0.025) {
			cs = append(cs, cand{hex: c, v: v})
		}
	}
	if len(cs) == 0 {
		return
	}
	sort.Slice(cs, func(i, j int) bool {
		if math.Abs(cs[i].v-cs[j].v) > 1e-9 {
			return cs[i].v > cs[j].v
		}
		return cs[i].hex < cs[j].hex
	})

	clear(e.cover)
	picked := 0
	used := make([]bool, len(cs))
	for picked < cfg.RobPosts {
		bestIdx := -1
		bestVal := 0.0
		bestStable := 0.0
		for i, c := range cs {
			if used[i] {
				continue
			}
			sum := 0.0
			stSum := 0.0
			for d := 0; d < 6; d++ {
				if nb := w.adj[c.hex][d]; nb >= 0 && passing[nb] > 0 {
					wgt := math.Pow(cfg.RobSpread, float64(e.cover[nb]))
					sum += passing[nb] * wgt
					stSum += stable[nb] * wgt
				}
			}
			home := 0.0
			if dh := e.home[c.hex]; dh < pvpInf {
				home = math.Exp(-float64(dh) * 0.08)
			}
			v := cfg.Rob * sum * cfg.StealP * (deny*cfg.EnemyBank + home) * e.growth()
			if v > bestVal+1e-9 {
				bestVal = v
				bestIdx = i
				if sum > 0 {
					bestStable = stSum / sum
				}
			}
		}
		if bestIdx < 0 || bestVal < 0.004 {
			break
		}
		used[bestIdx] = true
		hx := cs[bestIdx].hex
		for d := 0; d < 6; d++ {
			if nb := w.adj[hx][d]; nb >= 0 {
				e.cover[nb]++
			}
		}
		dist := make([]int, e.n)
		e.bfsFromHexes(w, dist, []int{hx})
		e.posts = append(e.posts, pPost{
			hex:    hx,
			val:    bestVal,
			stable: bestStable,
			dist:   dist,
		})
		picked++
	}
	e.findIntercepts(w)
	e.findBeeSeals(w)
}

func (e *pvpEngine) findIntercepts(w *World) {
	if len(e.enemyHives) == 0 {
		return
	}
	cfg := &e.cfg
	deny := e.denyW()
	walks := 0
	const maxWalks = 24
	var path [12]int
	for _, eb := range e.enemyBees {
		if walks >= maxWalks {
			break
		}
		ent := w.entity[eb]
		if ent == nil || !ent.HasFlower {
			continue
		}
		n := 0
		c := eb
		for n < len(path) && e.ehome[c] > 0 && e.ehome[c] < pvpInf {
			next := -1
			for d := 0; d < 6; d++ {
				m := w.adj[c][d]
				if m >= 0 && e.isPassable(w, m) && e.ehome[m] < e.ehome[c] && (next < 0 || e.ehome[m] < e.ehome[next]) {
					next = m
				}
			}
			if next < 0 {
				break
			}
			path[n] = next
			n++
			c = next
		}
		found := false
		for t := 1; t <= n && !found && walks < maxWalks; t++ {
			p := path[t-1]
			for d := 0; d < 6; d++ {
				x := w.adj[p][d]
				if x < 0 || !e.isPassable(w, x) || x == eb || (t > 1 && x == path[t-2]) {
					continue
				}
				onPath := false
				for k := 0; k < n; k++ {
					if path[k] == x {
						onPath = true
						break
					}
				}
				if onPath {
					continue
				}
				if en := w.entity[x]; en != nil && (en.Type == arena.HIVE || (en.Type == arena.BEE && en.Player != w.player)) {
					continue
				}
				near := false
				for i := range e.bees {
					if be := &e.bees[i]; !be.flower && !be.done && e.hexDist(w, be.at, x) <= t {
						near = true
						break
					}
				}
				if !near {
					continue
				}
				dist := make([]int, e.n)
				e.bfsFromHexes(w, dist, []int{x})
				walks++
				ok := false
				for i := range e.bees {
					if be := &e.bees[i]; !be.flower && !be.done && dist[be.at] <= t {
						ok = true
						break
					}
				}
				if !ok {
					if walks >= maxWalks {
						break
					}
					continue
				}
				home := 0.0
				if dh := e.home[x]; dh < pvpInf {
					home = math.Exp(-float64(dh) * 0.08)
				}
				v := 0.5 * cfg.StealP * (deny*cfg.EnemyBank + home) / float64(t+1)
				dup := false
				for j := range e.posts {
					if e.posts[j].hex == x {
						e.posts[j].val += v
						dup = true
					}
				}
				if !dup {
					e.posts = append(e.posts, pPost{hex: x, val: v, dist: dist})
				}
				found = true
				break
			}
		}
	}
}

func (e *pvpEngine) findWallBreaks(w *World) {
	e.breaks = e.breaks[:0]
	if len(e.walls) == 0 {
		return
	}
	freeAdj := func(h int) int {
		n := 0
		for d := 0; d < 6; d++ {
			if nb := w.adj[h][d]; nb >= 0 && !e.isBlocked(w, nb) {
				n++
			}
		}
		return n
	}
	ticks := float64(e.ticksLeft(w))

	blockedFields := 0
	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive || f.eroot {
			continue
		}
		if e.home[f.hex] >= pvpInf || (e.wallDist[f.hex] < pvpInf && e.home[f.hex] > (e.wallDist[f.hex]+3)/4+3) {
			blockedFields++
		}
	}

	type cand struct {
		hex int
		val float64
	}
	var cs []cand
	for _, wl := range e.walls {
		val := 0.0
		if fi := e.fieldID[wl]; fi >= 0 && e.fields[fi].stock > 0 {
			val += float64(e.fields[fi].stock) + 0.45*ticks
		}
		for d := 0; d < 6; d++ {
			nb := w.adj[wl][d]
			if nb >= 0 {
				if ent := w.entity[nb]; ent != nil && ent.Type == arena.HIVE && ent.Player == w.player {
					fa := freeAdj(nb)
					val += 18.0 / float64((1+fa)*(1+fa))
				}
			}
		}
		minR := pvpInf
		maxR := 0
		hasUnreach := false
		for d := 0; d < 6; d++ {
			nb := w.adj[wl][d]
			if nb < 0 || w.terrain[nb] == arena.ROCK {
				continue
			}
			if e.home[nb] < pvpInf {
				if e.home[nb] < minR {
					minR = e.home[nb]
				}
				if e.home[nb] > maxR {
					maxR = e.home[nb]
				}
			} else {
				hasUnreach = true
			}
		}
		if minR <= 8 && (hasUnreach || (blockedFields > 0 && maxR >= minR+4)) {
			val += e.cfg.AccessW * 1.5
		}
		if val > 0.5 {
			cs = append(cs, cand{hex: wl, val: val * e.cfg.BreakW})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		if math.Abs(cs[i].val-cs[j].val) > 1e-9 {
			return cs[i].val > cs[j].val
		}
		return cs[i].hex < cs[j].hex
	})
	if len(cs) > e.cfg.BreakMax {
		cs = cs[:e.cfg.BreakMax]
	}
	for _, c := range cs {
		dist := make([]int, e.n)
		e.bfsWeighted(w, dist, []int{c.hex}, true, e.cfg.WallSteps, 0)
		e.breaks = append(e.breaks, pBreak{
			hex:  c.hex,
			val:  c.val,
			dist: dist,
		})
	}
}

func (e *pvpEngine) findSeals(w *World) {
	e.seals = e.seals[:0]
	if e.cfg.SealW <= 0 || e.cfg.SealMax <= 0 || e.bank < int(w.rules.WallCost)+int(w.rules.BeeCost) || e.turn < 60 || len(e.enemyBees) == 0 || len(e.enemyHives) == 0 {
		return
	}
	risk := e.sealRisk()
	// Candidate narrow choke empty hexes adjacent to at least one threatened owned live root field.
	type cand struct {
		hex   int
		stake float64
		val   float64
	}
	var cs []cand
	seenC := make(map[int]bool)
	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive || !f.root || f.heat < 0.25 || f.stake <= 1.0 {
			continue
		}
		for d := 0; d < 6; d++ {
			nb := w.adj[f.hex][d]
			if nb < 0 || seenC[nb] || w.terrain[nb] != arena.EMPTY || w.entity[nb] != nil || e.home[nb] == 0 {
				continue
			}
			// Never seal adjacent to our hives (d=1 docks) and never disconnect map paths.
			if e.handIn(w, nb) {
				continue
			}
			seenC[nb] = true
			openNbs := 0
			for d2 := 0; d2 < 6; d2++ {
				if nb2 := w.adj[nb][d2]; nb2 >= 0 && !e.isBlocked(w, nb2) {
					openNbs++
				}
			}
			if openNbs > 3 {
				continue
			}
			if w.wouldDisconnect(nb) {
				continue
			}
			if f.de < e.ehome[nb] {
				continue // already past enemy side
			}
			prot := f.stake
			v := e.cfg.SealW * risk * prot
			if v >= 0.12 {
				cs = append(cs, cand{hex: nb, stake: prot, val: v})
			}
		}
	}
	if len(cs) == 0 {
		return
	}
	sort.Slice(cs, func(i, j int) bool {
		if math.Abs(cs[i].val-cs[j].val) > 1e-9 {
			return cs[i].val > cs[j].val
		}
		return cs[i].hex < cs[j].hex
	})
	if len(cs) > 8 {
		cs = cs[:8]
	}

	var filtered []cand
	for _, c := range cs {
		e.avoid[c.hex] = true
		e.bfs(w, e.tmpD, e.enemyHives, e.avoid)
		e.avoid[c.hex] = false

		protectedCount := 0
		protectedStake := 0.0
		for fi := range e.fields {
			f := &e.fields[fi]
			if !f.alive || !f.root || f.stake <= 1.0 {
				continue
			}
			baseD := e.ehome[f.hex]
			newD := e.tmpD[f.hex]
			if newD >= pvpInf || (baseD < pvpInf && newD-baseD >= 3) {
				protectedCount++
				protectedStake += f.stake
			}
		}
		if protectedCount >= 2 || (protectedCount >= 1 && protectedStake >= 16.0) {
			filtered = append(filtered, cand{
				hex:   c.hex,
				stake: protectedStake,
				val:   e.cfg.SealW * risk * protectedStake,
			})
		}
	}
	if len(filtered) == 0 {
		return
	}
	sort.Slice(filtered, func(i, j int) bool {
		if math.Abs(filtered[i].val-filtered[j].val) > 1e-9 {
			return filtered[i].val > filtered[j].val
		}
		return filtered[i].hex < filtered[j].hex
	})
	if len(filtered) > e.cfg.SealMax {
		filtered = filtered[:e.cfg.SealMax]
	}
	for _, c := range filtered {
		dist := make([]int, e.n)
		e.bfsFromHexes(w, dist, []int{c.hex})
		e.seals = append(e.seals, pSeal{
			hex:   c.hex,
			val:   c.val,
			stake: c.stake,
			dist:  dist,
		})
	}
}

func (e *pvpEngine) reflex(w *World) {
	aimed := make([]int, e.n)
	for bi := range e.bees {
		be := &e.bees[bi]
		be.fi = -1
		be.thex = -1
		be.done = false
		be.act = paStay
		be.seg = psMid
		be.pri = 0
		be.static = false
		be.allowWalls = false
		be.moved = false
		be.wanted = false
		be.moveTo = -1
		be.idleLate = false
		be.foraged = false
		be.delivered = false
		be.state = 0
		be.dep = -1
		be.depth = 0
		be.nfw = 0
		be.note = ""

		threat := e.adjE[be.at] > 0
		if be.flower {
			be.task = ptHome
			be.done = true
			if e.handIn(w, be.at) {
				be.act = paDeliver
				be.static = true
				be.delivered = true
				if threat {
					be.seg = psEarly
					be.pri = e.cfg.HandInPri
				}
				be.note = "deposit"
			} else {
				be.note = "return"
			}
			continue
		}

		// Empty bee adjacent to a carrying enemy: reflex steal!
		if be.memTask == ptBuild && be.memHex == e.site && e.site >= 0 {
			continue
		}
		bestDir := arena.E
		bestTgt := -1
		bestPri := -1.0
		for d := 0; d < 6; d++ {
			nb := w.adj[be.at][d]
			if nb < 0 || !w.visible[nb] {
				continue
			}
			ne := w.entity[nb]
			if ne == nil || ne.Player == w.player || ne.Type != arena.BEE || !ne.HasFlower {
				continue
			}
			if aimed[nb] > 0 {
				continue // OneThief: avoid over-committing 2 bees to 1 carrier unless needed
			}
			p := e.cfg.StealPri
			if e.ehome[nb] == 1 {
				p = e.cfg.StealHive
			}
			if p > bestPri {
				bestPri = p
				bestTgt = nb
				bestDir = allDirs[d]
			}
		}
		if bestTgt >= 0 {
			aimed[bestTgt]++
			be.task = be.memTask
			be.thex = be.memHex
			be.done = true
			be.act = paAttack
			be.dir = bestDir
			be.static = true
			be.seg = psEarly
			be.pri = bestPri
			be.note = "steal"
		}
	}
}

type pvpOpt struct {
	task pvpTask
	fi   int
	hex  int
	rate float64
}

func (e *pvpEngine) harvestRate(w *World, beeAt, fi int, leave float64, phantom bool) (float64, bool) {
	f := &e.fields[fi]
	if !f.alive {
		return 0, false
	}
	on := !phantom && beeAt == f.hex
	if f.occ == 1 && !on {
		return 0, false
	}
	bi := e.beeAt[beeAt]
	if phantom {
		bi = -1
	}
	if f.holder >= 0 && f.holder != bi {
		return 0, false
	}
	if f.stock-f.claims <= f.keep {
		return 0, false
	}
	if !on && f.occ == 2 {
		return 0, false
	}
	dist := e.fieldDist(w, fi)
	tgo := dist[beeAt]
	if on {
		tgo = 0
	}
	if tgo >= pvpInf {
		return 0, false
	}
	if f.dh >= pvpInf {
		return 0, false
	}
	if !on && f.dh >= 2 && f.queued >= max(1, (f.dh+1)/2) {
		return 0, false
	}
	walk := pvpInf
	if f.dh < pvpInf {
		walk = f.dh + 2*f.queued
	}
	if e.siteETA < pvpInf && !f.root && e.siteDist[f.hex] < pvpInf {
		siteWalk := max(tgo+e.siteDist[f.hex], e.siteETA) - tgo - 1 + 2*f.queued
		if siteWalk < 0 {
			siteWalk = 0
		}
		if siteWalk < walk {
			walk = siteWalk
		}
	}
	_, fdur := e.relayPace(w, beeAt, fi, tgo, walk)
	if fdur >= float64(pvpInf) || e.turn+int(math.Ceil(fdur)) >= e.maxTurn {
		return 0, false
	}
	deny := e.denyW()
	val := f.pSafe - (1.0-f.pSafe)*deny*e.cfg.RobCost + e.cfg.HarvestDeny*deny*f.es*e.cfg.EnemyBank
	killRate := 0.0
	if !phantom && f.keep == 0 && f.eroot && f.stock == 1 && f.claims == 0 && (tgo <= 2 || (f.occ == 0 && tgo <= 4)) {
		killRate = math.Max(0, deny*f.wThem-f.wUs) * math.Exp(-float64(tgo)*(e.cfg.Churn0+e.cfg.Churn1*f.heat)) / float64(tgo+2)
	} else if f.keep == 0 {
		val += (deny*f.wThem - f.wUs) / float64(max(1, f.stock-f.claims))
	}
	if f.keep > 0 && f.stock-f.claims == int(w.rules.FieldFlowers) && e.ticksLeft(w) > 0 {
		val += e.growth() * e.omega(f.dh)
	}
	if val <= 0 && killRate <= 0 {
		return 0, false
	}
	baseR := 0.0
	if val > 0 {
		v := val * math.Exp(-float64(tgo)*(e.cfg.Churn0+e.cfg.Churn1*f.heat))
		baseR = v / fdur
	}
	r := baseR + killRate
	if on && (f.root || e.relayNeighbor(w, f.hex) >= 0) {
		r += f.holdVal
	} else if on {
		if f.keep > 0 {
			r -= (f.hz*e.vuln(f.stock-1) + math.Min(1.0, e.grabRate()*f.heat) + f.near*e.vuln(f.stock-1)) * (f.wUs + 1.0) * float64(2*f.dh+1) / fdur
		}
	} else {
		r -= leave
	}
	_ = bi
	return r, r > 0.005
}

func (e *pvpEngine) holdRate(w *World, beeAt, fi int, leave float64, phantom bool) (float64, bool) {
	f := &e.fields[fi]
	if !f.alive || f.occ == 2 || f.holdVal <= 0 {
		return 0, false
	}
	if f.occ == 1 && (phantom || beeAt != f.hex) {
		return 0, false
	}
	if f.holder >= 0 {
		return 0, false
	}
	tgo := e.fieldDist(w, fi)[beeAt]
	if !phantom && beeAt == f.hex {
		tgo = 0
	}
	if tgo >= pvpInf {
		return 0, false
	}
	h := e.cfg.HoldHorizon
	r := f.holdVal * h / (h + float64(tgo)) * math.Exp(-float64(tgo)*(e.cfg.Churn0+e.cfg.Churn1*f.heat+f.near))
	return r, r > 0
}

func (e *pvpEngine) bestOption(w *World, beeAt int, memTask pvpTask, memHex int, isPhantom bool, freeIncome float64) pvpOpt {
	o := pvpOpt{task: ptIdle, fi: -1, hex: -1}
	stick := 1.0 + e.cfg.Stick
	leave := 0.0
	bi := -1
	if !isPhantom {
		bi = e.beeAt[beeAt]
		if fi := e.fieldID[beeAt]; fi >= 0 && e.fields[fi].alive {
			leave = e.fields[fi].protect
		}
	}

	for fi := range e.fields {
		f := &e.fields[fi]
		if !f.alive {
			continue
		}
		if r, ok := e.harvestRate(w, beeAt, fi, leave, isPhantom); ok {
			r *= 1.0 + f.learned
			if memTask == ptHarvest && memHex == f.hex {
				r *= stick
			}
			if r > o.rate {
				o = pvpOpt{task: ptHarvest, fi: fi, hex: f.hex, rate: r}
			}
		}
		if r, ok := e.holdRate(w, beeAt, fi, leave, isPhantom); ok {
			r *= 1.0 + f.learnedHold
			if isPhantom || beeAt != f.hex {
				r -= leave
			}
			if memTask == ptHold && memHex == f.hex {
				r *= stick
			}
			if r > o.rate {
				o = pvpOpt{task: ptHold, fi: fi, hex: f.hex, rate: r}
			}
		}
	}

	if !isPhantom && e.site >= 0 && !e.siteTaken && e.home[e.site] < pvpInf && !(e.openBeesOn() && e.openBees() < e.cfg.OpenBees) {
		was := memTask == ptBuild && memHex == e.site
		own := 0.0
		if !was {
			own = freeIncome
		}
		d := e.siteDist[beeAt]
		if d < pvpInf && (was || (d <= e.siteNear && e.canAffordWithout(w, d+e.cfg.BuildWait+e.siteRace(), own))) {
			r := (e.siteNet + float64(w.rules.HiveCost+w.rules.BeeCost)) / float64(d+2)
			if was {
				r *= 3.0
			}
			if r > o.rate {
				o = pvpOpt{task: ptBuild, fi: -1, hex: e.site, rate: r}
			}
		}
	}

	for pi := range e.posts {
		p := &e.posts[pi]
		if p.taken {
			continue
		}
		if occ := e.beeAt[p.hex]; occ >= 0 && occ != bi {
			continue
		}
		tgo := p.dist[beeAt]
		if tgo >= pvpInf {
			continue
		}
		r := p.val * (e.cfg.HoldHorizon / (e.cfg.HoldHorizon + float64(tgo))) * math.Exp(-float64(tgo)*e.cfg.Churn0)
		if tgo > 0 {
			r -= leave
		}
		if memTask == ptRob && memHex == p.hex {
			r *= stick
		}
		if r > o.rate {
			o = pvpOpt{task: ptRob, fi: pi, hex: p.hex, rate: r}
		}
	}

	for bi := range e.breaks {
		br := &e.breaks[bi]
		if br.taken {
			continue
		}
		steps := (br.dist[beeAt] + 3) / 4
		if steps >= pvpInf/4 {
			continue
		}
		r := br.val / float64(steps+e.cfg.WallSteps+2)
		if steps > 1 {
			r -= leave
		}
		if memTask == ptBreak && memHex == br.hex {
			r *= stick
		}
		if r > o.rate {
			o = pvpOpt{task: ptBreak, fi: bi, hex: br.hex, rate: r}
		}
	}

	for si := range e.seals {
		sl := &e.seals[si]
		if sl.taken {
			continue
		}
		tgo := sl.dist[beeAt]
		if tgo >= pvpInf {
			continue
		}
		r := sl.val / float64(tgo+2)
		if tgo > 1 {
			r -= leave
		}
		if r > o.rate {
			o = pvpOpt{task: ptSeal, fi: si, hex: sl.hex, rate: r}
		}
	}

	return o
}

func (e *pvpEngine) assign(w *World) {
	e.siteETA = pvpInf
	if e.site >= 0 && len(e.siteDist) == e.n {
		for i := range e.bees {
			be := &e.bees[i]
			if be.memTask == ptBuild && be.memHex == e.site {
				if d := e.siteDist[be.at]; d <= 10 {
					e.siteETA = d
				}
				break
			}
		}
	}
	e.siteNear = pvpInf
	if e.site >= 0 {
		for i := range e.bees {
			if !e.bees[i].done {
				if d := e.siteDist[e.bees[i].at]; d < e.siteNear {
					e.siteNear = d
				}
			}
		}
	}
	if e.cfg.TripClaim > 0 {
		for i := range e.bees {
			be := &e.bees[i]
			if !be.flower || be.memTrip < 0 || be.memTrip >= len(e.fields) {
				continue
			}
			f := &e.fields[be.memTrip]
			if f.alive && f.occ == 0 && f.holder < 0 && f.dh <= e.cfg.TripClaim {
				f.holder = i
				f.claims++
			}
		}
	}
	for i := range e.bees {
		if be := &e.bees[i]; be.done && be.task == ptRob {
			for k := range e.posts {
				if e.posts[k].hex == be.thex {
					e.posts[k].taken = true
				}
			}
		}
	}

	open := 0
	for i := range e.bees {
		if !e.bees[i].done {
			open++
		}
	}
	if len(e.relBook) != len(e.bees) {
		e.relBook = make([]bool, len(e.bees))
	}
	clear(e.relBook)

	if open == 0 {
		return
	}
	opts := make([]pvpOpt, len(e.bees))
	fresh := make([]bool, len(e.bees))
	freeShare := e.income / float64(max(1, len(e.bees)))

	for open > 0 {
		top := -1
		for i := range e.bees {
			if e.bees[i].done {
				continue
			}
			if !fresh[i] {
				opts[i] = e.bestOption(w, e.bees[i].at, e.bees[i].memTask, e.bees[i].memHex, false, freeShare)
				fresh[i] = true
			}
			if top < 0 || opts[i].rate > opts[top].rate+1e-9 || (math.Abs(opts[i].rate-opts[top].rate) <= 1e-9 && e.bees[i].at < e.bees[top].at) {
				top = i
			}
		}
		if top < 0 {
			break
		}
		be := &e.bees[top]
		o := opts[top]
		be.task, be.thex, be.fi, be.rate, be.done = o.task, o.hex, o.fi, o.rate, true
		open--

		// If a stationary relayer moves off its dock, invalidate harvests that counted on it.
		if e.relStand[be.at] == top && o.task != ptIdle && o.hex != be.at {
			e.relStand[be.at] = -1
			for i := range e.bees {
				if !e.bees[i].done && fresh[i] && opts[i].task == ptHarvest && e.hexDist(w, e.fields[opts[i].fi].hex, be.at) == 1 {
					fresh[i] = false
				}
			}
		}

		switch o.task {
		case ptHarvest:
			f := &e.fields[o.fi]
			if rh := e.relayNeighbor(w, f.hex); !f.root && rh >= 0 {
				ri := e.relStand[rh]
				if ri >= 0 && ri < len(e.relBook) {
					e.relBook[ri] = true
					for i := range e.bees {
						if !e.bees[i].done && fresh[i] && opts[i].task == ptHarvest && e.hexDist(w, e.fields[opts[i].fi].hex, rh) == 1 {
							fresh[i] = false
						}
					}
				}
			}
			f.claims++
			if f.root || be.at == f.hex {
				f.holder = top
			} else {
				f.queued++
			}
		case ptHold:
			e.fields[o.fi].holder = top
		case ptBuild:
			e.siteTaken = true
		case ptRob:
			e.posts[o.fi].taken = true
		case ptBreak:
			e.breaks[o.fi].taken = true
		case ptSeal:
			e.seals[o.fi].taken = true
		}

		// Invalidate competing options targeting the same slot.
		for i := range e.bees {
			if !e.bees[i].done && fresh[i] {
				sameField := (o.task == ptHarvest || o.task == ptHold) &&
					(opts[i].task == ptHarvest || opts[i].task == ptHold) &&
					opts[i].fi == o.fi
				sameTaskSlot := opts[i].task == o.task && (opts[i].fi == o.fi || o.task == ptBuild)
				if sameField || sameTaskSlot {
					fresh[i] = false
				}
			}
		}
	}
}

func (e *pvpEngine) siteRace() int {
	return 0
}
