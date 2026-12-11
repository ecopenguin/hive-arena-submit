package nectarstable14

import (
	"math"
	"slices"
	"sort"
)

// omega: the share of a field's regrowth a side banks when the field is d
// steps from its nearest hand-in hex
func (b *Bot) omega(d int) float64 {
	switch {
	case d == 0:
		return b.cfg.OmegaRoot
	case d >= int(inf):
		return 0
	}
	return b.cfg.OmegaTrip * math.Max(0, 1-float64(d)/b.cfg.OmegaRange)
}

// ticksLeft: regrowths still to come that can be used
func (b *Bot) ticksLeft() int {
	reg := int(b.rules.RegrowInterval)
	if reg == 0 {
		return 0
	}
	return max(0, (b.maxTurn-1)/reg-b.turn/reg)
}

func (b *Bot) denyW() float64 {
	return b.cfg.Deny / float64(max(1, b.players-1))
}

// growth: what a flower of regrowth far in the future is worth against a
// flower now. Early, a flower now buys a bee that brings in more: the
// long run counts for less until the map's fresh flowers are shared out.
func (b *Bot) growth() float64 {
	cfg := &b.cfg
	if b.turn >= cfg.GrowEnd {
		return 1
	}
	if b.turn <= cfg.GrowStart {
		return cfg.GrowMin
	}
	return cfg.GrowMin + (1-cfg.GrowMin)*float64(b.turn-cfg.GrowStart)/float64(cfg.GrowEnd-cfg.GrowStart)
}

// contact: how likely a flower on hex c has one of their bees next to it:
// 1 with a bee there now, falling off with the heat
func (b *Bot) contact(c int32) float64 {
	return math.Min(1.5, math.Max(0, (b.heatAt(c)-0.45)*2.5))
}

func (b *Bot) vuln(stock int) float64 {
	switch {
	case stock <= 1:
		return 1
	case stock == 2:
		return b.cfg.Vuln2
	case stock == 3:
		return b.cfg.Vuln3
	}
	return 0.02
}

// evalFields: what every field is worth this turn, to us and to them
func (b *Bot) evalFields() {
	cfg := &b.cfg
	if iv := int(b.rules.RegrowInterval); iv > 0 && b.turn%iv == 0 && b.ticksLeft() > 0 && b.ownMode() {
		// stats only: fields of our half full on a regrowth turn (PlugOwnHalf)
		for i := range b.fields {
			if f := &b.fields[i]; f.alive && f.stock >= int(b.rules.FieldFlowers) && b.ownHalfIn()[f.hex] {
				b.stats["plug: regrowths lost on our half"]++
				b.tracef("t%d LOST regrowth %s dh %d\n", b.turn, b.hexName(f.hex), f.dh)
				if b.turn >= 100 {
					b.stats["plug: regrowths lost on our half from turn 100"]++
				}
			}
		}
	}
	if b.turn == 450 && b.ownMode() {
		// stats only: fields of our half dead by turn 450 (PlugOwnHalf)
		for i := range b.fields {
			if f := &b.fields[i]; !f.alive && b.ownHalfIn()[f.hex] {
				b.stats["plug: fields of our half dead at turn 450"]++
			}
		}
	}
	if cfg.EcoFullBees > 0 {
		for i := range b.fields {
			if f := &b.fields[i]; f.alive && f.stock >= int(b.rules.FieldFlowers) {
				f.fullFor++
			} else {
				f.fullFor = 0
			}
		}
	}
	ticks := float64(b.ticksLeft())
	deny := b.denyW()
	reg := float64(max(1, int(b.rules.RegrowInterval)))
	haz, rob := b.hazRate(), b.robRate()
	grow := b.growth()
	guard := 0.0
	if cfg.GuardHaz > 0 {
		guard = b.guardRate()
		if cfg.GuardGrow > 0 && cfg.GrowEnd > cfg.GrowStart {
			// early, a bee-turn spent collecting buys more than a field kept
			g := float64(b.turn-cfg.GrowStart) / float64(cfg.GrowEnd-cfg.GrowStart)
			guard *= math.Pow(math.Min(1, math.Max(0, g)), cfg.GuardGrow)
		}
	}
	for i := range b.fields {
		f := &b.fields[i]
		// a field under a hive or a wall is out of the game (for as long as
		// the wall stands): nobody can stand on it
		k := b.ent[f.hex].kind
		f.alive = f.stock > 0 && k != eHive && k != eWall
		f.claims, f.holder, f.queued = 0, -1, 0
		f.onHarv = false
		f.pool = 0
		f.occ = 0
		if e := b.ent[f.hex]; e.kind == eBee {
			if int(e.owner) == b.me {
				f.occ = 1
			} else {
				f.occ = 2
				if f.enemyOn != b.turn-1 {
					f.enemyFor = 0
					f.grabCared = f.cared
				}
				f.enemyFor++
				if f.enemyFor == 3 && f.grabCared && f.alive {
					// one of their bees has come to stand on a field of ours, and stays
					b.grabbed++
					b.stats["fields they stood on"]++
				}
				f.enemyOn = b.turn
			}
		}
		// out of sight, a field last seen under one of their bees is taken to
		// be under it still, for a while
		if f.occ == 0 && !f.seenNow && f.seen > 0 && f.enemyOn == f.seen && b.turn-f.seen < 40 {
			f.occ = 2
		}
		if f.gExp {
			// what their bee next to it did since last turn
			f.gExp = false
			if f.seenNow && !(cfg.GuardFair && f.occ == 1) {
				b.gExpo++
				if f.occ == 2 {
					b.gEnter++
					b.stats["one-flower fields they stepped onto"]++
				}
			}
		}
		f.near, f.stake = 0, 0
		if !f.alive {
			f.cared = false
			continue
		}
		f.root = b.handIn(f.hex)
		f.eroot = b.nextToEnemyHive(f.hex)
		f.dh, f.de = int(b.home[f.hex]), int(b.ehome[f.hex])
		if f.root {
			f.dh = 0
		}
		if f.eroot {
			f.de = 0
		}
		f.heat = b.heatAt(f.hex)
		f.wUs = grow * ticks * b.omega(f.dh)
		f.wThem = grow * ticks * b.omega(f.de)
		// what they are seen to do under this heat: the chance a turn that
		// they take a flower here
		f.hz = math.Min(1, haz*f.heat)
		raid := int(inf)
		if cfg.GuardHaz > 0 && f.occ != 2 {
			// one of their empty bees on the move within a few steps: the
			// chance a turn that it steps onto the field
			if raid = int(b.raid[f.hex]); raid >= 1 && raid <= cfg.GuardRange {
				f.near = math.Min(1, guard*math.Pow(cfg.GuardFall, float64(raid-1)))
			}
		}
		// loose flowers go to the nearer side, and to the side that takes them
		switch {
		case f.de >= int(inf):
			f.es = 0
		case f.dh >= int(inf):
			f.es = 1
		default:
			f.es = math.Min(1, math.Max(0, 0.5+float64(f.dh-f.de)/(2*cfg.ShareRange)))
		}
		f.es = math.Min(1, f.es+math.Min(0.5, cfg.EsHaz*f.hz))
		if cfg.EcoSafe && b.plugUp && ((b.ecoIn != nil && b.ecoIn[f.hex] && b.ecoOn()) || (b.ownMode() && b.ownHalfIn()[f.hex])) {
			// EcoSafe: behind the standing plug the field is ours alone: their
			// bees count from beyond it only through our pluggers
			f.es, f.hz, f.near, f.de, f.wThem = 0, 0, 0, int(inf), 0
			if f.eroot {
				f.eroot = false
			}
		}
		back := float64(min(f.dh, 12))
		f.pSafe = math.Exp(-rob * b.contact(f.hex) * (2 + 0.3*back))
		if cfg.EcoSafe && f.de >= int(inf) && b.plugUp && ((b.ecoIn != nil && b.ecoIn[f.hex]) || (b.ownMode() && b.ownHalfIn()[f.hex])) {
			f.pSafe = 1 // EcoSafe
		}
		f.keep = cfg.Keep
		if cfg.KeepLate > 0 && b.turn >= cfg.KeepFrom && b.preMap == nil && (cfg.KeepLateHeat <= 0 || f.heat < cfg.KeepLateHeat) {
			f.keep = cfg.KeepLate
		}
		if f.pSafe+deny*f.wThem-f.wUs > cfg.KillMargin || ticks == 0 {
			f.keep = 0
		}
		if cfg.EcoKeep && ticks > 0 && ((b.ecoIn != nil && b.ecoIn[f.hex] && b.ecoOn()) || (b.ownMode() && b.ownHalfIn()[f.hex])) {
			// our half, plugged: no field dies before the last regrowth (also
			// with PlugOwnHalf, Eco off: 1044319 vs hei16, two fields of ours
			// by the plug emptied by turn 450 as if their bees threatened them)
			f.keep = max(f.keep, 1)
		}
		// Standing on a field keeps it: nobody else can collect there or
		// stand there. What that is worth a turn: the chance that they
		// take its last flowers (counted: hz) or come to stand on it (by
		// the heat), times what the field is worth to us and what it
		// would be worth to them.
		loose := float64(max(0, f.stock-1))
		f.cared = f.keep > 0
		f.protect, f.deny = 0, 0
		grab := math.Min(1, b.grabRate()*f.heat)
		if f.keep > 0 {
			stake := f.wUs + 1
			if f.root {
				// next to our hive the bee on it collects the loose flowers as well
				stake += loose * (1 - f.es)
			}
			f.protect = (f.hz*b.vuln(f.stock) + grab + f.near*b.vuln(f.stock)) * stake
			f.stake = stake
			f.gExp = raid == 1 && f.occ == 0 && f.stock == 1 && f.seenNow
			if f.near > 0 {
				b.tracef("t%d field %s (%d) their bee %d steps off: %.2f a turn, at stake %.1f\n", b.turn, b.hexName(f.hex), f.stock, raid, f.near, stake)
			}
			if f.occ != 1 {
				b.expo += f.heat
				if f.stock <= cfg.HazLow {
					b.expoLow += f.heat
				}
			}
		}
		their := f.wThem + loose
		// what they lose with our bee on it is spread over the rest of the game
		f.deny = cfg.DenyW * deny * f.es * their / math.Max(cfg.DenyHorizon, float64(b.maxTurn-b.turn))
		if cfg.CoRoot > 0 && f.root && f.eroot && f.occ != 2 {
			// between our hive and theirs: whoever stands on it keeps it (CoRoot)
			f.deny = math.Max(f.deny, cfg.DenyW*deny*their/cfg.CoRoot)
		}
		_ = reg
		f.holdVal = f.protect + f.deny
		if f.root {
			f.holdVal += cfg.RootBias
		}
	}
}

