package nectarstable14

import "slices"

// Cover stun: a collect of ours next to an empty bee of theirs (a would-be
// robber) and another bee of ours next to that bee. The second bee's attack
// early in our list stuns the robber half the time, before its late rob.

// cover classes of a collect (bee.cov, beeMem.cov)
const (
	covNone   = iota // no empty bee of theirs next to it (or no collect)
	covAttack        // every empty bee of theirs next to it is attacked by a bee of ours
	covAll           // every one has a bee of ours next to it, not all attacked
	covSome          // some have one
	covNobody        // none has one
)

var covNames = []string{"", "attacked already", "coverer for each", "coverer for some", "no coverer"}

// covCat: what a would-be coverer does this turn, the cheapest to turn
// into a cover attack first
func (b *Bot) covCat(o *bee) (int, string) {
	switch {
	case o.flower:
		return 5, "carrying"
	case o.act == aStay:
		return 0, "idle"
	case o.act == aMove:
		return 1, "walking"
	case o.act == aForage:
		return 2, "collecting"
	case o.act == aAttack:
		return 3, "attacking another"
	}
	return 4, "walls or hive"
}

// robbers: the empty bees of theirs next to hex c
func (b *Bot) robbers(c int32, out []int32) []int32 {
	out = out[:0]
	for _, n := range b.nb[c] {
		if n < 0 {
			continue
		}
		if e := b.ent[n]; e.kind == eBee && int(e.owner) != b.me && !e.flower {
			out = append(out, n)
		}
	}
	return out
}

// covClass: the cover of a bee of ours on hex at against the empty bees of
// theirs next to it (rs): attacked by a bee of ours, or with a bee of ours
// next to them whose covCat is at most maxCat (what the best one does)
func (b *Bot) covClass(at int32, rs []int32, maxCat int) (uint8, string) {
	attacked, covered := 0, 0
	cat, catS := 99, ""
	for _, r := range rs {
		hit, best, bestS := false, 99, ""
		for _, m := range b.nb[r] {
			if m < 0 || m == at || b.beeAt[m] < 0 {
				continue
			}
			o := &b.bees[b.beeAt[m]]
			if o.act == aAttack && b.nb[o.at][o.dir] == r {
				hit = true
			}
			if c, s := b.covCat(o); c <= maxCat && c < best {
				best, bestS = c, s
			}
		}
		switch {
		case hit:
			attacked++
			covered++
		case best < 99:
			covered++
			if best < cat {
				cat, catS = best, bestS
			}
		}
	}
	cls := uint8(covNobody)
	switch {
	case attacked == len(rs):
		cls = covAttack
	case covered == len(rs):
		cls = covAll
	case covered > 0:
		cls = covSome
	}
	if catS == "" {
		catS = "attacked"
	}
	return cls, catS
}

// carryActs: what a carrier of ours does (bee.cAct, beeMem.cAct)
const (
	caNone = iota
	caMove
	caDeliver
	caStay
	caOther
)

var caNames = []string{"", "walking", "handing in", "staying", "other"}

// coverStats: stats only. Each collect of ours next to an empty bee of
// theirs, by its cover (bee.cov), and what the bee that could cover it
// does; each carrier of ours the same (bee.ccov), with only idle, walking
// or collecting bees as its coverers.
func (b *Bot) coverStats() {
	var rb [6]int32
	for i := range b.bees {
		be := &b.bees[i]
		be.cov, be.covCat = covNone, ""
		be.ccov, be.ccat, be.cAct = covNone, "", caNone
		if be.flower {
			switch be.act {
			case aMove:
				be.cAct = caMove
			case aDeliver:
				be.cAct = caDeliver
			case aStay:
				be.cAct = caStay
			default:
				be.cAct = caOther
			}
			if rs := b.robbers(be.at, rb[:0]); len(rs) > 0 {
				be.ccov, be.ccat = b.covClass(be.at, rs, 2)
				b.coverCount("carry cover: carriers next to an empty bee of theirs", be.ccov, be.ccat)
				b.coverCount("carry cover: carriers next to an empty bee of theirs: "+caNames[be.cAct], be.ccov, be.ccat)
			}
			continue
		}
		if be.act != aForage || b.adjE[be.at] == 0 {
			continue
		}
		rs := b.robbers(be.at, rb[:0])
		if len(rs) == 0 {
			continue
		}
		be.cov, be.covCat = b.covClass(be.at, rs, 99)
		b.coverCount("cover: collects next to an empty bee of theirs", be.cov, be.covCat)
		if len(rs) > 1 {
			b.stats["cover: collects next to an empty bee of theirs: 2+ of them"]++
		}
	}
}

