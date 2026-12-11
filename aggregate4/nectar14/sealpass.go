package nectarstable14

import "slices"

// SealPass: our own seal lets our bees through (see Config). A seal bee
// never leaves its hex open at the end of a turn on purpose: the bee that
// passes steps on right after it steps off (its order after the seal
// bee's), and each pair of steps is made only when no bee of theirs is
// next to the bee that has to step on (or back): stunned, it could not,
// and the hex would stay open (a stun lasts the rest of the turn; a bee
// makes one order a turn, so a bee of theirs two hexes off cannot stun
// it). A bee of theirs next to the seal hex does not stop it: the server
// takes the players' orders round by round (one order of each, shuffled),
// so at most two orders of theirs fall between our two steps, and a bee
// of theirs steps in only if it was ordered onto a hex our bee stood on.

// sealPassRec: a loaded bee of ours on seal hex s since turn, the seal
// bee aside on a
type sealPassRec struct {
	s, a int32
	w, p *beeMem
	turn int
}

// sealRoom: hex c is on our last seal, with room for a swap round it
// (SealPassRoom free hexes next to it)
func (b *Bot) sealRoom(c int32) bool {
	if !slices.Contains(b.sealHexes, c) {
		return false
	}
	free := 0
	for _, n := range b.nb[c] {
		if n >= 0 && b.pass[n] && b.ent[n].kind == eNone {
			free++
		}
	}
	return free >= max(1, b.cfg.SealPassRoom)
}

