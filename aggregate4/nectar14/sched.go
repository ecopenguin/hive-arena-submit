package nectarstable14

import (
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/hivehelsinki/hive-arena/arena"
)

// The opening scheduler (Sched, with PlanOpen): the opening planner with
// the first new hive's site forced by its hex, on the sites worth most and
// the contested ones, with the bees before it counted out, played alone to
// turn SchedTo; a contested site among the good ones is raced for (the
// rollout that builds it first soonest), else assets and the second new
// hive's turn decide. Until it chooses the bot plays its own opening; once
// chosen, the game is the chosen rollout's for as long as our view is the
// solo game's (an enemy in sight changes it).

type schedAlt struct {
	name   string
	hex    int32 // the forced site (-1: own choice)
	of     int   // the alternative whose bees before its first new hive this counts from (-1: own count)
	bees   int   // relative to those
	race   bool  // a contested site
	capped bool  // SchedEco: SchedBeesMax bees before it, when the own count is more
	plan   bool  // SchedEco: one of the planner's own alternatives (planAlts: rank, worth)
	rank   int
	worth  bool
}

type schedRun struct {
	played   bool
	assets   int
	first    int   // the first new hive's turn (SchedTo: none)
	firstHex int32 // and hex (-1: none)
	hive3    int   // the second new hive's turn (0: none)
	bees     int   // bees before the first new hive
	mark     int   // SchedEco: assets at turn PlanOpen (the planner's measure)
	site     int32 // and the site its bot chose, on turn siteTurn (-1: none)
	siteTurn int
	cfg      Config
	v        float64
}

type schedState struct {
	r       *roller
	alts    []schedAlt
	runs    []schedRun
	d       []int // by alternative: bees before its first new hive alone (-1: none, or not played)
	next    int
	sited   bool
	race    int32 // the contested site raced for (-1: none)
	slowest time.Duration
	ms      time.Duration
	bestNet float64
}

// schedSites: the alternatives' sites, from the bot's view of the turn
// before (fields, steps to our hives and theirs)
func (b *Bot) schedSites(p *schedState) {
	cfg := &b.cfg
	if cfg.SchedEco && cfg.SchedScore {
		b.schedScoreSites(p)
		return
	}
	if cfg.SchedEco {
		b.schedEcoSites(p)
		return
	}
	type cand struct {
		h      int32
		net    float64
		contst bool
	}
	margin := cfg.SchedRace2
	if b.players >= 3 {
		margin = cfg.SchedRaceN
	}
	var cands []cand
	for i := range b.N {
		h := int32(i)
		net, ok := b.siteNetOf(h, false)
		if !ok || net < b.hiveMin() {
			continue
		}
		c := b.ehome[h] < inf && int(b.ehome[h]) <= int(b.home[h])+margin
		cands = append(cands, cand{h, net, c})
	}
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].net != cands[j].net {
			return cands[i].net > cands[j].net
		}
		return cands[i].h < cands[j].h
	})
	var kept []cand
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
	if len(kept) == 0 {
		return
	}
	p.bestNet = kept[0].net
	if cfg.SchedOne {
		// the best spot only, its timing by where it lies: contested, the
		// bot's own count of bees before it or one or two fewer, built
		// soonest; on our side, its own count or one or two more, the most
		// value
		c := kept[0]
		name := b.hexName(c.h)
		own := len(p.alts)
		p.alts = append(p.alts, schedAlt{name: name, hex: c.h, of: -1, race: c.contst})
		d := []int{+1, +2}
		if c.contst {
			d = []int{-1, -2}
			p.race = c.h
		}
		for _, k := range d {
			p.alts = append(p.alts, schedAlt{name: fmt.Sprintf("%s%+d", name, k), hex: c.h, of: own, bees: k, race: c.contst})
		}
		b.tracef("t%d sched site %s net %.1f steps us %d them %d contested %v\n", b.turn, name, c.net, b.home[c.h], b.ehome[c.h], c.contst)
		b.stats["sched: sites"] = 1
		if c.contst {
			b.stats["sched: best spot contested"] = 1
		}
		return
	}
	var sites []cand
	extra := 0
	for k, c := range kept {
		switch {
		case k < cfg.SchedSites:
			sites = append(sites, c)
		case c.contst && c.net >= cfg.SchedRaceShare*p.bestNet && extra < 2:
			sites = append(sites, c)
			extra++
		}
	}
	for _, c := range sites {
		if c.contst && c.net >= cfg.SchedRaceShare*p.bestNet && (p.race < 0) {
			p.race = c.h // the best contested site worth racing for
		}
	}
	for _, c := range sites {
		name := b.hexName(c.h)
		own := len(p.alts)
		p.alts = append(p.alts, schedAlt{name: name, hex: c.h, of: -1, race: c.contst})
		p.alts = append(p.alts, schedAlt{name: name + "+1", hex: c.h, of: own, bees: +1, race: c.contst})
		p.alts = append(p.alts, schedAlt{name: name + "-1", hex: c.h, of: own, bees: -1, race: c.contst})
		if c.contst {
			p.alts = append(p.alts, schedAlt{name: name + "-2", hex: c.h, of: own, bees: -2, race: true})
		}
		b.tracef("t%d sched site %s net %.1f steps us %d them %d contested %v\n", b.turn, name, c.net, b.home[c.h], b.ehome[c.h], c.contst)
	}
	b.stats["sched: sites"] = len(sites)
}

