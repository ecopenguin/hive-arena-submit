package nectarstable14

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hivehelsinki/hive-arena/arena"
)

// The map as a dense grid: a hex is row*W + col (doubled coordinates, so
// half of the grid is unused). Everything the bot computes is an array over
// this grid.

const inf = int16(30000)

const (
	tOff     = iota // not a hex of the map
	tUnknown        // not seen yet (unknown map): counted as open ground
	tEmpty
	tField
	tRock
)

const (
	eNone = iota
	eBee
	eHive
	eWall
)

var dirNames = [6]arena.Direction{arena.E, arena.NE, arena.NW, arena.W, arena.SW, arena.SE}
var dirOff = [6][2]int{{0, 2}, {-1, 1}, {-1, -1}, {0, -2}, {1, -1}, {1, 1}}

type ent struct {
	kind   uint8
	owner  int8
	flower bool
}

// setup: the grid, from the map of the game's seed when a map name fits
// what we see, else an empty grid that is filled in as hexes are seen
func (b *Bot) setup(s *arena.GameState) {
	b.players = s.NumPlayers
	var m *arena.MapData
	if b.preMap != nil {
		m = b.preMap
	} else if b.mapNames != nil {
		m, b.mapSeed = learnMapSeed(b.mapNames(), s, b.me)
	}
	if m != nil {
		b.mapKnown, b.mapData = true, m
		rows, cols := 0, 0
		for c := range m.Map {
			rows, cols = max(rows, c.Row+1), max(cols, c.Col+1)
		}
		b.H, b.W = rows, cols
	} else {
		// room for the largest random map (radius 14) and some more
		b.H, b.W = 40, 80
		for c := range s.Hexes {
			b.H, b.W = max(b.H, c.Row+12), max(b.W, c.Col+24)
		}
	}
	b.N = b.H * b.W
	n := b.N
	b.terr = make([]uint8, n)
	b.nb = make([][6]int32, n)
	b.fieldID = make([]int32, n)
	b.ent = make([]ent, n)
	b.visible = make([]bool, n)
	b.pass = make([]bool, n)
	b.home = make([]int16, n)
	b.ehome = make([]int16, n)
	b.heat = make([]float32, n)
	b.prey = make([]float32, n)
	b.adjE = make([]int8, n)
	b.blockS = make([]bool, n)
	b.resv = make([]int16, n)
	b.beeAt = make([]int16, n)
	b.pillar = make([]bool, n)
	b.wall = make([]bool, n)
	b.standFor = make([]uint8, n)
	b.standOwner = make([]int8, n)
	b.standSeen = make([]int32, n)
	b.enemyAt = make([]float32, n)
	b.wallDist = make([]int16, n)
	b.raid = make([]int16, n)
	b.row = make([]int16, n)
	b.col = make([]int16, n)
	for i := range n {
		b.fieldID[i] = -1
		b.row[i], b.col[i] = int16(i/b.W), int16(i%b.W)
		for d, o := range dirOff {
			r, c := i/b.W+o[0], i%b.W+o[1]
			if r < 0 || r >= b.H || c < 0 || c >= b.W {
				b.nb[i][d] = -1
			} else {
				b.nb[i][d] = int32(r*b.W + c)
			}
		}
	}
	if m != nil {
		for c, t := range m.Map {
			i := b.idx(c)
			switch t {
			case arena.EMPTY:
				b.terr[i] = tEmpty
			case arena.FIELD:
				b.terr[i] = tField
			case arena.ROCK:
				b.terr[i] = tRock
			}
		}
		for i := range n {
			if b.terr[i] == tField {
				b.addField(int32(i), int(s.Rules.FieldFlowers))
			}
		}
		for _, sp := range m.Spawns {
			if sp.Kind == arena.HIVE {
				b.ent[b.idx(sp.Coords)] = ent{kind: eHive, owner: int8(sp.Player)}
			}
		}
	} else {
		for i := range n {
			if (i/b.W+i%b.W)%2 == 0 {
				b.terr[i] = tUnknown
			}
		}
	}
	b.structVer = 1
}