// sealPass: the orders of the bees passing through our seal this turn
// (after act, before the moves are resolved)
func (b *Bot) sealPass() {
	if !b.cfg.SealPass {
		b.passes = b.passes[:0]
		return
	}
	if b.goalMaps == nil {
		b.goalMaps = map[int32][]int16{}
	}
	beeOf := func(m *beeMem) int {
		for i := range b.bees {
			if b.bees[i].mem == m {
				return i
			}
		}
		return -1
	}
	used := make([]bool, len(b.bees))
	for _, s := range b.passed {
		if e := b.ent[s]; e.kind != eBee || int(e.owner) != b.me {
			b.stats["seal pass: seal hex found open after a pass"]++
		}
	}
	b.passed = b.passed[:0]
	// the loaded bees half way through
	keep := b.passes[:0]
	for _, r := range b.passes {
		if r.turn != b.turn-1 {
			continue
		}
		wi, pi := beeOf(r.w), beeOf(r.p)
		switch {
		case wi >= 0 && pi >= 0 && b.bees[pi].at == r.s && b.bees[wi].at == r.a:
			w, p := &b.bees[wi], &b.bees[pi]
			used[wi], used[pi] = true, true
			if !p.flower {
				// robbed on the seal: it is the seal bee now, the other is free
				p.task, p.thex, p.act, p.static = tRob, r.s, aStay, true
				used[wi] = false
				b.stats["seal pass: robbed on the seal, it keeps the post"]++
				continue
			}
			in := b.passIn(r.s, r.a, b.goalMap(-1, true))
			if in >= 0 && b.adjE[r.a] == 0 {
				p.act, p.goal, p.pri, p.static = aMove, in, 50, false
				w.act, w.goal, w.pri, w.static = aMove, r.s, 49, false
				w.task, w.thex = tRob, r.s
				p.held = "SEAL PASS: steps on through"
				w.held = "SEAL PASS: back onto the seal"
				b.passed = append(b.passed, r.s)
				b.stats["seal pass: loaded bees through"]++
			} else {
				// it holds the seal with its flower until it is safe
				p.act, p.static = aStay, true
				w.act, w.static = aStay, true
				p.held = "SEAL PASS: waits on the seal"
				w.held = "SEAL PASS: waits aside"
				r.turn = b.turn
				keep = append(keep, r)
				b.stats["seal pass: turns waited on the seal"]++
			}
		case wi >= 0 && b.bees[wi].at == r.a && b.ent[r.s].kind == eNone:
			// the loaded bee did not step on: the seal bee goes back
			w := &b.bees[wi]
			used[wi] = true
			w.act, w.goal, w.pri, w.static = aMove, r.s, 60, false
			w.task, w.thex = tRob, r.s
			w.held = "SEAL PASS: back onto the seal (the other did not come)"
			b.stats["seal pass: seal bee back, the other did not come"]++
		}
	}
	b.passes = keep
	// new passes: a bee of ours next to a seal hex held by ours, whose way
	// leads over it
	for _, s := range b.sealHexes {
		wi := int(b.beeAt[s])
		if wi < 0 || used[wi] {
			continue
		}
		w := &b.bees[wi]
		if w.act == aMove {
			// a bee on a hex of the seal leaves it only for a bee that takes
			// its place the same turn (the seal is passable: what lies past
			// it would draw the seal bees off; a loaded one would walk its
			// flower home)
			w.act, w.task, w.thex, w.static = aStay, tRob, s, true
			if w.flower {
				w.held = "SEAL PASS: loaded, waits for a bee to take its place"
				b.stats["seal pass: loaded seal bee kept until relieved"]++
			} else {
				b.stats["seal pass: seal bee kept from walking off"]++
			}
		}
		if w.act != aStay || w.task != tRob || w.thex != s {
			continue
		}
		if w.flower {
			// loaded: home as soon as an empty bee of ours next to the hex
			// can step on after it; while none can safely, an empty bee of
			// ours next to it takes the flower (an attack: the seal bee
			// does not move)
			if b.relieve(wi, s, used) {
				used[wi] = true
			} else {
				used[wi] = b.passRelay(wi, s, used)
			}
			continue
		}
		for _, x := range b.nb[s] {
			if x < 0 {
				continue
			}
			pi := int(b.beeAt[x])
			if pi < 0 || pi == wi || used[pi] {
				continue
			}
			p := &b.bees[pi]
			if p.act != aMove || b.adjE[x] > 0 {
				continue
			}
			g := b.goalMap(p.goal, true)
			if !b.overSeal(x, s, g) {
				continue
			}
			if p.flower {
				in, a := b.passAside(s, x, g)
				if in < 0 || a < 0 {
					continue
				}
				w.act, w.goal, w.pri, w.static = aMove, a, 49, false
				p.goal, p.pri = s, 50
				w.held = "SEAL PASS: steps aside for a loaded bee"
				p.held = "SEAL PASS: steps onto the seal"
				b.passes = append(b.passes, sealPassRec{s: s, a: a, w: w.mem, p: p.mem, turn: b.turn})
				b.stats["seal pass: loaded bees onto the seal"]++
			} else {
				// the two change jobs: the seal bee steps off on the side
				// the other walks to and goes on with its job
				a := b.passSide(s, x, g)
				if a < 0 {
					continue
				}
				w.act, w.goal, w.pri, w.static = aMove, a, 49, false
				p.goal, p.pri = s, 50
				w.task, w.thex, p.task, p.thex = p.task, p.thex, tRob, s
				w.held = "SEAL PASS: steps off, takes the other's job"
				p.held = "SEAL PASS: steps onto the seal, takes the post"
				b.stats["seal pass: empty bees swapped"]++
			}
			used[wi], used[pi] = true, true
			b.passed = append(b.passed, s)
			b.tracef("t%d seal pass %s: %s onto the seal (loaded %v)\n", b.turn, b.hexName(s), b.hexName(x), p.flower)
			break
		}
		if !used[wi] {
			b.sealTake(wi, s, used)
		}
	}
}

// sealTake: empty seal bee wi on s takes the flower of a loaded bee of ours
// next to it whose way home leads over s, when it could not pass (their
// bees next to it, or no room): an attack, so the seal bee does not move
// and the seal stays shut; the loaded one waits for it. The seal bee then
// hands the flower in (relieve, passRelay).
func (b *Bot) sealTake(wi int, s int32, used []bool) bool {
	home := b.goalMap(-1, true)
	for _, x := range b.nb[s] {
		if x < 0 {
			continue
		}
		pi := int(b.beeAt[x])
		if pi < 0 || pi == wi || used[pi] {
			continue
		}
		p := &b.bees[pi]
		if !p.flower || slices.Contains(b.sealHexes, x) || !b.overSeal(x, s, home) {
			continue
		}
		w := &b.bees[wi]
		p.act, p.static = aStay, true
		w.act, w.dir, w.static = aAttack, int8(b.dirTo(s, x)), true
		w.seg, w.pri = sEarly, 4.5
		b.aimed[x] = true
		p.held = "SEAL PASS: gives its flower to the seal bee"
		w.held = "SEAL PASS: takes the flower of a loaded bee outside"
		used[wi], used[pi] = true, true
		b.stats["seal pass: seal bee takes a loaded bee's flower"]++
		b.tracef("t%d seal pass %s: takes the flower of %s\n", b.turn, b.hexName(s), b.hexName(x))
		return true
	}
	return false
}