// guardStats: the counted guard numbers, for the bench
func (b *Bot) guardStats() {
	if b.cfg.GuardHaz <= 0 {
		return
	}
	b.stats["exposed turns"] = int(b.gExpo)
	if b.turn == 250 {
		b.stats["exposed turns by 250"] = int(b.gExpo)
		b.stats["stepped onto by 250"] = int(b.gEnter)
	}
}

// sealKeeps (SealKeep): a loaded bee of ours at its post on a hex of the
// seal (last turn's: the seal is reckoned after the reflexes)
func (b *Bot) sealKeeps(be *bee) bool {
	if b.cfg.PlugKeep && b.plugUp && b.split != nil && be.mem.task == tRob && be.mem.thex == be.at && slices.Contains(b.split.plug, be.at) {
		return true // PlugKeep: a plugger with a flower keeps the plug
	}
	if !b.cfg.SealKeep || be.mem.task != tRob || be.mem.thex != be.at {
		return false
	}
	if !slices.Contains(b.sealHexes, be.at) {
		return false
	}
	if k := b.cfg.SealKeepNear; k > 0 {
		// only while one of their bees is near enough to come through
		for _, e := range b.ebees {
			if b.hexDist(e, be.at) <= k {
				return true
			}
		}
		return false
	}
	return true
}

// sealHold: the loaded seal bee stays at its post (kept for it: assign
// marks the post of a done tRob bee taken) and attacks a loaded bee of
// theirs next to it, the one nearest its home first (they lose the
// flower: a loaded bee cannot take it)
func (b *Bot) sealHold(be *bee) {
	be.task, be.thex, be.act, be.static = tRob, be.at, aStay, true
	b.stats["seal: loaded bee kept its post"]++
	be.held = "SEAL KEEP: stays on its post with the flower"
	best, bestD := int8(-1), 0.0
	for d, n := range b.nb[be.at] {
		if n < 0 {
			continue
		}
		if e := b.ent[n]; e.kind == eBee && int(e.owner) != b.me && e.flower {
			if b.cfg.OneThief && b.aimed[n] {
				continue
			}
			v := b.cfg.StealPri
			if b.nextToEnemyHive(n) {
				v = b.cfg.StealHive
			}
			if v > bestD {
				best, bestD = int8(d), v
			}
		}
	}
	if best >= 0 {
		b.aimed[b.nb[be.at][best]] = true
		be.act, be.dir = aAttack, best
		be.seg, be.pri = sEarly, bestD
		b.stats["seal: loaded bee attacks a loaded one"]++
		be.held = "SEAL KEEP: stays on its post with the flower, attacks a loaded bee of theirs"
	}
}

// sealRelays (SealKeep, SealRelay): an empty bee of ours with nothing to
// do next to a loaded seal bee of ours takes its flower: an attack last in
// the turn, after the seal bee's own order (relay.go: the stun lasts only
// the rest of the turn); next turn it walks the flower home
func (b *Bot) sealRelays() {
	if !b.cfg.SealKeep || !b.cfg.SealRelay {
		return
	}
	for i := range b.bees {
		be := &b.bees[i]
		if be.act != aStay || be.flower || (be.task != tIdle && be.task != tHarvest) {
			continue
		}
		for d, n := range b.nb[be.at] {
			if n < 0 || b.aimed[n] || b.beeAt[n] < 0 {
				continue
			}
			o := &b.bees[b.beeAt[n]]
			if !o.flower || o.task != tRob || o.thex != n || !slices.Contains(b.sealHexes, n) {
				continue
			}
			b.aimed[n] = true
			be.act, be.dir = aAttack, int8(d)
			be.seg, be.pri = sLate, 10
			b.stats["seal: relay attacks on a loaded seal bee"]++
			be.held = "SEAL RELAY: takes the seal bee's flower"
			break
		}
	}
}

