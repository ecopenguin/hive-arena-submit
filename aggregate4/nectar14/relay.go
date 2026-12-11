package nectarstable14

import (
	"fmt"
	"math"
	"sort"
)

// Relays (Relay > 0). An attack has no owner check: a bee of ours may attack
// another bee of ours, and with the rules' StunChance the target is stunned
// and its flower goes to the attacker if that one carries none. A stun lasts
// only the rest of the turn, so an attack placed after the target's own
// order costs the target nothing. A bee of ours that stands next to one of
// our hives with nothing to do this turn (the relayer) can then take the
// flower of a loaded bee of ours next to it and hand it in next turn: the
// carrier is free at once, and saves the steps in to a hand-in hex, the
// hand-in and the steps back. A miss costs nothing but the relayer's turn.
//
// The options: the relayer's late attack on a loaded bee of ours that ends
// its order next to it (a step, a collect, or waiting), worth the counted
// chance of success x the carrier's turns saved x what a turn of the carrier
// is worth (its rate) less the risk of their bees next to the relayer
// robbing it (robRate); with RelayWalk a hex next to a free relayer counts
// as a hand-in hex for a loaded bee, by the expected wait there (it waits
// for the relay); with RelayField a collect on a field next to a free
// relayer is valued at the relay's pace (the collector never walks), the
// relayer booked for it; with RelayHome a hex next to one of our bees that
// stands by a hive counts as one step from a hand-in hex in the distances
// home (a hive whose hexes are all held by our standing bees is reached
// through them).

// relayRate: the counted chance that a relay attack on a loaded bee moves
// the flower
func (b *Bot) relayRate() float64 {
	prior := b.cfg.RelayPrior
	if prior <= 0 {
		prior = b.rules.StunChance
		if prior <= 0 {
			prior = 0.5
		}
	}
	return (b.relSucc + prior*b.cfg.RelayWeight) / (b.relTries + b.cfg.RelayWeight)
}

// relayPrep: before the options are weighed, the bees of ours that will
// stand next to a hive with nothing to do: empty, on a live field whose
// flowers are down to what is kept, that stood there last turn, with none of
// their bees next to them (RelayField; the bee is booked for one collector)
func (b *Bot) relayPrep() {
	if b.relStand == nil {
		b.relStand = make([]int16, b.N)
		b.relBook = make([]int32, b.N)
	}
	for i := range b.relStand {
		b.relStand[i], b.relBook[i] = -1, 0
	}
	if b.cfg.Relay <= 0 {
		return
	}
	for i := range b.bees {
		be := &b.bees[i]
		if be.flower || be.done || b.adjE[be.at] > 0 || !b.handIn(be.at) {
			continue
		}
		if be.mem == nil || be.mem.lastAt != be.at {
			continue
		}
		id := b.fieldID[be.at]
		if id < 0 {
			continue
		}
		if f := &b.fields[id]; !f.alive || f.stock > f.keep {
			continue
		}
		b.relStand[be.at] = int16(i)
	}
}

// relayFor: a relayer standing next to field fi, free for bee bi (-1: none)
func (b *Bot) relayFor(fi, bi int) int32 {
	h := b.fields[fi].hex
	for _, n := range b.nb[h] {
		if n < 0 {
			continue
		}
		if r := b.relStand[n]; r >= 0 && int(r) != bi && (b.relBook[n] == 0 || b.relBook[n] == int32(bi+1)) {
			return n
		}
	}
	return -1
}

// relayDur: turns per flower of a collector on field fi tgo steps away with
// a relayer next to the field: the walk, the collect, and the tries (one
// turn each, 1/p of them; the relayer's hand-in comes with the next
// collect)
func (b *Bot) relayDur(tgo int) float64 {
	return float64(tgo) + 1 + 1/math.Max(0.05, b.relayRate())
}

// relayAvail: the relayers a loaded bee may walk to this turn (RelayWalk):
// empty bees of ours next to a hive that stay where they are, with none of
// their bees next to them
func (b *Bot) relayAvail() {
	b.relHexes = b.relHexes[:0]
	if b.cfg.Relay <= 0 || !b.cfg.RelayWalk {
		return
	}
	for i := range b.bees {
		be := &b.bees[i]
		if be.flower || be.act != aStay || be.task == tBuild || b.adjE[be.at] > 0 || !b.handIn(be.at) {
			continue
		}
		for _, x := range b.nb[be.at] {
			if x >= 0 && b.pass[x] && !b.wall[x] && !b.handIn(x) {
				b.relHexes = append(b.relHexes, x)
			}
		}
	}
}

