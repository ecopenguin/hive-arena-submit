package nectarstable14

import "fmt"

import "sort"

// Opening alternatives (OpenRank, OpenWorth, OpenBees): forced openings,
// for measuring what the choice of opening is worth on a map. All off by
// default; with them off nothing here changes the play (only counts).

// openSeen: our first hive, and the turn the first new hive stands (counted
// in every game: "open: ..." in the stats)
func (b *Bot) openSeen() {
	if !b.openInit {
		b.openInit = true
		b.startHives = len(b.hives)
		b.startHive = -1
		if len(b.hives) > 0 {
			b.startHive = b.hives[0]
		}
	}
	if b.openInit && b.preMap == nil {
		// stats only: the turn of the k-th new hive (k 1-6), by the most hives seen
		if k := len(b.hives) - b.startHives; k > b.newMost {
			for j := b.newMost + 1; j <= k && j <= 6; j++ {
				b.stats[fmt.Sprintf("hives: new %d turn", j)] = b.turn
			}
			b.newMost = k
		}
	}
	if b.openInit && len(b.hives) >= b.startHives+2 && b.stats["open: hive 3 turn"] == 0 {
		// stats only: the second new hive (the scheduler's score)
		b.stats["open: hive 3 turn"] = b.turn
	}
	if b.openBuilt || len(b.hives) <= b.startHives {
		return
	}
	b.openBuilt = true
	b.stats["open: first hive turn"] = b.turn
	b.stats["open: bees before it"] = b.openBees()
	for _, h := range b.hives {
		if h != b.startHive {
			b.stats["open: first hive hex"] = int(h)
			if b.startHive >= 0 {
				b.stats["open: first hive steps from start"] = b.hexDist(h, b.startHive)
			}
		}
	}
}

// openForced: the first new hive's site is forced (OpenRank, OpenWorth)
func (b *Bot) openForced() bool {
	return (b.cfg.OpenRank > 0 || b.cfg.OpenWorth || b.cfg.OpenHex > 0) && !b.openBuilt && !b.openLost
}

// openBeesOn: the bees before the first new hive are counted out (OpenBees)
func (b *Bot) openBeesOn() bool {
	if b.ecoOn() {
		return false
	}
	return b.cfg.OpenBees >= 0 && !b.openBuilt && b.site >= 0 && b.turn < 150
}

type siteCand struct {
	h        int32
	net, pay float64
}

// siteNetOf: what a hive on h is worth over its cost, as planHive counts it
// (0, false: not a site; passing: one of their bees on it does not count)
func (b *Bot) siteNetOf(h int32, passing bool) (float64, bool) {
	if !b.pass[h] || b.wall[h] || (b.terr[h] != tEmpty && !(b.siteOnField() && b.terr[h] == tField)) {
		return 0, false
	}
	if e := b.ent[h]; e.kind == eBee && int(e.owner) != b.me && !passing {
		return 0, false
	}
	near := false
	for _, n := range b.nb[h] {
		if n >= 0 && b.fieldID[n] >= 0 && b.fields[b.fieldID[n]].alive {
			near = true
		}
	}
	if !near || b.handIn(h) || b.home[h] >= inf {
		return 0, false
	}
	gain, adj := b.siteGain(h, 0, false) // a forced site: no walk discount (the rollouts are solo)
	if adj == 0 {
		return 0, false
	}
	net := gain - float64(b.rules.HiveCost+b.rules.BeeCost)
	if id := b.fieldID[h]; id >= 0 && b.fields[id].alive {
		f := &b.fields[id]
		loose := float64(max(0, f.stock-1))
		net -= f.wUs + loose*(1-f.es) + 1 - b.denyW()*f.es*(f.wThem+loose)
	}
	return net, true
}

