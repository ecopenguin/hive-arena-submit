package nectarstable14

import (
	"math"
	"slices"
)

// Seals (SealW): on a map that a few hexes split, a bee of ours that
// stands on each of those hexes keeps every bee of theirs out of our part
// (nothing removes a bee; an attack only stuns). The hexes are the fewest
// (at most SealMax) that separate every live field our bees can reach
// from their hives. Such a set exists only when their side is out of our
// reach already (their bees standing in the way, rocks doing the rest):
// standing there gives up nothing we can reach, and keeps what we have
// from their bees coming out. What that is worth a turn: the counted
// chance a turn that one of their bees empties a field of ours (first
// guess SealRisk, weight SealWeight field-turns) times what those fields
// are worth to us. Each hex of the seal is a post worth its share of that.

// sealPosts: the seal of the turn, as posts
func (b *Bot) sealPosts() {
	cfg := &b.cfg
	b.sealHeld = false
	b.plugUp = false
	if b.plugGone {
		b.sealHexes = b.sealHexes[:0]
		return // PlugDropFree: the plug fell to their bees inside: no seal on that line
	}
	if b.cfg.EcoNoPlug && b.ecoOn() {
		b.sealHexes = b.sealHexes[:0]
		return // EcoNoPlug: no plug, no seal
	}
	if b.sealGone {
		b.sealHexes = b.sealHexes[:0]
		return // SealGone: dropped for good
	}
	if b.sealPlug() {
		return
	}
	if cfg.SealW <= 0 || !b.mapKnown || len(b.hives) == 0 || len(b.ehives) == 0 {
		return
	}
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
	// our reach: from the hexes next to our hives, round their standing
	// bees (ours can step aside)
	reach := b.sealReach
	for i := range reach {
		reach[i] = inf
	}
	q := b.queue[:0]
	for _, h := range b.hives {
		for _, c := range b.nb[h] {
			if c >= 0 && b.pass[c] && !b.theirPillar(c) && reach[c] == inf {
				reach[c] = 0
				q = append(q, c)
			}
		}
	}
	// SealEarly: once their bees close the chokes of a split map, what lies
	// past the chokes still open counts as theirs already
	sp := b.split
	early := cfg.SealEarly && sp != nil && sp.on && sp.k < sp.k0 && sp.k > 0 && !sp.anyHive
	for k := 0; k < len(q); k++ {
		c := q[k]
		if early && slices.Contains(sp.open, c) {
			continue // an open choke: ours to stand on, not to pass
		}
		for _, m := range b.nb[c] {
			if m >= 0 && early && sp.beyond[m] && !slices.Contains(sp.open, m) {
				continue
			}
			if m >= 0 && b.pass[m] && reach[m] == inf && !b.theirPillar(m) {
				reach[m] = reach[c] + 1
				q = append(q, m)
			}
		}
	}
	b.queue = q
	// their side: the hexes next to their hives; ours: the hexes next to
	// our hives and every live field we reach. A hex we reach that none of
	// their bees stands on can take a bee of ours (capacity 1).
	src, snk, cp := b.sealSrc, b.sealSnk, b.sealCap
	for i := range n {
		src[i], snk[i], cp[i] = false, false, false
	}
	for _, h := range b.ehives {
		for _, c := range b.nb[h] {
			if c >= 0 && b.pass[c] {
				src[c] = true
			}
		}
	}
	stake := 0.0
	for _, h := range b.hives {
		for _, c := range b.nb[h] {
			if c >= 0 && b.pass[c] {
				snk[c] = true
			}
		}
	}
	for i := range b.fields {
		f := &b.fields[i]
		f.sealIn = false
		if f.alive && reach[f.hex] < inf {
			snk[f.hex] = true
		}
	}
	for i := range n {
		if src[i] && snk[i] {
			b.tracef("t%d seal none: their hive next to ground of ours %s\n", b.turn, b.hexName(int32(i)))
			b.sealKeepLast()
			return // their hive is next to ground of ours: no seal
		}
		c := int32(i)
		cp[i] = b.pass[c] && !b.wall[c] && reach[c] < inf && !src[i] && !snk[i] &&
			!(b.ent[c].kind == eBee && int(b.ent[c].owner) != b.me)
	}
	if cfg.SealOnFields {
		// a bee of ours standing on a field of ours keeps theirs off it:
		// the field may be a hex of the seal
		for i := range b.fields {
			c := b.fields[i].hex
			if snk[c] && !b.wall[c] && !(b.ent[c].kind == eBee && int(b.ent[c].owner) != b.me) {
				cp[c] = true
			}
		}
	}
	cut := b.minCut(src, snk, cp, b.sealMax())
	if k := cfg.SealWhole; k > 0 && len(cut) > 1 && len(b.bees) < len(cut)+k {
		// SealWhole: a seal only with the bees for all its hexes and k more
		b.stats["seal turns waiting for its bees (SealWhole)"]++
		b.tracef("t%d seal waits for bees: %d hexes, %d bees\n", b.turn, len(cut), len(b.bees))
		cut = nil
	}
	b.sealHexes = append(b.sealHexes[:0], cut...)
	if len(cut) == 0 {
		b.tracef("t%d seal none: no cut\n", b.turn)
		b.sealKeepLast()
		return
	}
	if k := cfg.SealInside; k > 0 {
		if in, hive := b.sealInside(src, cut); in >= k || hive {
			// their bees are on our side already, or a hive of theirs: the
			// seal keeps nobody out
			b.sealHexes = b.sealHexes[:0]
			b.stats["seal turns dropped (their bees or hive inside)"]++
			if cfg.SealGone {
				b.sealGone = true
				b.stats["seal dropped for good"]++
			}
			return
		}
	}
	for i := range b.fields {
		f := &b.fields[i]
		if f.alive && reach[f.hex] < inf {
			f.sealIn = true
			stake += f.stake
		}
	}
	risk := (b.sealKill + cfg.SealRisk*cfg.SealWeight) / (b.sealExpo + cfg.SealWeight)
	v := cfg.SealW * risk * stake / float64(len(cut))
	b.tracef("t%d seal %d hexes, at stake %.0f, risk %.5f (killed %.0f / %.0f), a post %.3f:", b.turn, len(cut), stake, risk, b.sealKill, b.sealExpo, v)
	b.addSealPosts(cut, v)
	b.sealLast = append(b.sealLast[:0], cut...)
	b.sealLastV, b.sealLastT = v, b.turn
	b.stats["seal turns"]++
	held := 0
	for _, c := range cut {
		if e := b.ent[c]; e.kind == eBee && int(e.owner) == b.me {
			held++
		}
	}
	if held == len(cut) {
		b.stats["seal turns held"]++
		b.sealHeld = true
	}
}

