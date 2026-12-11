package nectarstable14

import (
	"math"
	"sort"
)

// Split maps (SplitCut; all off by default). On a map that a few hexes
// split (known at turn 0 from the map's seed), a side that stands a bee on
// each of those hexes shuts the other out of its half for the game: a bee
// cannot be passed, an attack only stuns. What is beyond the wall then is
// lost to us, unless a bee of ours is there and builds a hive.
//
//   - Turn 0: the fewest hexes of open ground (rocks only, no bees) that
//     separate the hexes next to our start hive from those next to theirs
//     (minCut). More than SplitCut of them: an ordinary map, and nothing
//     below acts for the rest of the game.
//   - Every turn: the same cut with the hexes their bees have stood on for
//     SplitStand turns taken out of the map. Smaller than at turn 0 but not
//     zero: they are closing the way (closing); zero: it is closed.
//   - While the cut is smaller than at turn 0 (and with SplitPre from turn
//     0, before anything closes, at SplitPre of the worth), the hexes that
//     would be cut off from our start hive once the chokes still open close
//     too are beyond. A hive site beyond, while we have no hive there, is
//     worth SplitW x the regrowth to come of the fields next to it (and
//     OmegaTrip's share of those two steps off; none for a field next to a
//     hive of theirs) over the rest of the game, counted by growth() and
//     shared with their hives as loose flowers are (by who is nearer):
//     those are lost to us otherwise. While the way is still open such a
//     site is chosen before the sites that pay back (it cannot wait), when
//     its worth with that is at least HiveMin, and (SplitGo) its builder
//     leaves without waiting for the flowers: it waits on its site, or does
//     what else it can beyond (SplitIdle), until the bank has them. A bee of
//     ours beyond once the way has closed may build there too.

type splitState struct {
	done     bool      // turn-0 look taken
	on       bool      // a split map: the turn-0 cut is at most SplitCut hexes
	k0       int       // the turn-0 cut's size
	k        int       // this turn's, with their standing bees out (0: closed)
	closing  int       // first turn the cut shrank (-1: not yet)
	closed   int       // first turn it was zero (-1: not yet)
	ours     []int32   // the hexes next to our start hive
	theirs   []int32   // the hexes next to their start hives
	open     []int32   // this turn's cut: the chokes still open
	beyond   []bool    // hexes cut off from our start hive once those close too
	anyHive  bool      // a hive of ours stands beyond
	beeIn    bool      // a bee of ours stands beyond
	plug     []int32   // SplitPlug: the cut between the halves nearest ours
	chokes   []int32   // PlugFar: the hexes that alone part the halves, from their end to ours
	chokeAt  int       // PlugFar: the plug's place in chokes
	wide     bool      // PlugWide: the plug is on a map cut at more than SplitPlug
	near     []int32   // PlugAhead: the plug nearest our hive (fallen back to when the race ahead is lost)
	chain    [][]int32 // PlugAhead: the cuts from their side to ours (the last: near)
	chainAt  int       // PlugAhead: the plug's place in chain
	kept     bool      // PlugBreachKeep: kept through a breach
	dTheirs  []int16   // PlugRace: steps from their start hives
	raced    []int32   // PlugRace: plug hexes posted early
	hiveKey  int       // PlugMove: the hive counts the plug was last found for
	src, snk []bool
	cp, blk  []bool
	reach    []int16
}

// cutBufs: the buffers minCut uses (as sealPosts makes them)
func (b *Bot) cutBufs() {
	n := b.N
	if b.sealReach == nil {
		b.sealReach = make([]int16, n)
		b.sealSrc = make([]bool, n)
		b.sealSnk = make([]bool, n)
		b.sealCap = make([]bool, n)
		b.sealFint = make([]int16, n)
		b.sealFlow = make([][6]int16, n)
		b.sealVis = make([]bool, 2*n)
		b.sealPrev = make([]int32, 2*n)
		b.sealTag = make([]int8, 2*n)
	}
}