// posBand: an order's place in our list, by rounds
func posBand(p int) string {
	switch {
	case p < 0:
		return "no order"
	case p < 2:
		return "rounds 1-2"
	case p < 5:
		return "rounds 3-5"
	case p < 10:
		return "rounds 6-10"
	case p < 20:
		return "rounds 11-20"
	}
	return "rounds 21+"
}

// carryRobbed: stats only. A carrier of ours robbed last turn (m), now on
// hex at: what it did, its cover then and its order's place.
func (b *Bot) carryRobbed(m *beeMem, at int32) {
	c := "other"
	switch m.cAct {
	case caMove:
		switch {
		case at != m.lastAt:
			c = "robbed after its step"
		case m.to >= 0 && b.ent[m.to].kind != eNone:
			c = "step blocked (the hex taken now)"
		default:
			c = "stunned before its step"
		}
	case caStay:
		c = "stayed (no order)"
	case caOther:
		c = "other order"
	}
	pre := "carry cover: robbed carrying: " + c
	b.stats["carry cover: robbed carrying"]++
	b.stats[pre]++
	b.stats[pre+": "+posBand(m.cPos)]++
	if m.ccov == covNone {
		b.stats[pre+": no empty bee of theirs next to it before"]++
	} else {
		b.coverCount(pre+": cover", m.ccov, m.ccat)
	}
}

func (b *Bot) coverCount(pre string, cov uint8, cat string) {
	b.stats[pre]++
	b.stats[pre+": "+covNames[cov]]++
	if cov == covAll || cov == covSome {
		b.stats[pre+": "+covNames[cov]+": "+cat]++
	}
}

// collectRob: the counted chance that a collect next to an empty bee of
// theirs, with no early attack of ours on every such bee, is robbed
func (b *Bot) collectRob() float64 {
	return (b.colRobbed + b.cfg.CoverPrior*b.cfg.CoverWeight) / (b.colTries + b.cfg.CoverWeight)
}

// coverCost: what bee o gives up to attack instead this turn (a turn of
// its plan), and whether it may (CoverStun: a bee walking or collecting,
// empty, not on its way to build, not guarding a field this turn)
func (b *Bot) coverCost(o *bee) (float64, bool) {
	if o.flower || o.rel > 0 {
		return 0, false
	}
	switch o.task {
	case tBuild, tRob, tBreak, tHome:
		return 0, false
	}
	switch {
	case o.act == aForage:
		// it stays on the field: next to our hive (root) it holds it this
		// turn either way, and only the collect waits a turn
		c := o.rate
		if o.fi >= 0 && b.fields[o.fi].root {
			c = max(0, c-b.fields[o.fi].holdVal)
		}
		return c, true
	case o.act == aMove && o.seg != sEarly:
		return o.rate, true
	}
	return 0, false
}

