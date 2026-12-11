package nectarstable14

import (
	"math"
	"slices"
)

// Sealed-half economy (Eco). With the plug standing on a map cut at 1, no
// bee of theirs reaches our half: what we bank is what our half grows, and
// how fast we haul it. The flowers on our fields are safe; what is lost is
// regrowth: a field regrows (+1 every RegrowInterval turns) only while it
// holds 1-7, so a field left at 8 loses a flower every 40 turns, and one
// emptied before the end loses the rest. The plan: which hive sites, in
// which order and after how many bees, and how many bees in all, chosen by
// playing our half out to the last turn in a small event simulation (bees
// as trips: out to a field, take one, back to the nearest hive, hand in),
// for the most flowers banked at the end. The user, 2026-12-10 (980993,
// 980407, 981982 vs nectar-stable12): hives built late or never, too many
// bees, fields left at 8.
//
// While Eco acts: the plan's next site is the only hive site (planHive),
// bees are made up to the plan's count and none beyond (spawn), the
// opening's own bee count and site do not apply.

type ecoPlan struct {
	sites  []int32 // hive sites, in order
	before []int   // bees (not on the plug) wanted before each site is built
	bees   int     // bees to keep (not on the plug)
	score  int     // flowers banked at the end, as played out
	turn   int     // made on this turn
	tap    float64 // what a full field's first flower is worth more (EcoTap)
}

// ecoHub: an existing hive or a site, and the steps from the hexes next
// to it
type ecoHub struct {
	hex  int32
	dist []int16
}

type ecoWorld struct {
	t0, end  int
	tripK    float64 // EcoTripK, EcoTripAdd
	tripAdd  int
	bank     int
	fields   []int32 // field hexes in our half
	stock    []int8
	hubs     []ecoHub // existing hives first (nHives), then sites
	nHives   int
	bees     []ecoBee
	hiveCost int
	beeCost  int
	regrow   int
	full     int
	wFull    float64
}

type ecoBee struct {
	free  int
	hub   int // the hub it is at when free
	carry bool
	build int // >= 0: walks to build this hub
}

// ecoOn: the economy plan acts this turn
func (b *Bot) ecoOn() bool {
	return b.cfg.Eco && b.plugged() && b.players == 2 && (!b.split.wide || (b.cfg.EcoWide && b.plugStood))
}

// ecoHalf: our half (no way through the plug), and its live fields
func (b *Bot) ecoHalf() (in []bool, fields []int32) {
	return b.halfOf(b.split.plug)
}

// halfOf: our half inside these plug hexes, and its live fields
func (b *Bot) halfOf(plug []int32) (in []bool, fields []int32) {
	n := b.N
	blk := make([]bool, n)
	for _, c := range plug {
		blk[c] = true
	}
	var src []int32
	if b.cfg.HalfFromStart && b.split != nil && len(b.split.ours) > 0 {
		// HalfFromStart: from our start hive only: a hive of ours beyond the
		// plug is not our half (1042136: a hive at 1,27 beyond 7,27 made
		// their side ours, and their start hive \"inside\")
		for _, m := range b.split.ours {
			if !blk[m] {
				src = append(src, m)
			}
		}
	} else {
		for _, h := range b.hives {
			for _, m := range b.nb[h] {
				if m >= 0 {
					src = append(src, m)
				}
			}
		}
	}
	d := make([]int16, n)
	b.splitReach(d, src, blk)
	in = make([]bool, n)
	for i := range n {
		in[i] = d[i] < inf
	}
	for i := range b.fields {
		if f := &b.fields[i]; f.alive && in[f.hex] {
			fields = append(fields, f.hex)
		}
	}
	return in, fields
}

// ecoHubOf: the steps from the hexes next to h, in our half
func (b *Bot) ecoHubOf(h int32, in []bool, blk []bool) ecoHub {
	var src []int32
	for _, m := range b.nb[h] {
		if m >= 0 && in[m] {
			src = append(src, m)
		}
	}
	d := make([]int16, b.N)
	b.splitReach(d, src, blk)
	return ecoHub{h, d}
}

