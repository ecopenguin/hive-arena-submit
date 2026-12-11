package mapclass

import (
	"github.com/hivehelsinki/hive-arena/arena"
)

type C = arena.Coords

const inf = 1 << 28

// maxCut: the ring two steps around a start hive has 12 hexes, so a cut
// between start hives is never larger
const maxCut = 12

// The hex directions in arena's order (E, NE, NW, W, SW, SE): direction k's
// opposite is (k+3)%6
var dirs = [6]C{{Row: 0, Col: 2}, {Row: -1, Col: 1}, {Row: -1, Col: -1}, {Row: 0, Col: -2}, {Row: 1, Col: -1}, {Row: 1, Col: 1}}

// meter: one worker's buffers, reused from map to map (nothing is allocated
// per hex in the loops)
type meter struct {
	allSeats bool // cut measures for every seat (default: seat 0, the maps being symmetric)

	w, h  int     // grid of doubled coordinates
	index []int32 // grid cell -> walkable hex (-1: rock, a hive or off the map)

	// the walkable hexes but the start hives, in row-then-column order
	cells []C
	adj   [][6]int32 // neighbour in each direction (-1: none)
	field []bool

	dist  [][]int32 // per seat: steps from its hive (its neighbours: 1; -1: not reached)
	queue []int32
	mark  []int32 // stamps (marked when == stamp)
	stamp int32
	src   []bool
	snk   []bool
	side  []bool
	cut   []int32

	// flow network, node splitting: in(v)=2v, out(v)=2v+1; arc u*7+k: k=0
	// in->out (on an in node) or its reverse (on an out node); k=1..6 on an
	// out node out(v)->in(adj[v][k-1]), on an in node the reverse of
	// out(adj[v][k-1])->in(v). The sources' and sinks' S and T arcs are left
	// out: the search starts from every source's in node and ends at a
	// sink's out node.
	capa  []int32
	prevA []int32 // arc that reached a node (-1: not reached; -2: a start)
}

// load: the map's walkable hexes, without the hives
func (mt *meter) load(m arena.MapData, hives []C) {
	mt.h, mt.w = 0, 0
	for c := range m.Map {
		mt.h, mt.w = max(mt.h, c.Row+1), max(mt.w, c.Col+1)
	}
	mt.index = grow(mt.index, mt.w*mt.h)
	for i := range mt.index {
		mt.index[i] = -1
	}
	// row-then-column order without sorting: walk the grid
	mt.cells = mt.cells[:0]
	for r := range mt.h {
		for c := range mt.w {
			t, ok := m.Map[C{Row: r, Col: c}]
			if !ok || !t.IsWalkable() || isHive(hives, C{Row: r, Col: c}) {
				continue
			}
			mt.index[r*mt.w+c] = int32(len(mt.cells))
			mt.cells = append(mt.cells, C{Row: r, Col: c})
		}
	}
	n := len(mt.cells)
	mt.adj = grow(mt.adj, n)
	mt.field = grow(mt.field, n)
	for i, c := range mt.cells {
		mt.field[i] = m.Map[c] == arena.FIELD
		for k, d := range dirs {
			mt.adj[i][k] = mt.at(C{Row: c.Row + d.Row, Col: c.Col + d.Col})
		}
	}
	mt.queue = grow(mt.queue, 2*n)[:0]
	mt.mark = grow(mt.mark, 2*n)
	clear(mt.mark)
	mt.stamp = 0
	mt.src, mt.snk, mt.side = grow(mt.src, n), grow(mt.snk, n), grow(mt.side, n)
	mt.capa = grow(mt.capa, 2*n*7)
	mt.prevA = grow(mt.prevA, 2*n)
}

func isHive(hives []C, c C) bool {
	for _, h := range hives {
		if h == c {
			return true
		}
	}
	return false
}

func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

func (mt *meter) at(c C) int32 {
	if c.Row < 0 || c.Col < 0 || c.Row >= mt.h || c.Col >= mt.w {
		return -1
	}
	return mt.index[c.Row*mt.w+c.Col]
}

// walk: steps from a hive into d
func (mt *meter) walk(hive C, d []int32) {
	for i := range d {
		d[i] = -1
	}
	q := mt.queue[:0]
	for _, o := range dirs {
		if j := mt.at(C{Row: hive.Row + o.Row, Col: hive.Col + o.Col}); j >= 0 && d[j] < 0 {
			d[j] = 1
			q = append(q, j)
		}
	}
	for k := 0; k < len(q); k++ {
		v := q[k]
		for _, w := range mt.adj[v] {
			if w >= 0 && d[w] < 0 {
				d[w] = d[v] + 1
				q = append(q, w)
			}
		}
	}
	mt.queue = q[:0]
}