// openPick: the k-th best site (OpenRank), or the one worth most
// (OpenWorth), among those planHive would build on; -1: none yet
func (b *Bot) openPick(free []int32) int32 {
	cfg := &b.cfg
	if cfg.OpenHex > 0 {
		return int32(cfg.OpenHex - 1)
	}
	if b.projStock != nil {
		// rank on the fields as they will be when the hive goes up (PlanProj)
		type kept struct {
			stock int
			alive bool
		}
		saved := make([]kept, len(b.fields))
		for i := range b.fields {
			f := &b.fields[i]
			saved[i] = kept{f.stock, f.alive}
			if v, ok := b.projStock[b.coord(f.hex)]; ok {
				f.stock = v
				f.alive = f.alive && v > 0
			}
		}
		defer func() {
			for i := range b.fields {
				b.fields[i].stock, b.fields[i].alive = saved[i].stock, saved[i].alive
			}
		}()
		b.stats["open: ranked on projected fields"] = 1
	}
	var cands []siteCand
	for i := range b.N {
		h := int32(i)
		net, ok := b.siteNetOf(h, false)
		if !ok {
			continue
		}
		pay := b.sitePayback(h, free, 0, false)
		if pay > cfg.PayMax {
			pay = 1e9
			if net < b.hiveLate() {
				continue
			}
		} else if net < b.hiveMin() {
			continue
		}
		cands = append(cands, siteCand{h, net, pay})
	}
	if len(cands) == 0 {
		return -1
	}
	sort.SliceStable(cands, func(i, j int) bool {
		x, y := cands[i], cands[j]
		if cfg.OpenWorth {
			return x.net > y.net
		}
		if x.pay != y.pay {
			return x.pay < y.pay
		}
		return x.net > y.net
	})
	var kept []siteCand
	for _, c := range cands {
		ok := true
		for _, k := range kept {
			if b.hexDist(c.h, k.h) < cfg.OpenApart {
				ok = false
				break
			}
		}
		if ok {
			kept = append(kept, c)
		}
	}
	if b.tracing() {
		for j, c := range kept[:min(6, len(kept))] {
			b.tracef("t%d open cand %d: %s pay %.0f net %.1f ourhalf %v\n", b.turn, j+1, b.hexName(c.h), c.pay, c.net, !b.offHalf(c.h))
		}
	}
	k := max(1, cfg.OpenRank)
	b.stats["open: distinct sites"] = len(kept)
	if k > len(kept) {
		b.stats["open: rank missing"] = 1
		k = len(kept)
	}
	b.stats["open: rank used"] = k
	return kept[k-1].h
}

// openPlan: planHive's site while the first new hive is forced; false: not
// forced (or the site was lost), the bot's own choice
func (b *Bot) openPlan(free []int32) bool {
	if !b.openForced() {
		return false
	}
	if b.openSite < 0 {
		b.openSite = b.openPick(free)
		if b.openSite < 0 {
			return false
		}
		b.stats["open: site chosen turn"] = b.turn
	}
	h := b.openSite
	theirs := b.ent[h].kind == eBee && int(b.ent[h].owner) != b.me && b.pillar[h]
	net, ok := b.siteNetOf(h, true)
	low := false
	if ok && b.cfg.OpenFix && !theirs && !b.wall[h] {
		// worth too little to keep (OpenFix), as own play's kept site: below
		// SiteKeep; with OpenHiveMin, below HiveMin while no builder walks to it
		if net < b.cfg.SiteKeep {
			low = true
			b.stats["open: site dropped below SiteKeep"] = 1
		} else if net < b.hiveMin() {
			walked := false // a builder is on its way
			for i := range b.bees {
				if m := b.bees[i].mem; m.task == tBuild && m.thex == h {
					walked = true
				}
			}
			switch {
			case !walked && b.cfg.OpenHiveMin:
				low = true
				b.stats["open: site dropped below HiveMin"] = 1
			case !walked:
				b.stats["open: turns the site was below HiveMin with no builder"]++
			}
		}
	}
	if theirs || !ok || b.wall[h] || low {
		// lost: from now on the bot's own choice
		b.openLost = true
		b.stats["open: site lost"] = 1
		return false
	}
	if h != b.site || b.siteDist == nil || b.siteVer != b.structVer {
		if b.siteDist == nil {
			b.siteDist = make([]int16, b.N)
		}
		b.bfs(b.siteDist, []int32{h}, nil)
		b.siteVer = b.structVer
	}
	b.site, b.siteNet, b.sitePay = h, net, b.sitePayback(h, free, 0, false)
	return true
}