// sealPlug (SplitPlug): the plug as this turn's seal, each hex a post worth
// PlugW; false when there is none, or a bee of theirs stands on a hex of it
// (the seal as usual then: it sees that bee as a pillar once it stays)
func (b *Bot) sealPlug() bool {
	s := b.split
	if s == nil || len(s.plug) == 0 {
		return false
	}
	if b.turn < b.cfg.PlugFrom {
		return false
	}
	if b.cfg.PlugEnough > 0 && b.turn%10 == 0 {
		// PlugEnough: the fields seen since; the furthest cut still not enough:
		// the normal game
		best := s.plug
		if len(s.chain) > 0 {
			best = s.chain[0]
		} else if len(s.chokes) > 0 {
			best = s.chokes[:1]
		}
		if !b.plugEnough(best) {
			s.plug, s.near, s.chain, s.chokes = nil, nil, nil, nil
			b.stats["plug: not enough behind it (PlugEnough)"]++
			if b.eco != nil {
				b.eco = nil
			}
			return false
		}
	}
	if !b.plugFallBack() {
		return false
	}
	b.plugMove()
	if !s.kept && b.plugBreached() {
		if k := b.cfg.PlugBreachKeep; k > 0 && k < 4 && s.wide {
			// PlugBreachKeep (experiment): the plug stays (2: but its hex
			// nearest their bees inside)
			s.kept = true
			if k == 3 && len(s.plug) > 2 {
				// 3: the middle hex only (by row)
				p := slices.Clone(s.plug)
				slices.SortFunc(p, func(x, y int32) int { return int(b.coord(x).Row - b.coord(y).Row) })
				s.plug = []int32{p[len(p)/2]}
			}
			if k == 2 && len(s.plug) > 1 {
				best, bd := -1, 1<<30
				in, _ := b.halfOf(s.plug)
				for j, c := range s.plug {
					for i := range b.N {
						if e := b.ent[i]; in[i] && e.kind == eBee && int(e.owner) != b.me {
							if d := b.hexDist(c, int32(i)); d < bd {
								best, bd = j, d
							}
						}
					}
				}
				if best >= 0 {
					s.plug = slices.Delete(slices.Clone(s.plug), best, best+1)
				}
			}
			b.stats["plug: kept through a breach (PlugBreachKeep)"]++
			b.tracef("t%d plug kept through a breach: %v\n", b.turn, s.plug)
		} else {
			c, wait := b.plugReCut()
			if wait {
				// PlugReCut: the old plug kept until the bees for the new one are out
				b.stats["plug: turns kept, waiting for bees to cut again (PlugReCut)"]++
			} else if len(c) > 0 {
				s.plug, s.near, s.chain, s.chainAt, s.chokes = c, c, nil, 0, nil
				b.insideT = 0
				b.stats["plug: cut again round their bees (PlugReCut)"]++
				b.tracef("t%d plug cut again:", b.turn)
				for _, x := range c {
					b.tracef(" %s", b.hexName(x))
				}
				b.tracef("\n")
				if b.eco != nil {
					b.eco.turn = -1 << 20
				}
				return false
			}
			if !wait {
				// a hive of theirs on our side: the plug keeps nobody out; the plain
				// game (and the usual seal) from here on
				if b.cfg.PlugBreachKeep == 4 && s.wide && len(s.plug) > 2 {
					// 4: the plain game, but a post kept on the middle hex
					p := slices.Clone(s.plug)
					slices.SortFunc(p, func(x, y int32) int { return int(b.coord(x).Row - b.coord(y).Row) })
					b.midPost, b.midSet = p[len(p)/2], true
				}
				s.plug, s.chokes = nil, nil
				if b.cfg.PlugDropFree && s.wide {
					b.plugGone = true
					b.sealLast = nil
					b.sealHexes = b.sealHexes[:0]
				}
				b.stats["plug: dropped for good (a hive of theirs inside)"]++
				b.tracef("t%d plug dropped: a hive of theirs inside\n", b.turn)
				return false
			}
		}
	}
	need := b.cfg.PlugMin
	if s.wide {
		need = b.cfg.PlugWideMin
		if len(s.plug) >= 3 && b.cfg.PlugWide3Min > 0 {
			need = b.cfg.PlugWide3Min
		}
	}
	if len(b.bees) < len(s.plug)+need {
		if hs := b.plugRaced(); len(hs) > 0 && len(b.bees) > len(hs) {
			// PlugRace: their bees head for these plug hexes: post them now
			b.stats["plug: turns posted early (PlugRace)"]++
			b.sealHexes = append(b.sealHexes[:0], hs...)
			b.tracef("t%d plug race %d hexes:", b.turn, len(hs))
			b.addSealPosts(hs, b.cfg.PlugW)
			return true
		}
		b.stats["plug: turns waiting for bees"]++
		b.tracef("t%d plug off: waiting for bees (%d)\n", b.turn, len(b.bees))
		return false
	}
	for _, c := range s.plug {
		if e := b.ent[c]; e.kind == eBee && int(e.owner) != b.me {
			b.stats["plug: turns a bee of theirs stood on it"]++
			b.tracef("t%d plug off: a bee of theirs on %s\n", b.turn, b.hexName(c))
			if !(b.cfg.PlugKeepPosts && b.plugStood) {
				return false
			}
		}
	}
	if b.cfg.PlugHeldSwap {
		b.plugHeldSwap()
	}
	v := b.cfg.PlugW
	b.sealHexes = append(b.sealHexes[:0], s.plug...)
	b.tracef("t%d plug %d hexes, a post %.3f:", b.turn, len(s.plug), v)
	b.addSealPosts(s.plug, v)
	b.sealLast = append(b.sealLast[:0], s.plug...)
	b.sealLastV, b.sealLastT = v, b.turn
	b.stats["seal turns"]++
	b.plugUp = true
	b.plugStood = true
	held := 0
	for _, c := range s.plug {
		if e := b.ent[c]; e.kind == eBee && int(e.owner) == b.me {
			held++
		}
	}
	if held == len(s.plug) {
		b.stats["seal turns held"]++
		b.sealHeld = true
		if _, ok := b.stats["plug: held from turn"]; !ok {
			b.stats["plug: held from turn"] = b.turn
		}
	}
	return true
}