// reflex: what needs no weighing. A bee with a flower next to our hive
// hands it in; an empty bee next to one of their bees with a flower
// attacks it (half a chance to take the flower), first thing in the turn.
func (b *Bot) reflex() {
	if len(b.aimed) != b.N {
		b.aimed = make([]bool, b.N)
	}
	clear(b.aimed)
	b.hiveAfter = false
	b.raidCount()
	for i := range b.bees {
		be := &b.bees[i]
		be.fi = -1
		be.thex = -1
		threat := b.adjE[be.at] > 0
		if be.flower {
			if b.raiderCamp(i) {
				continue // PlugOwnHalf: a loaded raider stays out, on a field of theirs
			}
			be.task, be.done = tHome, true
			if b.handIn(be.at) {
				be.act, be.static = aDeliver, true
				if threat {
					be.seg, be.pri = sEarly, b.cfg.HandInPri
				}
			} else if b.sealKeeps(be) {
				b.sealHold(be)
			}
			continue
		}
		if b.cfg.BuildNoSteal && be.mem.task == tBuild && be.mem.thex == b.site && b.site >= 0 {
			continue // the builder on its way: a flower taken sends it home
		}
		if b.raiderOut(i) {
			continue // PlugOwnHalf: a raider strips their fields; a flower stolen and it could not
		}
		// an enemy bee with a flower next to us: the one nearest its home first
		best, bestD := int8(-1), 0.0
		for d, n := range b.nb[be.at] {
			if n < 0 {
				continue
			}
			if e := b.ent[n]; e.kind == eBee && int(e.owner) != b.me && e.flower {
				if b.cfg.OneThief && b.aimed[n] {
					continue // another bee of ours attacks it this turn
				}
				v := b.cfg.StealPri
				if b.nextToEnemyHive(n) {
					v = b.cfg.StealHive
				} else if b.cfg.StealKill > 0 && b.stealCost(n) >= 1 {
					continue // emptied, it collects again on a field of ours
				} else if b.raidSpare(n) {
					continue // a raider of ours' side: emptied, it kills a field
				}
				if v > bestD {
					best, bestD = int8(d), v
				}
			}
		}
		if best >= 0 {
			b.aimed[b.nb[be.at][best]] = true
			be.act, be.dir, be.static = aAttack, best, true
			be.seg, be.pri = sEarly, bestD
			be.task, be.done = be.mem.task, true
			be.thex = be.mem.thex
			b.stats["steal tries"]++
		}
	}
}

// harvestRate: flowers a turn of bee bi going to collect on field fi and
// bringing the flower home. leave: what the field it stands on now loses a
// turn with nobody on it.
func (b *Bot) harvestRate(bi, fi int, leave float64) (float64, bool) {
	f := &b.fields[fi]
	be := &b.bees[bi]
	if !f.alive || f.occ == 2 {
		return 0, false
	}
	on := be.at == f.hex
	// (QueueOn: a bee of ours on it not yet given its task will take a
	// flower first; else it holds the field, and this option goes stale)
	ahead := 0
	if f.occ == 1 && !on {
		if !b.cfg.QueueOn {
			return 0, false
		}
		if !f.onHarv {
			ahead = 1
		}
	}
	if f.holder >= 0 && f.holder != bi {
		return 0, false
	}
	avail := f.stock - f.keep - f.claims - ahead
	if avail <= 0 {
		return 0, false
	}
	if f.pool > 0 && (bi >= len(b.poolW) || !b.poolW[bi]) && float64(avail)-f.pool < 0.5 {
		// the bees working the fields near the hive take these (PoolH)
		return 0, false
	}
	tgo := int(b.fieldDist(fi)[be.at])
	if tgo >= int(inf) {
		return 0, false
	}
	walk := 1e9
	if f.dh < int(inf) {
		walk = float64(tgo + 2 + f.dh + 2*(f.queued+ahead))
	}
	if b.siteETA < int(inf) && b.siteNeed <= 0 {
		// the hive about to go up takes the flower too (SiteHome)
		if ds := int(b.siteDist[f.hex]); ds < int(inf) {
			walk = math.Min(walk, float64(max(tgo+ds, b.siteETA)+1+2*(f.queued+ahead)))
		}
	}
	// with a relayer next to the field, the collector need not walk (Relay)
	rh, fdur := b.relayPace(bi, fi, tgo, walk)
	relay := rh >= 0
	if fdur >= 1e9 || b.turn+int(math.Ceil(fdur)) >= b.maxTurn {
		return 0, false
	}
	deny := b.denyW()
	// banked with pSafe; robbed, it is theirs
	val := f.pSafe - (1-f.pSafe)*deny*b.cfg.RobCost + b.cfg.HarvestDeny*deny*f.es*b.cfg.EnemyBank
	if f.keep == 0 {
		// a field being emptied: its last flower ends their stream (and ours)
		val += (deny*f.wThem - f.wUs) / float64(f.stock-f.claims)
	}
	if f.keep > 0 && f.stock-f.claims == int(b.rules.FieldFlowers) && b.ticksLeft() > 0 {
		// a full field does not regrow: the first flower taken starts it
		val += b.growth() * b.omega(f.dh)
	}
	if b.cfg.EcoTap > 0 && f.stock-f.claims == int(b.rules.FieldFlowers) && b.ticksLeft() > 0 && (b.ecoOn() || (b.cfg.EcoTapOff && b.players == 2 && b.plugged() && b.plugUp)) {
		// the sealed half (Eco): every turn a field stays full loses its
		// regrowth, however far it is
		val += b.ecoTap()
	}
	if val <= 0 {
		return 0, false
	}
	// a field far away, among their bees, may not be there to take on arrival
	val *= math.Exp(-float64(tgo) * (b.cfg.Churn0 + b.cfg.Churn1*f.heat))
	r := val / fdur
	switch {
	case on && (f.root || relay):
		// collecting next to our hive is standing on the field as well
		r += f.holdVal
	case on:
		// the trip home leaves the field alone, with one flower less
		if f.keep > 0 {
			r -= (f.hz*b.vuln(f.stock-1) + math.Min(1, b.grabRate()*f.heat) + f.near*b.vuln(f.stock-1)) * (f.wUs + 1) * float64(2*f.dh+1) / fdur
		}
	default:
		r -= leave
	}
	return r, r > 0
}

// holdRate: flowers a turn of bee bi standing on field fi
func (b *Bot) holdRate(bi, fi int) (float64, bool) {
	f := &b.fields[fi]
	be := &b.bees[bi]
	if !f.alive || f.occ == 2 || f.holdVal <= 0 {
		return 0, false
	}
	if f.occ == 1 && be.at != f.hex {
		return 0, false
	}
	if f.holder >= 0 && f.holder != bi {
		return 0, false
	}
	tgo := int(b.fieldDist(fi)[be.at])
	if tgo >= int(inf) {
		return 0, false
	}
	h := b.cfg.HoldHorizon
	// (with one of their bees near it, it may be theirs before the bee arrives)
	return f.holdVal * h / (h + float64(tgo)) * math.Exp(-float64(tgo)*(b.cfg.Churn0+b.cfg.Churn1*f.heat+f.near)), true
}

type option struct {
	task uint8
	fi   int
	hex  int32
	rate float64
}

