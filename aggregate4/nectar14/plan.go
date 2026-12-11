package nectarstable14

import (
	"sort"
	"time"

	"github.com/hivehelsinki/hive-arena/arena"
)

// The opening planner (PlanOpen): with the map known from its seed, the
// bot plays the map forward alone from turn 0 (every other seat idle) with
// each opening alternative of open.go and keeps the one with the most
// assets (bank, bees and hives beyond the first at their cost) at turn
// PlanOpen; ties go to the alternative listed first (its own opening
// first). The rollouts run in the first turns, PlanPer a turn, while the
// bot plays its own opening. The rollouts use the map's seed for the game's dice, as the lab
// does, so in the lab they are the solo games of tools/opening move for
// move. They run on a loop of their own (the engine, our view and our
// Think, nothing measured), with the map setup found.

type planAlt struct {
	name  string
	rank  int
	worth bool
	bees  int // OpenBees relative to the bees before the first new hive of alternative `of` (0: not this kind)
	of    int
}

// planAlts: the bot's own opening, the 2nd and 3rd site by its ranking and
// the site worth most, each with its own bees before the first new hive and
// (PlanCombos) one fewer or one more. The first six are the planner's
// original ones, in their original places.
var planAlts = []planAlt{
	{name: "base"},
	{name: "r2", rank: 2},
	{name: "r3", rank: 3},
	{name: "worth", worth: true},
	{name: "early", bees: -1},
	{name: "late", bees: +1},
	{name: "r2+1", rank: 2, bees: +1, of: 1},
	{name: "r2-1", rank: 2, bees: -1, of: 1},
	{name: "r3+1", rank: 3, bees: +1, of: 2},
	{name: "r3-1", rank: 3, bees: -1, of: 2},
	{name: "worth+1", worth: true, bees: +1, of: 3},
	{name: "worth-1", worth: true, bees: -1, of: 3},
	// PlanProj: the best site on the fields as they will be, and its bees
	{name: "p1", rank: 1},
	{name: "p1+1", rank: 1, bees: +1, of: 12},
	{name: "p1-1", rank: 1, bees: -1, of: 12},
}

// planProj: the first alternative played only with PlanProj
const planProj = 12

// planCombos: the first alternative that is a combination (PlanCombos)
const planCombos = 6

// planOrder: the order the rollouts run in. Each site before its counts one
// fewer or more (they count from its bees), then by how often each was
// chosen alone on 540 seat-maps with all twelve (late 159, base 136, r2+1
// 49, early 43, r2 39, worth+1 31, worth 30, r3+1 18, r3 12, worth-1 12,
// r2-1 10, r3-1 1), so that a time cap (PlanMs) cuts the ones chosen least.
// Without the combinations it is the original order (0, 5, 1, 4, 3, 2). The
// choice does not depend on this order.
var planOrder = []int{0, 5, 1, 6, 4, 3, 10, 2, 8, 11, 7, 9, 12, 13, 14}

// planState: the planner between turns (PlanPer)
type planState struct {
	r        *roller
	next     int   // the next place in planOrder
	d        []int // by alternative: bees before its first new hive alone (-1: none by PlanOpen, or not played)
	best     int
	bestV    int
	chosen   Config
	site     int32 // the chosen one's forced site, and the turn it picked it alone (-1: none)
	siteTurn int
	slowest  time.Duration
	ms       time.Duration
	proj     map[arena.Coords]int // the fields' flowers when the own opening's first new hive stood (PlanProj)
	runs     []planRun            // by alternative, for PlanLate
}

// planRun: a rollout played, for PlanLate's choice at the end
type planRun struct {
	played   bool
	v, first int // assets, the turn its first new hive stood (PlanOpen: none)
	cfg      Config
	site     int32
	siteTurn int
}

