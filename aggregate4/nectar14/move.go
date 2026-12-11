package nectarstable14

import (
	"math"
	"slices"
	"sort"
)

// goalMap: steps to a goal (a hex, or -1: the nearest free hex next to one
// of our hives), round the units that will not move this turn
func (b *Bot) goalMap(goal int32, plain bool) []int16 {
	key := goal * 2
	if plain {
		key++
	}
	if m, ok := b.goalMaps[key]; ok {
		return m
	}
	var m []int16
	if n := len(b.freeMaps); n > 0 {
		m, b.freeMaps = b.freeMaps[n-1], b.freeMaps[:n-1]
	} else {
		m = make([]int16, b.N)
	}
	block := b.blockS
	if plain {
		block = nil
	}
	src := b.src[:0]
	if goal == -1 {
		for _, h := range b.hives {
			for _, n := range b.nb[h] {
				if n >= 0 && b.pass[n] && !b.wall[n] && (plain || !b.blockS[n]) {
					src = append(src, n)
				}
			}
		}
		if len(src) == 0 || b.sealed {
			src = b.walledIn(src)
		}
	} else {
		src = append(src, goal)
	}
	if s := b.split; b.cfg.PlugWalkIn && s != nil && goal >= 0 && len(s.plug) > 1 && slices.Contains(s.plug, goal) {
		// PlugWalkIn: the way to a plug hex goes on our side, not over
		// the other plug hexes and round by theirs
		blk := make([]bool, b.N)
		if block != nil {
			copy(blk, block)
		}
		for _, c := range s.plug {
			if c != goal {
				blk[c] = true
			}
		}
		block = blk
	}
	b.bfs(m, src, block)
	b.src = src
	b.goalMaps[key] = m
	return m
}

// resolveMoves: a step for every bee that walks, no two onto the same hex.
// A bee may step onto the hex of a bee of ours that steps away: its order
// then comes after that one's.
func (b *Bot) resolveMoves() {
	if b.goalMaps == nil {
		b.goalMaps = map[int32][]int16{}
	}
	for k, m := range b.goalMaps {
		b.freeMaps = append(b.freeMaps, m)
		delete(b.goalMaps, k)
	}
	if b.dangerMaps == nil {
		b.dangerMaps = map[int32][]int16{}
	}
	for k, m := range b.dangerMaps {
		b.freeMaps = append(b.freeMaps, m)
		delete(b.dangerMaps, k)
	}
	for i := range b.N {
		b.blockS[i] = false
		b.resv[i] = -1
	}
	for _, e := range b.ebees {
		b.blockS[e] = true
	}
	order := make([]int, 0, len(b.bees))
	for i := range b.bees {
		be := &b.bees[i]
		be.state, be.depth, be.dep, be.asker = 0, 0, -1, -1
		if be.act != aMove {
			b.blockS[be.at] = true
		} else {
			order = append(order, i)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return b.bees[order[i]].pri > b.bees[order[j]].pri })
	b.relayAvail()
	if b.cfg.Yield {
		b.forward(order)
	}
	for _, i := range order {
		b.resolve(i)
	}
	if b.cfg.EarlyMove {
		// next to their bees a step is a race: against the attack that would
		// stop it, and against their step onto the same hex
		for _, i := range order {
			be := &b.bees[i]
			if be.act == aMove && be.seg == sNormal && (b.adjE[be.at] > 0 || b.adjE[be.to] > 0) {
				be.seg = sEarly
				if be.pri < b.cfg.EarlyMovePri {
					be.pri = b.cfg.EarlyMovePri
				}
			}
		}
	}
	// a move that must come first takes the moves it waits for with it
	for _, i := range order {
		be := &b.bees[i]
		if be.act == aMove && be.seg == sEarly {
			for d, p := be.dep, be.pri; d >= 0; d = b.bees[d].dep {
				p += 0.01
				b.bees[d].seg, b.bees[d].pri = sEarly, p
			}
		}
	}
	if b.resvNow == nil {
		b.resvNow = make([]bool, b.N)
	}
	for i := range b.N {
		b.resvNow[i] = b.resv[i] >= 0
	}
}

type cand struct {
	hex  int32
	dir  int8
	cost float64
	way  int // what the step costs the other bees (Yield)
}