// best: the best option of bee bi, with what the others have taken so far
func (b *Bot) best(bi int) option {
	be := &b.bees[bi]
	o := option{task: tIdle, fi: -1, hex: -1}
	stick := 1 + b.cfg.Stick
	// what the field under the bee loses a turn when the bee walks off
	leave := 0.0
	if id := b.fieldID[be.at]; id >= 0 && b.fields[id].alive {
		leave = b.fields[id].protect
	}
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || b.offHalf(f.hex) || (b.cfg.EcoStayIn && b.ecoIn != nil && b.ecoOn() && !b.ecoIn[f.hex]) {
			continue
		}
		home := 1.0
		if b.cfg.HomeHive > 0 && b.homeOff(bi, fi) {
			home = 1 - b.cfg.HomeHive
		}
		if r, ok := b.harvestRate(bi, fi, leave); ok {
			if be.mem.task == tHarvest && be.mem.thex == f.hex {
				r *= stick
			}
			r *= home
			if r > o.rate {
				o = option{tHarvest, fi, f.hex, r}
			}
		}
		if r, ok := b.holdRate(bi, fi); ok {
			if be.at != f.hex {
				r -= leave
			}
			if be.mem.task == tHold && be.mem.thex == f.hex {
				r *= stick
			}
			r *= home
			if r > o.rate {
				o = option{tHold, fi, f.hex, r}
			}
		}
	}
	if b.site >= 0 && b.siteDist != nil && !b.siteTaken && !(b.openBeesOn() && b.openBees() < b.cfg.OpenBees) && !b.onCoRoot(bi) && !b.onPlug(bi) {
		// the builder: the bee already on its way, else the nearest one
		// once the flowers will be there soon after it arrives
		was := be.mem.task == tBuild && be.mem.thex == b.site
		own := 0.0
		if b.cfg.BuildOwn && !was {
			// its share of what our bees bring in
			own = b.income / float64(max(1, len(b.bees)))
		}
		if d := int(b.siteDist[be.at]); d < int(inf) && (was || (d <= b.siteNear && (b.canAffordWithout(d+b.cfg.BuildWait+b.siteRace(), own) || b.splitGo()))) {
			r := (b.siteNet + 22) / float64(d+2)
			if was {
				r *= 3
			}
			r = b.splitWait(bi, r)
			if r > o.rate {
				o = option{tBuild, -1, b.site, r}
			}
		}
	}
	for k := range b.posts {
		p := &b.posts[k]
		if p.taken || (b.offHalf(p.hex) && !p.raid) {
			continue
		}
		if o := b.beeAt[p.hex]; o >= 0 && int(o) != bi && !(b.cfg.SealPass && b.bees[o].flower && slices.Contains(b.sealHexes, p.hex)) {
			continue // (SealPass: a loaded seal bee waits there for a bee to take its place)
		}
		d := int(p.dist[be.at])
		if d >= int(inf) {
			continue
		}
		h := b.cfg.HoldHorizon
		r := p.val*h/(h+float64(d))*math.Exp(-float64(d)*b.cfg.Churn0) - leave
		if be.mem.task == tRob && be.mem.thex == p.hex {
			r *= stick
		}
		if r > o.rate {
			o = option{tRob, -2 - k, p.hex, r}
		}
	}
	for k := range b.breaks {
		if b.offHalf(b.breaks[k].hex) {
			continue
		}
		if r, ok := b.breakRate(bi, k, leave); ok {
			if be.mem.task == tBreak && be.mem.thex == b.breaks[k].hex {
				r *= stick
			}
			if r > o.rate {
				o = option{tBreak, breakFi - k, b.breaks[k].hex, r}
			}
		}
	}
	if o.task == tIdle && !b.mapKnown {
		if h := b.frontier(be.at); h >= 0 {
			o = option{tExplore, -1, h, 0.001}
		}
	}
	return o
}

// assign: the bees take their options in order of worth: the bee with the
// best option on the map takes it, the others reckon again with what is
// left.
func (b *Bot) assign() {
	b.homeHives()
	b.siteTaken = false
	b.siteETA = b.siteSoon()
	b.siteNeed = 0
	if b.cfg.SiteHomeShort && b.siteETA < int(inf) {
		// the flowers the hive still needs come home first (SiteHomeShort)
		b.siteNeed = int(b.rules.HiveCost) - b.bank
		for i := range b.bees {
			if b.bees[i].flower {
				b.siteNeed--
			}
		}
	}
	// the hive is built by the nearest bee that is free to go
	b.siteNear = int(inf)
	if b.site >= 0 && b.siteDist != nil {
		for i := range b.bees {
			if !b.bees[i].done && !b.onCoRoot(i) && !b.onPlug(i) {
				b.siteNear = min(b.siteNear, int(b.siteDist[b.bees[i].at]))
			}
		}
	}
	// a bee walking its flower home from a field near a hive comes back
	// to it: the field is not free in the meantime (else another bee
	// turns towards it every time it steps off, and away when it is back)
	if b.cfg.TripClaim > 0 {
		for i := range b.bees {
			be := &b.bees[i]
			if !be.flower || be.mem.trip < 0 {
				continue
			}
			f := &b.fields[be.mem.trip]
			if f.alive && f.occ == 0 && f.holder < 0 && f.dh <= b.cfg.TripClaim {
				f.holder = i
				f.claims++
			}
		}
	}
	if b.cfg.PoolH > 0 && (b.cfg.PoolOpen <= 0 || len(b.hives) <= b.cfg.PoolOpen) {
		b.poolClaims()
	}
	// a bee at its post that attacks this turn keeps the post
	for i := range b.bees {
		if be := &b.bees[i]; be.done && be.task == tRob {
			for k := range b.posts {
				if b.posts[k].hex == be.thex {
					b.posts[k].taken = true
				}
			}
		}
	}
	open := 0
	for i := range b.bees {
		if !b.bees[i].done {
			open++
		}
	}
	opts := make([]option, len(b.bees))
	fresh := make([]bool, len(b.bees))
	for open > 0 {
		top := -1
		for i := range b.bees {
			if b.bees[i].done {
				continue
			}
			if !fresh[i] {
				opts[i] = b.best(i)
				fresh[i] = true
			}
			if top < 0 || opts[i].rate > opts[top].rate {
				top = i
			}
		}
		be := &b.bees[top]
		o := opts[top]
		if m := be.mem; !be.flower && m.task == tHarvest && o.task == tHarvest && m.thex >= 0 && m.thex != o.hex && be.at != m.thex {
			b.stats["harvest target switches"]++
			if b.turn < 100 {
				b.stats["harvest target switches before 100"]++
			}
		}
		be.task, be.thex, be.fi, be.rate, be.done = o.task, o.hex, o.fi, o.rate, true
		open--
		if b.relStand[be.at] == int16(top) && o.task != tIdle && o.hex != be.at {
			// a relayer that walks off relays nothing: the collects that
			// counted on it are stale (Relay)
			b.relStand[be.at] = -1
			for i := range b.bees {
				if !b.bees[i].done && fresh[i] && opts[i].task == tHarvest && b.hexDist(b.fields[opts[i].fi].hex, be.at) == 1 {
					fresh[i] = false
				}
			}
		}
		switch o.task {
		case tHarvest:
			f := &b.fields[o.fi]
			if rh := b.relayBook(top, o.fi); rh >= 0 {
				// the options of the others that counted on this relayer are stale
				for i := range b.bees {
					if !b.bees[i].done && fresh[i] && opts[i].task == tHarvest && b.hexDist(b.fields[opts[i].fi].hex, rh) == 1 {
						fresh[i] = false
					}
				}
			}
			f.claims++
			if b.siteNeed > 0 {
				// a trip home: once enough are, the others count on the new hive
				b.siteNeed--
				if b.siteNeed == 0 {
					for i := range b.bees {
						if !b.bees[i].done && fresh[i] && opts[i].task == tHarvest {
							fresh[i] = false
						}
					}
				}
			}
			if f.root || (be.at == f.hex && !b.cfg.QueueOn) || (b.cfg.ShuttleHold && b.cfg.TripClaim > 0 && f.dh <= b.cfg.TripClaim && !(b.cfg.ShuttleOpen && b.openBuilt)) {
				f.holder = top
			} else if be.at == f.hex {
				// collects and leaves: the others queue behind it (QueueOn)
				f.onHarv = true
				f.queued++
			} else {
				f.queued++
			}
		case tHold:
			b.fields[o.fi].holder = top
		case tBuild:
			b.siteTaken = true
		case tRob:
			b.posts[-2-o.fi].taken = true
			if b.posts[-2-o.fi].raid {
				be.mem.raider = true // PlugOwnHalf: a raider from now on
			}
			be.fi = -1
		case tBreak:
			b.breaks[breakFi-o.fi].taken = true
			be.fi = -1
		}
		// the others' options that touched the same thing are stale
		for i := range b.bees {
			if !b.bees[i].done && fresh[i] {
				if (o.fi != -1 && opts[i].fi == o.fi) || (o.task == tBuild && opts[i].task == tBuild) {
					fresh[i] = false
				}
			}
		}
	}
	for i := range b.bees {
		if be := &b.bees[i]; be.task == tHold && be.fi >= 0 && b.fields[be.fi].near > 0 {
			b.stats["bee-turns standing against a bee near"]++
			switch {
			case b.turn < 120:
				b.stats["bee-turns standing against a bee near (before turn 120)"]++
			case b.turn < 250:
				b.stats["bee-turns standing against a bee near (turns 120-249)"]++
			}
		}
	}
	if b.tracing() {
		for i := range b.bees {
			be := &b.bees[i]
			fl := ' '
			if be.flower {
				fl = '*'
			}
			k := byte('-')
			if be.task == tRob {
				for j := range b.posts {
					if b.posts[j].hex == be.thex {
						k = b.posts[j].kind
					}
				}
			}
			b.tracef("t%d bee %s%c %s %s rate %.3f #%d at:%c to:%c post:%c\n", b.turn, b.hexName(be.at), fl, taskNames[be.task], b.hexName(be.thex), be.rate, be.mem.tid, b.traceSide(be.at), b.traceSide(be.thex), k)
		}
	}
}