// schedOpen: the planner's turn with Sched; t0: the start of the turn's
// Think (PlanMs)
func (b *Bot) schedOpen(s *arena.GameState, t0 time.Time) {
	cfg := &b.cfg
	p := b.sched
	if p == nil {
		p = &schedState{r: newRoller(b.mapData, b.mapSeed, s, b.me), race: -1}
		if cfg.SchedMirror {
			m := b.cfg
			m.PlanOpen, m.PlanMs, m.Trace, m.Sched = 0, 0, "", false
			p.r.mirror = &m
			p.r.mirrorN = cfg.SchedMirrorN
		}
		switch {
		case cfg.SchedEco && cfg.SchedScore && !cfg.SchedKeepPlan:
			// the alternatives come with the site (schedScoreSites)
		case cfg.SchedEco:
			// the planner's own alternatives first, in its places (their
			// "of" counts from those places)
			p.r.mark = cfg.PlanOpen
			for i, a := range planAlts {
				if i >= planProj || (i >= planCombos && !cfg.PlanCombos) {
					break
				}
				of := -1
				if a.bees != 0 {
					of = a.of
				}
				p.alts = append(p.alts, schedAlt{name: a.name, hex: -1, of: of, bees: a.bees, plan: true, rank: a.rank, worth: a.worth})
			}
		case !cfg.SchedOne:
			p.alts = []schedAlt{{name: "base", hex: -1, of: -1}}
		}
		b.sched = p
	}
	if !p.sited && s.Turn > 0 {
		// the sites from the view of the turn before (turn 0's Think has run)
		p.sited = true
		b.schedSites(p)
	}
	for len(p.runs) < len(p.alts) {
		p.runs = append(p.runs, schedRun{})
		p.d = append(p.d, -1)
	}
	start := time.Now()
	limit := time.Duration(cfg.PlanMs) * time.Millisecond
	last := cfg.PlanPer <= 0 || int(s.Turn) >= cfg.PlanBy
	ran := 0
	for p.next < len(p.alts) {
		i := p.next
		a := p.alts[i]
		if !last && ran >= cfg.PlanPer {
			break
		}
		c := b.cfg
		c.PlanOpen, c.PlanMs, c.Trace, c.Sched = 0, 0, "", false
		c.OpenRank, c.OpenWorth, c.OpenHex = 0, false, 0
		if a.hex >= 0 {
			c.OpenHex = int(a.hex) + 1
		}
		c.OpenRank, c.OpenWorth = a.rank, a.worth
		if a.of >= 0 {
			d := p.d[a.of]
			if d < 0 || d+a.bees < 0 || (a.capped && d <= cfg.SchedBeesMax) || (cfg.SchedEco && !a.capped && d+a.bees > cfg.SchedBeesMax) {
				p.next++
				continue
			}
			c.OpenBees = d + a.bees
			if a.capped {
				c.OpenBees = cfg.SchedBeesMax
			}
		}
		if limit > 0 && time.Since(t0)+p.slowest > limit && (last || ran > 0) {
			if !last {
				break
			}
			b.stats["plan: rollouts cut"]++
			p.next++
			continue
		}
		p.next++
		t1 := time.Now()
		v, st, _ := p.r.play(c, cfg.SchedTo, nil, false)
		p.slowest = max(p.slowest, time.Since(t1))
		ran++
		run := schedRun{played: true, assets: v, first: cfg.SchedTo, firstHex: -1, cfg: c}
		if t, ok := st["open: first hive turn"]; ok {
			run.first = t
			if h, ok := st["open: first hive hex"]; ok {
				run.firstHex = int32(h)
			}
			if a.of < 0 {
				p.d[i] = st["open: bees before it"]
			}
			run.bees = st["open: bees before it"]
		}
		run.mark, run.site = st["roll: assets mark"], -1
		if h, ok := st["open: site hex"]; ok {
			run.site, run.siteTurn = int32(h), st["open: site chosen turn"]
		}
		run.hive3 = st["open: hive 3 turn"]
		run.v = float64(v)
		if p.r.mirror != nil {
			run.v -= cfg.SchedMargin * float64(st["roll: their assets"])
		}
		if run.hive3 > 0 {
			run.v += cfg.SchedHiveW * float64(max(0, cfg.SchedTo-run.hive3))
		}
		p.runs[i] = run
		if b.tracing() {
			b.tracef("t%d sched %s: assets %d at %d, first new hive %d at %s, bees before it %d (OpenBees %d), hive 3 at %d, theirs %d, value %.1f\n", s.Turn, a.name, v, cfg.SchedTo, run.first, b.hexName(run.firstHex), st["open: bees before it"], c.OpenBees, run.hive3, st["roll: their assets"], run.v)
		}
	}
	p.ms += time.Since(start)
	if p.next < len(p.alts) || !p.sited {
		return
	}
	b.planned = true
	b.sched = nil
	b.stats["plan: ms"] = int(p.ms.Milliseconds())
	b.stats["plan: turn"] = int(s.Turn)
	best := -1
	if cfg.SchedEco && cfg.SchedScore {
		b.schedScoreChoose(p, s)
		return
	}
	if cfg.SchedEco {
		b.schedEcoChoose(p, s)
		return
	}
	if p.race >= 0 {
		// race: the soonest first new hive on the contested site, or the
		// most value within SchedRaceSlack turns of it
		soon := 1 << 30
		for _, r := range p.runs {
			if r.played && r.firstHex >= 0 && b.hexDist(r.firstHex, p.race) <= 1 {
				soon = min(soon, r.first)
			}
		}
		for i, r := range p.runs {
			if !r.played || r.firstHex < 0 || b.hexDist(r.firstHex, p.race) > 1 || r.first > soon+cfg.SchedRaceSlack {
				continue
			}
			if best < 0 || r.v > p.runs[best].v {
				best = i
			}
		}
		if best >= 0 {
			b.stats["sched: raced"] = 1
		} else {
			b.stats["sched: race not built alone"] = 1
		}
	}
	if best < 0 {
		for i, r := range p.runs {
			if cfg.SchedEco && r.played && r.firstHex >= 0 && (b.schedLean(r.firstHex) < -cfg.SchedBand || r.bees > cfg.SchedBeesMax) {
				continue // their side, or too many bees before it (SchedEco)
			}
			if r.played && (best < 0 || r.v > p.runs[best].v) {
				best = i
			}
		}
	}
	if best < 0 {
		return
	}
	ch := p.runs[best]
	b.stats["sched: chosen"] = best
	b.cfg.OpenRank, b.cfg.OpenWorth, b.cfg.OpenHex, b.cfg.OpenBees = 0, false, ch.cfg.OpenHex, ch.cfg.OpenBees
	if ch.cfg.OpenHex > 0 {
		b.openSite = int32(ch.cfg.OpenHex - 1)
		b.stats["open: site chosen turn"] = int(s.Turn)
	}
	b.tracef("t%d sched chosen %s (race %s): first new hive %d at %s, value %.1f\n", s.Turn, p.alts[best].name, b.hexName(p.race), ch.first, b.hexName(ch.firstHex), ch.v)
}

