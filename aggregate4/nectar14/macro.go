package nectarstable14

import (
	"math"
	"sort"
	"strconv"
)

// beeTurn: what a bee-turn is worth now, in flowers: what our bees bring in
// a turn each, lately, within bounds
func (b *Bot) beeTurn() float64 {
	if b.cfg.BeeTurn > 0 {
		return b.cfg.BeeTurn
	}
	v := b.income / float64(max(1, len(b.bees)))
	return math.Min(0.2, math.Max(0.05, v))
}

// walkQ: the share of the loose flowers on the fresh fields next to a site
// that others take a turn while our builder walks there, as counted (0:
// SiteWalkW off, fewer players than SiteWalkMin, or fewer hives than
// SiteWalkFrom), within SiteWalkQMin and SiteWalkQMax
func (b *Bot) walkQ() float64 {
	cfg := &b.cfg
	if cfg.SiteWalkW <= 0 || b.players < cfg.SiteWalkMin || len(b.hives) < cfg.SiteWalkFrom {
		return 0
	}
	q := b.walkLost / (b.walkExpo + cfg.SiteWalkW)
	q = math.Max(q, cfg.SiteWalkQMin)
	if cfg.SiteWalkQMax > 0 {
		q = math.Min(q, cfg.SiteWalkQMax)
	}
	return q
}

// killK: the share of fields out of view found emptied a turn, as counted
// (0: SiteWalkKill off, fewer players than SiteWalkMin, or fewer hives
// than SiteWalkFrom)
func (b *Bot) killK() float64 {
	cfg := &b.cfg
	if cfg.SiteWalkKill <= 0 || b.players < cfg.SiteWalkMin || len(b.hives) < cfg.SiteWalkFrom {
		return 0
	}
	return b.killSeen / (b.killExpo + cfg.SiteWalkKill)
}

// aliveP: the chance field f, out of view, still lives, at k a turn
func (b *Bot) aliveP(f *field, k float64) float64 {
	cfg := &b.cfg
	if k <= 0 || f.seenNow || (cfg.SiteWalkDh > 0 && f.dh <= cfg.SiteWalkDh) {
		return 1
	}
	age := max(0, b.turn-f.seen)
	if cfg.SiteWalkCap > 0 {
		age = min(age, cfg.SiteWalkCap)
	}
	return math.Pow(1-math.Min(k, 1), float64(age))
}

// walkUse: the walk discount at q applies to this use (SiteWalkIn: 1 the
// kept site, 2 the search for a new one)
func (b *Bot) walkUse(kept bool) bool {
	switch b.cfg.SiteWalkIn {
	case 1:
		return kept
	case 2:
		return !kept
	}
	return true
}

// walkDisc: the share of field f's loose flowers still there after a walk
// of this many steps (SiteWalkSelf: none) and, with SiteWalkAge, the turns
// since it was last seen (at most SiteWalkCap), at q a turn
func (b *Bot) walkDisc(f *field, walk int, q float64) float64 {
	cfg := &b.cfg
	if q <= 0 || (cfg.SiteWalkDh > 0 && f.dh <= cfg.SiteWalkDh) {
		return 1
	}
	n := 0.0
	if !cfg.SiteWalkSelf {
		n = float64(max(0, walk))
	}
	if a := cfg.SiteWalkAge; a > 0 && !f.seenNow {
		age := max(0, b.turn-f.seen)
		if cfg.SiteWalkCap > 0 {
			age = min(age, cfg.SiteWalkCap)
		}
		n += a * float64(age)
	}
	if n <= 0 {
		return 1
	}
	return math.Pow(1-math.Min(q, 1), n)
}

// countSiteWalk: while a builder of ours walks to the planned site (last
// turn's task and site), the loose flowers on the fresh fields next to it
// that none of our bees stands on, and those others took since last turn
// (our own collects there are left out). A field in view this turn and
// last counts one turn; with SiteWalkGap, one seen again after turns out
// of view counts those turns, and what it lost meanwhile. With SiteWalkAll
// every field seen again after turns out of view counts (not next to a
// hive, none of ours on it), builder or not.
func (b *Bot) countSiteWalk() {
	if b.turn == 0 {
		return
	}
	// fields seen again after turns out of view (not next to a hive, none
	// of ours on it): emptied meanwhile? (SiteWalkKill; counted always)
	for i := range b.fields {
		f := &b.fields[i]
		if !f.seenNow || f.prev < 1 || f.root || f.eroot || f.occ == 1 {
			continue
		}
		if k := b.ent[f.hex].kind; k == eHive || k == eWall {
			continue
		}
		turns := b.turn - f.lastSeen
		if turns <= 1 {
			continue
		}
		b.killExpo += float64(turns)
		b.stats["walk: field-turns out of view"] += turns
		if f.stock == 0 {
			b.killSeen++
			b.stats["walk: fields found emptied"]++
		}
	}
	if b.turn == 300 {
		b.stats["walk: field-turns out of view by turn 300"] = int(b.killExpo)
		b.stats["walk: fields found emptied by turn 300"] = int(b.killSeen)
	}
	if b.cfg.SiteWalkAll {
		for i := range b.fields {
			f := &b.fields[i]
			if !f.seenNow || f.prev <= 1 || f.root || f.eroot || f.occ == 1 {
				continue
			}
			if k := b.ent[f.hex].kind; k == eHive || k == eWall {
				continue
			}
			turns := b.turn - f.lastSeen
			if turns <= 1 {
				continue
			}
			loose := f.prev - 1
			lost := min(loose, max(0, f.prev-f.stock-f.took))
			b.stats["walk: all out-of-view loose-flower-turns"] += loose * turns
			b.stats["walk: all out-of-view flowers lost"] += lost
			b.walkExpo += float64(loose * turns)
			b.walkLost += float64(lost)
		}
	}
	h := b.site
	if h < 0 {
		return
	}
	committed := false
	for i := range b.bees {
		if m := b.bees[i].mem; m.task == tBuild && m.thex == h {
			committed = true
		}
	}
	if !committed {
		return
	}
	for _, nb := range b.nb[h] {
		if nb < 0 || b.fieldID[nb] < 0 {
			continue
		}
		f := &b.fields[b.fieldID[nb]]
		// in view now, no hive or wall on it, not next to a hive of ours,
		// none of ours on it
		if !f.seenNow || f.prev <= 1 || f.root || f.occ == 1 {
			continue
		}
		if k := b.ent[f.hex].kind; k == eHive || k == eWall {
			continue
		}
		turns := b.turn - f.lastSeen
		if turns < 1 {
			continue
		}
		loose := f.prev - 1
		lost := min(loose, max(0, f.prev-f.stock-f.took))
		if turns > 1 {
			// stats only: counted whether or not SiteWalkGap uses it
			b.stats["walk: out-of-view loose-flower-turns"] += loose * turns
			b.stats["walk: out-of-view flowers lost"] += lost
			if !b.cfg.SiteWalkGap || b.cfg.SiteWalkAll {
				continue // (SiteWalkAll: counted above)
			}
		} else {
			b.stats["walk: in-view loose-flower-turns"] += loose
			b.stats["walk: in-view flowers lost"] += lost
		}
		b.walkExpo += float64(loose * turns)
		b.walkLost += float64(lost)
	}
}

// nearFree: the steps from hex h to the nearest free bee
func (b *Bot) nearFree(h int32, free []int32) int {
	near := 40
	for _, c := range free {
		near = min(near, b.hexDist(h, c))
	}
	return near
}