// act: each bee's order for the turn, from its task
func (b *Bot) act() {
	for i := range b.bees {
		be := &b.bees[i]
		if be.act != aStay {
			continue
		}
		threat := b.adjE[be.at] > 0
		switch be.task {
		case tHome:
			be.act, be.goal = aMove, -1
			be.pri = 4
			if threat {
				be.seg = sEarly
				if b.cfg.HomePri > 0 {
					be.pri = b.cfg.HomePri
				}
			}
		case tHarvest:
			f := &b.fields[be.fi]
			if be.at != f.hex {
				be.act, be.goal = aMove, f.hex
				be.pri = 2 + be.rate
				break
			}
			if f.stock > f.keep {
				be.act, be.static = aForage, true
				if threat {
					// after their attacks: a stunned bee collects nothing, and has nothing to lose
					be.seg, be.pri = sLate, 5
					if b.cfg.ForageLast {
						be.pri = 11
					}
				}
			} else {
				be.static = true
			}
		case tHold:
			if be.at != be.thex {
				be.act, be.goal = aMove, be.thex
				be.pri = 1 + be.rate
				if be.fi >= 0 && b.fields[be.fi].near > 0 && b.hexDist(be.at, be.thex) == 1 {
					// one of their bees may step onto it this turn: first thing
					be.seg, be.pri = sEarly, b.cfg.GuardPri
				}
			} else {
				be.static = true
			}
		case tBuild:
			if be.at != be.thex {
				be.act, be.goal = aMove, be.thex
				be.pri = 3
			} else if b.bank+b.handInsNow() >= int(b.rules.HiveCost) {
				be.act, be.static = aHive, true
				if b.bank < int(b.rules.HiveCost) {
					// after the hand-ins of this turn (HiveNow: orderList puts
					// it last of the normal orders, not behind their attacks;
					// a hive paid for already keeps its place)
					b.hiveAfter = true
					b.stats["hives built on the turn of the last flower"]++
				}
				b.pendHive = be.at
				b.bank -= int(b.rules.HiveCost)
				b.stats["hives built"]++
				b.walkBuiltStats(be.at)
			} else {
				be.static = true
				b.stats["builder turns waiting on the site"]++
			}
		case tRob:
			if be.at != be.thex {
				be.act, be.goal = aMove, be.thex
				be.pri = 1 + be.rate
			} else {
				be.static = true
				if b.raidStrip(be) {
					// PlugRaidStrip: the raider takes the flowers first
					be.act, be.fi = aForage, int(b.fieldID[be.at])
					b.stats["raid: flowers taken"]++
				} else if b.plugForage(be) {
					// PlugForage: the plug bee collects on its hex without leaving it
					be.act, be.fi = aForage, int(b.fieldID[be.at])
					b.stats["plug: flowers collected on the plug (PlugForage)"]++
				}
			}
		case tExplore:
			be.act, be.goal = aMove, be.thex
		case tBreak:
			if d := b.dirTo(be.at, be.thex); d >= 0 {
				be.act, be.dir, be.static = aAttack, d, true
				b.hit = append(b.hit, be.thex)
				b.stats["wall break attacks"]++
			} else {
				be.act, be.goal = aMove, be.thex
				be.pri = 1 + be.rate
			}
		default:
			// nothing to do: off the hexes next to our hives, where bees hand in
			if b.handIn(be.at) && b.terr[be.at] != tField {
				if h := b.parking(be.at); h >= 0 {
					be.act, be.goal = aMove, h
					break
				}
			}
			be.static = true
		}
	}
}

// parking: a hex near c that is not next to one of our hives
func (b *Bot) parking(c int32) int32 {
	best, bd := int32(-1), 1<<30
	for i := range b.N {
		if !b.pass[i] || b.terr[i] == tField || b.handIn(int32(i)) || b.ent[i].kind != eNone {
			continue
		}
		if d := b.hexDist(c, int32(i)); d < bd && d <= 3 {
			best, bd = int32(i), d
		}
	}
	return best
}

// frontier: the nearest hex not seen yet (unknown map)
func (b *Bot) frontier(c int32) int32 {
	best, bd := int32(-1), 1<<30
	for i := range b.N {
		if b.terr[i] != tUnknown {
			continue
		}
		// only ground next to ground we know and can reach
		near := false
		for _, n := range b.nb[i] {
			if n >= 0 && (b.terr[n] == tEmpty || b.terr[n] == tField) && b.home[n] < inf {
				near = true
			}
		}
		if !near {
			continue
		}
		if d := b.hexDist(c, int32(i)); d < bd {
			best, bd = int32(i), d
		}
	}
	return best
}

// idleAttacks: a bee that stays where it is and has no order attacks a bee
// of theirs next to it: last thing in the turn when that bee stands on
// flowers it may collect this turn (the flower is then ours half the
// time), else first thing (a stunned bee does nothing this turn).
func (b *Bot) idleAttacks() {
	if !b.cfg.IdleAttack {
		return
	}
	for i := range b.bees {
		be := &b.bees[i]
		if be.act != aStay || b.adjE[be.at] == 0 {
			continue
		}
		best, v, late := b.idleChoice(be)
		if best < 0 {
			continue
		}
		be.act, be.dir = aAttack, best
		switch {
		case late:
			be.seg, be.pri = sLate, 9
			be.idleL = true
		case b.cfg.CoverStun && v == 3 && !b.ent[b.nb[be.at][best]].flower:
			// a cover stun on a would-be robber of a collect (cover.go)
			be.seg, be.pri = sEarly, b.cfg.CoverPri
			b.stats["cover: idle cover attacks"]++
		default:
			be.seg, be.pri = sEarly, 2
		}
		b.stats["idle attacks"]++
	}
}