// schedLean: how much nearer our hives than theirs hex h is, in steps
// walked (their steps less ours; large: they cannot reach it)
func (b *Bot) schedLean(h int32) int {
	if h < 0 || b.home[h] >= inf {
		return -1 << 20
	}
	if b.ehome[h] >= inf {
		return 1 << 20
	}
	return int(b.ehome[h]) - int(b.home[h])
}

// schedDivide: the divide bonus of a first new hive on h standing at turn
// first (SchedEco): SchedDivideW on the middle, half a step off it, times
// the share of SchedTo still to come
func (b *Bot) schedDivide(h int32, first int) float64 {
	cfg := &b.cfg
	if h < 0 || first >= cfg.SchedTo {
		return 0
	}
	l := b.schedLean(h)
	if l < -cfg.SchedBand || l > cfg.SchedBand {
		return 0
	}
	w := cfg.SchedDivideW
	if l != 0 {
		w /= 2
	}
	return w * float64(cfg.SchedTo-first) / float64(cfg.SchedTo)
}

// schedScore (SchedScore): a hive site's worth by the map alone, in fields:
// each live field next to it counts 1, two steps off SchedRing (a field two
// steps off nearer their hand-in than the site: SchedTheirRing of it; with
// SchedShare every field by the share of it that is ours once the hive
// stands, their walked steps to it against ours, half and half when equal,
// all at ShareRange steps nearer), and only what the hive brings nearer (a
// field as near our hand-in counts nothing); less the field it stands on
// (SchedFieldW), less SchedStepW a step walked from our hand-in, plus
// SchedDivideS on the middle of the map (not nearer either side than
// SchedBand, and at most SchedMidSlack steps off the shortest way between
// our hand-in and theirs: not an equidistant spot at the map edge)
func (b *Bot) schedScore(h int32) (score float64, adj, ring int) {
	cfg := &b.cfg
	if b.home[h] >= inf {
		return -1e9, 0, 0
	}
	for fi := range b.fields {
		f := &b.fields[fi]
		if !f.alive || f.root {
			continue
		}
		d := b.hexDist(h, f.hex)
		if d == 0 {
			score -= cfg.SchedFieldW // the field it stands on
			continue
		}
		if d > 2 || d >= f.dh {
			continue
		}
		share := 1.0
		switch {
		case cfg.SchedShare && f.de < int(inf):
			share = math.Min(1, math.Max(0, 0.5+float64(f.de-d)/(2*cfg.ShareRange)))
		case d == 2 && f.de < d:
			// two steps off and nearer their hand-in than the site
			share = cfg.SchedTheirRing
		}
		// what the hive brings nearer: all of it at SchedNearer steps or more
		share *= math.Min(1, float64(f.dh-d)/float64(cfg.SchedNearer))
		if d == 1 {
			score += share
			adj++
		} else {
			score += cfg.SchedRing * share
			ring++
		}
	}
	score -= cfg.SchedStepW * float64(b.home[h])
	if l := b.schedLean(h); l >= -cfg.SchedBand && l <= cfg.SchedBand && b.ehome[h] < inf && int(b.home[h])+int(b.ehome[h]) <= b.schedWay()+cfg.SchedMidSlack {
		score += cfg.SchedDivideS
	}
	return score, adj, ring
}