// setNeighbours: s[v] for the hexes next to hive h (add: keep what is set)
func (mt *meter) setNeighbours(s []bool, h C, add bool) {
	if !add {
		clear(s)
	}
	for _, o := range dirs {
		if j := mt.at(C{Row: h.Row + o.Row, Col: h.Col + o.Col}); j >= 0 {
			s[j] = true
		}
	}
}

// minCut: the fewest walkable hexes whose blocking separates mt.src from
// mt.snk, found by augmenting paths (each adds one hex to the cut). It stops
// at limit (the cut is then limit or more: it cannot beat a cut already
// had). With sides, mt.side is the hexes on the sources' side of the cut
// nearest them (the cut included) and mt.cut that cut.
func (mt *meter) minCut(limit int, sides bool) int {
	n := len(mt.cells)
	c := mt.capa
	for v := range n {
		in, out := 2*v*7, (2*v+1)*7
		if mt.src[v] || mt.snk[v] {
			c[in] = inf
		} else {
			c[in] = 1
		}
		c[out] = 0
		for k := range 6 {
			c[in+1+k] = 0
			if mt.adj[v][k] >= 0 {
				c[out+1+k] = inf
			} else {
				c[out+1+k] = 0
			}
		}
	}
	mt.cut = mt.cut[:0]
	size := 0
	for size < limit && mt.augment(true) {
		size++
	}
	if sides && size < limit {
		mt.augment(false) // (fails: marks what the sources reach)
		mt.cut = mt.cut[:0]
		for v := range n {
			mt.side[v] = mt.prevA[2*v] != -1
			if mt.side[v] && mt.prevA[2*v+1] == -1 {
				mt.cut = append(mt.cut, int32(v))
			}
		}
	}
	return size
}

// arcHead: the node arc a leads to
func (mt *meter) arcHead(a int32) int32 {
	u, k := a/7, a%7
	v := u / 2
	if k == 0 {
		return u ^ 1
	}
	w := mt.adj[v][k-1]
	if u%2 == 1 { // out(v) -> in(w)
		return 2 * w
	}
	return 2*w + 1 // in(v) -> out(w), the reverse arc
}

// augment: one shortest augmenting path from a source to a sink (push:
// send one unit along it); false: none, and prevA marks what was reached
func (mt *meter) augment(push bool) bool {
	n := len(mt.cells)
	for i := range 2 * n {
		mt.prevA[i] = -1
	}
	q := mt.queue[:0]
	for v := range n {
		if mt.src[v] {
			mt.prevA[2*v] = -2
			q = append(q, int32(2*v))
		}
	}
	end := int32(-1)
	for k := 0; k < len(q) && end < 0; k++ {
		u := q[k]
		base := u * 7
		for s := int32(0); s < 7; s++ {
			a := base + s
			if mt.capa[a] <= 0 {
				continue
			}
			w := mt.arcHead(a)
			if mt.prevA[w] != -1 {
				continue
			}
			mt.prevA[w] = a
			if w%2 == 1 && mt.snk[w/2] {
				end = w
				break
			}
			q = append(q, w)
		}
	}
	mt.queue = q[:0]
	if end < 0 {
		return false
	}
	if push {
		for w := end; mt.prevA[w] != -2; {
			a := mt.prevA[w]
			mt.capa[a]--
			mt.capa[mt.arcRev(a)]++
			w = a / 7
		}
	}
	return true
}

// arcRev: the reverse of arc a (k=0: the other half of the hex; k>0:
// the opposite direction's slot on the neighbour's other node)
func (mt *meter) arcRev(a int32) int32 {
	u, k := a/7, a%7
	if k == 0 {
		return (u ^ 1) * 7
	}
	w := mt.adj[u/2][k-1]
	back := int32((k-1+3)%6 + 1)
	if u%2 == 1 { // out(v)->in(w): its reverse is in(w)->out(v), on in(w)
		return (2*w)*7 + back
	}
	return (2*w+1)*7 + back // in(v)->out(w): its reverse is out(w)->in(v)
}