// idleChoice: the bee of theirs next to bee be that its idle attack goes
// for (the direction, -1: none), by kind (4: a loaded bee of theirs, ours
// loaded too; 3: one next to a flower of ours; 2: one standing on flowers it
// may collect, attacked last; 1: any other)
func (b *Bot) idleChoice(be *bee) (best int8, bv float64, late bool) {
	best = -1
	for d, n := range b.nb[be.at] {
		if n < 0 {
			continue
		}
		e := b.ent[n]
		if e.kind != eBee || int(e.owner) == b.me {
			continue
		}
		if e.flower && b.raidSpare(n) {
			continue // StealRaid: its flower taken or lost, it kills a field
		}
		v, l := 1.0, false
		if id := b.fieldID[n]; id >= 0 && b.fields[id].stock > 0 && !e.flower {
			v, l = 2, true
		}
		// a bee of theirs next to a bee of ours that collects or carries: stun it first
		for _, m := range b.nb[n] {
			if m >= 0 && b.beeAt[m] >= 0 {
				o := &b.bees[b.beeAt[m]]
				if o.flower || o.act == aForage {
					if v < 3 {
						v, l = 3, false
					}
				}
			}
		}
		if be.flower && e.flower {
			// a loaded bee cannot take the flower, but they lose it
			v, l = 4, false
		}
		if v > bv {
			best, bv, late = int8(d), v, l
		}
	}
	return best, bv, late
}

// idleWorth: what the idle attack of bee i (empty) is worth this turn, in
// flowers (RelayFix 4): last thing on a bee of theirs standing on flowers,
// the counted chance that such an attack took a flower; first thing on a
// bee of theirs next to a flower of ours, the chance it is stunned before
// it robs (StunChance x robRate); a flower counts 1 + what they lose of it
func (b *Bot) idleWorth(i int) float64 {
	be := &b.bees[i]
	if !b.cfg.IdleAttack || b.adjE[be.at] == 0 || be.flower {
		return 0
	}
	d, v, late := b.idleChoice(be)
	if d < 0 {
		return 0
	}
	w := 1 + b.denyW()*b.cfg.RobCost
	switch {
	case late:
		return w * (b.idleGot + b.cfg.IdlePrior*b.cfg.IdleWeight) / (b.idleTries + b.cfg.IdleWeight)
	case v >= 3:
		stun := b.rules.StunChance
		if stun <= 0 {
			stun = 0.5
		}
		return w * stun * b.robRate()
	}
	return 0
}

// cv: a hex and what a post on it is worth, in flowers a turn
type cv struct {
	hex int32
	v   float64
}

// findPosts: the hexes where standing pays by what passes: their bees with
// flowers seen next to the hex, lately, a turn. A bee of ours there attacks
// them (reflex, idleAttacks): StealP of those flowers change sides.
func (b *Bot) findPosts() {
	for k := range b.posts {
		b.posts[k].taken = false
	}
	b.posts = b.posts[:0]
	cfg := &b.cfg
	if cfg.Rob <= 0 {
		return
	}
	rob := cfg.Rob
	if cfg.RobMulti > 0 && b.players > 2 {
		rob = cfg.RobMulti
	}
	if cfg.RobOpen > 0 && b.openCut() >= cfg.RobOpenCut {
		rob *= cfg.RobOpen
	}
	deny := b.denyW()
	per := 1 - cfg.PreyDecay
	var cs []cv
	plain := cfg.RobSpread >= 1 && cfg.RootPrey <= 0
	// passing: their flowers a turn on hex n: seen lately, or known to come
	// (a bee of theirs standing on a live field takes its regrowth)
	passing := func(n int32) float64 {
		r := float64(b.prey[n]) * per
		if cfg.RootPrey > 0 && b.rules.RegrowInterval > 0 {
			if id := b.fieldID[n]; id >= 0 && b.fields[id].alive && b.fields[id].occ == 2 {
				r = math.Max(r, cfg.RootPrey/float64(b.rules.RegrowInterval))
			}
		}
		return r
	}
	for i := range b.N {
		c := int32(i)
		if !b.pass[c] || b.wall[c] || b.terr[c] == tUnknown {
			continue
		}
		if e := b.ent[c]; e.kind == eBee && int(e.owner) != b.me {
			continue
		}
		seen := 0.0
		for _, n := range b.nb[c] {
			if n >= 0 {
				if plain {
					seen += float64(b.prey[n])
				} else {
					seen += passing(n) / per
				}
			}
		}
		if seen*per < 0.004 {
			continue
		}
		// a stolen flower: theirs lost, and ours if it gets home
		home := 0.0
		if d := b.home[c]; d < inf {
			home = math.Exp(-float64(d) * 0.08)
		}
		v := rob * seen * per * cfg.StealP * (deny*cfg.EnemyBank + home)
		cs = append(cs, cv{c, v})
	}
	sort.Slice(cs, func(i, j int) bool {
		if cs[i].v != cs[j].v {
			return cs[i].v > cs[j].v
		}
		return cs[i].hex < cs[j].hex
	})
	// spreadAt: the spread factor of hex n: RootSpread when a bee of theirs
	// standing on it is what passes there
	spreadAt := func(n int32) float64 {
		if cfg.RootSpread > 0 && cfg.RootPrey > 0 && b.rules.RegrowInterval > 0 {
			if id := b.fieldID[n]; id >= 0 && b.fields[id].alive && b.fields[id].occ == 2 &&
				cfg.RootPrey/float64(b.rules.RegrowInterval) > float64(b.prey[n])*per {
				return cfg.RootSpread
			}
		}
		return cfg.RobSpread
	}
	if !plain && cfg.RobSpread < 1 {
		cs = b.spreadPosts(cs, func(c int32) float64 {
			// what a post on c is worth, with the better posts chosen so far
			sum := 0.0
			for _, n := range b.nb[c] {
				if n >= 0 {
					sum += passing(n) * math.Pow(spreadAt(n), float64(b.cover[n]))
				}
			}
			home := 0.0
			if d := b.home[c]; d < inf {
				home = math.Exp(-float64(d) * 0.08)
			}
			return rob * sum * cfg.StealP * (deny*cfg.EnemyBank + home)
		})
	}
	if len(cs) > cfg.RobPosts {
		cs = cs[:cfg.RobPosts]
	}
	for k, c := range cs {
		for len(b.postDist) <= k {
			b.postDist = append(b.postDist, make([]int16, b.N))
		}
		b.bfs(b.postDist[k], []int32{c.hex}, nil)
		stable := 0.0
		if cfg.PostStable > 0 {
			// the flowers that pass because one of their bees stands on a
			// live field next to the post: they come as long as it lives
			all, st := 0.0, 0.0
			for _, n := range b.nb[c.hex] {
				if n < 0 {
					continue
				}
				p := passing(n)
				all += p
				if id := b.fieldID[n]; id >= 0 && b.fields[id].alive && b.fields[id].occ == 2 {
					st += p
				}
			}
			if all > 0 {
				stable = st / all
			}
		}
		b.posts = append(b.posts, post{hex: c.hex, val: c.v, stable: stable, dist: b.postDist[k], kind: 'r'})
	}
}

// spreadPosts: the posts in order of what each adds to the ones before it:
// the best post first; the flowers that pass a hex next to a post already
// chosen count less for the next ones (one bee takes the flower, a second
// one only makes that surer), so the posts spread over their bees.
func (b *Bot) spreadPosts(cs []cv, worth func(c int32) float64) []cv {
	if b.cover == nil {
		b.cover = make([]uint8, b.N)
	}
	for i := range b.cover {
		b.cover[i] = 0
	}
	out := cs[:0:0]
	used := make([]bool, len(cs))
	for len(out) < b.cfg.RobPosts {
		best, bv := -1, 0.0
		for k, c := range cs {
			if used[k] {
				continue
			}
			// cs is sorted by the full worth: nothing below the best so far can beat it
			if c.v <= bv {
				break
			}
			if v := worth(c.hex); v > bv {
				best, bv = k, v
			}
		}
		if best < 0 {
			break
		}
		used[best] = true
		out = append(out, cv{cs[best].hex, bv})
		for _, n := range b.nb[cs[best].hex] {
			if n >= 0 && b.cover[n] < 250 {
				b.cover[n]++
			}
		}
	}
	return out
}