func (b *Bot) resolve(i int) {
	be := &b.bees[i]
	if be.state != 0 {
		return
	}
	if be.act != aMove {
		be.state = 2
		return
	}
	be.state = 1
	be.wanted = true
	var cs [6]cand
	list, limit, ok := b.steps(i, &cs)
	if ok {
		limit = b.headOn(i, list, limit)
		b.byCost(i, list)
		if b.tracing() {
			b.tracef("t%d   step %s goal %s limit %.1f:", b.turn, b.hexName(be.at), b.hexName(be.goal), limit)
			for _, c := range list {
				b.tracef(" %s=%.1f(wall %v resv %d bee %d)", b.hexName(c.hex), c.cost, b.wall[c.hex], b.resv[c.hex], b.beeAt[c.hex])
			}
			b.tracef("\n")
		}
		if b.take(i, list, limit) {
			if be.mem != nil {
				be.mem.waited = 0
			}
			return
		}
	}
	if be.mem != nil {
		if be.waits {
			be.mem.waited++
			b.stats["waits for a way to clear"]++
		} else {
			be.mem.waited = 0
		}
	}
	be.act, be.to, be.dir, be.state = aStay, -1, -1, 2
}

// steps: the hexes bee i may step onto and what each costs (not sorted),
// and the most a step may cost; ok false: it has no way, or is there.
// A bee with a flower takes the cheapest way of dangerMap (costs in
// quarter steps); if there is none, and for the other bees, the plain
// rules: the step that gets nearer, or one aside; one back after waiting.
func (b *Bot) steps(i int, cs *[6]cand) (list []cand, limit float64, ok bool) {
	be := &b.bees[i]
	waited := be.mem != nil && be.mem.stuck >= b.cfg.MoveSlack
	n := 0
	if be.flower && b.cfg.DangerPath {
		if g := b.dangerMap(be.goal); g[be.at] < inf {
			cur := g[be.at]
			if cur == 0 {
				return nil, 0, false
			}
			for d, h := range b.nb[be.at] {
				if h < 0 || !b.pass[h] || b.blockS[h] || g[h] >= inf {
					continue
				}
				cs[n] = cand{hex: h, dir: int8(d), cost: float64(int(g[h]) + b.stepCost(h))}
				n++
			}
			limit = float64(cur)
			if waited {
				limit += 4
			}
			return cs[:n], limit, true
		}
	}
	g := b.goalMap(be.goal, false)
	if g[be.at] >= inf {
		g = b.goalMap(be.goal, true)
	}
	cur := g[be.at]
	be.waits = false
	if b.cfg.WaitDetour > 0 && !waited && !be.flower && be.mem != nil && be.mem.waited < b.cfg.WaitMax {
		// a way round what stands in it this turn, much longer than the
		// way once it has moved: wait for it (WaitDetour)
		if p := b.goalMap(be.goal, true); p[be.at] < inf && (cur >= inf || int(cur)-int(p[be.at]) > b.cfg.WaitDetour) {
			g, cur, be.waits = p, p[be.at], true
		}
	}
	if cur >= inf || cur == 0 {
		return nil, 0, false
	}
	// a bee with a flower keeps away from their bees, until it has waited
	// too long: a flower that never arrives is worth nothing
	danger := 0.0
	if be.flower && !waited {
		danger = b.cfg.Danger * math.Min(2, b.robRate()/0.25)
	}
	for d, h := range b.nb[be.at] {
		if h < 0 || !b.pass[h] || b.blockS[h] || g[h] >= inf {
			continue
		}
		cs[n] = cand{hex: h, dir: int8(d), cost: float64(g[h]) + float64(b.stepW(h)) + danger*float64(b.adjE[h])}
		n++
	}
	limit = float64(cur) + 1 + danger*float64(b.adjE[be.at])
	if waited {
		limit++
	}
	return cs[:n], limit, true
}