func (b *Bot) idx(c arena.Coords) int32 {
	if c.Row < 0 || c.Row >= b.H || c.Col < 0 || c.Col >= b.W {
		return -1
	}
	return int32(c.Row*b.W + c.Col)
}

func (b *Bot) coord(i int32) arena.Coords {
	return arena.Coords{Row: int(i) / b.W, Col: int(i) % b.W}
}

func (b *Bot) hexDist(i, j int32) int {
	dr := int(b.row[i]) - int(b.row[j])
	if dr < 0 {
		dr = -dr
	}
	dc := int(b.col[i]) - int(b.col[j])
	if dc < 0 {
		dc = -dc
	}
	return dr + max(0, (dc-dr)/2)
}

func (b *Bot) addField(hex int32, stock int) {
	b.fieldID[hex] = int32(len(b.fields))
	b.fields = append(b.fields, field{hex: hex, stock: stock, alive: stock > 0, holder: -1})
	b.fd = append(b.fd, nil)
	b.fdVer = append(b.fdVer, 0)
}

// learnMapSeed: the map of a name "random:<seed>" that fits what we see on
// the first turn, and its seed; nil if none does
func learnMapSeed(names []string, s *arena.GameState, player int) (*arena.MapData, int64) {
	for _, name := range names {
		rest, ok := strings.CutPrefix(name, "random:")
		if !ok {
			continue
		}
		seed, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			continue
		}
		m, err := arena.GenerateMap(s.NumPlayers, seed, arena.DefaultMapSettings())
		if err != nil || len(s.Hexes) == 0 {
			continue
		}
		fit := true
		for c, h := range s.Hexes {
			if t, ok := m.Map[c]; !ok || t != h.Terrain {
				fit = false
				break
			}
			if e := h.Entity; e != nil && e.Type == arena.HIVE && s.Turn == 0 {
				found := false
				for _, sp := range m.Spawns {
					if sp.Kind == arena.HIVE && sp.Coords == c && sp.Player == e.Player {
						found = true
					}
				}
				fit = fit && found
			}
		}
		if fit {
			return &m, seed
		}
	}
	return nil, 0
}