// poolClaims (PoolH): the bees working the fields at most TripClaim steps
// from a hive, not next to one (those are collected standing on them), take what they will collect there over PoolH turns, a
// flower a trip of 2*dh+2 turns: their own field first, then the others
// near the hive, nearest to theirs first
func (b *Bot) poolClaims() {
	d := max(b.cfg.TripClaim, 1)
	b.poolW = append(b.poolW[:0], make([]bool, len(b.bees))...)
	for i := range b.bees {
		be := &b.bees[i]
		if be.mem == nil {
			continue
		}
		fi := -1
		if be.flower {
			fi = be.mem.trip
		} else if be.mem.task == tHarvest && be.mem.thex >= 0 {
			fi = int(b.fieldID[be.mem.thex])
		}
		if fi < 0 || b.fields[fi].dh > d || b.fields[fi].root {
			continue
		}
		b.poolW[i] = true
		w := &b.fields[fi]
		take := b.poolPut(fi, b.cfg.PoolH/float64(2*w.dh+2))
		for take > 0 {
			g, gd := -1, 0
			for k := range b.fields {
				f := &b.fields[k]
				if k == fi || !f.alive || f.root || f.dh > d || float64(f.stock-f.keep)-f.pool <= 0 {
					continue
				}
				if dd := b.hexDist(w.hex, f.hex); dd <= 2*d && (g < 0 || dd < gd) {
					g, gd = k, dd
				}
			}
			if g < 0 {
				break
			}
			take = b.poolPut(g, take)
		}
	}
}

// poolPut: up to take flowers of field fi to the pool; what did not fit
func (b *Bot) poolPut(fi int, take float64) float64 {
	f := &b.fields[fi]
	if !f.alive || f.root {
		return take
	}
	room := float64(f.stock-f.keep) - f.pool
	if room <= 0 {
		return take
	}
	x := math.Min(room, take)
	f.pool += x
	return take - x
}

// onCoRoot (BuildOffCoRoot): bee bi stands on a field next to a hive of
// ours and one of theirs with flowers on it
func (b *Bot) onCoRoot(bi int) bool {
	if !b.cfg.BuildOffCoRoot || bi >= len(b.bees) {
		return false
	}
	id := b.fieldID[b.bees[bi].at]
	if id < 0 {
		return false
	}
	f := &b.fields[id]
	return f.alive && f.root && f.eroot && f.stock > f.keep
}

// stealCost (StealKill): what a loaded bee of theirs at n, once our attack
// takes its flower, costs us by collecting again before it goes home, in
// flowers against the one we take: the field of ours it reaches soonest
// (StealFall a step beyond the first, within StealRange steps) loses a
// flower, or the field itself when it has one left (its stake). On map
// 970141 against hornet-stable2 a bee of theirs stood with its flower on
// our side for 100 turns; each time we took it, it emptied one of our
// fields (6 fields lost)
func (b *Bot) stealCost(n int32) float64 {
	cfg := &b.cfg
	worst := 0.0
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || f.occ == 1 || f.eroot || f.stock <= 0 {
			continue
		}
		d := int(b.fieldDist(fi)[n])
		if d > cfg.StealRange {
			continue
		}
		lose := 1.0
		if f.stock <= 1 && f.keep > 0 {
			lose = f.stake
		}
		if d > 1 {
			lose *= math.Pow(cfg.StealFall, float64(d-1))
		}
		worst = math.Max(worst, lose)
	}
	return cfg.StealKill * worst
}

// siteSoon (SiteHome): the turns until the planned hive goes up, when a
// bee of ours is on its way to build it and it is up within SiteHome
// turns (its walk, and the flowers still to come at the income of the
// last turns); else inf. On map 970176 against pathbot-stable15 two bees
// that had handed in walked to the fields far north on turns 51 and 54,
// with the hive due on turn 55 next to fields of 8
func (b *Bot) siteSoon() int {
	if b.cfg.SiteHome <= 0 || b.site < 0 || b.siteDist == nil {
		return int(inf)
	}
	if len(b.hives) > 1 && !b.cfg.SiteHomeAll {
		// later sites are contested more often: the build may slip
		return int(inf)
	}
	d := int(inf)
	for i := range b.bees {
		be := &b.bees[i]
		if be.mem.task == tBuild && be.mem.thex == b.site {
			d = min(d, int(b.siteDist[be.at]))
		}
	}
	if d >= int(inf) {
		return int(inf)
	}
	short := int(b.rules.HiveCost) - b.bank
	if short > 0 && b.cfg.SiteHomeBank {
		// the flowers still to come would be the ones our bees bring home:
		// a bee turned to the site's fields brings none (SiteHomeBank)
		return int(inf)
	}
	wait := 0
	if short > 0 {
		if b.income <= 0 {
			return int(inf)
		}
		wait = int(math.Ceil(float64(short) / b.income))
	}
	eta := max(d, wait) + 1
	if eta > b.cfg.SiteHome {
		return int(inf)
	}
	return eta
}

// siteRace (BuildRace): the turns more a builder may wait on the planned
// site when one of their bees is within BuildRaceR steps of it: it sets off
// that much sooner (their builder may be on its way; on map 970165 against
// claude-stable3 theirs stood next to our site from turn 46 and built on
// 52, ours, the flowers in hand from turn 45, set off on 43 and built on 54)
func (b *Bot) siteRace() int {
	if b.cfg.BuildRace <= 0 || b.site < 0 || b.siteDist == nil {
		return 0
	}
	if d := b.cfg.BuildRaceD; d > -100 && int(b.ehome[b.site]) <= int(b.home[b.site])+d {
		// their hives are about as near the site as ours: it is a race from
		// the start (map 970118: their builder stood on our site, 4 steps
		// from both start hives, from turn 34)
		return b.cfg.BuildRace
	}
	for i := range b.N {
		if e := b.ent[i]; e.kind == eBee && int(e.owner) != b.me && int(b.siteDist[i]) <= b.cfg.BuildRaceR {
			return b.cfg.BuildRace
		}
	}
	return 0
}

// handInsNow (HiveNow): the flowers our bees hand in this turn (their
// orders come before the hive's); 0 with HiveNow off. Without it a builder
// on its site built the turn after the last flower came in
func (b *Bot) handInsNow() int {
	if !b.cfg.HiveNow {
		return 0
	}
	n := 0
	for i := range b.bees {
		if b.bees[i].act == aDeliver {
			n++
		}
	}
	return n
}

// raidCount (StealRaid): their bees seen on our side this turn (nearer a
// hive of ours than one of theirs), and the turns in a row there have been
// some there but no more than RaidMax
func (b *Bot) raidCount() {
	if b.cfg.StealRaid <= 0 {
		return
	}
	b.raidIn = 0
	b.raidSpared = b.raidSpared[:0]
	if b.cfg.RaidPer {
		if b.raidStay == nil {
			b.raidStay = make([]int16, b.N)
			b.raidPrev = make([]int16, b.N)
		}
		b.raidStay, b.raidPrev = b.raidPrev, b.raidStay
		clear(b.raidStay)
		for _, e := range b.ebees {
			if b.home[e] >= b.ehome[e] {
				continue
			}
			s := b.raidPrev[e]
			for _, m := range b.nb[e] {
				if m >= 0 && b.raidPrev[m] > s {
					s = b.raidPrev[m]
				}
			}
			b.raidStay[e] = s + 1
			if int(s+1) >= b.cfg.StealRaid {
				b.raidIn++
			}
		}
		return
	}
	for _, e := range b.ebees {
		if b.home[e] < b.ehome[e] {
			b.raidIn++
		}
	}
	if b.raidIn > 0 && b.raidIn <= b.cfg.RaidMax {
		b.raidTurns++
	} else {
		b.raidTurns = 0
	}
}