// gaps: the cut's hexes in groups of neighbours (a passage two hexes wide is
// one gap), and the widest group
func (mt *meter) gaps() (count, widest int) {
	mt.stamp += 2
	inCut, done := mt.stamp-1, mt.stamp
	for _, v := range mt.cut {
		mt.mark[v] = inCut
	}
	for _, v := range mt.cut { // (in index order)
		if mt.mark[v] == done {
			continue
		}
		count++
		size := 0
		q := append(mt.queue[:0], v)
		mt.mark[v] = done
		for k := 0; k < len(q); k++ {
			size++
			for _, w := range mt.adj[q[k]] {
				if w >= 0 && mt.mark[w] == inCut {
					mt.mark[w] = done
					q = append(q, w)
				}
			}
		}
		mt.queue = q[:0]
		widest = max(widest, size)
	}
	return count, widest
}

// seatStats: what one seat has around its start hive
type seatStats struct {
	ring4    float64 // fields at most 4 hexes from the hive (as the crow flies)
	walk6    float64 // fields at most 6 steps away (a step: the hive's neighbours are 1)
	walk10   float64 // ... at most 10
	nearest  float64 // steps to the nearest field
	vor      float64 // fields nearer this hive than any other by walking (ties shared)
	safe     float64 // fields 4 or more steps nearer this hive than any other
	cut      float64 // fewest hexes walling this hive off from all the others
	gaps     float64 // groups of neighbouring hexes in that cut
	widest   float64 // the widest group
	pocket   float64 // fields on the hive's side of that cut (the cut nearest the hive; the cut included)
	cutNext  float64 // fewest hexes walling this hive off from one other hive alone (the narrowest over the others)
	hiveWalk float64 // steps to the nearest other hive (a neighbour of it)
	hiveHex  float64 // hexes to the nearest other hive
	farSide  float64 // 2 players: fields on our side of the cut nearest the other hive, the cut left out (split.go's share)
}

// measures: one map's numbers (see README.md)
type measures struct {
	seed                      int64
	players                   int
	radius, hexes, walkable   int
	rockShare                 float64
	fields, flowers           int
	fieldsPerSeat             float64
	open                      float64 // mean walkable neighbours of a walkable hex
	clusters, largest         int
	largestShare, hhi, effClu float64
	seat                      []seatStats
	mean, spread              seatStats // over the seats measured; spread: largest less smallest
}