// ecoReplan: a new plan at turn 0 (the sites searched), and every
// EcoEvery turns after (the sites left and the bee counts searched again)
func (b *Bot) ecoReplan() {
	if !b.ecoOn() || len(b.hives) == 0 {
		return
	}
	p := b.eco
	if p != nil && b.turn-p.turn < max(1, b.cfg.EcoEvery) {
		return
	}
	in, fields := b.ecoHalf()
	b.ecoIn = in
	if len(fields) == 0 {
		return
	}
	n := b.N
	blk := make([]bool, n)
	for _, c := range b.split.plug {
		blk[c] = true
	}
	w := &ecoWorld{
		t0: b.turn, end: b.maxTurn, bank: b.bank, fields: fields,
		hiveCost: int(b.rules.HiveCost), beeCost: int(b.rules.BeeCost),
		regrow: max(1, int(b.rules.RegrowInterval)), full: int(b.rules.FieldFlowers),
		tripK: b.cfg.EcoTripK, tripAdd: b.cfg.EcoTripAdd,
		wFull: b.cfg.EcoTap,
	}
	if w.full <= 0 {
		w.full = 8
	}
	for _, c := range fields {
		w.stock = append(w.stock, int8(b.fields[b.fieldID[c]].stock))
	}
	for _, h := range b.hives {
		w.hubs = append(w.hubs, b.ecoHubOf(h, in, blk))
	}
	w.nHives = len(w.hubs)
	// the sites: open ground in our half next to a field (no hive on a
	// field), not next to a hive; the EcoSites best by the steps they save
	isField := make([]bool, n)
	for _, c := range fields {
		isField[c] = true
	}
	type cand struct {
		h    int32
		save int
	}
	var cands []cand
	keep := map[int32]bool{}
	if p != nil {
		for k, s := range p.sites {
			if k >= p.built(b) {
				keep[s] = true
			}
		}
	}
	for i := range n {
		h := int32(i)
		if !in[h] || !b.pass[h] || b.wall[h] || b.terr[h] != tEmpty || blk[h] || b.handIn(h) {
			continue
		}
		if e := b.ent[h]; e.kind != eNone && !(e.kind == eBee && int(e.owner) == b.me) {
			continue
		}
		near := false
		for _, m := range b.nb[h] {
			if m >= 0 && isField[m] {
				near = true
			}
		}
		if !near && !keep[h] {
			continue
		}
		hub := b.ecoHubOf(h, in, blk)
		save := 0
		for _, c := range fields {
			d0 := int(inf)
			for k := 0; k < w.nHives; k++ {
				d0 = min(d0, int(w.hubs[k].dist[c]))
			}
			if d := int(hub.dist[c]); d < d0 {
				save += d0 - d
			}
		}
		cands = append(cands, cand{h, save})
		w.hubs = append(w.hubs, hub)
	}
	// hub index by hex, for the plan's sites
	hubOf := map[int32]int{}
	for k := range w.hubs {
		hubOf[w.hubs[k].hex] = k
	}
	order := make([]int, len(cands))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(i, j int) int { return cands[j].save - cands[i].save })
	if len(order) > b.cfg.EcoSites {
		order = order[:b.cfg.EcoSites]
	}
	// our bees now (not on the plug)
	for i := range b.bees {
		be := &b.bees[i]
		if slices.Contains(b.split.plug, be.at) {
			continue
		}
		hub, d := 0, int(inf)
		for k := 0; k < w.nHives; k++ {
			if x := int(w.hubs[k].dist[be.at]); x < d {
				hub, d = k, x
			}
		}
		if d >= int(inf) {
			continue // not in our half
		}
		w.bees = append(w.bees, ecoBee{free: b.turn + d, hub: hub, carry: be.flower, build: -1})
	}
	beeSet := []int{3, 4, 5, 6, 7, 8, 10, 12, 15, 20}
	best := &ecoPlan{turn: b.turn}
	try := func(sites []int, before []int) (int, int) {
		bs, bb := -1<<30, 0
		for _, nb := range beeSet {
			if nb < len(w.bees) && nb != beeSet[0] {
				continue
			}
			s := w.play(sites, before, max(nb, len(w.bees)))
			if s > bs {
				// the count it wants (more out already: none made; never
				// the bees out now, or a surplus raises every plan after)
				bs, bb = s, nb
			}
		}
		return bs, bb
	}
	var sites, before []int
	if p != nil {
		// the sites not yet built stay; their bee counts and the bees again
		for k := p.built(b); k < len(p.sites); k++ {
			if hb, ok := hubOf[p.sites[k]]; ok && hb >= w.nHives {
				sites = append(sites, hb)
				before = append(before, p.before[k])
			}
		}
	}
	score, bees := try(sites, before)
	if p == nil {
		// the sites one by one: each the best of the candidates and bee
		// counts before it, while it adds at least EcoGain flowers
		for len(sites) < b.cfg.EcoHives {
			bs, bh, bf, bb := score, -1, 0, bees
			for _, ci := range order {
				hub := w.nHives + ci
				if slices.Contains(sites, hub) {
					continue
				}
				for _, f := range []int{2, 4, 7} {
					s, nb := try(append(slices.Clone(sites), hub), append(slices.Clone(before), f))
					if s > bs {
						bs, bh, bf, bb = s, hub, f, nb
					}
				}
			}
			if bh < 0 || bs < score+b.cfg.EcoGain {
				break
			}
			sites, before = append(sites, bh), append(before, bf)
			score, bees = bs, bb
		}
	}
	for k, hb := range sites {
		best.sites = append(best.sites, w.hubs[hb].hex)
		best.before = append(best.before, before[k])
	}
	// the worth of a full field's first flower: early bees from near
	// flowers, or regrowth started far off, as plays out best on this map
	best.tap = w.wFull
	for _, tap := range []float64{0, 1, 2, 3, 5} {
		if tap == best.tap {
			continue
		}
		keep := w.wFull
		w.wFull = tap
		if s, nb := try(sites, before); s > score {
			score, bees, best.tap = s, nb, tap
		}
		w.wFull = keep
	}
	best.bees, best.score = bees, score
	b.eco = best
	b.stats["eco: plans"]++
	if b.turn == 0 {
		b.stats["eco: sites planned"] = len(best.sites)
		b.stats["eco: bees planned"] = bees
		b.stats["eco: banked as played out at turn 0"] = score
	}
	b.tracef("t%d eco plan: %d fields, bees %d, score %d, tap %.0f, sites", b.turn, len(fields), bees, score, best.tap)
	for k, s := range best.sites {
		b.tracef(" %s(after %d)", b.hexName(s), best.before[k])
	}
	b.tracef("\n")
}