// siteGain: what a hive on hex h would add, in flowers: the fields next to
// it become fields a bee works without a step (their flowers come in
// sooner, and their regrowth is ours to keep), the fields two steps away
// get a shorter trip. With use (SiteWalkW) the loose flowers next to it
// count what is left of them after the builder's walk of this many steps
// and the turns they were out of view, and (SiteWalkKill) their regrowth
// the chance they still live.
func (b *Bot) siteGain(h int32, walk int, use bool) (gain float64, adj int) {
	cfg := &b.cfg
	ticks := float64(b.ticksLeft()) * b.siteGrowth()
	lambda := b.beeTurn()
	speed := func(d int) float64 {
		if d >= int(inf) {
			return 1
		}
		return math.Min(1, 2*float64(d)*lambda)
	}
	q, k := 0.0, 0.0
	if use {
		q, k = b.walkQ(), b.killK()
	}
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || f.root || f.occ == 2 {
			continue
		}
		d := b.hexDist(h, f.hex)
		if d > 2 || d == 0 {
			continue
		}
		hold := 1.0
		if f.occ != 1 {
			es := f.es
			if cfg.SiteEsAt && f.de < int(inf) && d < f.dh {
				// their share once the hive stands: from the field's steps to
				// it, not to our hives now (SiteEsAt)
				es = math.Min(1, math.Max(0, 0.5+float64(d-f.de)/(2*cfg.ShareRange)))
				es = math.Min(1, es+math.Min(0.5, cfg.EsHaz*f.hz))
			}
			hold = (1 - cfg.SiteEs*es) * (1 - 0.5*math.Min(1, 10*f.hz))
		}
		if cfg.SiteLow > 0 && f.stock <= cfg.SiteLow && b.plugged() {
			// SiteLow: a field already low is being stripped by the hives
			// we have: a new hive adds little to it (the user, 1043444)
			hold *= cfg.SiteLowK
		}
		loose := float64(max(0, f.stock-1)) * b.erootLoose(f)
		stream := cfg.StreamW
		if cfg.SealShare && b.sealHeld && f.sealIn {
			// behind our held seal the regrowth is ours wherever the hive
			// stands: a hive nearer adds nothing to it (SealShare)
			stream = 0
		}
		if d == 1 {
			if q > 0 {
				loose *= b.walkDisc(f, walk, q)
			}
			alive := 1.0
			if k > 0 {
				alive = b.aliveP(f, k)
			}
			gain += hold * (loose*speed(f.dh) + alive*ticks*(cfg.OmegaRoot-b.omega(f.dh))*stream)
			adj++
		} else if f.dh > 1 {
			gain += cfg.HiveNear * hold * (loose*(speed(f.dh)-speed(1)) + ticks*(b.omega(1)-b.omega(f.dh))*stream)
		}
	}
	return gain, adj
}

// sitePayback: turns for a hive on hex h to earn back what it costs,
// counting only what comes in soon: each fresh field next to it lets a bee
// collect without walking. Bees of ours that do less than that move there
// (free: where they stand); beyond those, the fields need new bees. With
// the walk of the nearest free bee: the builder. With use (SiteWalkW) the
// loose flowers count what is left of them after a walk of this many steps
// (and the turns out of view).
func (b *Bot) sitePayback(h int32, free []int32, walk int, use bool) float64 {
	var gains, deps [6]float64
	n := 0
	q := 0.0
	if use {
		q = b.walkQ()
	}
	for _, nb := range b.nb[h] {
		if nb < 0 || b.fieldID[nb] < 0 {
			continue
		}
		f := &b.fields[b.fieldID[nb]]
		if !f.alive || f.root || f.occ == 2 {
			continue
		}
		loose := float64(f.stock-1) * b.erootLoose(f)
		if q > 0 {
			loose *= b.walkDisc(f, walk, q)
		}
		if loose >= 2 {
			trip := 0.0
			if f.dh < int(inf) {
				trip = 1 / float64(2*f.dh+2)
			}
			deps[n] = math.Min(1, loose/5)
			gains[n] = (0.5 - trip) * deps[n]
			n++
		}
	}
	if n == 0 {
		return 1e9
	}
	near := b.nearFree(h, free)
	cost := float64(b.rules.HiveCost + b.rules.BeeCost)
	if id := b.fieldID[h]; b.cfg.PayField > 0 && id >= 0 && b.fields[id].alive {
		// the field under the hive is lost with it
		cost += b.cfg.PayField * float64(max(0, b.fields[id].stock-1))
	}
	g := 0.0
	for i := 0; i < n; i++ {
		if i < len(free)-1 {
			g += gains[i]
		} else {
			g += 0.5 * deps[i]
			cost += float64(b.rules.BeeCost)
		}
	}
	return cost/g + float64(near)*(1-b.cfg.PayWalkCut)
}