// splitPrep: the turn-0 look, then this turn's state of the chokes
func (b *Bot) splitPrep() {
	cfg := &b.cfg
	if cfg.SplitCut <= 0 {
		return
	}
	s := b.split
	if s == nil {
		s = &splitState{closing: -1, closed: -1}
		b.split = s
	}
	if !s.done {
		s.done = true
		if !b.mapKnown || len(b.hives) == 0 || len(b.ehives) == 0 {
			return
		}
		n := b.N
		s.src, s.snk, s.cp, s.blk = make([]bool, n), make([]bool, n), make([]bool, n), make([]bool, n)
		s.reach = make([]int16, n)
		s.beyond = make([]bool, n)
		for _, h := range b.hives {
			for _, c := range b.nb[h] {
				if c >= 0 && b.pass[c] {
					s.ours = append(s.ours, c)
				}
			}
		}
		for _, h := range b.ehives {
			for _, c := range b.nb[h] {
				if c >= 0 && b.pass[c] {
					s.theirs = append(s.theirs, c)
				}
			}
		}
		k, _ := b.splitCut(cfg.SplitCut)
		if k > 0 && k <= cfg.SplitCut {
			s.on, s.k0, s.k = true, k, k
			b.stats["split: map"]++
			b.stats["split: turn-0 cut"] = k
			b.tracef("t%d hives: ours %s theirs %s\n", b.turn, b.hexName(b.hives[0]), b.hexName(b.ehives[0]))
			b.tracef("t%d split map: cut %d:", b.turn, k)
			for _, c := range s.open {
				b.tracef(" %s", b.hexName(c))
			}
			b.tracef("\n")
			if (k <= cfg.SplitPlug || k <= cfg.PlugWide) && cfg.PlugW > 0 && b.players == 2 {
				s.wide = k > cfg.SplitPlug
				s.plug = b.plugCut(k)
				if s.wide && cfg.PlugAhead && len(s.plug) > 0 {
					s.near = s.plug
					s.chain = b.plugChainOf(s.ours, s.theirs, cfg.PlugWide, s.plug)
					s.plug = s.chain[0]
					for i, c := range s.chain {
						_, f := b.halfOf(c)
						b.tracef("t%d plug chain %d (%d fields ours):", b.turn, i, len(f))
						for _, x := range c {
							b.tracef(" %s", b.hexName(x))
						}
						b.tracef("\n")
					}
				}
				if cfg.PlugEnough > 0 && len(s.plug) > 0 && !b.plugEnough(s.plug) {
					s.plug, s.near, s.chain = nil, nil, nil
					b.stats["plug: not enough behind it (PlugEnough)"]++
					return
				}
				b.stats["plug: hexes"] = len(s.plug)
				b.tracef("t%d plug:", b.turn)
				for _, c := range s.plug {
					b.tracef(" %s (open next to it %d)", b.hexName(c), b.openNb(c))
				}
				b.tracef("\n")
			}
		}
		return
	}
	if !s.on {
		return
	}
	// their bees that have stood on their hex SplitStand turns (out of
	// sight: taken to be there still, as the pillars are)
	stand := uint8(max(1, cfg.SplitStand))
	for i := range s.blk {
		s.blk[i] = false
	}
	nblk := 0
	for i := range b.N {
		if b.standFor[i] >= stand && b.standOwner[i] >= 0 && int(b.standOwner[i]) != b.me && b.pass[i] {
			s.blk[i] = true
			nblk++
		}
	}
	k, _ := b.splitCut(s.k0)
	s.k = k
	if k < s.k0 && s.closing < 0 {
		s.closing = b.turn
		b.stats["split: closing from turn"] = b.turn
	}
	if k == 0 && s.closed < 0 {
		s.closed = b.turn
		b.stats["split: closed from turn"] = b.turn
	}
	if k < s.k0 || cfg.SplitPre > 0 {
		// beyond: what our start hive does not reach round their standing
		// bees and the chokes still open
		for _, c := range s.open {
			s.blk[c] = true
		}
		b.splitReach(s.reach, s.ours, s.blk)
		for _, c := range s.open {
			s.blk[c] = false
		}
		s.anyHive, s.beeIn = false, false
		for i := range b.N {
			s.beyond[i] = b.pass[i] && s.reach[i] >= inf && !s.blk[i]
		}
		for i := range b.bees {
			s.beeIn = s.beeIn || s.beyond[b.bees[i].at]
		}
		for i := range b.N {
			if b.terr[i] != tOff && b.terr[i] != tRock && b.ent[i].kind == eHive && int(b.ent[i].owner) == b.me {
				// a hive of ours stands beyond: next to a hex beyond
				for _, c := range b.nb[i] {
					if c >= 0 && s.beyond[c] {
						s.anyHive = true
					}
				}
			}
		}
	}
	if b.tracing() {
		b.tracef("t%d split: cut %d of %d (standing %d) closing %d closed %d open", b.turn, k, s.k0, nblk, s.closing, s.closed)
		for _, c := range s.open {
			b.tracef(" %s", b.hexName(c))
		}
		b.tracef(" hive beyond %v\n", s.anyHive)
	}
}