// coverPick (CoverStun): for each empty bee of theirs next to a collect of
// ours (by hex), the bee of ours next to it whose attack on it is worth
// most more than what it gives up: early in our list, so that a stun
// comes before their rob. An idle bee of ours next to it attacks it anyway
// (idleAttacks, at CoverPri).
func (b *Bot) coverPick() {
	if !b.cfg.CoverStun {
		return
	}
	stun := b.rules.StunChance
	if stun <= 0 {
		stun = 0.5
	}
	worth := stun * b.collectRob() * (1 + b.denyW()*b.cfg.RobCost)
	var rb [6]int32
	var targets []int32
	for i := range b.bees {
		c := &b.bees[i]
		if c.act != aForage || c.flower || b.adjE[c.at] == 0 {
			continue
		}
		for _, r := range b.robbers(c.at, rb[:0]) {
			if !slices.Contains(targets, r) {
				targets = append(targets, r)
			}
		}
	}
	slices.Sort(targets)
	for _, r := range targets {
		skip := false
		for _, m := range b.nb[r] {
			if m < 0 || b.beeAt[m] < 0 {
				continue
			}
			o := &b.bees[b.beeAt[m]]
			if (o.act == aStay && b.cfg.IdleAttack) || (o.act == aAttack && b.nb[o.at][o.dir] == r) {
				skip = true
				break
			}
		}
		if skip {
			b.stats["cover: would-be robbers attacked or next to an idle bee of ours"]++
			continue
		}
		best, bestNet := -1, 0.0
		cands := 0
		for _, m := range b.nb[r] {
			if m < 0 || b.beeAt[m] < 0 {
				continue
			}
			oi := int(b.beeAt[m])
			cost, ok := b.coverCost(&b.bees[oi])
			if !ok {
				continue
			}
			cands++
			b.stats["cover: coverer options, cost x1000 (sum)"] += int(1000 * cost)
			// the collects next to r other than its own, each sharing its
			// risk among the empty bees of theirs next to it
			gain := 0.0
			for _, n := range b.nb[r] {
				if n < 0 || n == m || b.beeAt[n] < 0 {
					continue
				}
				c := &b.bees[b.beeAt[n]]
				if c.act != aForage || c.flower {
					continue
				}
				gain += worth / float64(len(b.robbers(c.at, rb[:0])))
			}
			b.stats["cover: coverer options, gain x1000 (sum)"] += int(1000 * gain)
			if net := gain - b.cfg.CoverK*cost; net > bestNet {
				best, bestNet = oi, net
			}
		}
		if best < 0 {
			if cands > 0 {
				b.stats["cover: would-be robbers with a coverer not worth it"]++
			} else {
				b.stats["cover: would-be robbers with no coverer"]++
			}
			continue
		}
		o := &b.bees[best]
		_, cat := b.covCat(o)
		b.stats["cover: cover attacks"]++
		b.stats["cover: cover attacks by a bee "+cat]++
		o.act, o.dir, o.static = aAttack, b.dirTo(o.at, r), true
		o.seg, o.pri = sEarly, b.cfg.CoverPri
		o.held = "COVER: stuns a would-be robber of our collect"
	}
}

// attackedEarly: an early attack of ours goes for the bee of theirs on r
func (b *Bot) attackedEarly(r int32) bool {
	for _, m := range b.nb[r] {
		if m < 0 || b.beeAt[m] < 0 {
			continue
		}
		o := &b.bees[b.beeAt[m]]
		if o.act == aAttack && o.seg == sEarly && b.nb[o.at][o.dir] == r {
			return true
		}
	}
	return false
}

// coverPlace (CoverPlace): a collect whose every would-be robber gets an
// early attack of ours moves up the list
func (b *Bot) coverPlace() {
	if !b.cfg.CoverStun || b.cfg.CoverPlace == 0 {
		return
	}
	var rb [6]int32
	for i := range b.bees {
		c := &b.bees[i]
		if c.act != aForage || c.flower || c.seg != sLate {
			continue
		}
		rs := b.robbers(c.at, rb[:0])
		if len(rs) == 0 {
			continue
		}
		all := true
		for _, r := range rs {
			if !b.attackedEarly(r) {
				all = false
				break
			}
		}
		if !all {
			continue
		}
		if b.cfg.CoverPlace == 1 {
			c.pri = 5
		} else {
			c.seg, c.pri = sNormal, 0
		}
		b.stats["cover: collects placed earlier"]++
	}
}

// carryRob: the counted chance that a carrier of ours next to an empty bee
// of theirs, its step CarryRound or more orders down our list and no attack
// of ours on every such bee, is robbed
func (b *Bot) carryRob() float64 {
	return (b.carRobbed + b.cfg.CarryPrior*b.cfg.CarryWeight) / (b.carTries + b.cfg.CarryWeight)
}

// earlyPos: how many of our orders come before bee i's (its early ones
// only; a bee not among the early orders comes after all of them)
func (b *Bot) earlyPos(i int) int {
	c := &b.bees[i]
	n := 0
	for j := range b.bees {
		o := &b.bees[j]
		if j == i || o.act == aStay || o.seg != sEarly {
			continue
		}
		if c.seg != sEarly || o.pri > c.pri || (o.pri == c.pri && j < i) {
			n++
		}
	}
	return n
}