// sealCount: last turn's fields of ours inside a seal: exposure, and the
// ones their bees emptied (called from recall, on the fields' counts)
func (b *Bot) sealCount(f *field, killed bool) {
	if !f.sealIn {
		return
	}
	b.sealExpo++
	if killed {
		b.sealKill++
	}
}

// sealInside (SealInside): their bees seen this turn on our side of the
// cut: not in their part (the hexes their hives' neighbours reach without
// crossing the cut) and not on the cut itself; and whether a hive of
// theirs stands on our side of the last seal that stood (sealOurs)
func (b *Bot) sealInside(src []bool, cut []int32) (int, bool) {
	seen := b.sealVis[:b.N]
	clear(seen)
	for _, c := range cut {
		seen[c] = true
	}
	q := b.queue[:0]
	for i := range b.N {
		if src[i] && !seen[i] {
			seen[i] = true
			q = append(q, int32(i))
		}
	}
	for k := 0; k < len(q); k++ {
		for _, m := range b.nb[q[k]] {
			if m >= 0 && b.pass[m] && !b.wall[m] && !seen[m] {
				seen[m] = true
				q = append(q, m)
			}
		}
	}
	b.queue = q
	in := 0
	for _, e := range b.ebees {
		if !seen[e] { // seen: their part and the cut
			in++
		}
	}
	// a hive of theirs on a hex that was on our side of the last seal that
	// stood (a hive of theirs inside makes a cut of its own round it, or
	// none: this one's sides say nothing of it)
	if b.sealOurs == nil {
		b.sealOurs = make([]bool, b.N)
	}
	hive := false
	for _, h := range b.ehives {
		if b.sealOurs[h] {
			hive = true
		}
	}
	if in < b.cfg.SealInside && !hive {
		for i := range b.N {
			b.sealOurs[i] = !seen[i] && b.pass[int32(i)]
		}
	}
	clear(seen)
	return in, hive
}