// schedEcoSites (SchedEco): our side's SchedSites sites by payback and up
// to three on the divide by worth; none nearer them than SchedBand
func (b *Bot) schedEcoSites(p *schedState) {
	cfg := &b.cfg
	var free []int32
	for _, be := range b.bees {
		free = append(free, be.at)
	}
	type cand struct {
		h        int32
		net, pay float64
		lean     int
	}
	var own, div []cand
	for i := range b.N {
		h := int32(i)
		net, ok := b.siteNetOf(h, false)
		if !ok || net < b.hiveMin() {
			continue
		}
		c := cand{h, net, b.sitePayback(h, free, 0, false), b.schedLean(h)}
		if c.lean >= -cfg.SchedBand {
			p.bestNet = max(p.bestNet, net)
		}
		switch {
		case c.lean > cfg.SchedBand:
			own = append(own, c)
		case c.lean >= -cfg.SchedBand:
			div = append(div, c)
		}
	}
	sort.SliceStable(own, func(i, j int) bool {
		if own[i].pay != own[j].pay {
			return own[i].pay < own[j].pay
		}
		return own[i].h < own[j].h
	})
	sort.SliceStable(div, func(i, j int) bool {
		if div[i].net != div[j].net {
			return div[i].net > div[j].net
		}
		return div[i].h < div[j].h
	})
	var kept []int32
	apart := func(h int32) bool {
		for _, k := range kept {
			if b.hexDist(h, k) < cfg.OpenApart {
				return false
			}
		}
		return true
	}
	add := func(c cand, ds []int, kind string) {
		kept = append(kept, c.h)
		name := b.hexName(c.h)
		own := len(p.alts)
		p.alts = append(p.alts, schedAlt{name: name, hex: c.h, of: -1})
		for _, k := range ds {
			p.alts = append(p.alts, schedAlt{name: fmt.Sprintf("%s%+d", name, k), hex: c.h, of: own, bees: k})
		}
		p.alts = append(p.alts, schedAlt{name: fmt.Sprintf("%s=%d", name, cfg.SchedBeesMax), hex: c.h, of: own, capped: true})
		b.tracef("t%d sched site %s (%s) net %.1f payback %.1f steps us %d them %d\n", b.turn, name, kind, c.net, c.pay, b.home[c.h], b.ehome[c.h])
	}
	n := 0
	for _, c := range own {
		if n >= cfg.SchedSites {
			break
		}
		if apart(c.h) {
			add(c, []int{+1, +2}, "ours")
			n++
		}
	}
	n = 0
	for _, c := range div {
		if n >= 3 {
			break
		}
		if apart(c.h) {
			add(c, []int{-1}, "divide")
			n++
		}
	}
	b.stats["sched: sites"] = len(kept)
}