func (mt *meter) measure(players int, seed int64) (measures, error) {
	m, err := arena.GenerateMap(players, seed, arena.DefaultMapSettings())
	if err != nil {
		return measures{}, err
	}
	r := measures{seed: seed, players: players}
	hives := make([]C, players)
	for _, s := range m.Spawns {
		if s.Kind == arena.HIVE {
			hives[s.Player] = s.Coords
		}
	}
	maxRow := 0
	for c, t := range m.Map {
		r.hexes++
		maxRow = max(maxRow, c.Row)
		if t == arena.FIELD {
			r.fields++
		}
		if t.IsWalkable() {
			r.walkable++
		}
	}
	r.radius = maxRow / 2
	r.rockShare = float64(r.hexes-r.walkable) / float64(r.hexes)
	r.flowers = r.fields * int(arena.DefaultRules().FieldFlowers)
	r.fieldsPerSeat = float64(r.fields) / float64(players)

	mt.load(m, hives)
	n := len(mt.cells)
	nbs := 0
	for v := range n {
		for _, w := range mt.adj[v] {
			if w >= 0 {
				nbs++
			}
		}
	}
	r.open = float64(nbs) / float64(n)

	// clusters: fields joined through neighbouring fields
	mt.stamp++
	seen := mt.stamp
	for v := range n {
		if !mt.field[v] || mt.mark[v] == seen {
			continue
		}
		size := 0
		q := append(mt.queue[:0], int32(v))
		mt.mark[v] = seen
		for k := 0; k < len(q); k++ {
			size++
			for _, w := range mt.adj[q[k]] {
				if w >= 0 && mt.field[w] && mt.mark[w] != seen {
					mt.mark[w] = seen
					q = append(q, w)
				}
			}
		}
		mt.queue = q[:0]
		r.clusters++
		r.largest = max(r.largest, size)
		f := float64(size) / float64(r.fields)
		r.hhi += f * f
	}
	r.largestShare = float64(r.largest) / float64(r.fields)
	r.effClu = 1 / r.hhi

	for len(mt.dist) < players {
		mt.dist = append(mt.dist, nil)
	}
	for p, h := range hives {
		mt.dist[p] = grow(mt.dist[p], n)
		mt.walk(h, mt.dist[p])
	}
	cutSeats := 1
	if mt.allSeats {
		cutSeats = players
	}
	r.seat = make([]seatStats, players)
	for p, h := range hives {
		s := &r.seat[p]
		s.nearest = -1
		dp := mt.dist[p]
		for v := range n {
			if !mt.field[v] {
				continue
			}
			d := dp[v]
			if mt.cells[v].Distance(h) <= 4 {
				s.ring4++
			}
			if d >= 0 && d <= 6 {
				s.walk6++
			}
			if d >= 0 && d <= 10 {
				s.walk10++
			}
			if d >= 0 && (s.nearest < 0 || float64(d) < s.nearest) {
				s.nearest = float64(d)
			}
			best, ties, other := int32(inf), 0, int32(inf)
			for q := range players {
				dq := mt.dist[q][v]
				if dq < 0 {
					dq = inf
				}
				if q != p {
					other = min(other, dq)
				}
				if dq < best {
					best, ties = dq, 1
				} else if dq == best {
					ties++
				}
			}
			if d >= 0 && d == best {
				s.vor += 1 / float64(ties)
			}
			if d >= 0 && d+4 <= other {
				s.safe++
			}
		}
		nearWalk, nearHex := int32(inf), inf
		for q, hq := range hives {
			if q == p {
				continue
			}
			w := int32(inf)
			for _, o := range dirs {
				if j := mt.at(C{Row: hq.Row + o.Row, Col: hq.Col + o.Col}); j >= 0 && dp[j] >= 0 {
					w = min(w, dp[j])
				}
			}
			if w < nearWalk || (w == nearWalk && hq.Distance(h) < nearHex) {
				nearWalk, nearHex = w, hq.Distance(h)
			}
		}
		s.hiveWalk, s.hiveHex = float64(nearWalk), float64(nearHex)
		if p >= cutSeats {
			continue
		}
		// the cut walling this hive off from all the others
		mt.setNeighbours(mt.src, h, false)
		clear(mt.snk)
		for q, hq := range hives {
			if q != p {
				mt.setNeighbours(mt.snk, hq, true)
			}
		}
		s.cut = float64(mt.minCut(maxCut+1, true))
		gc, gw := mt.gaps()
		s.gaps, s.widest = float64(gc), float64(gw)
		for v := range n {
			if mt.side[v] && mt.field[v] {
				s.pocket++
			}
		}
		if players == 2 {
			s.cutNext = s.cut
			// the cut nearest the other hive (split.go's): the fields on our
			// side of it, the cut left out
			mt.src, mt.snk = mt.snk, mt.src
			mt.minCut(maxCut+1, true)
			mt.src, mt.snk = mt.snk, mt.src
			for v := range n {
				if !mt.side[v] && mt.field[v] {
					s.farSide++
				}
			}
			continue
		}
		// the narrowest wall between this hive and any one other hive (at
		// most the cut from all of them; each search stops at the best yet)
		best := int(s.cut)
		for q, hq := range hives {
			if q != p && best > 1 {
				mt.setNeighbours(mt.snk, hq, false)
				best = min(best, mt.minCut(best, false))
			}
		}
		s.cutNext = float64(best)
	}
	r.mean, r.spread = summarize(r.seat[:cutSeats], r.seat)
	return r, nil
}

// the seatStats fields, in output order; cutOnly: the ones measured for
// seat 0 only unless allSeats
func (s *seatStats) fields() []*float64 {
	return []*float64{&s.ring4, &s.walk6, &s.walk10, &s.nearest, &s.vor, &s.safe,
		&s.cut, &s.gaps, &s.widest, &s.pocket, &s.cutNext, &s.hiveWalk, &s.hiveHex, &s.farSide}
}

var seatNames = []string{"ring4", "walk6", "walk10", "nearest", "vor", "safe",
	"cut", "gaps", "widest", "pocket", "cutNext", "hiveWalk", "hiveHex", "farSide"}

var cutOnly = map[string]bool{"cut": true, "gaps": true, "widest": true, "pocket": true, "cutNext": true, "farSide": true}

// summarize: mean and spread over the seats (the cut measures over cutSeats)
func summarize(cutSeats, seats []seatStats) (mean, spread seatStats) {
	mf, sf := mean.fields(), spread.fields()
	for i, name := range seatNames {
		over := seats
		if cutOnly[name] {
			over = cutSeats
		}
		lo, hi, sum := float64(inf), -float64(inf), 0.0
		for k := range over {
			v := *over[k].fields()[i]
			lo, hi, sum = min(lo, v), max(hi, v), sum+v
		}
		*mf[i] = sum / float64(len(over))
		*sf[i] = hi - lo
	}
	return mean, spread
}