// built: the plan's sites with a hive of ours on them, from the first
// (a site lost to anything else ends the plan's sites there)
func (p *ecoPlan) built(b *Bot) int {
	k := 0
	for k < len(p.sites) && slices.Contains(b.hives, p.sites[k]) {
		k++
	}
	return k
}

// ecoSite: the plan's next site, when its bees are there; -1: none
func (b *Bot) ecoSite() int32 {
	p := b.eco
	if p == nil {
		return -1
	}
	k := p.built(b)
	if k >= len(p.sites) {
		return -1
	}
	s := p.sites[k]
	if !b.pass[s] || b.wall[s] || b.terr[s] != tEmpty || b.handIn(s) {
		return -1
	}
	if e := b.ent[s]; e.kind == eHive || (e.kind == eBee && int(e.owner) != b.me) {
		return -1
	}
	if b.ecoBees() < p.before[k] {
		return -1
	}
	b.ecoDue = true
	if b.cfg.EcoSiteBank && b.bank < int(b.rules.HiveCost) {
		return -1 // EcoSiteBank: the builder sets out with the hive paid for (as the plan plays it)
	}
	return s
}

// ecoBees: our bees not on the plug, wherever they are (a bee out beyond
// the plug still counts: it is not made again)
func (b *Bot) ecoBees() int {
	n := 0
	for i := range b.bees {
		if !slices.Contains(b.split.plug, b.bees[i].at) {
			n++
		}
	}
	return n
}