func (b *Bot) theirPillar(c int32) bool {
	return (b.pillar[c] || b.splitStands(c)) && int(b.standOwner[c]) != b.me && b.standOwner[c] >= 0
}

// minCut: the fewest hexes (at most max) whose removal separates every hex
// of src from every hex of snk, over the hexes we can walk; only hexes of
// cp can be in it (the others have no limit). The cut nearest src; nil
// when there is none of at most max hexes (or none is needed).
//
// Max flow over the hexes split in two (in, out), by augmenting paths.
// A state is 2*hex (in) or 2*hex+1 (out); tags say how a state was reached:
// 0 from the source, 1 in->out, 2 out->in (back), 3+d forward to the
// neighbour in direction d, 9+d back along the arc from this hex's out to
// its neighbour d.
func (b *Bot) minCut(src, snk, cp []bool, max int) []int32 {
	n := b.N
	fint, flow := b.sealFint, b.sealFlow
	for i := range n {
		fint[i] = 0
		flow[i] = [6]int16{}
	}
	vis, prev, tag := b.sealVis, b.sealPrev, b.sealTag
	search := func() int32 {
		for i := range vis {
			vis[i] = false
		}
		q := b.queue[:0]
		for i := range n {
			if src[i] && b.pass[i] {
				s := int32(2 * i)
				vis[s], prev[s], tag[s] = true, -1, 0
				q = append(q, s)
			}
		}
		defer func() { b.queue = q }()
		for k := 0; k < len(q); k++ {
			s := q[k]
			v := s / 2
			if s%2 == 0 {
				if o := s + 1; !vis[o] && (!cp[v] || fint[v] < 1) {
					vis[o], prev[o], tag[o] = true, s, 1
					q = append(q, o)
				}
				for d, u := range b.nb[v] {
					if u < 0 || !b.pass[u] {
						continue
					}
					// back along the arc from u's out to v's in
					du := (d + 3) % 6
					if o := 2*u + 1; !vis[o] && flow[u][du] > 0 {
						vis[o], prev[o], tag[o] = true, s, int8(9+du)
						q = append(q, o)
					}
				}
				continue
			}
			if snk[v] {
				return s
			}
			if i := s - 1; !vis[i] && fint[v] > 0 {
				vis[i], prev[i], tag[i] = true, s, 2
				q = append(q, i)
			}
			for d, u := range b.nb[v] {
				if u < 0 || !b.pass[u] {
					continue
				}
				if i := 2 * u; !vis[i] {
					vis[i], prev[i], tag[i] = true, s, int8(3+d)
					q = append(q, i)
				}
			}
		}
		return -1
	}
	total := 0
	for {
		end := search()
		if end < 0 {
			break
		}
		total++
		if total > max {
			return nil
		}
		for s := end; prev[s] >= 0; s = prev[s] {
			v, t := s/2, tag[s]
			switch {
			case t == 1:
				fint[v]++
			case t == 2:
				fint[v]--
			case t >= 3 && t < 9:
				p := prev[s] / 2
				flow[p][t-3]++
			case t >= 9:
				flow[v][t-9]--
			}
		}
	}
	if total == 0 {
		return nil
	}
	var out []int32
	for i := range n {
		if vis[2*i] && !vis[2*i+1] {
			out = append(out, int32(i))
		}
	}
	return out
}