// planHive: the hex for a new hive, if any is worth one. While there are
// fresh fields to grow on, the site that pays back soonest; after that,
// the one worth most.
func (b *Bot) planHive() {
	b.pendHive = -1
	cfg := &b.cfg
	b.countSiteWalk()
	prevPick := b.lastPick // stats only
	b.lastPick = sitePick{pick: -1, rich: -1}
	if b.turn == 300 {
		// stats only: what the site walk count has seen by turn 300
		b.stats["walk: loose-flower-turns counted by turn 300"] = int(b.walkExpo)
		b.stats["walk: flowers others took from them by turn 300"] = int(b.walkLost)
		b.stats["walk: hives at turn 300"] = len(b.hives)
	}
	if len(b.hives) >= cfg.MaxHives || len(b.bees) < 2 {
		b.site = -1
		return
	}
	if b.ecoOn() && b.eco != nil {
		// the sealed half's plan (Eco): its next site, or none
		b.ecoDue = false
		b.site = b.ecoSite()
		if b.site >= 0 {
			b.siteNet, b.sitePay = 100, 1
			b.freshSiteDist(b.site)
			b.tracef("t%d hive site %s (eco) bank %d\n", b.turn, b.hexName(b.site), b.bank)
		}
		return
	}
	var free []int32
	for i := range b.bees {
		be := &b.bees[i]
		if be.mem.rate < 0.3 || (be.mem.task == tBuild && be.mem.thex == b.site) {
			free = append(free, be.at)
		}
	}
	if b.openPlan(free) {
		b.tracef("t%d hive site %s (forced) net %.1f pays in %.0f bank %d income %.2f\n", b.turn, b.hexName(b.site), b.siteNet, b.sitePay, b.bank, b.income)
		return
	}
	cost := float64(b.rules.HiveCost + b.rules.BeeCost)
	q := b.walkQ()
	useKept, useNew := b.walkUse(true), b.walkUse(false)
	dropped, dropWhy := int32(-1), "" // stats only
	// a builder is on its way: the site stays until it is built or lost
	// (one of their bees settles on it, its fields are gone)
	if h := b.site; h >= 0 && cfg.SiteKeep > -1e8 {
		committed := false
		for i := range b.bees {
			if m := b.bees[i].mem; m.task == tBuild && m.thex == h {
				committed = true
			}
		}
		if committed && b.walkSite != h {
			// stats only: a builder set off for this site
			b.walkSite, b.walkStart, b.walkHeld, b.walkNet0 = h, b.turn, 0, b.siteNet
			b.sitePickStats(h, prevPick)
		}
		theirs := b.ent[h].kind == eBee && int(b.ent[h].owner) != b.me && b.pillar[h]
		if committed && b.pass[h] && !b.wall[h] && (b.terr[h] == tEmpty || b.terr[h] == tField) && !theirs && !b.handIn(h) {
			walk := 0
			if useKept && q > 0 {
				// the builder's steps left
				b.freshSiteDist(h)
				walk = 40
				for i := range b.bees {
					if be := &b.bees[i]; be.mem.task == tBuild && be.mem.thex == h {
						d := int(b.siteDist[be.at])
						if d >= int(inf) {
							d = b.hexDist(be.at, h)
						}
						walk = min(walk, d)
					}
				}
			}
			gain, adj := b.siteGain(h, walk, useKept)
			gain += b.splitSiteGain(h)
			b.walkNet1 = gain - cost // stats only
			if adj > 0 && gain-cost >= cfg.SiteKeep {
				b.freshSiteDist(h)
				b.siteNet, b.sitePay = gain-cost, b.sitePayback(h, free, walk, useKept)
				b.tracef("t%d hive site %s (kept) net %.1f pays in %.0f bank %d income %.2f walk %d q %.4f k %.4f\n", b.turn, b.hexName(h), b.siteNet, b.sitePay, b.bank, b.income, walk, q, b.killK())
				return
			}
			dropWhy = "no fresh field left next to it"
			if adj > 0 {
				dropWhy = "worth fell below SiteKeep"
			}
		} else if committed {
			dropWhy = "blocked, theirs or next to a hive of ours"
		}
		if committed {
			dropped = h
		}
	}
	best, bestNet, bestPay := int32(-1), 0.0, 1e9
	prevNet, prevPay := -1e9, 1e9
	b.siteAny = -1e9
	tr := b.tracing() // the candidates below the bars too, for the trace
	var cands []siteTrace
	defer func() {
		if !tr || len(cands) == 0 {
			return
		}
		sort.Slice(cands, func(i, j int) bool {
			if cands[i].net != cands[j].net {
				return cands[i].net > cands[j].net
			}
			return cands[i].h < cands[j].h
		})
		b.tracef("t%d site candidates:", b.turn)
		for _, c := range cands[:min(8, len(cands))] {
			b.tracef(" %s net %.1f pay %.0f adj %d walk %d;", b.hexName(c.h), c.net, c.pay, c.adj, c.walk)
		}
		b.tracef("\n")
	}()
	for i := range b.N {
		h := int32(i)
		if !b.pass[h] || b.wall[h] || (b.terr[h] != tEmpty && !(b.siteOnField() && b.terr[h] == tField)) {
			continue
		}
		if b.ownMode() && b.offHalf(h) {
			continue // PlugOwnHalf: no hive beyond the plug while it holds
		}
		if cfg.PlugSiteSat && b.ownMode() && b.homeEnough() {
			continue // PlugSiteSat: our half worked enough, a hive only saves idle bees walks
		}
		if e := b.ent[h]; e.kind == eBee && int(e.owner) != b.me {
			continue
		}
		near := false
		for _, n := range b.nb[h] {
			if n >= 0 && b.fieldID[n] >= 0 && b.fields[b.fieldID[n]].alive {
				near = true
			}
		}
		if !near || b.handIn(h) || (b.home[h] >= inf && !b.splitReachable(h)) {
			continue
		}
		if cfg.SiteFog > 0 && b.players >= cfg.SiteFogFrom && b.siteFogged(h) {
			continue
		}
		walk := 0
		if useNew && q > 0 {
			// the steps of the bee that would build it
			walk = b.nearFree(h, free)
		}
		gain, adj := b.siteGain(h, walk, useNew)
		if adj == 0 {
			continue
		}
		gain += b.splitSiteGain(h)
		net := gain - cost
		if id := b.fieldID[h]; id >= 0 && b.fields[id].alive {
			// a hive on a field: the field is gone, for us and for them
			f := &b.fields[id]
			loose := float64(max(0, f.stock-1))
			net -= f.wUs + loose*(1-f.es) + 1 - b.denyW()*f.es*(f.wThem+loose)
		}
		pay := b.splitSite(h, net, b.sitePayback(h, free, walk, useNew))
		if tr {
			cands = append(cands, siteTrace{h, net, pay, adj, walk})
		}
		if cfg.SpawnSave > 0 {
			bar := b.hiveBar(b.hiveMin())
			if pay > cfg.PayMax {
				bar = b.hiveBar(b.hiveLate())
			}
			b.siteAny = math.Max(b.siteAny, net-bar)
		}
		if pay > cfg.PayMax {
			pay = 1e9
			if net < b.hiveBar(b.hiveLate()) {
				continue
			}
		} else if net < b.hiveBar(b.hiveMin()) {
			continue
		}
		if h == b.site {
			prevNet, prevPay = net, pay
		}
		if lp := &b.lastPick; lp.rich < 0 || net > lp.richNet {
			// stats only: the site worth most
			lp.rich, lp.richNet, lp.richPay = h, net, pay
		}
		if (cfg.SitePayBand > 0 || cfg.SiteNear) && pay < 1e9 {
			b.siteCands = append(b.siteCands, payCand{h, net, pay})
		}
		if pay < bestPay || (pay == bestPay && net > bestNet) {
			best, bestNet, bestPay = h, net, pay
		}
	}
	if cfg.SitePayBand > 0 && bestPay < 1e9 {
		// paybacks this near are one step of a free bee apart: the site
		// worth most of them (SitePayBand)
		for _, c := range b.siteCands {
			if c.pay <= bestPay+cfg.SitePayBand && c.net > bestNet {
				best, bestNet, bestPay = c.h, c.net, c.pay
			}
		}
		if bestPay > prevPay && prevPay+cfg.SitePayBand >= bestPay && prevNet >= bestNet {
			best, bestNet, bestPay = b.site, prevNet, prevPay
		}
	}
	if cfg.SiteNear && best >= 0 && bestPay < 1e9 {
		// SiteNear: the soonest site may move one step, to the hex next to it
		// worth most (980589: 16,24 net 4.6 against 17,25 net 13.7, a fraction
		// of a turn apart in payback)
		b0, bn := best, bestNet
		for _, c := range b.siteCands {
			if c.net > bn && b.hexDist(c.h, b0) == 1 {
				best, bn, bestPay = c.h, c.net, c.pay
			}
		}
		bestNet = bn
	}
	b.siteCands = b.siteCands[:0]
	// the site planned last turn stays unless another is clearly better
	if b.site >= 0 && prevNet > -1e9 {
		stick := 3.0
		if cfg.SiteStick > 0 {
			stick = cfg.SiteStick
		}
		if (prevPay < 1e9 && prevPay <= bestPay+stick) || (prevPay >= 1e9 && bestPay >= 1e9 && prevNet >= 0.85*bestNet) {
			best, bestNet, bestPay = b.site, prevNet, prevPay
		}
	}
	if best >= 0 && (best != b.site || b.siteDist == nil || b.siteVer != b.structVer) {
		if b.siteDist == nil {
			b.siteDist = make([]int16, b.N)
		}
		b.bfs(b.siteDist, []int32{best}, nil)
		b.siteVer = b.structVer
	}
	if dropped >= 0 && best != dropped {
		// stats only: a site given up while its builder was on the way
		b.walkDropStats(dropped, dropWhy)
	}
	b.site, b.siteNet, b.sitePay = best, bestNet, bestPay
	b.lastPick.pick, b.lastPick.pickNet, b.lastPick.pickPay = best, bestNet, bestPay
	if b.tracing() {
		b.tracef("t%d hive site %s net %.1f pays in %.0f bank %d income %.2f | haz %.3f grab %.3f (took %.0f stood %.0f / %.0f) rob %.3f (%.0f / %.0f) guard %.3f (%.0f / %.0f) walk q %.4f (%.0f / %.0f) k %.4f (%.0f / %.0f) bees %d hives %d\n", b.turn, b.hexName(best), bestNet, bestPay, b.bank, b.income,
			b.hazRate(), b.grabRate(), b.taken, b.grabbed, b.expoLow, b.robRate(), b.robbed, b.carryExpo, b.guardRate(), b.gEnter, b.gExpo, q, b.walkLost, b.walkExpo, b.killK(), b.killSeen, b.killExpo, len(b.bees), len(b.hives))
	}
}