// raidSpare (StealRaid): leave the loaded bee of theirs at n its flower: one
// of the few that have stayed on our side StealRaid turns in a row, with a
// field of ours on its last flower within StealRange steps of it. A loaded
// bee collects nothing: robbed (or its flower knocked out), it goes to
// that field and kills it
func (b *Bot) raidSpare(n int32) bool {
	cfg := &b.cfg
	if cfg.StealRaid <= 0 || b.home[n] >= b.ehome[n] {
		return false
	}
	if cfg.RaidPer {
		if int(b.raidStay[n]) < cfg.StealRaid || b.raidIn > cfg.RaidMax {
			return false
		}
	} else if b.raidTurns < cfg.StealRaid {
		return false
	}
	if cfg.RaidUntil > 0 && b.turn >= cfg.RaidUntil {
		return false
	}
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || f.stock != 1 || f.occ == 1 || f.eroot {
			continue
		}
		if int(b.fieldDist(fi)[n]) <= cfg.StealRange {
			b.stats["raid: steals left out"]++
			if !slices.Contains(b.raidSpared, n) {
				b.raidSpared = append(b.raidSpared, n)
			}
			return true
		}
	}
	return false
}

// intercepts (Intercept): a loaded bee of theirs in view goes home the
// shortest way (down their distances home, the first of equal steps);
// the first hex next to that way that an empty bee of ours reaches no
// later than it passes is a post for one shot at its flower: Intercept x
// StealP x what the flower is worth (as a rob post's), over the turns to
// wait for it. At most InterceptBFS walks are counted a turn. From
// nectar-think (without its InterceptShots and InterceptLearn).
func (b *Bot) intercepts() {
	cfg := &b.cfg
	if cfg.Intercept <= 0 || len(b.ehives) == 0 {
		return
	}
	deny := b.denyW()
	walks := 0
	maxWalks := cfg.InterceptBFS
	if maxWalks <= 0 {
		maxWalks = 24
	}
	var path [12]int32
	for _, e := range b.ebees {
		if !b.ent[e].flower || walks >= maxWalks {
			continue
		}
		// its way home
		n := 0
		c := e
		for n < len(path) && b.ehome[c] > 0 && b.ehome[c] < inf {
			next := int32(-1)
			for _, m := range b.nb[c] {
				if m >= 0 && b.pass[m] && !b.wall[m] && b.ent[m].kind != eHive && b.ehome[m] < b.ehome[c] && (next < 0 || b.ehome[m] < b.ehome[next]) {
					next = m
				}
			}
			if next < 0 {
				break
			}
			path[n] = next
			n++
			c = next
		}
		found := false
		for t := 1; t <= n && !found && walks < maxWalks; t++ {
			p := path[t-1]
			for _, x := range b.nb[p] {
				if x < 0 || !b.pass[x] || b.wall[x] || x == e || (t > 1 && x == path[t-2]) || slices.Contains(path[:n], x) {
					continue
				}
				if en := b.ent[x]; en.kind == eHive || (en.kind == eBee && int(en.owner) != b.me) {
					continue
				}
				// an empty bee of ours near enough, as the crow flies
				near := false
				for i := range b.bees {
					if be := &b.bees[i]; !be.flower && !be.done && b.hexDist(be.at, x) <= t {
						near = true
						break
					}
				}
				if !near {
					continue
				}
				k := len(b.posts)
				for len(b.postDist) <= k {
					b.postDist = append(b.postDist, make([]int16, b.N))
				}
				b.bfs(b.postDist[k], []int32{x}, nil)
				walks++
				ok := false
				for i := range b.bees {
					if be := &b.bees[i]; !be.flower && !be.done && int(b.postDist[k][be.at]) <= t {
						ok = true
						break
					}
				}
				if !ok {
					if walks >= maxWalks {
						break
					}
					continue
				}
				home := 0.0
				if d := b.home[x]; d < inf {
					home = math.Exp(-float64(d) * 0.08)
				}
				v := cfg.Intercept * cfg.StealP * (deny*cfg.EnemyBank + home) / float64(t+1)
				dup := false
				for j := range b.posts {
					if b.posts[j].hex == x {
						b.posts[j].val += v
						dup = true
					}
				}
				if !dup {
					b.posts = append(b.posts, post{hex: x, val: v, dist: b.postDist[k], kind: 'i'})
				}
				b.stats["intercept posts"]++
				found = true
				break
			}
		}
	}
}

// windowStats (stats only, WindowStats): what each bee of ours does, by
// window of turns, task and order; a holding bee also by its field's heat
func (b *Bot) windowStats() {
	if b.turn == 80 || b.turn == 150 || b.turn == 300 {
		t := map[int]string{80: "rate at 80 x1000: ", 150: "rate at 150 x1000: ", 300: "rate at 300 x1000: "}[b.turn]
		b.stats[t+"haz"] = int(1000 * b.hazRate())
		b.stats[t+"grab"] = int(1000 * b.grabRate())
		b.stats[t+"guard"] = int(1000 * b.guardRate())
		b.stats[t+"rob"] = int(1000 * b.robRate())
		b.stats[t+"haz exposure"] = int(b.expoLow)
		b.stats[t+"taken"] = int(b.taken)
	}
	acts := [...]string{"stay", "step", "collect", "hand-in", "attack", "wall", "hive"}
	w := "w500 "
	for _, x := range [...]struct {
		t int
		s string
	}{{50, "w000 "}, {100, "w050 "}, {150, "w100 "}, {200, "w150 "}, {300, "w200 "}, {500, "w300 "}} {
		if b.turn < x.t {
			w = x.s
			break
		}
	}
	for i := range b.bees {
		be := &b.bees[i]
		k := w + taskNames[be.task] + " " + acts[be.act]
		if be.flower {
			k += " loaded"
		}
		if be.act == aStay && be.task == tHarvest && be.fi >= 0 && be.at == b.fields[be.fi].hex {
			k += " (field at keep)"
		}
		if be.act == aStay && be.task == tHold && b.fieldID[be.at] >= 0 {
			f := &b.fields[b.fieldID[be.at]]
			switch {
			case f.stock > f.keep:
				k += " (field with flowers to spare)"
			case f.heat <= 0:
				k += " (field at keep, heat 0)"
			case f.heat < 0.5:
				k += " (field at keep, heat <0.5)"
			default:
				k += " (field at keep, heat >=0.5)"
			}
		}
		b.stats[k]++
	}
}

// openCut: the turn-0 cut between the start hives over open ground, the
// hexes within 2 of a start not in it (as many hexes as the fewest that
// part the starts); read once, 1v1 on a known map (0: not read)
func (b *Bot) openCut() int {
	if b.openCutRead {
		return b.openCutK
	}
	b.openCutRead = true
	if !b.mapKnown || b.players != 2 || len(b.hives) != 1 || len(b.ehives) != 1 {
		return 0
	}
	const most = 30
	b.cutBufs()
	n := b.N
	src, snk, cp := make([]bool, n), make([]bool, n), make([]bool, n)
	h, e := b.hives[0], b.ehives[0]
	for i := range n {
		c := int32(i)
		if !b.pass[c] {
			continue
		}
		src[c], snk[c] = b.hexDist(c, e) <= 2, b.hexDist(c, h) <= 2
		if src[c] && snk[c] {
			b.openCutK = most
			return most
		}
		cp[c] = !src[c] && !snk[c]
	}
	if cut := b.minCut(src, snk, cp, most); cut != nil {
		b.openCutK = len(cut)
	} else {
		b.openCutK = most
	}
	b.stats["open map: turn-0 cut"] = b.openCutK
	return b.openCutK
}