// overSeal: the way from x (by goal map g) leads over seal hex s: no
// step from x is better than s, and s is better than x
func (b *Bot) overSeal(x, s int32, g []int16) bool {
	if g[s] >= g[x] {
		return false
	}
	for _, n := range b.nb[x] {
		if n >= 0 && b.pass[n] && g[n] < g[s] {
			return false
		}
	}
	return true
}

// free: a hex a bee can step onto (no unit on it)
func (b *Bot) freeHex(n int32) bool {
	return n >= 0 && b.pass[n] && b.ent[n].kind == eNone
}

// passIn: the free hex next to s (not a) where a loaded bee on s steps
// next on its way (g): nearer than s; -1: none
func (b *Bot) passIn(s, a int32, g []int16) int32 {
	best := int32(-1)
	for _, n := range b.nb[s] {
		if n != a && b.freeHex(n) && g[n] < g[s] && (best < 0 || g[n] < g[best]) {
			best = n
		}
	}
	return best
}

// passAside: for a loaded bee on x that passes over seal hex s: in, its
// step after s, and a, the free hex next to s where the seal bee waits
// (another, with no bee of theirs next to it, nearer than x on the way);
// -1 when there is none
func (b *Bot) passAside(s, x int32, g []int16) (in, a int32) {
	in = b.passIn(s, x, g)
	if in < 0 {
		return -1, -1
	}
	a = -1
	for _, n := range b.nb[s] {
		if n == x || n == in || !b.freeHex(n) || b.adjE[n] > 0 || g[n] >= g[x] {
			continue
		}
		if a < 0 || g[n] < g[a] {
			a = n
		}
	}
	return in, a
}

// passSide: for an empty bee on x that passes over seal hex s, the free
// hex next to s where the seal bee steps off: the best on the bee's way
func (b *Bot) passSide(s, x int32, g []int16) int32 {
	best := int32(-1)
	for _, n := range b.nb[s] {
		if n != x && b.freeHex(n) && (best < 0 || g[n] < g[best]) {
			best = n
		}
	}
	return best
}

// relieve: loaded seal bee wi on seal hex s goes home if an empty bee of
// ours next to s (none of theirs next to it: it cannot be stunned before
// its step) steps on right after it: that bee takes the post. A bee
// walking to the post is taken first, then one standing. False: none.
func (b *Bot) relieve(wi int, s int32, used []bool) bool {
	w := &b.bees[wi]
	home := b.goalMap(-1, true)
	best, bestK := -1, 0
	for _, x := range b.nb[s] {
		if x < 0 {
			continue
		}
		ri := int(b.beeAt[x])
		if ri < 0 || ri == wi || used[ri] {
			continue
		}
		r := &b.bees[ri]
		if r.flower || b.adjE[x] > 0 || slices.Contains(b.sealHexes, x) {
			continue
		}
		if b.cfg.PlugForage && r.task == tRob && r.thex != s && slices.Contains(b.sealHexes, r.thex) {
			continue // PlugForage: a bee on its way to another seal post walks on
		}
		if b.passIn(s, x, home) < 0 {
			continue
		}
		k := 1
		if r.act == aMove && r.goal == s {
			k = 3
		} else if r.act == aStay {
			k = 2
		}
		if k > bestK {
			best, bestK = ri, k
		}
	}
	if best < 0 {
		return false
	}
	r := &b.bees[best]
	in := b.passIn(s, r.at, home)
	w.act, w.goal, w.pri, w.static, w.task, w.thex = aMove, in, 49, false, tHome, -1
	r.act, r.goal, r.pri, r.static, r.task, r.thex = aMove, s, 50, false, tRob, s
	w.held = "SEAL PASS: relieved, takes its flower home"
	r.held = "SEAL PASS: takes the post of a loaded seal bee"
	b.stats["seal pass: loaded seal bees relieved"]++
	b.tracef("t%d seal pass %s: relieved by %s\n", b.turn, b.hexName(s), b.hexName(r.at))
	b.passed = append(b.passed, s)
	return true
}