// addSealPosts: each hex of seal cut a post worth v
func (b *Bot) addSealPosts(cut []int32, v float64) {
	for _, c := range cut {
		b.tracef(" %s", b.hexName(c))
		k := len(b.posts)
		for len(b.postDist) <= k {
			b.postDist = append(b.postDist, make([]int16, b.N))
		}
		b.bfs(b.postDist[k], []int32{c}, nil)
		b.posts = append(b.posts, post{hex: c, val: v, dist: b.postDist[k], kind: 'p'})
	}
	b.tracef("\n")
}

// sealKeepLast: the seal is out of the plan this turn for a reason that
// passes; with SealHold the last one keeps its posts for that many turns
func (b *Bot) sealKeepLast() {
	if b.cfg.SealHold <= 0 || len(b.sealLast) == 0 || b.turn-b.sealLastT > b.cfg.SealHold {
		return
	}
	b.sealHexes = append(b.sealHexes[:0], b.sealLast...)
	b.stats["seal turns kept through a gap in the plan (SealHold)"]++
	b.tracef("t%d seal kept (SealHold, from turn %d), a post %.3f:", b.turn, b.sealLastT, b.sealLastV)
	b.addSealPosts(b.sealLast, b.sealLastV)
}

// plugged: a plug is planned (SplitPlug)
func (b *Bot) plugged() bool {
	return b.split != nil && len(b.split.plug) > 0
}

// plugHive: PlugHive and PlugNoField act: a plug is planned (and with
// PlugHiveUp, it stood this turn)
func (b *Bot) plugHive() bool {
	return b.plugged() && (!(b.cfg.PlugHiveUp || b.split.wide) || b.plugUp)
}

// hiveMin, hiveLate: HiveMin and HiveLate, at least PlugHive when plugHive
func (b *Bot) hiveMin() float64 {
	if b.plugHive() {
		return math.Max(b.cfg.HiveMin, b.cfg.PlugHive)
	}
	return b.cfg.HiveMin
}

func (b *Bot) hiveLate() float64 {
	if b.plugHive() {
		return math.Max(b.cfg.HiveLate, b.cfg.PlugHive)
	}
	return b.cfg.HiveLate
}

// siteOnField: SiteOnField, not when plugged with PlugNoField
func (b *Bot) siteOnField() bool {
	return b.cfg.SiteOnField && !(b.cfg.PlugNoField && b.plugHive())
}

// onPlug: bee i stands on a hex of the plug while it is the seal: it is
// not the builder (980993: the hive site nearest the plug went to the plug
// bee, held there, and stood unbuilt from turn 0 to 138)
func (b *Bot) onPlug(i int) bool {
	return b.plugUp && slices.Contains(b.split.plug, b.bees[i].at)
}

// plugBreached: a hive of theirs stands on our side of the plug
func (b *Bot) plugBreached() bool {
	if len(b.ehives) == 0 || len(b.hives) == 0 {
		return false
	}
	s := b.split
	near := s.plug
	if len(s.near) > 0 {
		// PlugAhead: inside means inside the plug nearest our hive (and the
		// plug that stands: a hive of ours on the near cut opens that one)
		b.plugAheadPick()
		if !b.plugged() {
			return false
		}
		near = append(slices.Clone(s.near), s.plug...)
	}
	in, _ := b.halfOf(near)
	if b.cfg.PlugInside > 0 && (b.split.wide || b.cfg.PlugInsideAll) && (!b.plugStood || b.cfg.PlugInsideAfter) {
		// their bees in our half, turn after turn: they stun ours and stand
		// by our hives, and the few bees the plug leaves cannot clear them
		k := 0
		for i := range b.N {
			if e := b.ent[i]; e.kind == eBee && int(e.owner) != b.me && in[i] {
				k++
				b.tracef("t%d breach: their bee %s inside\n", b.turn, b.hexName(int32(i)))
			}
		}
		if k >= b.cfg.PlugInside {
			b.insideT++
		} else {
			b.insideT = 0
		}
		if b.insideT >= max(1, b.cfg.PlugInsideT) {
			b.stats["plug: dropped for good (their bees inside, PlugInside)"]++
			return true
		}
	}
	for _, h := range b.ehives {
		if in[h] {
			b.tracef("t%d breach: their hive %s inside\n", b.turn, b.hexName(h))
			return true
		}
		for _, m := range b.nb[h] {
			if m >= 0 && in[m] {
				b.tracef("t%d breach: their hive %s next to %s inside\n", b.turn, b.hexName(h), b.hexName(m))
				return true
			}
		}
	}
	return false
}