// schedEcoChoose (SchedEco): the planner's own choice (its alternatives,
// the most assets at turn PlanOpen, the first of equals), unless a run
// worth SchedEcoMargin more by assets at SchedTo, the second new hive's
// turn and the divide's bonus (a site worth SchedDivideShare of the best)
// is allowed: not nearer them than SchedBand, not more than SchedBeesMax
// bees before its first new hive
func (b *Bot) schedEcoChoose(p *schedState, s *arena.GameState) {
	cfg := &b.cfg
	pl := -1
	for i, r := range p.runs {
		if r.played && p.alts[i].plan && (pl < 0 || r.mark > p.runs[pl].mark) {
			pl = i
		}
	}
	val := func(i int) (float64, bool) {
		r := &p.runs[i]
		if !r.played {
			return 0, false
		}
		v := r.v
		if r.firstHex >= 0 {
			if b.schedLean(r.firstHex) < -cfg.SchedBand || r.bees > cfg.SchedBeesMax {
				return 0, false
			}
			if net, ok := b.siteNetOf(r.firstHex, true); ok && net >= cfg.SchedDivideShare*p.bestNet {
				v += b.schedDivide(r.firstHex, r.first)
			}
		}
		return v, true
	}
	best, bestV := -1, 0.0
	for i := range p.runs {
		if v, ok := val(i); ok && (best < 0 || v > bestV) {
			best, bestV = i, v
		}
	}
	ch := pl
	plV, plOK := 0.0, false
	if pl >= 0 {
		plV, plOK = val(pl)
	}
	if best >= 0 && (pl < 0 || !plOK || bestV > plV+cfg.SchedEcoMargin) {
		ch = best
	}
	if ch < 0 {
		return
	}
	r := p.runs[ch]
	b.stats["sched: chosen"] = ch
	if ch != pl {
		b.stats["sched: changed the planner's choice"] = 1
	}
	b.schedApply(p, ch, s)
	name := "-"
	if pl >= 0 {
		name = p.alts[pl].name
	}
	b.tracef("t%d sched eco: planner's choice %s (value %.1f), chosen %s (value %.1f): first new hive %d at %s, bees before it %d\n", s.Turn, name, plV, p.alts[ch].name, bestV, r.first, b.hexName(r.firstHex), r.bees)
}