// sitePick: stats only, one turn's site choice: the site picked and the
// site worth most among those past the bars (net, payback)
type sitePick struct {
	pick, rich       int32
	pickNet, pickPay float64
	richNet, richPay float64
}

// sitePickStats: stats only, when a builder sets off for site h: how far
// it is from our hives, and how the site worth most on the turn it was
// picked compares with it (farther, worth more, paying back later)
func (b *Bot) sitePickStats(h int32, p sitePick) {
	if p.pick != h || p.rich < 0 || len(b.hives) == 0 {
		b.stats["site pick: builders set off with no choice to compare"]++
		return
	}
	n := len(b.hives) + 1
	if n > 4 {
		n = 4
	}
	k := "site pick: hive " + strconv.Itoa(n)
	if n == 4 {
		k = "site pick: hive 4+"
	}
	b.stats[k+": builders set off"]++
	if b.home[h] >= inf || b.home[p.rich] >= inf {
		return
	}
	b.stats[k+": steps from our hives (sum)"] += int(b.home[h])
	if p.rich == h {
		return
	}
	b.stats[k+": richer site passed over"]++
	far := int(b.home[p.rich]) - int(b.home[h])
	more := p.richNet - p.pickNet
	if far > 0 {
		b.stats[k+": richer and farther passed over"]++
		b.stats[k+": richer and farther: steps farther (sum)"] += far
		b.stats[k+": richer and farther: net more (sum)"] += int(math.Round(more))
		if more >= 10 {
			b.stats[k+": richer by 10+ and farther"]++
		}
		if p.richPay >= 1e9 {
			b.stats[k+": richer and farther: past PayMax"]++
		} else {
			b.stats[k+": richer and farther: payback later (sum)"] += int(math.Round(p.richPay - p.pickPay))
		}
	}
}

// siteFogged: hex h is nearer to a hive of theirs than to ours and none of
// the fields next to it has been seen for more than SiteFog turns: a hive of
// theirs may stand there by now (SiteFog)
func (b *Bot) siteFogged(h int32) bool {
	if b.ehome[h] >= inf || b.ehome[h] >= b.home[h] || b.visible[h] {
		return false
	}
	last := 0
	for _, n := range b.nb[h] {
		if n >= 0 && b.fieldID[n] >= 0 {
			last = max(last, b.fields[b.fieldID[n]].seen)
		}
	}
	return b.turn-last > b.cfg.SiteFog
}

// freshSiteDist: the steps to site h, for the map as it stands
func (b *Bot) freshSiteDist(h int32) {
	if b.siteDist == nil || b.siteVer != b.structVer {
		if b.siteDist == nil {
			b.siteDist = make([]int16, b.N)
		}
		b.bfs(b.siteDist, []int32{h}, nil)
		b.siteVer = b.structVer
	}
}

// walkDropStats: stats only, for site h given up while a builder was on
// its way there, in turns 0-299
func (b *Bot) walkDropStats(h int32, why string) {
	if b.walkSite != h {
		return
	}
	if b.turn < 300 {
		b.stats["walk: sites dropped with a builder on the way, turns 0-299"]++
		b.stats["walk: dropped because "+why+", turns 0-299"]++
		b.stats["walk: builder-turns to dropped sites, turns 0-299"] += b.turn - b.walkStart
		b.stats["walk: turns a bee was held for dropped sites, turns 0-299"] += b.walkHeld
		if why == "worth fell below SiteKeep" {
			b.stats["walk: drop below SiteKeep, net when the builder set off (sum)"] += int(math.Round(b.walkNet0))
			b.stats["walk: drop below SiteKeep, net at the drop (sum)"] += int(math.Round(b.walkNet1))
		}
		// what the fields next to it look like when it is given up
		for _, nb := range b.nb[h] {
			if nb < 0 || b.fieldID[nb] < 0 {
				continue
			}
			f := &b.fields[b.fieldID[nb]]
			b.stats["walk: drop, fields next to it"]++
			switch {
			case !f.alive:
				b.stats["walk: drop, of them dead"]++
			case f.occ == 2:
				b.stats["walk: drop, of them with their bee on"]++
			case !f.seenNow:
				b.stats["walk: drop, of them out of view"]++
			case f.root:
				b.stats["walk: drop, of them next to a hive of ours"]++
			case f.eroot:
				b.stats["walk: drop, of them next to a hive of theirs"]++
			case f.stock <= 2:
				b.stats["walk: drop, of them at 1-2 flowers"]++
			default:
				b.stats["walk: drop, of them in view with 3+"]++
			}
		}
	}
	b.walkSite = -1
}

// walkBuiltStats: stats only, for a hive ordered on hex h
func (b *Bot) walkBuiltStats(h int32) {
	if b.turn < 300 {
		b.stats["walk: hives ordered, turns 0-299"]++
		if b.walkSite == h {
			b.stats["walk: builder-turns to built sites, turns 0-299"] += b.turn - b.walkStart
			b.stats["walk: turns a bee was held for built sites, turns 0-299"] += b.walkHeld
		}
	}
	if b.walkSite == h {
		b.walkSite = -1
	}
}

// canAfford: the flowers for a hive will be there when a bee d steps away
// arrives, after the bees for the fresh fields next to our hives that
// nobody works yet (those pay back sooner than any hive)
func (b *Bot) canAfford(d int) bool {
	return b.canAffordWithout(d, 0)
}

// canAffordWithout: canAfford with own flowers a turn left out of the
// income (what the builder itself brings in, BuildOwn)
func (b *Bot) canAffordWithout(d int, own float64) bool {
	need := float64(b.rules.HiveCost)
	rate := b.lastBeeRate
	if rate <= 0 {
		rate = b.beeTurn()
	}
	if !b.cfg.SiteHazGo || !b.hiveFirst(rate) {
		for i := range b.fields {
			if f := &b.fields[i]; f.alive && f.root && f.occ == 0 && f.holder < 0 && f.stock >= 4 {
				need += float64(b.rules.BeeCost)
			}
		}
	}
	if b.openBeesOn() && b.openBees() >= b.cfg.OpenBees {
		// the opening's bees are made (OpenBees): the hive comes next
		need = float64(b.rules.HiveCost)
	}
	return float64(b.bank)+math.Max(0, b.income-own)*float64(d) >= need
}