// plugMove (PlugMove): a plug of PlugWide not yet stood moves with the
// hives: when one is built, on either side, the cut is found again between
// all of ours and all of theirs, so that a hive of theirs built early in the
// middle is left on their side
func (b *Bot) plugMove() {
	s := b.split
	if !b.cfg.PlugMove || !s.wide || b.plugStood {
		return
	}
	key := len(b.hives)*1000 + len(b.ehives)
	if key == s.hiveKey {
		return
	}
	s.hiveKey = key
	ours := slices.Clone(s.ours)
	theirs := slices.Clone(s.theirs)
	for _, h := range b.hives {
		for _, m := range b.nb[h] {
			if m >= 0 && !slices.Contains(ours, m) {
				ours = append(ours, m)
			}
		}
	}
	for _, h := range b.ehives {
		for _, m := range b.nb[h] {
			if m >= 0 && !slices.Contains(theirs, m) {
				theirs = append(theirs, m)
			}
		}
	}
	c := b.plugCutOf(ours, theirs, b.cfg.PlugWide)
	if b.cfg.PlugAhead && len(c) > 0 && len(s.near) > 0 {
		s.near = c
		s.chain, s.chainAt = b.plugChainOf(ours, theirs, b.cfg.PlugWide, c), 0
		c = s.chain[0]
	}
	if len(c) == 0 || slices.Equal(c, s.plug) {
		return
	}
	s.plug = c
	b.stats["plug: moved with the hives (PlugMove)"]++
	b.tracef("t%d plug moves to", b.turn)
	for _, x := range c {
		b.tracef(" %s", b.hexName(x))
	}
	b.tracef("\n")
}

// plugAheadPick (PlugAhead): the plug is the furthest cut of the chain with
// no bee of theirs, nor a hive of theirs, on our side of it; the race for
// the hexes past it is lost to the bee seen there (the user, 2026-12-10:
// plug the middle unless they are in it). Only ever nearer
func (b *Bot) plugAheadPick() {
	s := b.split
	if len(s.chain) < 2 {
		return
	}
	from := s.chainAt
	if b.cfg.PlugAheadBack > 0 && s.chainAt > 0 {
		from = 0 // PlugAheadBack: a further cut again, when it is ours to take
	}
	if from >= len(s.chain)-1 {
		return
	}
	at := len(s.chain) - 1
	for i := from; i < len(s.chain)-1; i++ {
		in, _ := b.halfOf(s.chain[i])
		if !b.theirsIn(in) && (i >= s.chainAt || b.plugFirst(s.chain[i])) && !(b.cfg.PlugAheadOn && b.theirsOn(s.chain[i])) {
			at = i
			break
		}
	}
	if at == s.chainAt {
		return
	}
	if b.cfg.PlugEnough > 0 && !b.plugEnough(s.chain[at]) {
		// PlugEnough: the plug falls back to too little behind it (the user,
		// 2026-12-10, 1043387: a plug round 9 fields of 42): the plain game
		s.plug, s.near, s.chain, s.chokes = nil, nil, nil, nil
		b.stats["plug: dropped, too little behind the fallback (PlugEnough)"]++
		b.tracef("t%d plug dropped: too little behind the fallback\n", b.turn)
		return
	}
	fwd := at < s.chainAt
	s.chainAt = at
	s.plug = s.chain[at]
	if fwd {
		b.stats["plug: ahead went forward again (PlugAheadBack)"]++
		b.tracef("t%d plug ahead goes forward to %d:", b.turn, at)
	} else {
		b.stats["plug: ahead fell back (PlugAhead)"]++
		b.tracef("t%d plug ahead falls back to %d:", b.turn, at)
	}
	for _, c := range s.plug {
		b.tracef(" %s", b.hexName(c))
	}
	b.tracef("\n")
	if b.eco != nil {
		b.eco.turn = -1 << 20 // the plan again next
	}
}

