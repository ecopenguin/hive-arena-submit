package nectarstable14

import (
	"math"
	"sort"
)

// Home hives (HomeHive; p-aggregate1, user 2026-12-10): with two hives or
// more, each field of our side belongs to the hive nearest it by walk, and
// each harvesting bee to one hive, which it keeps; a bee collects the fields
// of its hive, so it no longer wanders from hive to hive. A hive gets bees
// by the work its fields need: a flower of a field d steps from its hand-in
// hexes costs a trip of 2d+2 bee-turns, a live field regrows one flower
// every RegrowInterval turns and the flowers standing on it above its keep
// are drained over HomeDrain turns, so a hive needs sum (2d+2) * (1/R +
// spare/HomeDrain) bees. A field as near to two hives goes to the one with
// less work so far (the fields taken nearest first, so the split comes out
// even). The bees are shared in proportion to the needs; a bee leaves its
// hive only when that evens the split by more than HomeSlack bees (so the
// homes do not flip as the stocks change).

// hiveArea: one of our hives: its hand-in walk, the work its fields need
// (bees), the bees whose home it is
type hiveArea struct {
	hex   int32
	dist  []int16
	need  float64
	bees  []int // indexes into b.bees
	share float64
}

func (b *Bot) homeOn() bool { return b.cfg.HomeHive > 0 && len(b.hives) >= 2 }

// homeHives: the areas, every field's hive (b.fieldHive) and every
// harvesting bee's home (its mem.home), for this turn
func (b *Bot) homeHives() {
	b.fieldHive = b.fieldHive[:0]
	if !b.homeOn() {
		return
	}
	if len(b.hiveAreas) != len(b.hives) {
		b.hiveAreas = make([]hiveArea, len(b.hives))
	}
	for k, h := range b.hives {
		a := &b.hiveAreas[k]
		a.hex, a.need, a.bees, a.share = h, 0, a.bees[:0], 0
		if len(a.dist) != b.N {
			a.dist = make([]int16, b.N)
		}
		src := b.homeSrc[:0]
		for _, n := range b.nb[h] {
			if n >= 0 && b.pass[n] && !b.wall[n] {
				src = append(src, n)
			}
		}
		b.homeSrc = src
		b.bfs(a.dist, src, nil)
	}
	// the fields, nearest to a hive first; a tie to the hive with less work
	type fd struct {
		fi int
		d  int
	}
	var fs []fd
	for fi := range b.fields {
		f := &b.fields[fi]
		b.fieldHive = append(b.fieldHive, -1)
		if !f.alive || b.offHalf(f.hex) || b.home[f.hex] >= inf || b.ehome[f.hex] < b.home[f.hex] {
			continue
		}
		d := int(inf)
		for k := range b.hiveAreas {
			d = min(d, int(b.hiveAreas[k].dist[f.hex]))
		}
		if d < int(inf) {
			fs = append(fs, fd{fi, d})
		}
	}
	sort.Slice(fs, func(i, j int) bool {
		if fs[i].d != fs[j].d {
			return fs[i].d < fs[j].d
		}
		return b.fields[fs[i].fi].hex < b.fields[fs[j].fi].hex
	})
	reg := math.Max(1, float64(b.rules.RegrowInterval))
	drain := math.Max(1, float64(b.cfg.HomeDrain))
	total := 0.0
	for _, x := range fs {
		f := &b.fields[x.fi]
		k := -1
		for j := range b.hiveAreas {
			if int(b.hiveAreas[j].dist[f.hex]) == x.d && (k < 0 || b.hiveAreas[j].need < b.hiveAreas[k].need) {
				k = j
			}
		}
		b.fieldHive[x.fi] = k
		rate := 0.0
		if f.stock < int(b.rules.FieldFlowers) && b.ticksLeft() > 0 {
			rate = 1 / reg
		}
		rate += float64(max(0, f.stock-f.keep)) / drain
		w := float64(2*x.d+2) * rate
		b.hiveAreas[k].need += w
		total += w
	}
	b.homeNeed = total
	// the harvesting bees (not those at a post, building, breaking a wall),
	// their homes kept while their hive stands
	var free []int
	n := 0
	for i := range b.bees {
		m := b.bees[i].mem
		if m == nil || m.task == tRob || m.task == tBuild || m.task == tBreak {
			continue
		}
		n++
		k := -1
		if m.homeSet {
			for j := range b.hiveAreas {
				if b.hiveAreas[j].hex == m.home {
					k = j
				}
			}
		}
		if k < 0 {
			free = append(free, i)
			continue
		}
		b.hiveAreas[k].bees = append(b.hiveAreas[k].bees, i)
	}
	if n == 0 || total <= 0 {
		return
	}
	for k := range b.hiveAreas {
		b.hiveAreas[k].share = float64(n) * b.hiveAreas[k].need / total
	}
	// over: how many bees hive k has above its share
	over := func(k int) float64 { return float64(len(b.hiveAreas[k].bees)) - b.hiveAreas[k].share }
	short := func() int {
		k := -1
		for j := range b.hiveAreas {
			if k < 0 || over(j) < over(k) {
				k = j
			}
		}
		return k
	}
	// bees with no home: to the hive most short of bees (the nearest of them
	// first)
	for len(free) > 0 {
		k := short()
		a := &b.hiveAreas[k]
		bi := 0
		for x := 1; x < len(free); x++ {
			if a.dist[b.bees[free[x]].at] < a.dist[b.bees[free[bi]].at] {
				bi = x
			}
		}
		i := free[bi]
		free = append(free[:bi], free[bi+1:]...)
		a.bees = append(a.bees, i)
		b.bees[i].mem.home, b.bees[i].mem.homeSet = a.hex, true
	}
	// a bee moves from the hive most over its share to the one most short,
	// while that evens the split by more than HomeSlack: the one nearest
	// the short hive, empty first
	for moves := 0; moves < len(b.bees); moves++ {
		k, j := 0, short()
		for x := range b.hiveAreas {
			if over(x) > over(k) {
				k = x
			}
		}
		if k == j || over(k)-over(j) <= 1+b.cfg.HomeSlack {
			break
		}
		from, to := &b.hiveAreas[k], &b.hiveAreas[j]
		bi := -1
		for x, i := range from.bees {
			if bi < 0 || b.homeBetter(i, from.bees[bi], to.dist) {
				bi = x
			}
		}
		i := from.bees[bi]
		from.bees = append(from.bees[:bi], from.bees[bi+1:]...)
		to.bees = append(to.bees, i)
		b.bees[i].mem.home = to.hex
		b.stats["home: bees moved to another hive"]++
	}
}

// homeBetter: bee i before bee o to move to the hive of walk dist: empty
// first, then nearer, then the older
func (b *Bot) homeBetter(i, o int, dist []int16) bool {
	bi, bo := &b.bees[i], &b.bees[o]
	if bi.flower != bo.flower {
		return !bi.flower
	}
	if dist[bi.at] != dist[bo.at] {
		return dist[bi.at] < dist[bo.at]
	}
	return bi.mem.tid < bo.mem.tid
}

// homeOff (HomeHive): a field of another hive than bee bi's: its options
// count only 1 - HomeHive of their worth
func (b *Bot) homeOff(bi, fi int) bool {
	if fi < 0 || fi >= len(b.fieldHive) || b.fieldHive[fi] < 0 {
		return false
	}
	m := b.bees[bi].mem
	if m == nil || !m.homeSet || m.task == tRob || m.task == tBuild || m.task == tBreak {
		return false
	}
	return b.hiveAreas[b.fieldHive[fi]].hex != m.home
}