// observe: the turn's view into the grid. Bees are kept only while seen;
// hives and walls are remembered until their hex is seen without them;
// fields keep their last count, with the regrowth they had since.
func (b *Bot) observe(s *arena.GameState) {
	b.turn = int(s.Turn)
	b.rules = s.Rules
	b.maxTurn = int(s.Rules.MaxTurns)
	if b.maxTurn == 0 {
		b.maxTurn = 1 << 20
	}
	b.bank = int(s.PlayerResources[b.me])
	reg := int(s.Rules.RegrowInterval)
	if reg > 0 && b.turn > 0 && b.turn%reg == 0 && b.lastRegrow != b.turn {
		b.lastRegrow = b.turn
		for i := range b.fields {
			if f := &b.fields[i]; f.stock > 0 && f.stock < int(s.Rules.FieldFlowers) {
				f.stock++
			}
		}
	}
	for i := range b.fields {
		b.fields[i].lastSeen = b.fields[i].seen
		b.fields[i].prev, b.fields[i].seenNow = b.fields[i].stock, false
	}
	for i := range b.visible {
		b.visible[i] = false
		if b.ent[i].kind == eBee {
			b.ent[i] = ent{}
		}
	}
	changed := false
	var newFields []int32
	for c, h := range s.Hexes {
		i := b.idx(c)
		if i < 0 {
			continue
		}
		b.visible[i] = true
		if !b.mapKnown {
			t := uint8(tEmpty)
			switch h.Terrain {
			case arena.FIELD:
				t = tField
			case arena.ROCK:
				t = tRock
			}
			if b.terr[i] != t {
				b.terr[i] = t
				changed = true
				if t == tField {
					newFields = append(newFields, i)
				}
			}
		}
		if id := b.fieldID[i]; id >= 0 {
			f := &b.fields[id]
			f.stock = int(h.Resources)
			f.seen, f.seenNow = b.turn, true
		}
		var e ent
		if h.Entity != nil {
			switch h.Entity.Type {
			case arena.BEE:
				e = ent{kind: eBee, owner: int8(h.Entity.Player), flower: h.Entity.HasFlower}
			case arena.HIVE:
				e = ent{kind: eHive, owner: int8(h.Entity.Player)}
			case arena.WALL:
				e = ent{kind: eWall, owner: int8(h.Entity.Player)}
			}
		}
		old := b.ent[i]
		if (old.kind == eHive || old.kind == eWall) != (e.kind == eHive || e.kind == eWall) || (old.kind == eHive && old.owner != e.owner) {
			changed = true
		}
		b.ent[i] = e
	}
	if len(newFields) > 0 {
		sort.Slice(newFields, func(i, j int) bool { return newFields[i] < newFields[j] })
		for _, i := range newFields {
			h := s.Hexes[b.coord(i)]
			b.addField(i, int(h.Resources))
			f := &b.fields[len(b.fields)-1]
			f.prev, f.seen, f.seenNow, f.lastSeen = f.stock, b.turn, true, b.turn
		}
	}
	// our units, in a fixed order
	b.bees = b.bees[:0]
	b.hives = b.hives[:0]
	b.ehives = b.ehives[:0]
	b.ebees = b.ebees[:0]
	for i := range b.N {
		e := b.ent[i]
		switch {
		case e.kind == eBee && int(e.owner) == b.me:
			b.bees = append(b.bees, bee{at: int32(i), flower: e.flower, dir: -1, to: -1, goal: -2})
		case e.kind == eBee:
			b.ebees = append(b.ebees, int32(i))
		case e.kind == eHive && int(e.owner) == b.me:
			b.hives = append(b.hives, int32(i))
		case e.kind == eHive:
			b.ehives = append(b.ehives, int32(i))
		}
	}
	if !b.mapKnown {
		// hexes in sight that the view does not list are not part of the map
		fov := s.Rules.FieldOfView
		mark := func(at int32) {
			c := b.coord(at)
			for r := c.Row - fov; r <= c.Row+fov; r++ {
				for cl := c.Col - 2*fov; cl <= c.Col+2*fov; cl++ {
					o := arena.Coords{Row: r, Col: cl}
					if (r+cl)%2 != 0 || c.Distance(o) > fov {
						continue
					}
					if i := b.idx(o); i >= 0 && !b.visible[i] && b.terr[i] == tUnknown {
						b.terr[i] = tOff
						changed = true
					}
				}
			}
		}
		for _, be := range b.bees {
			mark(be.at)
		}
		for _, h := range b.hives {
			mark(h)
		}
	}
	// pillars: bees that have stood on their hex for a while. Out of sight,
	// one of theirs is taken to be still there.
	need := uint8(max(1, b.cfg.PillarTurns))
	for i := range b.N {
		e := b.ent[i]
		was := b.pillar[i]
		switch {
		case e.kind == eBee && int8(b.standOwner[i]) == e.owner:
			if int(e.owner) == b.me {
				// the same bee of ours only if it meant to stay
				if m := b.memAt[int32(i)]; m == nil || m.to >= 0 {
					b.standFor[i] = 0
				}
			} else if b.turn-int(b.standSeen[i]) > 1 {
				b.standFor[i] = 0 // not seen last turn: another sighting
			}
			if b.standFor[i] < 250 {
				b.standFor[i]++
			}
			b.standSeen[i] = int32(b.turn)
		case e.kind == eBee:
			b.standOwner[i], b.standFor[i] = e.owner, 1
			b.standSeen[i] = int32(b.turn)
		case b.visible[i] || int(b.standOwner[i]) == b.me:
			b.standFor[i] = 0
		case b.standFor[i] > 0 && b.turn-int(b.standSeen[i]) > 40:
			b.standFor[i] = 0 // out of sight for long: it may be gone
		}
		b.pillar[i] = b.standFor[i] >= need
		if b.cfg.CampPillar && !b.pillar[i] && e.kind == eBee && int(e.owner) == b.me {
			// our bee on a field with flowers to collect: it collects there
			// (CampPillar); one with a flower away from our hives is passing
			if id := b.fieldID[i]; id >= 0 && b.fields[id].alive && b.fields[id].stock >= 2 && (!e.flower || b.handIn(int32(i))) {
				b.pillar[i] = true
			}
		}
		if b.pillar[i] && b.cfg.SealPass && int(b.standOwner[i]) == b.me && b.sealRoom(int32(i)) && !b.plugShut(int32(i)) {
			b.pillar[i] = false // our seal lets us through (SealPass)
		}
		if b.pillar[i] != was {
			changed = true
		}
	}
	if changed {
		b.structVer++
	}
	b.anyWall = false
	for i := range b.N {
		t := b.terr[i]
		k := b.ent[i].kind
		// a wall is ground that costs WallSteps steps: it can be broken
		open := t == tEmpty || t == tField || t == tUnknown
		b.pass[i] = open && k != eHive
		b.wall[i] = open && k == eWall
		b.anyWall = b.anyWall || b.wall[i]
		b.beeAt[i] = -1
		b.adjE[i] = 0
	}
	for i, be := range b.bees {
		b.beeAt[be.at] = int16(i)
	}
	for _, e := range b.ebees {
		for _, n := range b.nb[e] {
			if n >= 0 {
				b.adjE[n]++
			}
		}
	}
	sort.Slice(b.ehives, func(i, j int) bool { return b.ehives[i] < b.ehives[j] })
	b.maxEnemy = max(b.maxEnemy, len(b.ebees))
}