// schedScoreSites (SchedScore): the site that scores best by the map
// (schedScore, at least SchedAdjMin fields next to it), timed by the
// rollouts: the bot's own count of bees before it and one or two more on
// our side, one fewer on the divide, one more nearer them; and at most
// SchedBeesMax
func (b *Bot) schedScoreSites(p *schedState) {
	cfg := &b.cfg
	best, bestS, bestL := int32(-1), 0.0, 0
	for i := range b.N {
		h := int32(i)
		if _, ok := b.siteNetOf(h, false); !ok {
			continue
		}
		sc, adj, _ := b.schedScore(h)
		if adj < cfg.SchedAdjMin {
			continue
		}
		// equal scores: the site nearer us (on a mirrored map the other is
		// nearer them)
		l := b.schedLean(h)
		if best < 0 || sc > bestS+1e-6 || (sc > bestS-1e-6 && l > bestL) {
			best, bestS, bestL = h, sc, l
		}
	}
	if best < 0 {
		return
	}
	l := b.schedLean(best)
	var more []int // our side: up to SchedMore more bees than its own count
	for k := 1; k <= cfg.SchedMore; k++ {
		more = append(more, k)
	}
	ds, kind := more, "ours"
	switch {
	case l < -cfg.SchedBand:
		ds, kind = []int{+1}, "theirs"
	case l <= cfg.SchedBand:
		ds, kind = []int{-1}, "divide"
	}
	name := b.hexName(best)
	own := len(p.alts)
	p.alts = append(p.alts, schedAlt{name: name, hex: best, of: -1})
	for _, k := range ds {
		p.alts = append(p.alts, schedAlt{name: fmt.Sprintf("%s%+d", name, k), hex: best, of: own, bees: k})
	}
	p.alts = append(p.alts, schedAlt{name: fmt.Sprintf("%s=%d", name, cfg.SchedBeesMax), hex: best, of: own, capped: true})
	p.race = best
	b.stats["sched: sites"] = 1
	b.tracef("t%d sched score site %s (%s) score %.2f steps us %d them %d\n", b.turn, name, kind, bestS, b.home[best], b.ehome[best])
}