// carryCoverCost: what bee o loses attacking this turn instead of its
// order, and whether it may (CarryCover): an empty bee idle, collecting, or
// walking with no bee of ours stepping onto its hex; not a builder, a
// guard step, a rob post or a relayer
func (b *Bot) carryCoverCost(oi int) (float64, bool) {
	o := &b.bees[oi]
	if o.flower || o.rel > 0 {
		return 0, false
	}
	switch o.task {
	case tBuild, tRob, tBreak, tHome:
		return 0, false
	}
	switch {
	case o.act == aStay:
		return 0, true
	case o.act == aForage:
		// a full field does not regrow: on the turn before the tick, a
		// collect put off loses that regrowth
		f := &b.fields[o.fi]
		if iv := int(b.rules.RegrowInterval); iv > 0 && f.stock >= int(b.rules.FieldFlowers) && (b.turn+1)%iv == 0 {
			return 1, true
		}
		return 0, true
	case o.act == aMove && o.seg != sEarly:
		for j := range b.bees {
			if p := &b.bees[j]; p.act == aMove && p.to == o.at {
				return 0, false
			}
		}
		return 0, true
	}
	return 0, false
}

// carryCover (CarryCover): for each empty bee of theirs next to a carrier
// of ours that cannot get away first (its order CarryRound or more down our
// list), by hex: a bee of ours next to it attacks it first thing.
func (b *Bot) carryCover() {
	if !b.cfg.CarryCover {
		return
	}
	stun := b.rules.StunChance
	if stun <= 0 {
		stun = 0.5
	}
	worth := stun * b.carryRob() * (1 + b.denyW()*b.cfg.RobCost)
	var rb [6]int32
	var targets []int32
	late := make([]bool, len(b.bees))
	for i := range b.bees {
		c := &b.bees[i]
		if !c.flower || (c.act != aMove && c.act != aDeliver) || b.adjE[c.at] == 0 {
			continue
		}
		if b.earlyPos(i) < b.cfg.CarryRound {
			continue
		}
		late[i] = true
		for _, r := range b.robbers(c.at, rb[:0]) {
			if !slices.Contains(targets, r) {
				targets = append(targets, r)
			}
		}
	}
	slices.Sort(targets)
	for _, r := range targets {
		gain := 0.0
		for _, n := range b.nb[r] {
			if n >= 0 && b.beeAt[n] >= 0 && late[b.beeAt[n]] {
				gain += worth / float64(len(b.robbers(n, rb[:0])))
			}
		}
		// an attack of ours on it already: first thing
		done := false
		for _, m := range b.nb[r] {
			if m < 0 || b.beeAt[m] < 0 {
				continue
			}
			o := &b.bees[b.beeAt[m]]
			if o.act == aAttack && b.nb[o.at][o.dir] == r {
				done = true
				if b.cfg.CarryMove && (o.seg != sEarly || o.pri < b.cfg.CarryPri) {
					o.seg, o.pri, o.idleL = sEarly, b.cfg.CarryPri, false
					b.stats["carry cover: attacks moved first"]++
				}
			}
		}
		if done {
			continue
		}
		best, bestCost := -1, 0.0
		for _, m := range b.nb[r] {
			if m < 0 || b.beeAt[m] < 0 {
				continue
			}
			oi := int(b.beeAt[m])
			cost, ok := b.carryCoverCost(oi)
			if !ok || gain <= b.cfg.CarryK*cost {
				continue
			}
			if best < 0 || cost < bestCost {
				best, bestCost = oi, cost
			}
		}
		if best < 0 {
			b.stats["carry cover: would-be robbers with no coverer"]++
			continue
		}
		o := &b.bees[best]
		_, cat := b.covCat(o)
		b.stats["carry cover: cover attacks"]++
		b.stats["carry cover: cover attacks by a bee "+cat]++
		o.act, o.dir, o.static, o.wanted = aAttack, b.dirTo(o.at, r), true, false
		o.seg, o.pri, o.idleL = sEarly, b.cfg.CarryPri, false
		o.held = "CARRY COVER: stuns a would-be robber of our carrier"
	}
}