// planOpen: choose the opening by rollouts; t0: the start of the turn's
// Think, for PlanMs. With PlanPer the rollouts are spread over the first
// turns, PlanPer a turn, and the choice is made when they are done (by turn
// PlanBy at the latest); until then the bot plays its own opening, which no
// alternative's orders differ from before turn 8 (540 seat-maps, 2-6
// players). Without it they all run at the first turn.
func (b *Bot) planOpen(s *arena.GameState, t0 time.Time) {
	if b.cfg.PlanOpen <= 0 || b.planned || !b.mapKnown || b.mapData == nil {
		return
	}
	if b.cfg.Sched {
		b.schedOpen(s, t0)
		return
	}
	p := b.plan
	if p == nil {
		p = &planState{r: newRoller(b.mapData, b.mapSeed, s, b.me), best: -1, site: -1}
		p.d = make([]int, len(planAlts))
		p.runs = make([]planRun, len(planAlts))
		for i := range p.d {
			p.d[i] = -1
		}
		b.plan = p
	}
	start := time.Now()
	limit := time.Duration(b.cfg.PlanMs) * time.Millisecond
	last := b.cfg.PlanPer <= 0 || int(s.Turn) >= b.cfg.PlanBy // run what is left now
	ran := 0
	for p.next < len(planOrder) {
		i := planOrder[p.next]
		a := planAlts[i]
		if (i >= planCombos && i < planProj && !b.cfg.PlanCombos) || (i >= planProj && (!b.cfg.PlanProj || p.proj == nil)) {
			p.next++
			continue
		}
		if !last && ran >= b.cfg.PlanPer {
			break // the rest next turn
		}
		cfg := b.cfg
		cfg.PlanOpen, cfg.PlanMs, cfg.Trace = 0, 0, ""
		cfg.OpenRank, cfg.OpenWorth = a.rank, a.worth
		if a.bees != 0 {
			d := p.d[a.of]
			if d < 0 || d+a.bees < 0 {
				p.next++
				continue
			}
			cfg.OpenBees = d + a.bees
		}
		if limit > 0 && time.Since(t0)+p.slowest > limit && (last || ran > 0) {
			// the real client only: the next rollout would end past the cap
			// (before the last turn, one a turn is played anyway)
			if !last {
				break // the rest next turn
			}
			b.stats["plan: rollouts cut"]++
			p.next++
			continue
		}
		p.next++ // before it is played: one that panics is not played again
		t1 := time.Now()
		var proj map[arena.Coords]int
		if b.cfg.PlanProj && (a.rank > 0 || a.worth) {
			proj = p.proj
		}
		v, st, seen := p.r.play(cfg, b.cfg.PlanOpen, proj, b.cfg.PlanProj && i == 0)
		if seen != nil {
			p.proj = seen
			b.stats["plan: projected at turn"] = st["open: first hive turn"]
		}
		p.slowest = max(p.slowest, time.Since(t1))
		ran++
		if a.bees == 0 {
			if _, ok := st["open: first hive turn"]; ok {
				p.d[i] = st["open: bees before it"]
			}
		}
		b.stats["plan: assets "+a.name] = v
		run := planRun{played: true, v: v, first: b.cfg.PlanOpen, cfg: cfg, site: -1}
		if t, ok := st["open: first hive turn"]; ok {
			run.first = t
		}
		if h, ok := st["open: site hex"]; ok {
			run.site, run.siteTurn = int32(h), st["open: site chosen turn"]
		}
		p.runs[i] = run
		if b.tracing() {
			site := "-"
			if h, ok := st["open: site hex"]; ok {
				site = b.hexName(int32(h))
			}
			b.tracef("t%d plan %s: assets %d at turn %d, first new hive turn %d at %s, bees before it %d (OpenBees %d)\n", s.Turn, a.name, v, b.cfg.PlanOpen, st["open: first hive turn"], site, st["open: bees before it"], cfg.OpenBees)
		}
		if p.best < 0 || v > p.bestV || (v == p.bestV && i < p.best) {
			p.best, p.bestV, p.chosen = i, v, cfg
			p.site, p.siteTurn = -1, 0
			if h, ok := st["open: site hex"]; ok {
				p.site, p.siteTurn = int32(h), st["open: site chosen turn"]
			}
		}
	}
	p.ms += time.Since(start)
	if p.next < len(planOrder) {
		return
	}
	b.planned = true
	b.plan = nil
	b.stats["plan: ms"] = int(p.ms.Milliseconds())
	b.stats["plan: turn"] = int(s.Turn)
	if b.cfg.PlanHalf && b.split != nil && b.plugged() {
		// PlanHalf: alone it cannot see their bees take a site beyond the
		// plug (the user, 2026-12-10: 1046077 vs hornet-stable2, its first
		// hive at 15,15, 93-262; without the planner 204-10)
		in := b.ownHalfIn()
		p.best = -1
		for i, r := range p.runs {
			if !r.played {
				continue
			}
			if r.site >= 0 && !in[r.site] {
				p.runs[i].played = false
				b.stats["plan: alternatives off our half skipped (PlanHalf)"]++
				b.tracef("t%d plan %s skipped: site %s off our half\n", s.Turn, planAlts[i].name, b.hexName(r.site))
				continue
			}
			if p.best < 0 || r.v > p.bestV {
				p.best, p.bestV, p.chosen, p.site, p.siteTurn = i, r.v, r.cfg, r.site, r.siteTurn
			}
		}
	}
	if p.best < 0 {
		return
	}
	if k := b.cfg.PlanLate; k > 0 {
		// a later first hive loses the race for its site (PlanLate)
		early := b.cfg.PlanOpen
		for _, r := range p.runs {
			if r.played {
				early = min(early, r.first)
			}
		}
		best, bestV := -1, 0.0
		for i, r := range p.runs {
			if !r.played {
				continue
			}
			v := float64(r.v) - k*float64(r.first-early)
			if best < 0 || v > bestV || (v == bestV && i < best) {
				best, bestV = i, v
			}
		}
		if best != p.best {
			b.stats["plan: PlanLate changed the choice"]++
		}
		r := p.runs[best]
		p.best, p.chosen, p.site, p.siteTurn = best, r.cfg, r.site, r.siteTurn
		b.tracef("t%d plan chosen with PlanLate %.2f: %s (earliest first new hive %d)\n", s.Turn, k, planAlts[best].name, early)
	}
	b.cfg.OpenRank, b.cfg.OpenWorth, b.cfg.OpenBees = p.chosen.OpenRank, p.chosen.OpenWorth, p.chosen.OpenBees
	b.stats["plan: chosen"] = p.best
	if (p.chosen.OpenRank > 0 || p.chosen.OpenWorth) && p.site >= 0 && (p.siteTurn < int(s.Turn) || b.cfg.PlanProj) {
		// alone it picked its site on a turn already played: the same one
		// (the turns before were the same game), not one picked now
		b.openSite = p.site
		b.stats["open: site chosen turn"] = p.siteTurn
	}
}