// play: the half played out to the end with these sites (hub indexes),
// built once that many bees are out, and up to nb bees; the flowers banked
func (w *ecoWorld) play(sites, before []int, nb int) int {
	stock := slices.Clone(w.stock)
	bees := slices.Clone(w.bees)
	active := make([]int, w.nHives, w.nHives+len(sites))
	for k := range active {
		active[k] = k
	}
	bank := w.bank
	next := 0        // the next site
	walking := false // its builder walks
	tick := (w.t0/w.regrow + 1) * w.regrow
	nf := len(w.fields)
	// home: the nearest active hub of each field and its steps
	home := make([]int, nf)
	homeD := make([]int, nf)
	setHome := func() {
		for f, c := range w.fields {
			home[f], homeD[f] = -1, int(inf)
			for _, h := range active {
				if d := int(w.hubs[h].dist[c]); d < homeD[f] {
					home[f], homeD[f] = h, d
				}
			}
		}
	}
	setHome()
	for {
		bi, t := -1, w.end
		for i := range bees {
			if bees[i].free < t {
				bi, t = i, bees[i].free
			}
		}
		if bi < 0 {
			break
		}
		for tick <= t {
			for f := range stock {
				if stock[f] > 0 && int(stock[f]) < w.full {
					stock[f]++
				}
			}
			tick += w.regrow
		}
		be := &bees[bi]
		if be.carry {
			bank++
			be.carry = false
		}
		if be.build >= 0 {
			// the builder is there: the hive stands, the bee is gone
			active = append(active, be.build)
			setHome()
			walking = false
			next++
			bees[bi] = bees[len(bees)-1]
			bees = bees[:len(bees)-1]
			continue
		}
		// the next site: this bee walks there once its bees are out and
		// the flowers are there (kept from then on)
		if !walking && next < len(sites) && len(bees) >= before[next] && bank >= w.hiveCost {
			s := sites[next]
			d := int(w.hubs[be.hub].dist[w.hubs[s].hex])
			if d < int(inf) && t+d+1 < w.end {
				bank -= w.hiveCost
				walking = true
				be.build = s
				be.free = t + d + 1
				continue
			}
			next = len(sites) // out of reach: no more sites
		}
		// bees up to nb, the next site's flowers kept once its bees are out
		reserve := 0
		if !walking && next < len(sites) && len(bees) >= before[next] {
			reserve = w.hiveCost
		}
		for len(bees) < nb && bank-w.beeCost >= reserve && t+1 < w.end {
			bank -= w.beeCost
			bees = append(bees, ecoBee{free: t + 1, hub: active[len(active)-1], build: -1})
			be = &bees[bi]
		}
		// a trip: the field with the most worth a turn
		bf, bs, btrip := -1, 0.0, 0
		last := t >= w.end-w.regrow // no regrowth left to lose
		for f, c := range w.fields {
			if stock[f] <= 0 {
				continue
			}
			if stock[f] == 1 && !last {
				continue // the last flower keeps the field regrowing
			}
			trip := int(w.hubs[be.hub].dist[c]) + 1 + homeD[f] + 1
			if w.tripK > 0 {
				// EcoTripK: trips as they play, not shortest walks (crowding,
				// waits, detours)
				trip = int(math.Ceil(float64(trip)*w.tripK)) + w.tripAdd
			}
			if t+trip > w.end {
				continue
			}
			v := 1.0
			if int(stock[f]) >= w.full {
				v += w.wFull
			}
			if s := v / float64(trip); s > bs {
				bf, bs, btrip = f, s, trip
			}
		}
		if bf < 0 {
			// nothing to take: wait for the next regrowth
			if tick >= w.end {
				be.free = w.end
			} else {
				be.free = tick
			}
			continue
		}
		stock[bf]--
		be.carry = true
		be.free = t + btrip
		be.hub = home[bf]
	}
	for i := range bees {
		if bees[i].carry && bees[i].free <= w.end {
			bank++
		}
	}
	return bank
}

// ecoTap: what a full field's first flower is worth more (EcoTap; with
// EcoTapPlan, the plan's choice)
func (b *Bot) ecoTap() float64 {
	if b.cfg.EcoTapPlan && b.eco != nil {
		return b.eco.tap
	}
	return b.cfg.EcoTap
}