// bfs: steps from the sources over open hexes (bees do not count), not
// through the hexes of block. A source is its own start even when blocked.
// A wall is a hex that costs WallSteps steps to step onto.
func (b *Bot) bfs(dist []int16, src []int32, block []bool) {
	for i := range dist {
		dist[i] = inf
	}
	if b.anyWall {
		b.bfsWalls(dist, src, block)
		return
	}
	q := b.queue[:0]
	for _, s := range src {
		if dist[s] == inf {
			dist[s] = 0
			q = append(q, s)
		}
	}
	for h := 0; h < len(q); h++ {
		c := q[h]
		d := dist[c] + 1
		for _, n := range b.nb[c] {
			if n >= 0 && dist[n] == inf && b.pass[n] && (block == nil || !block[n]) {
				dist[n] = d
				// a bee that has stood on its hex for long can be walked up
				// to, not through
				if !b.pillar[n] {
					q = append(q, n)
				}
			}
		}
	}
	b.queue = q
}

// bfsWalls: the same with walls on the map: hexes are taken in order of
// distance, from a list per distance
func (b *Bot) bfsWalls(dist []int16, src []int32, block []bool) {
	w := int16(max(1, b.cfg.WallSteps))
	bk := b.buckets
	for i := range bk {
		bk[i] = bk[i][:0]
	}
	put := func(d int16, h int32) {
		for int(d) >= len(bk) {
			bk = append(bk, nil)
		}
		bk[d] = append(bk[d], h)
	}
	for _, s := range src {
		if dist[s] != 0 {
			dist[s] = 0
			put(0, s)
		}
	}
	for d := 0; d < len(bk); d++ {
		for k := 0; k < len(bk[d]); k++ {
			c := bk[d][k]
			if dist[c] != int16(d) || (d > 0 && b.pillar[c]) {
				continue
			}
			// the way runs from n onto c: it is c that has to be stepped on
			nd := int16(d) + 1
			if b.wall[c] {
				nd = int16(d) + w
			}
			for _, n := range b.nb[c] {
				if n < 0 || !b.pass[n] || (block != nil && block[n]) {
					continue
				}
				if nd < dist[n] {
					dist[n] = nd
					put(nd, n)
				}
			}
		}
	}
	b.buckets = bk
}