// splitCut: the cut between the start hives' hexes over open ground, the
// hexes of blk out of it, of at most max hexes; its size (0: no way left,
// max+1: none of at most max) and the hexes in s.open
func (b *Bot) splitCut(max int) (int, []int32) {
	s := b.split
	b.cutBufs()
	n := b.N
	for i := range n {
		s.src[i], s.snk[i], s.cp[i] = false, false, false
	}
	// minCut walks b.pass: the blocked hexes are taken out of it meanwhile
	var saved []int32
	for i := range n {
		if s.blk[i] && b.pass[i] {
			b.pass[i] = false
			saved = append(saved, int32(i))
		}
	}
	defer func() {
		for _, c := range saved {
			b.pass[c] = true
		}
	}()
	srcs, snks := 0, 0
	for _, c := range s.theirs {
		if b.pass[c] {
			s.src[c] = true
			srcs++
		}
	}
	for _, c := range s.ours {
		if b.pass[c] {
			if s.src[c] {
				s.open = s.open[:0]
				return max + 1, nil // their hive next to ours: no cut
			}
			s.snk[c] = true
			snks++
		}
	}
	if srcs == 0 || snks == 0 {
		s.open = s.open[:0]
		return 0, nil
	}
	for i := range n {
		s.cp[i] = b.pass[i] && !s.src[i] && !s.snk[i]
	}
	cut := b.minCut(s.src, s.snk, s.cp, max)
	s.open = append(s.open[:0], cut...)
	if cut != nil {
		return len(cut), cut
	}
	// nil: no way at all, or none of at most max
	b.splitReach(s.reach, s.ours, nil)
	for _, c := range s.theirs {
		if b.pass[c] && s.reach[c] < inf {
			return max + 1, nil
		}
	}
	return 0, nil
}

// plugCut (SplitPlug, turn 0): the fewest hexes, at most max, between our
// half and theirs, nearest ours. Our half: the hexes next to our start hive
// and the fields nearer it than their start hives; theirs the same. The cut
// nearest our hive alone could be the mouth of a pocket round it, with
// fields of ours outside. nil: none of at most max.
func (b *Bot) plugCut(max int) []int32 {
	return b.plugCutOf(b.split.ours, b.split.theirs, max)
}

// plugCutOf: plugCut between these hexes of ours and theirs
func (b *Bot) plugCutOf(ours, theirs []int32, max int) []int32 {
	n := b.N
	d0, d1 := make([]int16, n), make([]int16, n)
	b.splitReach(d0, ours, nil)
	b.splitReach(d1, theirs, nil)
	src, snk, cp := make([]bool, n), make([]bool, n), make([]bool, n)
	for _, c := range ours {
		src[c] = true
	}
	for _, c := range theirs {
		if src[c] {
			return nil
		}
		snk[c] = true
	}
	for i := range b.fields {
		c := b.fields[i].hex
		switch {
		case d0[c] < d1[c]:
			src[c] = true
		case d1[c] < d0[c]:
			snk[c] = true
		}
	}
	for i := range n {
		cp[i] = b.pass[i] && !src[i] && !snk[i]
	}
	cut := b.minCut(src, snk, cp, max)
	if len(cut) == 0 && b.cfg.PlugGaps {
		// the fields nearer each side cannot be parted in so few hexes: the
		// map's own gaps between the start hives (fields beyond given up)
		for i := range n {
			src[i], snk[i] = false, false
		}
		for _, c := range ours {
			src[c] = true
		}
		for _, c := range theirs {
			snk[c] = true
		}
		for i := range n {
			cp[i] = b.pass[i] && !src[i] && !snk[i]
		}
		cut = b.minCut(src, snk, cp, max)
		b.stats["plug: on the map's gaps (PlugGaps)"]++
	}
	if b.cfg.PlugFar && len(cut) == 1 {
		if c := b.plugChokes(src, snk); c >= 0 {
			return []int32{c}
		}
	}
	return cut
}