// theirsIn: a bee of theirs in, or a hive of theirs next to, these hexes
func (b *Bot) theirsIn(in []bool) bool {
	for i := range b.N {
		if e := b.ent[i]; e.kind == eBee && int(e.owner) != b.me && in[i] {
			return true
		}
	}
	for _, h := range b.ehives {
		if in[h] {
			return true
		}
		for _, m := range b.nb[h] {
			if m >= 0 && in[m] {
				return true
			}
		}
	}
	return false
}

// plugChainOf (PlugAhead): cuts of at most max hexes from their side to
// ours: for leads from -PlugAheadLead to 0 by 2, the cut nearest their side
// over the hexes our bees reach no more than lead steps after theirs (from
// the start hives); each giving us more hexes than the next; near last
func (b *Bot) plugChainOf(ours, theirs []int32, max int, near []int32) [][]int32 {
	n := b.N
	d0, d1 := make([]int16, n), make([]int16, n)
	b.splitReach(d0, ours, nil)
	b.splitReach(d1, theirs, nil)
	nearIn, _ := b.halfOf(near)
	size := func(in []bool) int {
		k := 0
		for _, v := range in {
			if v {
				k++
			}
		}
		return k
	}
	type cut struct {
		c []int32
		k int
	}
	var cs []cut
	o := make([]bool, n)
	for _, c := range ours {
		o[c] = true
	}
	for lead := -b.cfg.PlugAheadLead; lead <= 0; lead += 2 {
		a, cp := make([]bool, n), make([]bool, n)
		for _, c := range theirs {
			a[c] = true
		}
		for i := range n {
			if !b.pass[i] || o[i] || a[i] || d0[i] >= inf {
				continue
			}
			if d1[i] < inf && int(d0[i])+lead > int(d1[i]) {
				a[i] = true
				continue
			}
			cp[i] = true
		}
		c := b.minCut(a, o, cp, max)
		if len(c) == 0 {
			continue
		}
		in, _ := b.halfOf(c)
		sup := true
		for i := range n {
			if nearIn[i] && !in[i] {
				sup = false
				break
			}
		}
		k := size(in)
		if !sup || k <= size(nearIn) {
			continue
		}
		dup := false
		for _, x := range cs {
			if x.k == k {
				dup = true
			}
		}
		if !dup {
			cs = append(cs, cut{slices.Clone(c), k})
		}
	}
	slices.SortStableFunc(cs, func(x, y cut) int { return y.k - x.k })
	chain := make([][]int32, 0, len(cs)+1)
	for _, x := range cs {
		chain = append(chain, x.c)
	}
	return append(chain, near)
}

// plugRaced (PlugRace): the plug hexes a bee of theirs has come PlugRace
// steps nearer to than their start hives are (on its way to the middle:
// the race for that hex is on), the ones already posted kept
func (b *Bot) plugRaced() []int32 {
	s := b.split
	if b.cfg.PlugRace <= 0 || !s.wide {
		return nil
	}
	var src []int32
	for i := range b.N {
		if e := b.ent[i]; e.kind == eBee && int(e.owner) != b.me {
			src = append(src, int32(i))
		}
	}
	if len(src) == 0 {
		return nil
	}
	n := b.N
	if len(s.dTheirs) != n {
		s.dTheirs = make([]int16, n)
		b.splitReach(s.dTheirs, s.theirs, nil)
	}
	d := make([]int16, n)
	b.splitReach(d, src, nil)
	var hs []int32
	for _, c := range s.plug {
		if slices.Contains(s.raced, c) || (d[c] < inf && int(d[c])+b.cfg.PlugRace <= int(s.dTheirs[c])) {
			hs = append(hs, c)
		}
	}
	s.raced = hs
	return hs
}