// raidPosts (PlugRaid): posts on fields of their half beyond the plug
func (b *Bot) raidPosts() {
	b.raids, b.raidWant = 0, 0
	own := b.ownMode() // PlugOwnHalf: raiders once our half is worked enough
	if b.cfg.PlugRaid <= 0 || !(b.ecoOn() || own) || !b.plugUp || (!own && b.ecoIn == nil) {
		return
	}
	in := b.ecoIn
	if own {
		in = b.ownHalfIn()
	}
	plug := b.split.plug
	// shut: their standing bees cut every live field of their half off from
	// the plug (a full counterplug). A bee of theirs next to the plug does
	// not shut it: SealPass takes our bees out past it (the user, 2026-12-10)
	blk := make([]bool, b.N)
	for i := range b.N {
		if e := b.ent[i]; b.pillar[i] && e.kind == eBee && int(e.owner) != b.me {
			blk[i] = true
		}
	}
	d := make([]int16, b.N)
	b.splitReach(d, plug, blk)
	shut := true
	for i := range b.fields {
		if f := &b.fields[i]; f.alive && f.stock > 0 && !in[f.hex] && d[f.hex] < inf {
			shut = false
			break
		}
	}
	type cand struct {
		hex  int32
		d    int16
		held bool
	}
	var cs []cand
	for i := range b.fields {
		f := &b.fields[i]
		if !f.alive || in[f.hex] || d[f.hex] >= inf {
			continue
		}
		e := b.ent[f.hex]
		held := e.kind == eBee && int(e.owner) == b.me
		if f.stock <= 0 || (!held && (shut || e.kind == eBee)) {
			// (an emptied field is dead: the raider moves on)
			continue
		}
		cs = append(cs, cand{f.hex, d[f.hex], held})
	}
	slices.SortStableFunc(cs, func(x, y cand) int {
		if x.held != y.held {
			if x.held {
				return -1
			}
			return 1
		}
		if x.d != y.d {
			return int(x.d) - int(y.d)
		}
		return int(x.hex) - int(y.hex)
	})
	// raiders only once our half has its plan: its sites built, its bees out;
	// then the bees beyond the plan's count (a field held stays held)
	held := 0
	for _, c := range cs {
		if c.held {
			held++
		}
	}
	want := held
	if ((b.eco != nil && b.eco.built(b) >= len(b.eco.sites)) || (own && b.homeEnough())) && !shut {
		want = max(held, min(b.cfg.PlugRaid, len(cs)))
	}
	b.raidWant = want
	n := held
	if own {
		n = want
	} else if b.eco != nil {
		n = max(held, min(want, b.ecoBees()-b.eco.bees))
	}
	if len(cs) > n {
		cs = cs[:n]
	}
	b.tracef("t%d raid: shut %v, %d fields\n", b.turn, shut, len(cs))
	if shut {
		b.stats["raid: turns shut out"]++
	}
	for _, c := range cs {
		k := len(b.posts)
		for len(b.postDist) <= k {
			b.postDist = append(b.postDist, make([]int16, b.N))
		}
		b.bfs(b.postDist[k], []int32{c.hex}, nil)
		b.posts = append(b.posts, post{hex: c.hex, val: b.cfg.PlugRaidW, dist: b.postDist[k], kind: 'R', raid: true})
		if c.held {
			b.stats["raid: field-turns held"]++
		}
	}
	b.raids = len(cs)
}

// offHalf (EcoNoPlug): a hex beyond our half, where none of our bees goes
func (b *Bot) offHalf(c int32) bool {
	if b.ownMode() {
		// PlugOwnHalf: while the plug holds, no field, post or hive site
		// beyond it (raid posts aside: eval)
		return !b.ownHalfIn()[c]
	}
	return b.cfg.EcoNoPlug && b.ecoIn != nil && b.ecoOn() && !b.ecoIn[c]
}

// raidStrip (PlugRaidStrip): bee be, empty, stands on a field of their half
// (a raid post, not the plug) with at most PlugRaidStrip flowers: it takes one
func (b *Bot) raidStrip(be *bee) bool {
	if b.cfg.PlugRaidStrip <= 0 || be.flower {
		return false
	}
	if b.ownMode() {
		if b.ownHalfIn()[be.at] {
			return false
		}
	} else if b.ecoIn == nil || b.ecoIn[be.at] || !b.ecoOn() {
		return false
	}
	if slices.Contains(b.split.plug, be.at) {
		return false
	}
	id := b.fieldID[be.at]
	if id < 0 {
		return false
	}
	f := &b.fields[id]
	return f.alive && f.stock > 0 && f.stock <= b.cfg.PlugRaidStrip
}

// endLeft (stats only): on the last turn, the flowers on the fields nearer
// a hive of ours than one of theirs (left unharvested)
func (b *Bot) endLeft() {
	d := make([]int16, b.N)
	b.bfs(d, b.ehives, nil)
	n := 0
	for i := range b.fields {
		f := &b.fields[i]
		if f.alive && b.home[f.hex] < d[f.hex] {
			n += f.stock
			if f.stock > 0 {
				b.tracef("t%d END field %s stock %d home %d theirs %d keep %d in %v\n", b.turn, b.hexName(f.hex), f.stock, b.home[f.hex], d[f.hex], f.keep, b.ecoIn != nil && b.ecoIn[f.hex])
			}
		}
	}
	b.stats["end: flowers left on fields nearer us"] += n
}

// ownMode (PlugOwnHalf): the plug holds (posted and not stood on by theirs
// this turn; last turn's, before sealPosts), no plan (Eco), 1v1
func (b *Bot) ownMode() bool {
	return b.cfg.PlugOwnHalf && !b.ecoOn() && b.players == 2 && b.plugged() && b.plugUp
}