// splitReach: steps from src over open ground (b.pass), not onto blk
func (b *Bot) splitReach(dist []int16, src []int32, blk []bool) {
	for i := range dist {
		dist[i] = inf
	}
	q := b.queue[:0]
	for _, c := range src {
		if b.pass[c] && (blk == nil || !blk[c]) && dist[c] == inf {
			dist[c] = 0
			q = append(q, c)
		}
	}
	for k := 0; k < len(q); k++ {
		c := q[k]
		for _, m := range b.nb[c] {
			if m >= 0 && b.pass[m] && dist[m] == inf && (blk == nil || !blk[m]) {
				dist[m] = dist[c] + 1
				q = append(q, m)
			}
		}
	}
	b.queue = q
}

// splitActive: the way to their half is closing or closed (or SplitPre), and we have no
// hive beyond yet
func (b *Bot) splitActive() bool {
	s := b.split
	return b.cfg.SplitW > 0 && s != nil && s.on && (s.k < s.k0 || b.cfg.SplitPre > 0) && !s.anyHive
}

// splitBeyond: hex h is beyond the closing chokes (splitActive)
func (b *Bot) splitBeyond(h int32) bool {
	return b.splitActive() && b.split.beyond[h]
}

// splitOpen: the way is closing, not closed yet
func (b *Bot) splitOpen() bool {
	return b.splitActive() && b.split.k > 0
}

// splitSiteGain: what a hive on hex h beyond adds over the rest of the game
// on top of siteGain: the regrowth of the fields beyond next to it, and
// OmegaTrip's share of those two steps off, which are lost to us otherwise
func (b *Bot) splitSiteGain(h int32) float64 {
	if !b.splitBeyond(h) {
		return 0
	}
	s := b.split
	ticks := float64(b.ticksLeft()) * b.growth()
	g := 0.0
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || !s.beyond[f.hex] || f.hex == h || f.eroot {
			continue
		}
		d := b.hexDist(h, f.hex)
		if d > 2 {
			continue
		}
		// shared with their hives as loose flowers are: by who is nearer
		share := 1.0
		if f.de < int(inf) {
			share = math.Min(1, math.Max(0, 0.5+float64(f.de-(d-1))/(2*b.cfg.ShareRange)))
		}
		if d == 1 {
			g += share * b.cfg.OmegaRoot
		} else {
			g += share * b.omega(1)
		}
	}
	if s.k >= s.k0 {
		g *= b.cfg.SplitPre // not closing yet: the prior chance it will
	}
	return b.cfg.SplitW * ticks * g
}

// splitSite: a hive site beyond while the way is still open cannot wait:
// it comes before the sites that pay back (its payback counted as 0) when
// worth at least HiveMin
func (b *Bot) splitSite(h int32, net, pay float64) float64 {
	if b.splitOpen() && b.split.beyond[h] && net >= b.cfg.HiveMin {
		return 0
	}
	return pay
}

// splitReachable: a site beyond that our start hive no longer reaches is
// still one for a bee of ours beyond (SplitW)
func (b *Bot) splitReachable(h int32) bool {
	return b.splitBeyond(h) && b.split.beeIn
}

// splitGo: the builder of a site beyond leaves while the way is open,
// without waiting for the flowers (SplitGo)
func (b *Bot) splitGo() bool {
	return b.cfg.SplitGo && b.site >= 0 && b.splitOpen() && b.split.beyond[b.site]
}

