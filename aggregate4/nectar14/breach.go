package nectarstable14

import (
	"math"
	"sort"
)

// breakFi: an option's fi for breaking wall k is breakFi - k (posts use -2-k)
const breakFi = -1000

// findBreaks: the walls of theirs worth breaking (BreakW), the most worth
// first, each with the steps to break it from every hex (a wall costs
// WallSteps to step onto: the attacks it takes, and the step). A wall is
// worth what it keeps from us, whoever built it and why: the field under it
// (a wall on a field keeps its flowers and its regrowth out of play) and,
// next to a hive of ours, a hex to hand in and to make bees on.
func (b *Bot) findBreaks() {
	cfg := &b.cfg
	if b.turn > 0 {
		// what came of last turn's attacks
		for _, w := range b.hit {
			if b.visible[w] && !b.wall[w] {
				b.stats["walls broken"]++
			}
		}
	}
	b.hit = b.hit[:0]
	b.breaks = b.breaks[:0]
	// (a count only)
	b.cutOff = b.cutOffNow()
	if b.cutOff {
		b.stats["turns cut off"]++
		if b.turn < 300 {
			b.stats["turns cut off by 300"]++
		}
	}
	if cfg.BreakW <= 0 || !b.anyWall {
		return
	}
	var cs []cv
	for i := range b.N {
		w := int32(i)
		if !b.wall[w] || int(b.ent[w].owner) == b.me {
			continue
		}
		if v := cfg.BreakW * b.wallWorth(w); v > 0.5 {
			cs = append(cs, cv{w, v})
		}
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].v != cs[j].v {
			return cs[i].v > cs[j].v
		}
		return cs[i].hex < cs[j].hex
	})
	if len(cs) > cfg.BreakMax {
		cs = cs[:cfg.BreakMax]
	}
	for k, c := range cs {
		for len(b.breakDist) <= k {
			b.breakDist = append(b.breakDist, make([]int16, b.N))
		}
		b.bfs(b.breakDist[k], []int32{c.hex}, nil)
		b.breaks = append(b.breaks, post{hex: c.hex, val: c.v, dist: b.breakDist[k]})
		b.tracef("t%d wall %s worth %.1f\n", b.turn, b.hexName(c.hex), c.v)
	}
}

// wallWorth: what breaking wall w gives us, in flowers: the field under it
// back in play (its loose flowers by who is nearer, its regrowth by the
// distance to each side's hives, less what it gives them), and for a hive
// of ours next to it a free hex, worth more the fewer the hive has
func (b *Bot) wallWorth(w int32) float64 {
	cfg := &b.cfg
	v := 0.0
	root := b.handIn(w)
	if id := b.fieldID[w]; id >= 0 && b.fields[id].stock > 0 {
		f := &b.fields[id]
		dh, de := int(b.home[w]), int(b.ehome[w])
		if root {
			dh = 0
		}
		if b.nextToEnemyHive(w) {
			de = 0
		}
		if dh < int(inf) {
			es := 0.0
			switch {
			case de >= int(inf):
			default:
				es = math.Min(1, math.Max(0, 0.5+float64(dh-de)/(2*cfg.ShareRange)))
			}
			grow, ticks := b.growth(), float64(b.ticksLeft())
			wUs, wThem := grow*ticks*b.omega(dh), grow*ticks*b.omega(de)
			loose := float64(max(0, f.stock-cfg.Keep))
			v += (1-es)*loose + wUs - b.denyW()*(es*loose+wThem)
		}
	}
	if root && cfg.AccessW > 0 {
		least := 6
		for _, h := range b.nb[w] {
			if h >= 0 && b.ent[h].kind == eHive && int(b.ent[h].owner) == b.me {
				least = min(least, b.freeNext(h))
			}
		}
		v += cfg.AccessW / float64((1+least)*(1+least))
	}
	return math.Max(0, v)
}

// freeNext: the hexes next to hive h a bee can stand on (ours and their
// bees on the move count as free; walls and their standing bees do not)
func (b *Bot) freeNext(h int32) int {
	n := 0
	for _, c := range b.nb[h] {
		if c < 0 || !b.pass[c] || b.wall[c] {
			continue
		}
		if e := b.ent[c]; e.kind == eBee && int(e.owner) != b.me && b.pillar[c] {
			continue
		}
		n++
	}
	return n
}

// breakRate: flowers a turn of bee bi going to break wall k (leave: what the
// field it stands on loses a turn with nobody on it; a bee next to the wall
// attacks from where it stands)
func (b *Bot) breakRate(bi, k int, leave float64) (float64, bool) {
	br := &b.breaks[k]
	be := &b.bees[bi]
	if br.taken {
		return 0, false
	}
	d := int(br.dist[be.at])
	if d >= int(inf) {
		return 0, false
	}
	r := br.val / float64(max(1, d))
	if b.hexDist(be.at, br.hex) != 1 {
		r -= leave
	}
	return r, r > 0
}

// openHex: hex c is empty, or holds a bee of ours with a flower (it hands
// in and goes)
func (b *Bot) openHex(c int32) bool {
	if c < 0 || !b.pass[c] || b.wall[c] {
		return false
	}
	e := b.ent[c]
	return e.kind == eNone || (e.kind == eBee && int(e.owner) == b.me && e.flower)
}

// cutOffNow: no hive of ours has an open hex next to it
func (b *Bot) cutOffNow() bool {
	for _, h := range b.hives {
		for _, n := range b.nb[h] {
			if b.openHex(n) {
				return false
			}
		}
	}
	return len(b.hives) > 0
}

// dirTo: the direction from hex a to its neighbour c (-1: not a neighbour)
func (b *Bot) dirTo(a, c int32) int8 {
	for d, n := range b.nb[a] {
		if n == c {
			return int8(d)
		}
	}
	return -1
}