// spawn: a hive makes a bee when the best option left for one more bee
// pays for it. With a hive planned and not enough flowers for both, the
// one that pays back sooner comes first.
func (b *Bot) spawn() {
	b.spawns = b.spawns[:0]
	b.spawnHex = b.spawnHex[:0]
	cfg := &b.cfg
	left := b.maxTurn - b.turn
	if left < cfg.SpawnUntil {
		return
	}
	cost := int(b.rules.BeeCost)
	// the bees before the first new hive counted out (OpenBees): until there
	// are that many, a bee is made whenever there are flowers for one; then
	// none until the hive stands, or (OpenFix) by the usual rules while the
	// bank keeps the hive's flowers
	forced, held := false, false
	if b.openBeesOn() {
		if b.openBees() >= cfg.OpenBees {
			if !cfg.OpenFix || b.bank-cost < int(b.rules.HiveCost) {
				return
			}
			held = true
			b.stats["open: turns the bee hold gave way"]++
		} else {
			forced = true
		}
	}
	ecoCap := -1
	if b.ecoOn() && b.eco != nil && !cfg.EcoFreeSpawn {
		// the sealed half's plan (Eco): bees up to its count, the next
		// site's flowers kept first
		forced, held = true, false
		ecoCap = b.eco.bees + len(b.bees) - b.ecoBees()
		ecoCap += b.raidWant      // PlugRaid: the raiders, once the plan is out
		ecoCap += cfg.EcoBeesPlus // EcoBeesPlus: bees beyond the plan's count
		if cfg.EcoFullBees > 0 && left > cfg.EcoFullBeesLeft {
			// EcoFull: a field of our half full a regrowth or more (its
			// regrowth lost): the plan's bees are too few: one more each
			n := 0
			for i := range b.fields {
				if f := &b.fields[i]; f.alive && b.ecoIn != nil && b.ecoIn[f.hex] && f.fullFor >= int(b.rules.RegrowInterval) {
					n++
				}
			}
			if n > 0 && b.turn%max(1, int(b.rules.RegrowInterval)) == 0 {
				b.ecoExtra = min(b.ecoExtra+1, cfg.EcoFullBees)
				b.stats["eco: turns a field sat full (EcoFullBees)"]++
			}
			ecoCap += b.ecoExtra
		}
		if (b.site >= 0 || b.ecoDue) && b.bank-cost < int(b.rules.HiveCost) {
			return // the next site's flowers first
		}
	}
	if !b.openBuilt {
		defer func() { b.openMade += len(b.spawns) }()
	}
	idle, workers := 0, 0
	for i := range b.bees {
		switch b.bees[i].task {
		case tIdle:
			if !(b.cfg.IdleBoxed && b.boxedIn(b.bees[i].at)) {
				idle++
			}
		case tHold:
		default:
			workers++
		}
	}
	horizon := math.Min(b.spawnLife(), float64(left-20))
	payHive := b.sitePay
	if b.site < 0 {
		payHive = 1e9
	}
	// a builder on its way: its flowers are kept
	builderETA := -1
	for i := range b.bees {
		if be := &b.bees[i]; be.task == tBuild && b.siteDist != nil {
			builderETA = int(b.siteDist[be.at])
		}
	}
	ownCap := -1
	if k := cfg.PlugBeeK; k > 0 && b.ownMode() {
		// PlugBeeK: our half needs no more bees than its regrowth keeps busy
		// (the user, 2026-12-10, 1046072 vs nectar-stable12: 13 bees to
		// their 10, 4-5 of ours idle while 7 would have stripped it all)
		c := len(b.split.plug) + b.raids + int(math.Ceil(k*b.ownNeed()))
		ownCap = c
		if len(b.bees) >= c {
			b.stats["plug: turns spawning held, bees enough for our half (PlugBeeK)"]++
		}
	}
	made := 0
	for b.bank >= cost && len(b.bees)+made < cfg.MaxBees && idle == 0 && (ecoCap < 0 || len(b.bees)+made < ecoCap) && (ownCap < 0 || len(b.bees)+made < ownCap) {
		// the best hex next to any hive for one more bee
		bestHive, bestDir, bestRate, bestRank, bestOpt := int32(-1), int8(-1), 0.0, 0.0, option{}
		free, ownOn := 0, 0
		type spawnCand struct {
			hive int32
			dir  int8
			o    option
		}
		var cands []spawnCand // SpawnTie
		for _, h := range b.hives {
			used := false // a hive makes one bee a turn
			for _, sp := range b.spawns {
				used = used || sp.hive == h
			}
			if used {
				continue
			}
			for d, n := range b.nb[h] {
				if n >= 0 && b.beeAt[n] >= 0 {
					ownOn++
				}
				if n < 0 || !b.pass[n] || b.ent[n].kind != eNone || b.spawnResv(n) {
					continue
				}
				free++
				o := b.phantom(n)
				rank := o.rate
				if b.cfg.SpawnRing > 0 && o.hex >= 0 && o.hex != n && o.rate > bestRank {
					// the hex is chosen by the way out (SpawnRing); whether to
					// make the bee, by the option's own rate (it only lowers a
					// rate: none for one that would not be the best)
					rank *= b.ringFactor(n, o.hex)
				}
				if b.tracing() {
					b.tracef("t%d   spawn hex %s: %s %s rate %.3f\n", b.turn, b.hexName(n), taskNames[o.task], b.hexName(o.hex), o.rate)
					if id := b.fieldID[n]; id >= 0 {
						f := &b.fields[id]
						b.tracef("t%d     field %s stock %d keep %d dh %d de %d root %v eroot %v pSafe %.2f es %.2f wUs %.2f wThem %.2f hold %.3f protect %.3f hz %.3f near %.3f heat %.2f\n", b.turn, b.hexName(n), f.stock, f.keep, f.dh, f.de, f.root, f.eroot, f.pSafe, f.es, f.wUs, f.wThem, f.holdVal, f.protect, f.hz, f.near, f.heat)
					}
				}
				if rank > bestRank {
					bestHive, bestDir, bestRate, bestRank, bestOpt = h, int8(d), o.rate, rank, o
				}
				if b.cfg.SpawnTie > 0 && o.rate > 0 {
					cands = append(cands, spawnCand{h, int8(d), o})
				}
			}
		}
		if b.cfg.SpawnTie > 0 && len(cands) > 1 {
			// of the hexes about as good as the best, the one with the
			// clearest way out past the hexes where our carriers hand in
			bestF := -1.0
			for _, c := range cands {
				if c.o.rate < bestRate*(1-b.cfg.SpawnTie) {
					continue
				}
				f := 1.0
				if n := b.nb[c.hive][c.dir]; c.o.hex >= 0 && c.o.hex != n {
					f = b.ringFactor(n, c.o.hex)
				}
				if f > bestF+1e-9 || (math.Abs(f-bestF) <= 1e-9 && c.o.rate > bestRate) {
					bestHive, bestDir, bestRate, bestOpt, bestF = c.hive, c.dir, c.o.rate, c.o, f
				}
			}
		}
		if bestDir < 0 {
			if made == 0 && free == 0 {
				b.stats["turns with flowers for a bee and no free hex by a hive"]++
				if ownOn > 0 {
					b.stats["turns with flowers for a bee and no free hex by a hive, ours on one"]++
				}
			}
			break
		}
		if made == 0 {
			b.lastBeeRate = bestRate
		}
		value := bestRate * horizon
		if bestOpt.task == tRob && cfg.PostLife > 0 {
			// a post does not run out like a field: the bee stands there
			// for as long as their flowers pass (with PostStable: those of
			// their bees standing on live fields next to it)
			life := math.Min(cfg.PostLife, float64(left-20))
			if s := cfg.PostStable; s > 0 {
				life = horizon + (life-horizon)*(1-s+s*b.posts[-2-bestOpt.fi].stable)
			}
			value = bestRate * life
		}
		work, race := -1.0, -1.0
		if bestOpt.task == tHarvest {
			// no more than the work there is for a bee: what is left for our
			// bees alone, or, when the map is being shared out, what the
			// fields nobody stands on hold, for every bee on the map
			work = b.workLeft() / float64(workers+made+1)
			race = b.raceValue(made)
			w := work
			if race > w {
				w = race
			}
			if value > w {
				value = w
			}
		}
		if bestOpt.task == tBreak {
			// a bee made to break a wall brings in no more than the wall is worth
			value = math.Min(value, b.breaks[breakFi-bestOpt.fi].val)
		}
		if bestOpt.task == tHold && bestOpt.fi >= 0 && cfg.GuardHaz > 0 {
			// a bee made to stand on a field saves no more than the field
			f := &b.fields[bestOpt.fi]
			if w := f.stake + (f.holdVal-f.protect)*horizon; value > w {
				value = w
			}
		}
		raw := value // stats and SpawnCal: the worth before SpawnCal's cut
		if cfg.SpawnCal > 0 && !forced {
			value *= b.spawnCal()
		}
		if ecoCap < 0 && forced && b.openBees()+made >= cfg.OpenBees {
			break
		}
		if held && b.bank-cost < int(b.rules.HiveCost) {
			break // the hive's flowers stay
		}
		if !forced && value < float64(cost)*b.spawnMargin() {
			b.tracef("t%d no spawn: %s rate %.3f value %.1f (work %.1f race %.1f) bees %d theirs %d\n", b.turn, taskNames[bestOpt.task], bestRate, value, work, race, len(b.bees)+made, b.maxEnemy)
			break
		}
		if !forced && builderETA >= 0 && builderETA <= cfg.BuildWait && b.bank-cost < int(b.rules.HiveCost) {
			b.tracef("t%d no spawn: the builder is there\n", b.turn)
			if made == 0 {
				b.walkHeld++ // stats only
			}
			break
		}
		if !forced && builderETA >= 0 && float64(b.bank-cost)+cfg.SiteSave*b.income*float64(builderETA) < float64(b.rules.HiveCost) {
			b.tracef("t%d no spawn: the builder's flowers are kept\n", b.turn)
			if made == 0 {
				b.walkHeld++ // stats only
			}
			break
		}
		if !forced && builderETA < 0 && b.site >= 0 && b.bank-cost < int(b.rules.HiveCost) {
			if pay := float64(cost) / bestRate; pay > payHive*cfg.SpawnPref {
				b.tracef("t%d no spawn: hive first (bee pays in %.0f, hive in %.0f)\n", b.turn, pay, payHive)
				break
			}
			if b.hiveFirst(bestRate) {
				b.tracef("t%d no spawn: hive first, the site may be lost (hazard %.3f, bee rate %.3f)\n", b.turn, b.siteHaz(), bestRate)
				b.stats["bank: bee turns held for a contested site"]++
				break
			}
		}
		if !forced && b.bank-cost < int(b.rules.HiveCost) && b.spawnSave() {
			b.tracef("t%d no spawn: saving for a site near the bar (%.1f)\n", b.turn, b.siteAny)
			b.stallFire("save")
			break
		}
		sp := spawnOrder{hive: bestHive, dir: bestDir, act: aStay, adir: -1}
		// a bee acts in the turn it is made: its first step, or its first collect
		at := b.nb[bestHive][bestDir]
		if b.cfg.SpawnSwap && bestOpt.task == tHarvest && bestOpt.fi >= 0 {
			if fi, ok := b.spawnSwap(at, bestOpt.fi); ok {
				bestOpt.fi, bestOpt.hex = fi, b.fields[fi].hex
			}
		}
		switch {
		case bestOpt.task == tHarvest && bestOpt.hex == at:
			sp.act = aForage
		case bestOpt.hex >= 0 && bestOpt.hex != at:
			g := b.goalMap(bestOpt.hex, true)
			ring := (b.cfg.SpawnRing > 0 || b.cfg.SpawnStep) && b.ringWay(bestOpt.hex, at) < inf
			for d, n := range b.nb[at] {
				if n < 0 {
					continue
				}
				near := g[n] < g[at]
				if ring {
					// off the hexes next to our hives, where the carriers hand
					// in (SpawnRing): towards the option the way that keeps off them
					near = !b.ringBlk[n] && b.ringD[n] < b.ringWay(bestOpt.hex, at)
				}
				if b.pass[n] && b.ent[n].kind == eNone && !b.spawnResv(n) && near {
					sp.act, sp.adir = aMove, int8(d)
					b.spawnHex = append(b.spawnHex, n)
					break
				}
			}
		}
		b.spawns = append(b.spawns, sp)
		b.beeVals = append(b.beeVals, beeVal{turn: b.turn, val: raw, task: bestOpt.task, site: b.site >= 0, net: b.siteNet})
		b.bank -= cost
		made++
		b.spawnHex = append(b.spawnHex, at)
		// the new bee's option is taken
		if bestOpt.task == tRob {
			b.posts[-2-bestOpt.fi].taken = true
		}
		if bestOpt.task == tBreak {
			b.breaks[breakFi-bestOpt.fi].taken = true
		}
		if bestOpt.fi >= 0 {
			f := &b.fields[bestOpt.fi]
			if bestOpt.task == tHarvest && b.cfg.Relay > 0 && b.cfg.RelayField {
				b.bees = append(b.bees, bee{at: at, mem: &beeMem{thex: -1, forage: -1, trip: -1}, fi: -1})
				rh := b.relayBook(len(b.bees)-1, bestOpt.fi)
				b.bees = b.bees[:len(b.bees)-1]
				if rh >= 0 && b.cfg.RelayFix&1 != 0 {
					// booked by a bee that has no index yet: the next bee made
					// (the same index, see phantom) does not count on it
					b.relBook[rh] = -1
				}
			}
			if bestOpt.task == tHarvest {
				f.claims++
				if f.root {
					f.holder = 1 << 20
				}
			} else {
				f.holder = 1 << 20
			}
		}
		b.tracef("t%d spawn at %s for %s %s rate %.3f (hive pays in %.0f)\n", b.turn, b.hexName(bestHive), taskNames[bestOpt.task], b.hexName(bestOpt.hex), bestRate, payHive)
		if held {
			b.stats["open: bees made past the hold"]++
		}
	}
}