// fieldDist: steps from every hex to field fi (kept until a hive or a wall
// changes)
func (b *Bot) fieldDist(fi int) []int16 {
	if b.fdVer[fi] != b.structVer || b.fd[fi] == nil {
		if b.fd[fi] == nil {
			b.fd[fi] = make([]int16, b.N)
		}
		b.bfs(b.fd[fi], []int32{b.fields[fi].hex}, nil)
		b.fdVer[fi] = b.structVer
	}
	return b.fd[fi]
}

// handIn: hex c is next to one of our hives
func (b *Bot) handIn(c int32) bool {
	for _, n := range b.nb[c] {
		if n >= 0 && b.ent[n].kind == eHive && int(b.ent[n].owner) == b.me {
			return true
		}
	}
	return false
}

func (b *Bot) nextToEnemyHive(c int32) bool {
	for _, n := range b.nb[c] {
		if n >= 0 && b.ent[n].kind == eHive && int(b.ent[n].owner) != b.me {
			return true
		}
	}
	return false
}

// maps: the distance and pressure maps of the turn
func (b *Bot) maps() {
	src := b.src[:0]
	for _, h := range b.hives {
		for _, n := range b.nb[h] {
			if n >= 0 && b.pass[n] && !b.wall[n] && !b.pillar[n] && !(b.ent[n].kind == eBee && int(b.ent[n].owner) != b.me) {
				src = append(src, n)
			}
		}
	}
	b.sealed = false
	if b.cfg.RingSeal > 0 && len(b.hives) > 0 {
		open := 0
		for _, h := range b.hives {
			for _, n := range b.nb[h] {
				if n >= 0 && b.pass[n] && !b.wall[n] && !(b.ent[n].kind == eBee && int(b.ent[n].owner) != b.me) {
					open++
				}
			}
		}
		if open <= 1 {
			b.sealT++
		} else {
			b.sealT = 0
		}
		if b.sealT >= b.cfg.RingSeal {
			b.sealed = true
			b.stats["ring sealed turns"]++
		}
	}
	if len(src) == 0 || b.sealed {
		src = b.walledIn(src)
	}
	b.bfs(b.home, src, nil)
	if b.cfg.Relay > 0 && b.cfg.RelayHome > 0 {
		// a hex next to one of our bees standing by a hive: one step from a
		// hand-in hex, through the relay (RelayHome 1: only by a hive with no
		// free hex to hand in on)
		open := func(n int32) bool {
			return n >= 0 && b.pass[n] && !b.wall[n] && !b.pillar[n] && !(b.ent[n].kind == eBee && int(b.ent[n].owner) != b.me)
		}
		src = src[:0]
		for _, h := range b.hives {
			if b.cfg.RelayHome == 1 {
				free := false
				for _, n := range b.nb[h] {
					free = free || open(n)
				}
				if free {
					continue
				}
			}
			for _, c := range b.nb[h] {
				if c < 0 || b.beeAt[c] < 0 || b.ent[c].flower || !b.pillar[c] {
					continue
				}
				for _, x := range b.nb[c] {
					if open(x) && !b.handIn(x) {
						src = append(src, x)
					}
				}
			}
		}
		if len(src) > 0 {
			if b.homeTmp == nil {
				b.homeTmp = make([]int16, b.N)
			}
			b.bfs(b.homeTmp, src, nil)
			for i, d := range b.homeTmp {
				if d < inf && d+1 < b.home[i] {
					b.home[i] = d + 1
				}
			}
		}
	}
	src = src[:0]
	for _, h := range b.ehives {
		for _, n := range b.nb[h] {
			if n >= 0 && b.pass[n] && !b.wall[n] {
				src = append(src, n)
			}
		}
	}
	b.bfs(b.ehome, src, nil)
	if b.cfg.GuardHaz > 0 {
		// their empty bees on the move: the ones that can take a flower soon
		// (a bee that has stood on its hex for long is seen to stay)
		src = src[:0]
		for _, e := range b.ebees {
			if !b.ent[e].flower && !b.pillar[e] {
				src = append(src, e)
			}
		}
		b.bfs(b.raid, src, nil)
	}
	b.src = src

	// pressure: where their bees are and have been lately, fading; and a
	// floor near their hives
	decay := float32(b.cfg.HeatDecay)
	hr := b.cfg.HeatRange
	wd := float32(b.cfg.WallDecay)
	for i := range b.heat {
		b.heat[i] *= decay
		b.prey[i] *= float32(b.cfg.PreyDecay)
		b.enemyAt[i] *= wd
	}
	for _, e := range b.ebees {
		b.enemyAt[e] += 1 - wd
	}
	for _, e := range b.ebees {
		for i := range b.N {
			if b.terr[i] == tOff || b.terr[i] == tRock {
				continue
			}
			d := b.hexDist(e, int32(i))
			if d < hr {
				if v := 1 - float32(d)/float32(hr); v > b.heat[i] {
					b.heat[i] = v
				}
			}
		}
		if b.ent[e].flower && b.preyCounts(e) {
			b.prey[e] += 1
		}
	}
	if b.cfg.PreyHome {
		// where their loaded bees stood: last turn, and the turn before
		if b.preyPrev1 == nil {
			b.preyPrev1, b.preyPrev2 = make([]bool, b.N), make([]bool, b.N)
		}
		b.preyPrev2, b.preyPrev1 = b.preyPrev1, b.preyPrev2
		for i := range b.preyPrev1 {
			b.preyPrev1[i] = false
		}
		for _, e := range b.ebees {
			if b.ent[e].flower {
				b.preyPrev1[e] = true
			}
		}
	}
}