// headOn (HeadOn): bee i, empty, was resolved first for a bee of ours with
// a flower that steps onto i's hex, while i's own way leads onto that bee's
// hex: the two cannot pass, so i steps aside at once, even a step back, the
// steps off the loaded bee's way first. The new limit.
func (b *Bot) headOn(i int, list []cand, limit float64) float64 {
	be := &b.bees[i]
	if !b.cfg.HeadOn || be.flower || be.asker < 0 {
		return limit
	}
	a := &b.bees[be.asker]
	if !a.flower {
		return limit
	}
	if b.cfg.HeadOnOnly {
		// only a deadlock: the loaded bee has no other free step it may take
		var acs [6]cand
		al, alim, aok := b.steps(be.asker, &acs)
		if !aok {
			return limit
		}
		for _, c := range al {
			if c.hex != be.at && c.cost <= alim && b.resv[c.hex] < 0 && b.beeAt[c.hex] < 0 && !b.wall[c.hex] {
				return limit
			}
		}
	}
	head, best := false, math.Inf(1)
	for _, c := range list {
		best = math.Min(best, c.cost)
	}
	for _, c := range list {
		if c.hex == a.at && c.cost <= limit && (!b.cfg.HeadOnOnly || c.cost == best) {
			head = true
		}
	}
	if !head {
		return limit
	}
	ga := b.goalMap(a.goal, true)
	for k := range list {
		if list[k].hex == a.at {
			list[k].cost = 1e9
		} else if ga[list[k].hex] < ga[a.at] {
			list[k].cost += 0.5 // still on its way
		}
	}
	b.stats["head-on: stepped aside"]++
	b.tracef("t%d head-on: %s steps aside for %s (goal %s)\n", b.turn, b.hexName(be.at), b.hexName(a.at), b.hexName(a.goal))
	return limit + 2.5
}

// byCost: the candidates best first; among equals, with Yield, the one
// that is least in the other bees' way
func (b *Bot) byCost(i int, list []cand) {
	if b.cfg.Yield {
		for k := range list {
			list[k].way = b.inWay(i, list[k].hex)
		}
	}
	sort.SliceStable(list, func(x, y int) bool {
		if list[x].cost != list[y].cost {
			return list[x].cost < list[y].cost
		}
		return list[x].way < list[y].way
	})
}

// forward: before any step is taken, the hexes of every walking bee's best
// step: a bee with a choice can then leave another its only way
func (b *Bot) forward(order []int) {
	if b.sole == nil {
		b.sole = make([]int8, b.N)
	}
	for i := range b.sole {
		b.sole[i] = 0
	}
	for _, i := range order {
		be := &b.bees[i]
		be.nfw = 0
		var cs [6]cand
		list, limit, ok := b.steps(i, &cs)
		if !ok {
			continue
		}
		best := math.Inf(1)
		for _, c := range list {
			best = math.Min(best, c.cost)
		}
		if best > limit {
			continue
		}
		for _, c := range list {
			if c.cost == best {
				be.fw[be.nfw] = c.hex
				be.nfw++
			}
		}
		if be.nfw == 1 {
			b.sole[be.fw[0]]++
		}
	}
}

// inWay: what bee i stepping onto hex h costs the others: the bees that
// have no other step forward than onto h, and the bee of ours on h whose
// way leads through i's own hex (the two cannot change places)
func (b *Bot) inWay(i int, h int32) int {
	be := &b.bees[i]
	k := 2 * int(b.sole[h])
	if be.nfw == 1 && be.fw[0] == h {
		k -= 2
	}
	if o := b.beeAt[h]; o >= 0 && int(o) != i {
		ob := &b.bees[o]
		for _, f := range ob.fw[:ob.nfw] {
			if f == be.at {
				k++
				if ob.nfw == 1 {
					k += 2
				}
			}
		}
	}
	return k
}

// take: bee i steps onto the first of its candidate hexes (best first,
// none above limit) that is free or being left by a bee of ours
func (b *Bot) take(i int, list []cand, limit float64) bool {
	be := &b.bees[i]
	for _, c := range list {
		if c.cost > limit {
			break
		}
		if b.resv[c.hex] >= 0 {
			continue
		}
		if b.wall[c.hex] {
			// a wall in the way: one attack in six breaks it
			be.act, be.dir, be.to, be.state = aAttack, c.dir, -1, 2
			b.stats["wall attacks"]++
			return true
		}
		dep := -1
		if o := int(b.beeAt[c.hex]); o >= 0 {
			ob := &b.bees[o]
			if ob.state == 0 {
				ob.asker = i
				b.resolve(o)
			}
			if ob.state == 1 || ob.act != aMove {
				continue
			}
			dep = o
		}
		b.resv[c.hex] = int16(i)
		be.to, be.dir, be.dep, be.state = c.hex, c.dir, dep, 2
		if dep >= 0 {
			be.depth = b.bees[dep].depth + 1
		}
		return true
	}
	return false
}

// stepCost: what a step onto hex h costs a bee with a flower, in quarter
// steps: a step, and the detour worth making to keep the flower away from
// each of their bees next to h
func (b *Bot) stepCost(h int32) int {
	d := b.cfg.Danger * math.Min(2, b.robRate()/0.25)
	return 4*b.stepW(h) + int(4*d*float64(b.adjE[h])+0.5)
}