// relayWait: what a hex next to a relayer costs a loaded bee more than a
// hand-in hex, in quarter steps: the expected wait for the flower to move,
// less the turn a hand-in takes
func (b *Bot) relayWait() int16 {
	p := math.Max(0.05, b.relayRate())
	return int16(math.Max(0, math.Round(4*((1-p)/p-1))))
}

// relaySave: the turns a carrier on hex x saves when its flower is taken
// there: the steps to the hand-in hex it would use, the hand-in, the steps
// back. With RelayFix 8 the way there is the one the carrier walks with its
// flower (dangerMap without the relays: round their bees, or through them
// at the risk's cost in steps), the way back the plain one.
func (b *Bot) relaySave(x int32) (save, plain float64) {
	if b.handIn(x) {
		return 1, 1
	}
	g := b.goalMap(-1, false)
	d := int(g[x])
	if d >= int(inf) {
		d = int(b.goalMap(-1, true)[x])
	}
	if d >= int(inf) || d > 6 {
		d = 6
	}
	plain = float64(2*d + 1)
	if b.cfg.RelayFix&8 == 0 || !b.cfg.DangerPath {
		return plain, plain
	}
	there := float64(d)
	if c := b.dangerMap(goalHandIn)[x]; c < inf {
		there = math.Max(there, math.Min(12, float64(c)/4))
	}
	return there + 1 + float64(d), plain
}

type relayPair struct {
	r, c int
	x    int32
	v    float64
	save float64
}

// relays: the relayers' attacks of the turn: every empty bee of ours next to
// a hive with no order, against each loaded bee of ours (or one that
// collects this turn) whose order ends next to it; the most worth first, a
// relayer and a carrier in one pair at most
func (b *Bot) relays() {
	cfg := &b.cfg
	if cfg.Relay <= 0 {
		return
	}
	p := b.relayRate()
	rob := b.robRate()
	deny := b.denyW()
	var pairs []relayPair
	for ri := range b.bees {
		r := &b.bees[ri]
		hand := b.handIn(r.at)
		if r.flower || r.act != aStay || (r.wanted && cfg.RelayFix&32 == 0) || r.task == tBuild || (!hand && !(cfg.RelayIdle && r.task == tIdle)) {
			continue
		}
		// RelayIdle: away from the hives, the relayer walks home with it
		var home []int16
		walk := 0.0
		if !hand {
			home = b.goalMap(-1, true)
			rs, _ := b.relaySave(r.at)
			walk = rs * r.rate
		}
		// with their bees next to it, the relayer gives up its attack on them
		// (idleAttacks): the relay must be worth more (RelayFix 4)
		idle := 0.0
		if cfg.RelayFix&4 != 0 {
			idle = b.idleWorth(ri)
		}
		for ci := range b.bees {
			c := &b.bees[ci]
			if ci == ri {
				continue
			}
			var x int32
			kind := ""
			switch {
			case c.act == aMove && c.flower:
				x, kind = c.to, "step"
			case c.act == aForage && !c.flower:
				x, kind = c.at, "collect"
			case c.act == aStay && c.flower:
				x, kind = c.at, "wait"
			default:
				continue
			}
			if x < 0 || b.dirTo(r.at, x) < 0 {
				continue
			}
			if !hand && home[x] <= home[r.at] {
				continue // the flower would not get nearer home
			}
			_ = kind
			if cfg.RelayFix&64 != 0 && hand && r.task == tHarvest && b.handIn(x) {
				continue // nothing saved: the hand-in moves from the carrier to the relayer
			}
			save, plain := b.relaySave(x)
			bt := b.beeTurn()
			if c.act == aForage {
				bt = math.Max(bt, c.rate)
			} else if c.mem != nil {
				bt = math.Max(bt, c.mem.work)
			}
			risk := p * rob * float64(int(b.adjE[r.at])-int(b.adjE[x])) * (1 + deny*cfg.RobCost)
			v := cfg.Relay*p*(save*bt-walk) - risk
			if save != plain && v > idle && cfg.Relay*p*plain*bt-risk <= idle {
				// (a count only: pairs that the way round their bees makes worth a relay)
				b.stats["relay pairs worth it only by the way round their bees"]++
			}
			if v > 0 && v <= idle {
				b.stats["relay pairs given up for an idle attack"]++
			}
			v -= idle
			if v > 0 {
				pairs = append(pairs, relayPair{ri, ci, x, v, save})
			}
		}
	}
	if len(pairs) == 0 {
		return
	}
	sort.SliceStable(pairs, func(i, j int) bool { return pairs[i].v > pairs[j].v })
	usedC := map[int]bool{}
	for _, pr := range pairs {
		r := &b.bees[pr.r]
		if r.rel > 0 || usedC[pr.c] {
			continue
		}
		usedC[pr.c] = true
		c := &b.bees[pr.c]
		r.act, r.dir, r.static = aAttack, b.dirTo(r.at, pr.x), true
		r.rel, r.relHex, r.relSave = pr.c+1, pr.x, pr.save
		switch {
		case c.act == aMove:
			b.stats["relay tries on a step"]++
		case c.act == aForage:
			b.stats["relay tries on a collect"]++
		default:
			b.stats["relay tries on a waiting bee"]++
			// nothing to wait for: before their attacks on it
			r.seg, r.pri = sEarly, 4.5
		}
		b.stats["relay tries"]++
		if !b.handIn(r.at) {
			b.stats["relay tries by an idle bee away from the hives (RelayIdle)"]++
		}
		b.stats[fmt.Sprintf("relay tries, turns %d-%d", b.turn/100*100, b.turn/100*100+99)]++
		if b.adjE[r.at] > 0 {
			b.stats["relay tries with their bees next to the relayer"]++
		}
		b.tracef("t%d relay %s takes from %s at %s (save %.0f, worth %.3f, p %.2f)\n", b.turn, b.hexName(r.at), b.hexName(c.at), b.hexName(pr.x), pr.save, pr.v, p)
	}
}