// openBees: the bees made before the first new hive so far: the spawn
// orders, less (OpenFix) those seen to make no bee
func (b *Bot) openBees() int {
	if b.cfg.OpenFix {
		return b.openMade - b.openNoBee
	}
	return b.openMade
}

func (b *Bot) spawnResv(n int32) bool {
	for _, x := range b.spawnHex {
		if x == n {
			return true
		}
	}
	return b.resvNow != nil && b.resvNow[n]
}

// phantom: the best option of one more bee standing on hex c
// ringWay: b.ringD from hex h with the other hexes next to our hives
// closed (kept for the turn); the steps from hex n next to a hive out to
// h that way, inf with none (SpawnRing)
func (b *Bot) ringWay(h, n int32) int16 {
	if len(b.ringD) != b.N {
		b.ringD = make([]int16, b.N)
		b.ringBlk = make([]bool, b.N)
		b.ringFor = -1
	}
	if b.ringFor != h || b.ringTurn != b.turn || b.ringHives != len(b.hives) {
		b.ringFor, b.ringTurn, b.ringHives = h, b.turn, len(b.hives)
		clear(b.ringBlk)
		for _, hv := range b.hives {
			for _, x := range b.nb[hv] {
				if x >= 0 && x != h {
					b.ringBlk[x] = true
				}
			}
		}
		b.bfs(b.ringD, []int32{h}, b.ringBlk)
	}
	if n == h {
		return 0
	}
	best := int16(inf)
	for _, x := range b.nb[n] {
		if x >= 0 && !b.ringBlk[x] && b.ringD[x] < best {
			best = b.ringD[x]
		}
	}
	if best >= inf {
		return inf
	}
	return best + 1
}