// passRelay: an empty bee of ours inside, next to loaded seal bee wi on s, attacks
// it, last thing in the turn: stunned, the seal bee loses its flower to
// it (the attacker carries it home), and stays where it is. A bee walking
// to the post is taken first, then one standing; not one that attacks.
func (b *Bot) passRelay(wi int, s int32, used []bool) bool {
	home := b.goalMap(-1, true)
	best, bestK := -1, 0
	for _, x := range b.nb[s] {
		if x < 0 {
			continue
		}
		ri := int(b.beeAt[x])
		if ri < 0 || ri == wi || used[ri] {
			continue
		}
		r := &b.bees[ri]
		if r.flower || r.act == aAttack || r.act == aDeliver || slices.Contains(b.sealHexes, x) {
			continue
		}
		if b.cfg.PlugForage && r.task == tRob && slices.Contains(b.sealHexes, r.thex) {
			continue // PlugForage: a bee on its way to a seal post walks on (1045424: the 5,21 plugger relayed 9 times at 8,16, 5,21 lost)
		}
		if home[x] >= home[s] {
			continue // a bee outside the seal would carry the flower back out
		}
		k := 1
		if r.act == aMove && r.goal == s {
			k = 3
		} else if r.act == aStay {
			k = 2
		}
		if k > bestK {
			best, bestK = ri, k
		}
	}
	if best < 0 {
		return false
	}
	r := &b.bees[best]
	r.act, r.dir, r.static = aAttack, int8(b.dirTo(r.at, s)), true
	r.seg, r.pri = sLate, 10
	b.aimed[s] = true
	r.held = "SEAL PASS: takes the flower of a loaded seal bee"
	b.bees[wi].mem.plugGive = true // PlugForage: our relay, not a theft
	b.stats["seal pass: relay attacks on a loaded seal bee"]++
	b.tracef("t%d seal pass %s: relay from %s\n", b.turn, b.hexName(s), b.hexName(r.at))
	used[best] = true
	return true
}

// onPlugHex (PlugForage): c is a hex of the planned plug
func (b *Bot) onPlugHex(c int32) bool {
	return b.split != nil && slices.Contains(b.split.plug, c)
}

// plugForage (PlugForage): empty bee be stands on a plug hex that is a live
// field with flowers above its keep, and collects there (SealPass's relay
// takes the flower inward). Once their bees have stolen from our plug bee
// there, it collects only while the stealers they can fit next to the hex
// on their side (and have within 3 steps) are fewer than the relayers we
// can fit on ours (and have there empty within 3 steps): the user,
// 2026-12-10
func (b *Bot) plugForage(be *bee) bool {
	if !b.cfg.PlugForage || be.flower || !b.onPlugHex(be.at) || !b.plugUp {
		return false
	}
	for _, p := range b.split.plug {
		// only once the plug is formed: every plug hex has a bee of ours
		// (1047425: the first bee on 11,27 collected at turn 7, the plug
		// never formed, and it walked home with the flower)
		if i := b.beeAt[p]; i < 0 {
			return false
		}
	}
	id := b.fieldID[be.at]
	if id < 0 {
		return false
	}
	if f := &b.fields[id]; !f.alive || f.stock <= f.keep {
		return false
	}
	if len(b.plugStolen) != b.N || !b.plugStolen[be.at] {
		return true
	}
	in := b.ownHalfIn()
	eSlots, oSlots := 0, 0
	for _, n := range b.nb[be.at] {
		if n < 0 || !b.pass[n] || b.wall[n] || b.onPlugHex(n) {
			continue
		}
		if in[n] {
			oSlots++
		} else {
			eSlots++
		}
	}
	eHave, oHave := 0, 0
	for _, e := range b.ebees {
		if !in[e] && b.hexDist(e, be.at) <= 3 {
			eHave++
		}
	}
	for i := range b.bees {
		r := &b.bees[i]
		if r.at != be.at && !r.flower && in[r.at] && !b.onPlugHex(r.at) && b.hexDist(r.at, be.at) <= 3 {
			oHave++
		}
	}
	if min(eSlots, eHave) >= min(oSlots, oHave) {
		b.stats["plug: collects held back, their stealers as many as our relayers (PlugForage)"]++
		return false
	}
	return true
}