// relayRecall: what came of last turn's relays (before the bees' memories
// are read): a relayer that now has a flower took it; a carrier still on
// the hex with its flower was missed
func (b *Bot) relayRecall() {
	if b.cfg.Relay <= 0 {
		return
	}
	var mems []*beeMem
	for i := range b.bees {
		mems = append(mems, b.memOf(b.bees[i].at))
	}
	for i := range b.bees {
		m := mems[i]
		if m == nil {
			continue
		}
		be := &b.bees[i]
		if m.relDel {
			m.relDel = false
			if !be.flower {
				b.stats["flowers delivered by relay"]++
			}
		}
		if m.relPart == nil {
			continue
		}
		part := m.relPart
		j := -1
		for k := range b.bees {
			if mems[k] == part {
				j = k
			}
		}
		onX := j >= 0 && b.bees[j].at == m.relHex
		switch {
		case be.flower && onX:
			b.relSucc++
			b.relTries++
			part.relDone = true
			m.relGot = true
			b.stats["relay successes"]++
			b.stats["relay bee-turns saved"] += int(m.relSave)
			b.stats[fmt.Sprintf("relay successes, turns %d-%d", (b.turn-1)/100*100, (b.turn-1)/100*100+99)]++
		case be.flower:
			m.relGot = true
			b.stats["relay attacks that took another flower"]++
		case onX && b.bees[j].flower:
			b.relTries++
			b.stats["relay misses"]++
		}
		m.relPart = nil
	}
}

// relayPace: with RelayField, the relayer next to field fi that bee bi, tgo
// steps from it, would hand its flowers to, and the turns a flower then
// takes (walk: the turns by walking home; -1 and walk: no relay)
func (b *Bot) relayPace(bi, fi, tgo int, walk float64) (int32, float64) {
	if b.cfg.Relay <= 0 || !b.cfg.RelayField || b.fields[fi].root {
		return -1, walk
	}
	r := b.relayFor(fi, bi)
	if r < 0 {
		return -1, walk
	}
	if d := b.relayDur(tgo) + 2*float64(b.fields[fi].queued); d < walk {
		return r, d
	}
	return -1, walk
}

// relayBook: bee bi takes the collect on field fi; if that is at the relay's
// pace, the relayer is booked for it (its hex; -1: none)
func (b *Bot) relayBook(bi, fi int) int32 {
	if b.cfg.Relay <= 0 || !b.cfg.RelayField {
		return -1
	}
	f := &b.fields[fi]
	tgo := int(b.fieldDist(fi)[b.bees[bi].at])
	walk := 1e9
	if f.dh < int(inf) {
		walk = float64(tgo + 2 + f.dh + 2*f.queued)
	}
	rh, _ := b.relayPace(bi, fi, tgo, walk)
	if rh >= 0 {
		if b.relBook[rh] == int32(bi+1) {
			// only a second bee made in one turn (RelayFix 1 off)
			b.stats["relay bookings counted twice"]++
		}
		b.relBook[rh] = int32(bi + 1)
		b.stats["relay field bookings"]++
	}
	return rh
}