// ownHalfIn (PlugOwnHalf): our half this turn, the plug's hexes in it
func (b *Bot) ownHalfIn() []bool {
	if b.ownTurn != b.turn || b.ownIn == nil {
		b.ownIn, _ = b.halfOf(b.split.plug)
		for _, p := range b.split.plug {
			b.ownIn[p] = true // the plug's own hexes are ours to stand on
		}
		b.ownTurn = b.turn
		// saturated: no live field of our half (the plug aside) is full, so
		// none loses a regrowth (the user, 2026-12-10: we are not losing
		// growths for not getting a field down to 7 in time)
		b.ownEnough = true
		for i := range b.fields {
			if f := &b.fields[i]; f.alive && b.ownIn[f.hex] && !slices.Contains(b.split.plug, f.hex) && f.stock >= int(b.rules.FieldFlowers) {
				b.ownEnough = false
			}
		}
		if b.ownEnough {
			b.stats["plug: turns no field of our half full (PlugOwnHalf)"]++
		}
	}
	return b.ownIn
}

// homeEnough (PlugOwnHalf): no live field of our half is full this turn (raiders
// may go out)
func (b *Bot) homeEnough() bool {
	b.ownHalfIn()
	return b.ownEnough
}

// traceSide (trace only): P a plug hex, o our half, X beyond the plug, - no
// plug or no hex
func (b *Bot) traceSide(c int32) byte {
	if c < 0 || b.split == nil || len(b.split.plug) == 0 {
		return '-'
	}
	if slices.Contains(b.split.plug, c) {
		return 'P'
	}
	if b.ownHalfIn()[c] {
		return 'o'
	}
	return 'X'
}

// raiderOut (PlugOwnHalf): bee i took a raid post once (a raider) and
// stands beyond the holding plug. It strips their fields (the raid posts,
// PlugRaidStrip) and steals nothing on the way: a flower stolen and it
// could strip no more (the user, 2026-12-10)
func (b *Bot) raiderOut(i int) bool {
	be := &b.bees[i]
	return be.mem.raider && b.ownMode() && !b.ownHalfIn()[be.at]
}

// raiderCamp (PlugOwnHalf): raider i beyond the plug, loaded (it took a
// field's last flower): it does not walk home through our plug but stands
// on the nearest live field of theirs no one holds, and stays: each raider
// denies them two fields. There it attacks a bee of theirs next to it, a
// loaded one first, without moving (the user, 2026-12-10)
func (b *Bot) raiderCamp(i int) bool {
	if !b.raiderOut(i) {
		return false
	}
	be := &b.bees[i]
	in := b.ownHalfIn()
	best, bd := -1, int16(inf)
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || f.stock <= 0 || in[f.hex] || (f.holder >= 0 && f.holder != i) {
			continue
		}
		if e := b.ent[f.hex]; e.kind == eBee && f.hex != be.at {
			continue
		}
		if d := b.fieldDist(fi)[be.at]; d < bd {
			best, bd = fi, d
		}
	}
	be.done = true
	if best < 0 {
		be.task, be.act, be.static = tIdle, aStay, true
		return true
	}
	f := &b.fields[best]
	f.holder = i
	be.task, be.fi, be.thex = tHold, best, f.hex
	b.stats["raid: loaded raider turns on a field of theirs"]++
	if be.at != f.hex {
		return true
	}
	dir, fl := int8(-1), false
	for d, n := range b.nb[be.at] {
		if n < 0 {
			continue
		}
		if e := b.ent[n]; e.kind == eBee && int(e.owner) != b.me && (dir < 0 || (e.flower && !fl)) {
			dir, fl = int8(d), e.flower
		}
	}
	if dir >= 0 {
		be.act, be.dir, be.static = aAttack, dir, true
		b.aimed[b.nb[be.at][dir]] = true
		b.stats["raid: camping raider attacks"]++
	}
	return true
}

// ownNeed (PlugBeeK): the bees our half's regrowth keeps busy: for each live
// field of it (the plug's hexes aside) a trip of 2 turns a hex from our
// nearest hive and 2 more, every RegrowInterval turns
func (b *Bot) ownNeed() float64 {
	in := b.ownHalfIn()
	reg := float64(max(1, int(b.rules.RegrowInterval)))
	need := 0.0
	for i := range b.fields {
		f := &b.fields[i]
		if f.alive && in[f.hex] && !b.onPlugHex(f.hex) && f.dh < int(inf) {
			need += float64(2*f.dh+2) / reg
		}
	}
	return need
}