// roller: the games of the rollouts on one map: the engine, our view of
// it (every hex within sight of a unit of ours, as the server shows it) and
// our bot; the other seats give no orders
type roller struct {
	m       *arena.MapData
	seed    int64
	rules   arena.Rules
	players int
	me      int
	cells   []arena.Coords
	cover   [][]int32 // by cell: the cells within sight of it
	mirror  *Config   // the other seats' bot (SchedMirror; nil: they give no orders)
	mirrorN int       // only this many other seats play, the ones whose start hives are nearest ours (0: all)
	mark    int       // also our assets at this turn, in the counts as "roll: assets mark" (0: none)
}

// mirrored: the seats the mirror plays, by the start hives on the map
func (r *roller) mirrored() []bool {
	on := make([]bool, r.players)
	type seat struct{ p, d int }
	var mine *arena.Coords
	for i := range r.m.Spawns {
		if sp := r.m.Spawns[i]; sp.Kind == arena.HIVE && sp.Player == r.me {
			mine = &r.m.Spawns[i].Coords
			break
		}
	}
	var seats []seat
	for _, sp := range r.m.Spawns {
		if sp.Kind != arena.HIVE || sp.Player == r.me || sp.Player < 0 || sp.Player >= r.players {
			continue
		}
		d := 0
		if mine != nil {
			d = mine.Distance(sp.Coords)
		}
		seats = append(seats, seat{sp.Player, d})
	}
	sort.SliceStable(seats, func(i, j int) bool {
		if seats[i].d != seats[j].d {
			return seats[i].d < seats[j].d
		}
		return seats[i].p < seats[j].p
	})
	for k, s := range seats {
		if r.mirrorN > 0 && k >= r.mirrorN {
			break
		}
		on[s.p] = true
	}
	return on
}

func newRoller(m *arena.MapData, seed int64, s *arena.GameState, me int) *roller {
	r := &roller{m: m, seed: seed, rules: s.Rules, players: s.NumPlayers, me: me}
	if r.rules == (arena.Rules{}) {
		r.rules = arena.DefaultRules()
	}
	index := make(map[arena.Coords]int32, len(m.Map))
	for c := range m.Map {
		index[c] = int32(len(r.cells))
		r.cells = append(r.cells, c)
	}
	fov := r.rules.FieldOfView
	r.cover = make([][]int32, len(r.cells))
	for i, c := range r.cells {
		for dr := -fov; dr <= fov; dr++ {
			for dc := -2 * fov; dc <= 2*fov; dc++ {
				n := arena.Coords{Row: c.Row + dr, Col: c.Col + dc}
				if j, ok := index[n]; ok && c.Distance(n) <= fov {
					r.cover[i] = append(r.cover[i], j)
				}
			}
		}
	}
	return r
}