// splitWait: the build option of a bee beyond on its way to (or on) a site
// beyond, which the bank cannot pay for within BuildWait turns, once the
// way has closed behind it: it does what else it can meanwhile (SplitIdle:
// the option counts this share of itself; 1: it waits on the site)
func (b *Bot) splitWait(bi int, r float64) float64 {
	cfg := &b.cfg
	if cfg.SplitIdle <= 0 || cfg.SplitIdle >= 1 || !b.splitActive() || b.split.k > 0 {
		return r
	}
	be := &b.bees[bi]
	if !b.split.beyond[be.at] || b.site < 0 || !b.split.beyond[b.site] {
		return r
	}
	d := int(b.siteDist[be.at])
	if b.canAfford(d + cfg.BuildWait) {
		return r
	}
	return math.Max(0, r*cfg.SplitIdle)
}

// Stats only (SplitLife): what each bee and hive of ours made after turn 0
// brings in by the end: a bee's hand-in orders (its own flowers home), a
// hive's hand-ins next to it; by the turn it was made (the end of the game
// counts what has come by then). Nothing here changes the play.
type splitLives struct {
	bees  map[*beeMem]*[2]int // turn made, hand-ins
	hives map[int32]*[2]int
	turn0 map[int32]bool // the start hives
}

func (b *Bot) splitLife() {
	if !b.cfg.SplitLife {
		return
	}
	if b.lives == nil {
		b.lives = &splitLives{bees: map[*beeMem]*[2]int{}, hives: map[int32]*[2]int{}, turn0: map[int32]bool{}}
		for _, h := range b.hives {
			b.lives.turn0[h] = true
		}
	}
	l := b.lives
	for _, h := range b.hives {
		if l.hives[h] == nil {
			l.hives[h] = &[2]int{b.turn, 0}
		}
	}
	for i := range b.bees {
		be := &b.bees[i]
		x := l.bees[be.mem]
		if x == nil {
			x = &[2]int{b.turn, 0}
			if b.turn == 0 {
				x[0] = -1 // a start bee
			}
			l.bees[be.mem] = x
		}
		if be.act != aDeliver {
			continue
		}
		x[1]++
		for _, h := range b.hives {
			if b.hexDist(h, be.at) == 1 {
				l.hives[h][1]++
				break
			}
		}
	}
	if b.turn+1 < b.maxTurn {
		return
	}
	bucket := func(t int) string {
		switch {
		case t < 0:
			return "start"
		case t < 100:
			return "t0-99"
		case t < 200:
			return "t100-199"
		case t < 300:
			return "t200-299"
		case t < 500:
			return "t300-499"
		}
		return "t500+"
	}
	split := b.split != nil && b.split.on
	pre := "life: "
	if split {
		pre = "life (split map): "
	}
	for _, x := range l.bees {
		k := bucket(x[0])
		b.stats[pre+"bees made "+k]++
		b.stats[pre+"hand-ins of bees made "+k] += x[1]
		if x[1] < int(b.rules.BeeCost) {
			b.stats[pre+"bees under BeeCost hand-ins, made "+k]++
		}
	}
	for h, x := range l.hives {
		if l.turn0[h] {
			continue
		}
		k := bucket(x[0])
		b.stats[pre+"hives built "+k]++
		b.stats[pre+"hand-ins at hives built "+k] += x[1]
		if x[1] < int(b.rules.HiveCost) {
			b.stats[pre+"hives under HiveCost hand-ins, built "+k]++
		}
	}
}

// sealMax: the seal's largest cut, SealSplit on a split map (SplitCut),
// else SealMax
func (b *Bot) sealMax() int {
	if s := b.split; b.cfg.SealSplit > 0 && s != nil && s.on {
		return b.cfg.SealSplit
	}
	return b.cfg.SealMax
}

// splitStands: on a split map, a bee of theirs that has stood on hex c for
// SealStand turns shuts our bees out for the seal, as a pillar does after
// PillarTurns (0: only pillars)
func (b *Bot) splitStands(c int32) bool {
	s := b.split
	return b.cfg.SealStand > 0 && s != nil && s.on && b.standFor[c] >= uint8(b.cfg.SealStand)
}

// openNb: the open hexes (b.pass) next to c
func (b *Bot) openNb(c int32) int {
	n := 0
	for _, m := range b.nb[c] {
		if m >= 0 && b.pass[m] {
			n++
		}
	}
	return n
}