// ringFactor: what the way from a new bee's hex n to its option's hex h
// keeps of the option's rate when the other hexes next to our hives are
// closed (SpawnRing)
func (b *Bot) ringFactor(n, h int32) float64 {
	d0 := b.goalMap(h, true)[n]
	if d0 >= inf {
		return 1
	}
	extra := 6.0
	if d1 := b.ringWay(h, n); d1 < inf {
		extra = math.Min(6, float64(d1-d0))
	}
	w := b.cfg.SpawnRing
	if w <= 0 {
		w = 1 // SpawnTie
	}
	return (float64(d0) + 2) / (float64(d0) + 2 + w*extra)
}

func (b *Bot) phantom(c int32) option {
	b.bees = append(b.bees, bee{at: c, mem: &beeMem{thex: -1, forage: -1, trip: -1}, fi: -1})
	site := b.site
	b.site = -1 // a new bee is not made to build
	o := b.best(len(b.bees) - 1)
	b.site = site
	b.bees = b.bees[:len(b.bees)-1]
	return o
}

// workLeft: what there is for our working bees to bring in over the spawn
// horizon: the loose flowers that are ours to take, the regrowth of the
// fields we can use, and the fields worth standing on that nobody stands on
// siteTrace: a site candidate as planHive saw it (Trace)
type siteTrace struct {
	h        int32
	net, pay float64
	adj      int
	walk     int
}

// spawnLife: the turns a new bee's worth is counted over (SpawnLife; at
// most the turns left)
func (b *Bot) spawnLife() float64 {
	h := b.cfg.SpawnHorizon
	if b.cfg.SpawnQuietH > 0 && b.spawnQuiet() {
		h = b.cfg.SpawnQuietH
	}
	if l := b.cfg.SpawnLife; l > 0 {
		return math.Max(h, math.Min(l, float64(b.maxTurn-b.turn-20)))
	}
	return h
}

// spawnMargin: SpawnMargin, or SpawnQuietM while spawnQuiet
func (b *Bot) spawnMargin() float64 {
	if b.spawnQuiet() {
		return b.cfg.SpawnQuietM
	}
	return b.cfg.SpawnMargin
}

// spawnQuiet: SpawnQuietM is on, a 1v1 split map (turn-0 cut at most
// SplitCut), and no bee of theirs seen nearer our hives than theirs yet
func (b *Bot) spawnQuiet() bool {
	if b.cfg.SpawnQuietM <= 0 || b.players != 2 || b.split == nil || !b.split.on || b.quietContact {
		return false
	}
	if b.cfg.PlugQuiet && b.plugged() {
		return true
	}
	if b.cfg.SpawnQuietSeal {
		return b.split.closing >= 0
	}
	if b.cfg.SpawnQuietAll {
		return true
	}
	for _, e := range b.ebees {
		if b.home[e] < b.ehome[e] {
			b.quietContact = true
			b.stats["spawn quiet: contact turn (sum)"] += b.turn
			b.stats["spawn quiet: contact"]++
			return false
		}
	}
	return true
}

func (b *Bot) workLeft() float64 {
	w := 0.0
	reg := float64(max(1, int(b.rules.RegrowInterval)))
	ticks := float64(b.ticksLeft())
	for i := range b.fields {
		f := &b.fields[i]
		if !f.alive || f.occ == 2 || f.dh >= int(inf) {
			continue
		}
		if n := f.stock - f.keep - f.claims; n > 0 {
			w += float64(n) * (1 - b.cfg.WorkEs*f.es)
		}
		if f.keep > 0 {
			w += b.omega(f.dh) * math.Min(ticks, b.spawnLife()/reg)
		}
		if f.holder < 0 && f.occ == 0 {
			if b.cfg.GuardHaz > 0 {
				// no more than the field is worth
				w += math.Min(f.protect*b.spawnLife(), f.stake) + (f.holdVal-f.protect)*b.spawnLife()
			} else {
				w += f.holdVal * b.spawnLife()
			}
		}
	}
	return w
}

// walls: a bee that stays where it is with nothing to do this turn builds a
// wall on a free hex next to it, when their bees standing on that hex
// would rob more than the wall costs: what the bees of ours next to the
// hex collect by their hive (the loose flowers now, the regrowth later),
// times the share of it their bees have been seen to take, times how much
// their bees stand there. A wall never closes a hive's last free hex and
// never cuts a bee or a field of ours off.
func (b *Bot) walls() {
	cfg := &b.cfg
	if cfg.Walls <= 0 {
		return
	}
	rob := b.robRate()
	ticks := float64(b.ticksLeft())
	cost := int(b.rules.WallCost)
	// what a bee on each hex has at stake by its hive
	stake := func(c int32) float64 {
		id := b.fieldID[c]
		if id < 0 || b.beeAt[c] < 0 {
			return 0
		}
		f := &b.fields[id]
		if !f.alive || !f.root {
			return 0
		}
		return 0.5*float64(max(0, f.stock-1)) + ticks
	}
	for i := range b.bees {
		be := &b.bees[i]
		if be.act != aStay || b.bank < cost+b.wallReserve() {
			continue
		}
		best, bv := int8(-1), 0.0
		for d, w := range b.nb[be.at] {
			if w < 0 || !b.pass[w] || b.terr[w] != tEmpty || b.ent[w].kind != eNone || b.resvNow[w] || b.spawnResv(w) {
				continue
			}
			visits := math.Max(float64(b.enemyAt[w]), cfg.WallHeat*float64(b.heat[w]))
			at := 0.0
			for _, n := range b.nb[w] {
				if n >= 0 {
					at += stake(n)
				}
			}
			v := cfg.Walls*rob*(1+cfg.RobCost)*visits*at - float64(cost)
			if v > bv && b.wallSafe(w) {
				best, bv = int8(d), v
			}
		}
		if best >= 0 {
			be.act, be.dir = aWall, best
			w := b.nb[be.at][best]
			b.pendWalls = append(b.pendWalls, w)
			b.resvNow[w] = true
			b.bank -= cost
			b.stats["walls built"]++
		}
	}
}

// wallReserve: flowers a wall must leave in the bank (the planned hive
// comes first when it is nearly paid for)
func (b *Bot) wallReserve() int {
	return 0
}