// play: the bot with cfg alone on the map, in its own seat, to turn
// `turn`: its assets then, and its counts (it also thinks at that turn, as
// the lab's game to turn+1 did)
func (r *roller) play(cfg Config, turn int, proj map[arena.Coords]int, record bool) (int, map[string]int, map[arena.Coords]int) {
	gs := arena.NewGame(*r.m, r.players, r.rules, r.seed)
	if gs == nil {
		return 0, nil, nil
	}
	bot := New(cfg)
	bot.preMap = r.m
	bot.projStock = proj
	bots := make([]*Bot, r.players) // by seat: the bots that give orders
	if r.me < r.players {
		bots[r.me] = bot
	}
	if r.mirror != nil {
		on := r.mirrored()
		for p := range bots {
			if p != r.me && on[p] {
				bots[p] = New(*r.mirror)
				bots[p].preMap = r.m
			}
		}
	}
	var seen0 map[arena.Coords]int // the fields when our first new hive stands (record)
	hives0 := -1
	hexes := make([]*arena.Hex, len(r.cells))
	for i, c := range r.cells {
		hexes[i] = gs.Hexes[c]
	}
	seen := make([]bool, len(r.cells))
	var vis []int32
	all := make([][]*arena.Order, r.players)
	assets, theirs := 0, 0
	worth := func(p int) int {
		a := int(gs.PlayerResources[p]) - int(gs.Rules.HiveCost)
		for _, h := range hexes {
			if e := h.Entity; e != nil && e.Player == p {
				switch e.Type {
				case arena.BEE:
					a += int(gs.Rules.BeeCost)
				case arena.HIVE:
					a += int(gs.Rules.HiveCost)
				}
			}
		}
		return a
	}
	mark := -1
	for !gs.GameOver && gs.Turn <= uint(turn) {
		if r.mark > 0 && gs.Turn == uint(r.mark) && r.me < len(gs.PlayerResources) {
			mark = worth(r.me)
		}
		if gs.Turn == uint(turn) && r.me < len(gs.PlayerResources) {
			assets = worth(r.me)
			if r.mirror != nil {
				n := 0
				for p, pb := range bots {
					if p != r.me && pb != nil {
						theirs += worth(p)
						n++
					}
				}
				if n > 0 {
					theirs /= n
				}
			}
		}
		if record && seen0 == nil {
			n := 0
			for _, h := range hexes {
				if e := h.Entity; e != nil && e.Player == r.me && e.Type == arena.HIVE {
					n++
				}
			}
			if hives0 < 0 {
				hives0 = n
			} else if n > hives0 {
				seen0 = map[arena.Coords]int{}
				for i, h := range hexes {
					if h.Terrain == arena.FIELD {
						seen0[r.cells[i]] = int(h.Resources)
					}
				}
			}
		}
		last := gs.Turn == uint(turn)
		for p, pb := range bots {
			if pb == nil || (last && p != r.me) {
				continue
			}
			// the seat's view: every hex within sight of a unit of its own
			clear(seen)
			vis = vis[:0]
			for i, h := range hexes {
				if e := h.Entity; e != nil && e.Player == p {
					for _, j := range r.cover[i] {
						if !seen[j] {
							seen[j] = true
							vis = append(vis, j)
						}
					}
				}
			}
			view := &arena.GameState{
				NumPlayers:      gs.NumPlayers,
				Turn:            gs.Turn,
				Rules:           gs.Rules,
				PlayerResources: make([]uint, len(gs.PlayerResources)),
				GameOver:        gs.GameOver,
				Hexes:           make(map[arena.Coords]*arena.Hex, len(vis)),
			}
			view.PlayerResources[p] = gs.PlayerResources[p]
			copies := make([]arena.Hex, len(vis))
			ents := make([]arena.Entity, 0, len(vis))
			for k, j := range vis {
				h := &copies[k]
				*h = *hexes[j]
				if h.Entity != nil {
					ents = append(ents, *h.Entity)
					h.Entity = &ents[len(ents)-1]
				}
				view.Hexes[r.cells[j]] = h
			}
			orders := pb.Think(view, p)
			if last {
				continue
			}
			all[p] = all[p][:0]
			for k := range orders {
				all[p] = append(all[p], &orders[k])
			}
		}
		if last {
			break
		}
		if _, err := gs.ProcessOrders(all); err != nil {
			break
		}
	}
	st := bot.Stats()
	if bot.openSite >= 0 {
		st["open: site hex"] = int(bot.openSite)
	}
	if r.mirror != nil {
		st["roll: their assets"] = theirs
	}
	if mark >= 0 {
		st["roll: assets mark"] = mark
	}
	return assets, st, seen0
}