// plugChokes (PlugFar, turn 0): every hex that alone parts src from snk,
// from their end to ours (s.chokes); the plug is the furthest one our
// start bees reach PlugLead steps before theirs can (the one nearest ours
// if none); -1: none
func (b *Bot) plugChokes(src, snk []bool) int32 {
	s := b.split
	n := b.N
	dOur, dTheir, dist := make([]int16, n), make([]int16, n), make([]int16, n)
	b.splitReach(dOur, s.ours, nil)
	b.splitReach(dTheir, s.theirs, nil)
	var from []int32
	for i := range n {
		if src[i] {
			from = append(from, int32(i))
		}
	}
	blk := make([]bool, n)
	type choke struct {
		h            int32
		ours, theirs int16
	}
	var cs []choke
	for i := range n {
		if !b.pass[i] || src[i] || snk[i] || dOur[i] >= inf || dTheir[i] >= inf {
			continue
		}
		blk[i] = true
		b.splitReach(dist, from, blk)
		blk[i] = false
		parts := true
		for j := range n {
			if snk[j] && dist[j] < inf {
				parts = false
				break
			}
		}
		if parts {
			cs = append(cs, choke{int32(i), dOur[i], dTheir[i]})
		}
	}
	if len(cs) == 0 {
		return -1
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].theirs != cs[j].theirs {
			return cs[i].theirs < cs[j].theirs
		}
		if cs[i].ours != cs[j].ours {
			return cs[i].ours > cs[j].ours
		}
		return cs[i].h < cs[j].h
	})
	s.chokes = s.chokes[:0]
	for _, c := range cs {
		s.chokes = append(s.chokes, c.h)
	}
	s.chokeAt = len(cs) - 1
	for k, c := range cs {
		if int(c.ours)+b.cfg.PlugLead <= int(c.theirs) {
			s.chokeAt = k
			break
		}
	}
	b.tracef("t%d plug chokes:", b.turn)
	for k, c := range cs {
		b.tracef(" %s(%d/%d)", b.hexName(c.h), c.ours, c.theirs)
		if k == s.chokeAt {
			b.tracef("*")
		}
	}
	b.tracef("\n")
	return cs[s.chokeAt].h
}

// plugFallBack (PlugFar): a bee of theirs seen on the plug or a choke
// behind it (nearer ours): the plug falls back to the choke behind that
// bee; false when none is left
func (b *Bot) plugFallBack() bool {
	s := b.split
	if len(s.chokes) == 0 {
		return true
	}
	at := s.chokeAt
	for k := s.chokeAt; k < len(s.chokes); k++ {
		if e := b.ent[s.chokes[k]]; e.kind == eBee && int(e.owner) != b.me {
			at = k + 1
		}
	}
	if at >= len(s.chokes) {
		// none left behind it: the last stays the plug, taken when their
		// bee moves off (the plug is still planned, the plan still holds)
		at = len(s.chokes) - 1
	}
	if at == s.chokeAt {
		return true
	}
	b.stats["plug: fell back"]++
	s.chokeAt = at
	s.plug = []int32{s.chokes[at]}
	b.tracef("t%d plug falls back to %s\n", b.turn, b.hexName(s.plug[0]))
	return true
}

// plugEnough (PlugEnough): the plug's half holds at least PlugEnough of the
// fields nearer our start hive than theirs (ties half); else the normal
// game (the user, 2026-12-10: 1040706, a 3-hex cut gave away 13 fields
// nearer us; unplugged it played 1313 to 831 alone)
func (b *Bot) plugEnough(plug []int32) bool {
	s := b.split
	d0, d1 := make([]int16, b.N), make([]int16, b.N)
	b.splitReach(d0, s.ours, nil)
	b.splitReach(d1, s.theirs, nil)
	near := 0.0
	for i := range b.fields {
		c := b.fields[i].hex
		switch {
		case d0[c] < d1[c]:
			near++
		case d0[c] == d1[c] && d0[c] < inf:
			near += 0.5
		}
	}
	_, f := b.halfOf(plug)
	ok := float64(len(f)) >= b.cfg.PlugEnough*near
	b.tracef("t%d plug enough: %d fields behind it, %.1f nearer us: %v\n", b.turn, len(f), near, ok)
	return ok
}