// plugReCut (PlugReCut): the plug broken (their bees or a hive of theirs
// on our side): a new cut of at most PlugReCut hexes between our hives and
// every bee and hive of theirs we see, as near them as it goes (the user,
// 2026-12-10: 980589, 9,19 and a few hexes round each bee of theirs inside
// still made a plug); nil: none, or not the bees for it
func (b *Bot) plugReCut() ([]int32, bool) {
	if b.cfg.PlugReCut <= 0 || !b.split.wide || len(b.hives) == 0 {
		return nil, false
	}
	n := b.N
	src, snk, cp := make([]bool, n), make([]bool, n), make([]bool, n)
	for _, h := range b.hives {
		for _, m := range b.nb[h] {
			if m >= 0 {
				src[m] = true
			}
		}
	}
	for i := range n {
		if e := b.ent[i]; e.kind == eBee && int(e.owner) != b.me {
			snk[i] = true
		}
	}
	for _, h := range b.ehives {
		snk[h] = true
		for _, m := range b.nb[h] {
			if m >= 0 {
				snk[m] = true
			}
		}
	}
	for i := range n {
		if src[i] && snk[i] {
			b.tracef("t%d recut: their bee next to our hive\n", b.turn)
			return nil, false
		}
	}
	for i := range n {
		cp[i] = b.pass[i] && !src[i] && !snk[i]
	}
	// the cut nearest their bees: minCut gives the one nearest its source
	c := b.minCut(snk, src, cp, b.cfg.PlugReCut)
	b.tracef("t%d recut: %d hexes, bees %d\n", b.turn, len(c), len(b.bees))
	if len(c) == 0 {
		return nil, false
	}
	if len(b.bees) < len(c)+max(1, b.cfg.PlugWideMin) {
		return nil, true // a cut, not the bees for it yet
	}
	return slices.Clone(c), false
}

// isPost: c is a post this turn
func (b *Bot) isPost(c int32) bool {
	for _, p := range b.posts {
		if p.hex == c {
			return true
		}
	}
	return false
}

// plugFirst (PlugAheadBack): a bee of ours reaches every hex of the cut at
// least PlugAheadBack steps before any bee of theirs we see
func (b *Bot) plugFirst(cut []int32) bool {
	var ours, theirs []int32
	for i := range b.bees {
		ours = append(ours, b.bees[i].at)
	}
	for i := range b.N {
		if e := b.ent[i]; e.kind == eBee && int(e.owner) != b.me {
			theirs = append(theirs, int32(i))
		}
	}
	if len(ours) < len(cut) {
		return false
	}
	d0, d1 := make([]int16, b.N), make([]int16, b.N)
	b.bfs(d0, ours, nil)
	b.bfs(d1, theirs, nil)
	for _, c := range cut {
		if len(theirs) > 0 && int(d0[c])+b.cfg.PlugAheadBack > int(d1[c]) {
			return false
		}
		if d0[c] >= inf {
			return false
		}
	}
	return true
}

// theirsOn (PlugAheadOn): a bee of theirs stands on a hex of the cut: the
// cut is theirs, not ours to take (981873: their bee on 7,15 on turn 3;
// our pluggers stepped off the nearer cut they stood on, and theirs came
// through)
func (b *Bot) theirsOn(cut []int32) bool {
	for _, c := range cut {
		if e := b.ent[c]; e.kind == eBee && int(e.owner) != b.me {
			return true
		}
	}
	return false
}

// plugHeldSwap (PlugHeldSwap): a plug hex none of ours stands on is swapped
// for a hex next to it on last turn's seal that a bee of ours holds, when the
// line still shuts their side off and keeps as many of our fields
func (b *Bot) plugHeldSwap() {
	s := b.split
	for i, c := range s.plug {
		if e := b.ent[c]; e.kind == eBee && int(e.owner) == b.me {
			continue
		}
		for _, x := range b.sealLast {
			if slices.Contains(s.plug, x) || b.hexDist(x, c) != 1 {
				continue
			}
			if e := b.ent[x]; e.kind != eBee || int(e.owner) != b.me {
				continue
			}
			p := slices.Clone(s.plug)
			p[i] = x
			in, fs := b.halfOf(p)
			shut := true
			for _, t := range s.theirs {
				if in[t] {
					shut = false
					break
				}
			}
			if !shut {
				continue
			}
			if _, fs0 := b.halfOf(s.plug); len(fs) < len(fs0) {
				continue
			}
			b.tracef("t%d plug swap %s for the held %s\n", b.turn, b.hexName(c), b.hexName(x))
			b.stats["plug: a hex swapped for a held one next to it (PlugHeldSwap)"]++
			s.plug = p
			if slices.Contains(s.near, c) {
				s.near = slices.Clone(p)
			}
			break
		}
	}
}