// goalHandIn: as dangerMap's goal, the hexes next to our hives only (-1:
// and the hexes next to free relayers)
const goalHandIn = -3

// dangerMap: for a bee with a flower, the cost (quarter steps) of the best
// way from each hex to the goal, where a way past their bees is longer by
// what the flower risks there. A way round is taken when it is short
// enough; else the bee goes through: it never waits for danger to pass.
func (b *Bot) dangerMap(goal int32) []int16 {
	if m, ok := b.dangerMaps[goal]; ok {
		return m
	}
	var m []int16
	if n := len(b.freeMaps); n > 0 {
		m, b.freeMaps = b.freeMaps[n-1], b.freeMaps[:n-1]
	} else {
		m = make([]int16, b.N)
	}
	for i := range m {
		m[i] = inf
	}
	// a plain heap of (cost, hex)
	type item struct {
		c int16
		h int32
	}
	var heap []item
	push := func(it item) {
		heap = append(heap, it)
		for k := len(heap) - 1; k > 0; {
			p := (k - 1) / 2
			if heap[p].c <= heap[k].c {
				break
			}
			heap[p], heap[k] = heap[k], heap[p]
			k = p
		}
	}
	pop := func() item {
		top := heap[0]
		last := len(heap) - 1
		heap[0] = heap[last]
		heap = heap[:last]
		for k := 0; ; {
			l, r, sm := 2*k+1, 2*k+2, k
			if l < len(heap) && heap[l].c < heap[sm].c {
				sm = l
			}
			if r < len(heap) && heap[r].c < heap[sm].c {
				sm = r
			}
			if sm == k {
				break
			}
			heap[k], heap[sm] = heap[sm], heap[k]
			k = sm
		}
		return top
	}
	if goal == -1 || goal == goalHandIn {
		for _, h := range b.hives {
			for _, n := range b.nb[h] {
				if n >= 0 && b.pass[n] && !b.wall[n] && !b.blockS[n] && m[n] == inf {
					m[n] = 0
					push(item{0, n})
				}
			}
		}
		if b.sealed {
			// RingSeal: the walls next to our hives end the way home too
			for _, n := range b.walledIn(nil) {
				if m[n] == inf {
					m[n] = 0
					push(item{0, n})
				}
			}
		}
		if goal == -1 && len(b.relHexes) > 0 {
			// next to a free relayer: the wait there for the flower to move
			w := b.relayWait()
			for _, x := range b.relHexes {
				if !b.blockS[x] && w < m[x] {
					m[x] = w
					push(item{w, x})
				}
			}
		}
	} else {
		m[goal] = 0
		push(item{0, goal})
	}
	for len(heap) > 0 {
		it := pop()
		if it.c > m[it.h] {
			continue
		}
		// a step from x onto it.h costs stepCost(it.h)
		c := it.c + int16(b.stepCost(it.h))
		if c >= inf {
			continue
		}
		for _, x := range b.nb[it.h] {
			if x < 0 || !b.pass[x] || c >= m[x] {
				continue
			}
			m[x] = c
			// a standing unit is where a way starts, not what it goes through
			if !b.blockS[x] && !b.pillar[x] {
				push(item{c, x})
			}
		}
	}
	b.dangerMaps[goal] = m
	return m
}

// stepW: steps a step onto hex h costs: one, or what breaking a wall takes
func (b *Bot) stepW(h int32) int {
	if b.wall[h] {
		if b.sealed && b.nextToOurHive(h) {
			return 1 // RingSeal: the way out of the ring
		}
		return max(1, b.cfg.WallSteps)
	}
	return 1
}

// nextToOurHive: hex h is next to a hive of ours
func (b *Bot) nextToOurHive(h int32) bool {
	for _, n := range b.nb[h] {
		if n >= 0 && b.ent[n].kind == eHive && int(b.ent[n].owner) == b.me {
			return true
		}
	}
	return false
}

// walledIn: every hex next to our hives is closed: the walls among them
// are where a way home ends (and has to be broken open)
func (b *Bot) walledIn(src []int32) []int32 {
	for _, h := range b.hives {
		for _, n := range b.nb[h] {
			if n >= 0 && b.wall[n] {
				src = append(src, n)
			}
		}
	}
	return src
}