// schedScoreChoose (SchedScore): the most value (assets at SchedTo, the
// second new hive's turn, the divide's bonus) among the runs that built
// on the site with at most SchedBeesMax bees before it; none: own play
func (b *Bot) schedScoreChoose(p *schedState, s *arena.GameState) {
	cfg := &b.cfg
	best, bestV := -1, 0.0
	for i, r := range p.runs {
		if !r.played || r.firstHex < 0 || p.race < 0 || b.hexDist(r.firstHex, p.race) > 0 || r.bees > cfg.SchedBeesMax {
			continue
		}
		v := r.v + b.schedDivide(r.firstHex, r.first)
		if best < 0 || v > bestV {
			best, bestV = i, v
		}
	}
	if cfg.SchedKeepPlan {
		// the planner's own choice (its alternatives, the most assets at
		// turn PlanOpen, the first of equals) unless the score's site has
		// more fields next to it and is not 2 steps further from us
		pl := -1
		for i, r := range p.runs {
			if r.played && p.alts[i].plan && (pl < 0 || r.mark > p.runs[pl].mark) {
				pl = i
			}
		}
		if pl >= 0 {
			r := p.runs[pl]
			ph := r.firstHex
			if ph < 0 {
				ph = r.site
			}
			take := false
			sa, pa := 0, 0
			if ph >= 0 && p.race >= 0 {
				_, sa, _ = b.schedScore(p.race)
				_, pa, _ = b.schedScore(ph)
				// stats only: the two sites (grid index + 1), their fields next to them, their steps
				b.stats["sched: planner site"], b.stats["sched: score site"] = int(ph)+1, int(p.race)+1
				b.stats["sched: planner site adj"], b.stats["sched: score site adj"] = pa, sa
				b.stats["sched: planner site steps"], b.stats["sched: score site steps"] = int(b.home[ph]), int(b.home[p.race])
				if best < 0 {
					b.stats["sched: score site not built alone"] = 1
				}
			}
			if best >= 0 && ph >= 0 && ph != p.race {
				take = sa > pa && (cfg.SchedKeepFar || int(b.home[p.race]) < int(b.home[ph])+2)
			}
			if !take {
				b.schedApply(p, pl, s)
				b.tracef("t%d sched score: the planner's %s kept (first new hive %d at %s; the score's site %s)\n", s.Turn, p.alts[pl].name, r.first, b.hexName(r.firstHex), b.hexName(p.race))
				return
			}
			b.stats["sched: changed the planner's choice"] = 1
		}
	}
	if best < 0 {
		b.stats["sched: site not built alone"] = 1
		return
	}
	r := p.runs[best]
	b.stats["sched: chosen"] = best
	b.cfg.OpenRank, b.cfg.OpenWorth, b.cfg.OpenHex, b.cfg.OpenBees = 0, false, r.cfg.OpenHex, r.cfg.OpenBees
	b.openSite = int32(r.cfg.OpenHex - 1)
	b.stats["open: site chosen turn"] = int(s.Turn)
	b.tracef("t%d sched score: chosen %s (value %.1f): first new hive %d at %s, bees before it %d\n", s.Turn, p.alts[best].name, bestV, r.first, b.hexName(r.firstHex), r.bees)
}

// schedWay: the fewest steps walked from our hand-in to theirs through one
// hex (the middle of the map is on such ways; an equidistant hex at the
// map edge is far off them)
func (b *Bot) schedWay() int {
	if b.schedSumTurn == b.turn+1 {
		return b.schedSum
	}
	best := 1 << 30
	for i := range b.N {
		if b.home[i] < inf && b.ehome[i] < inf {
			best = min(best, int(b.home[i])+int(b.ehome[i]))
		}
	}
	b.schedSum, b.schedSumTurn = best, b.turn+1
	return best
}

// schedApply: run i's opening becomes the bot's (SchedEco)
func (b *Bot) schedApply(p *schedState, i int, s *arena.GameState) {
	r := &p.runs[i]
	b.stats["sched: chosen"] = i
	b.cfg.OpenRank, b.cfg.OpenWorth, b.cfg.OpenHex, b.cfg.OpenBees = r.cfg.OpenRank, r.cfg.OpenWorth, r.cfg.OpenHex, r.cfg.OpenBees
	switch {
	case r.cfg.OpenHex > 0:
		b.openSite = int32(r.cfg.OpenHex - 1)
		b.stats["open: site chosen turn"] = int(s.Turn)
	case (r.cfg.OpenRank > 0 || r.cfg.OpenWorth) && r.site >= 0 && r.siteTurn < int(s.Turn):
		// as the planner: alone it picked its site on a turn already played
		b.openSite = r.site
		b.stats["open: site chosen turn"] = r.siteTurn
	}
}