// preyCounts: whether the loaded bee of theirs on e counts as a flower passing
// (PreyHome: only one on its way home: newly seen, or a step nearer their
// hives than where one stood last turn and not where one stood two turns
// ago; a bee that waits or steps back and forth carries nothing past)
func (b *Bot) preyCounts(e int32) bool {
	if !b.cfg.PreyHome {
		return true
	}
	if b.preyPrev1 == nil {
		b.preyPrev1, b.preyPrev2 = make([]bool, b.N), make([]bool, b.N)
	}
	seen, nearer := false, false
	check := func(p int32) {
		if p >= 0 && b.preyPrev1[p] {
			seen = true
			if b.ehome[e] < b.ehome[p] || b.ehome[p] >= inf {
				nearer = true
			}
		}
	}
	check(e)
	for _, p := range b.nb[e] {
		check(p)
	}
	return !seen || (nearer && !b.preyPrev2[e])
}

// heatAt: pressure on hex c, with the floor their hives give
func (b *Bot) heatAt(c int32) float64 {
	h := float64(b.heat[c])
	if d := b.ehome[c]; d < inf {
		if v := b.cfg.BaseHeat * (1 - float64(d)/b.cfg.BaseRange); v > h {
			h = v
		}
	}
	return h
}

// enemyNext: a bee of theirs next to hex c (this turn)
func (b *Bot) enemyNext(c int32) bool {
	for _, n := range b.nb[c] {
		if n >= 0 {
			if e := b.ent[n]; e.kind == eBee && int(e.owner) != b.me {
				return true
			}
		}
	}
	return false
}

// plugShut (PlugPassShut): a hex of the plug that is up, with a bee of
// theirs next to it: no way through for our paths
func (b *Bot) plugShut(c int32) bool {
	s := b.split
	if b.cfg.PlugPassShut <= 0 || s == nil || !b.plugUp || (b.cfg.PlugPassShut == 2 && !s.wide) {
		return false
	}
	return slices.Contains(s.plug, c) && b.enemyNext(c)
}