// wallSafe: a wall on hex w leaves every hive of ours a free hex next to
// it, and every bee and field of ours within reach of a hive
func (b *Bot) wallSafe(w int32) bool {
	for _, h := range b.hives {
		free := 0
		for _, n := range b.nb[h] {
			if n >= 0 && n != w && b.pass[n] && !b.wall[n] && b.terr[n] != tField && !b.resvWall(n) {
				free++
			}
		}
		if free < 2 {
			return false
		}
	}
	b.pass[w] = false
	src := b.src[:0]
	for _, h := range b.hives {
		for _, n := range b.nb[h] {
			if n >= 0 && b.pass[n] && !b.wall[n] {
				src = append(src, n)
			}
		}
	}
	b.bfs(b.wallDist, src, nil)
	b.src = src
	b.pass[w] = true
	// no way home of ours gets longer
	for i := range b.bees {
		if at := b.bees[i].at; b.home[at] < inf && b.wallDist[at] > b.home[at] {
			return false
		}
	}
	for i := range b.fields {
		f := &b.fields[i]
		if f.alive && b.home[f.hex] < inf && b.wallDist[f.hex] > b.home[f.hex] {
			return false
		}
	}
	for _, e := range b.ehives {
		// their hives stay within reach: a way through is a way to their fields
		ok := false
		for _, n := range b.nb[e] {
			if n >= 0 && (b.wallDist[n] < inf || b.home[n] >= inf) {
				ok = true
			}
		}
		if !ok {
			return false
		}
	}
	return true
}

func (b *Bot) resvWall(n int32) bool {
	for _, w := range b.pendWalls {
		if w == n {
			return true
		}
	}
	return false
}

// raceValue: what one more bee is worth while the map is being shared out:
// the flowers and the regrowth of the fields nobody stands on, over all the
// bees on the map (theirs taken as many as ours, or as many as were seen)
func (b *Bot) raceValue(made int) float64 {
	cfg := &b.cfg
	if cfg.RaceW <= 0 {
		return 0
	}
	ticks := float64(b.ticksLeft()) * b.growth()
	u := 0.0
	for i := range b.fields {
		f := &b.fields[i]
		if !f.alive || f.occ != 0 || f.dh >= int(inf) {
			continue
		}
		u += float64(max(0, f.stock-1)) + ticks*cfg.RaceOmega
	}
	n := len(b.bees) + made
	return cfg.RaceW * u / float64(n+max(n, b.maxEnemy))
}

// boxedIn: no hex next to c a bee could step onto now or once our own bees
// move: every one off the map, rock, a wall, a hive or a bee of theirs
// (IdleBoxed: such a bee is idle for want of a way out, not of work)
func (b *Bot) boxedIn(c int32) bool {
	for _, n := range b.nb[c] {
		if n < 0 || !b.pass[n] {
			continue
		}
		switch e := b.ent[n]; e.kind {
		case eNone:
			return false
		case eBee:
			if int(e.owner) == b.me {
				return false
			}
		}
	}
	return true
}

// spawnSwap (SpawnSwap): a new bee on hex at whose field is fi: a bee of
// ours stepping this turn towards another field it would reach no sooner
// than fi, which the new bee reaches sooner than fi, gets fi instead, with
// its step this turn onto a free hex towards fi; the new bee takes its
// field, which is returned
func (b *Bot) spawnSwap(at int32, fi int) (int, bool) {
	dNew := int(b.fieldDist(fi)[at])
	best, bestGain, bestTo, bestDir := -1, 0, int32(-1), int8(-1)
	for j := range b.bees {
		be := &b.bees[j]
		if be.task != tHarvest || be.flower || be.fi < 0 || be.fi == fi || be.act != aMove || be.to < 0 {
			continue
		}
		g := be.fi
		dG, dF := int(b.fieldDist(g)[be.at]), int(b.fieldDist(fi)[be.at])
		nG := int(b.fieldDist(g)[at])
		if dF > dG || nG >= dNew || dF >= int(inf) {
			continue
		}
		gain := (dNew + dG) - (nG + dF)
		if gain <= bestGain {
			continue
		}
		// its step towards fi: onto a free hex, nobody's this turn
		m := b.fieldDist(fi)
		for d, n := range b.nb[be.at] {
			if n < 0 || n == at || !b.pass[n] || b.wall[n] || b.ent[n].kind != eNone || (b.resv[n] >= 0 && int(b.resv[n]) != j) || b.spawnResv(n) {
				continue
			}
			if m[n] < m[be.at] {
				best, bestGain, bestTo, bestDir = j, gain, n, int8(d)
				break
			}
		}
	}
	if best < 0 {
		return fi, false
	}
	be := &b.bees[best]
	g := be.fi
	b.resv[be.to] = -1
	b.resvNow[be.to] = false
	b.resv[bestTo] = int16(best)
	b.resvNow[bestTo] = true
	be.to, be.dir, be.dep = bestTo, bestDir, -1
	be.fi, be.thex = fi, b.fields[fi].hex
	b.fields[g].claims--
	b.fields[fi].claims++
	b.stats["spawn swaps"]++
	b.tracef("t%d spawn swap: bee %s to %s, the new bee on %s to %s\n", b.turn, b.hexName(be.at), b.hexName(be.thex), b.hexName(at), b.hexName(b.fields[g].hex))
	return g, true
}

// siteHaz (SiteHaz): the chance a turn that the planned site is lost to
// them: SiteHaz with their hives as near it as ours (or nearer), falling
// to 0 when ours are SiteHazR steps nearer
func (b *Bot) siteHaz() float64 {
	cfg := &b.cfg
	// not in the planner's rollouts (preMap), nor before our first new
	// hive stands: the opening stays the planner's
	if cfg.SiteHaz <= 0 || b.preMap != nil || !b.openBuilt || b.site < 0 || b.ehome[b.site] >= inf || b.home[b.site] >= inf {
		return 0
	}
	r := float64(int(b.ehome[b.site]) - int(b.home[b.site]))
	c := 1 - r/math.Max(1, cfg.SiteHazR)
	return cfg.SiteHaz * math.Max(0, math.Min(1, c))
}

// hiveFirst (SiteHaz): the planned site's loss over the turns one more bee
// delays its hive (BeeCost of the site's worth at the hazard) outweighs
// what that bee brings in over the turns the hive would delay it (HiveCost
// at its rate)
func (b *Bot) hiveFirst(rate float64) bool {
	h := b.siteHaz()
	if h <= 0 || rate <= 0 {
		return false
	}
	// a bee that pays for itself before the bank would pay for the hive
	// without it does not delay the hive
	wait := float64(max(0, int(b.rules.HiveCost)-b.bank)) / math.Max(b.income, 1e-3)
	if float64(b.rules.BeeCost)/rate <= wait {
		return false
	}
	worth := math.Max(0, b.siteNet) + float64(b.rules.HiveCost+b.rules.BeeCost)
	return h*float64(b.rules.BeeCost)*worth > float64(b.rules.HiveCost)*rate
}

// erootLoose (SiteERoot): the share of field f's remembered loose flowers a
// hive site counts: SiteERoot for a field next to a hive of theirs out of
// view, else all
func (b *Bot) erootLoose(f *field) float64 {
	if f.eroot && !f.seenNow && b.preMap == nil {
		return b.cfg.SiteERoot
	}
	return 1
}

// hiveBar: a site's bar (HiveMin, HiveLate) on this map: on a known map of
// fewer fields than HiveMinFields, that share of it (a poor map has no
// better sites to wait for)
func (b *Bot) hiveBar(bar float64) float64 {
	n := b.cfg.HiveMinFields
	if n <= 0 || !b.mapKnown || len(b.fields) >= n || bar <= 0 {
		return b.hiveFloor(bar)
	}
	return b.hiveFloor(bar * float64(len(b.fields)) / float64(n))
}
