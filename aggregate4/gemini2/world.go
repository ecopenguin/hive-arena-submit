package geministable2

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hivehelsinki/hive-arena/arena"
)

// Fixed direction order matching arena.Coords.Neighbours().
var allDirs = [6]arena.Direction{
	arena.E, arena.NE, arena.NW, arena.W, arena.SW, arena.SE,
}

func coordsLess(a, b arena.Coords) bool {
	if a.Row != b.Row {
		return a.Row < b.Row
	}
	return a.Col < b.Col
}

// World holds the complete known map state with compact 0..N-1 hex indexing
// for fast, deterministic BFS and planning.
type World struct {
	player     int
	numPlayers int
	rules      arena.Rules
	turn       uint
	bank       uint

	mapKnown bool
	knownMap arena.MapData
	n        int
	coords   []arena.Coords
	coordID  map[arena.Coords]int
	terrain  []arena.Terrain
	adj      [][6]int // -1 if neighbor does not exist

	// Dynamic per-hex state
	resources []uint
	visible   []bool
	entity    []*arena.Entity

	// Field list (sorted by ID) and static reachability from our starting hive
	fields       []int
	isField      []bool
	reachable    []bool
	coverHubs    []bool
	d2Home       int
	startHive    int
	enemyHives   []int
	staticDist   []int // flat n*n matrix of static walk distances (rocks & enemy start hives blocked), -1 if unreachable
	bfsDistBuf   []int
	bfsQueueBuf  []int
	bfsParentBuf []int

	// Current turn's units (sorted by ID)
	ourHives []int
	ourBees  []int

	// Enemy intelligence & PvP tracking (zero runtime cost when !enemyActive)
	enemyStartSpawn  []bool
	enemyActive      bool
	enemyBeeLastSeen []int
	enemyStay        []int
	ourStay          []int
	prey             []float64
	adjEnemy         []int
	enemyBees        []int
	enemyCarriers    []int
	enemyAllHives    []int
	enemyWalls       []int
}

func newWorld() *World {
	return &World{
		coordID:   make(map[arena.Coords]int),
		startHive: -1,
	}
}

// tryKnowMap reconstructs the full map on turn 0 from the server/sim map names ("random:<seed>").
func (w *World) tryKnowMap(names []string, s *arena.GameState, player int) bool {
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
		if err != nil || !mapFitsView(m, s, player) {
			continue
		}
		w.initFromMapData(m, s, player)
		return true
	}
	return false
}

func mapFitsView(m arena.MapData, s *arena.GameState, player int) bool {
	if len(s.Hexes) == 0 {
		return false
	}
	for c, h := range s.Hexes {
		t, ok := m.Map[c]
		if !ok || t != h.Terrain {
			return false
		}
		if h.Terrain == arena.FIELD && s.Turn == 0 && h.Resources != s.Rules.FieldFlowers {
			return false
		}
	}
	for _, sp := range m.Spawns {
		if sp.Kind == arena.HIVE && sp.Player == player {
			h := s.Hexes[sp.Coords]
			return h != nil && h.Entity != nil && h.Entity.Type == arena.HIVE && h.Entity.Player == player
		}
	}
	return false
}

func (w *World) initFromMapData(m arena.MapData, s *arena.GameState, player int) {
	w.player = player
	w.numPlayers = s.NumPlayers
	w.rules = s.Rules
	w.mapKnown = true
	w.knownMap = m

	// Sort all coordinates deterministically.
	coords := make([]arena.Coords, 0, len(m.Map))
	for c := range m.Map {
		coords = append(coords, c)
	}
	sort.Slice(coords, func(i, j int) bool { return coordsLess(coords[i], coords[j]) })

	n := len(coords)
	w.n = n
	w.coords = coords
	w.coordID = make(map[arena.Coords]int, n)
	w.terrain = make([]arena.Terrain, n)
	w.adj = make([][6]int, n)
	w.resources = make([]uint, n)
	w.visible = make([]bool, n)
	w.entity = make([]*arena.Entity, n)
	w.isField = make([]bool, n)
	w.reachable = make([]bool, n)
	w.bfsDistBuf = make([]int, n)
	w.bfsQueueBuf = make([]int, n)
	w.bfsParentBuf = make([]int, n)
	w.enemyStartSpawn = make([]bool, n)
	w.enemyBeeLastSeen = make([]int, n)
	w.enemyStay = make([]int, n)
	w.ourStay = make([]int, n)
	w.prey = make([]float64, n)
	w.adjEnemy = make([]int, n)

	for i, c := range coords {
		w.coordID[c] = i
		t := m.Map[c]
		w.terrain[i] = t
		if t == arena.FIELD {
			w.isField[i] = true
			w.resources[i] = s.Rules.FieldFlowers
		}
	}
	for i, c := range coords {
		for d, dir := range allDirs {
			nb := c.Neighbour(dir)
			if id, ok := w.coordID[nb]; ok {
				w.adj[i][d] = id
			} else {
				w.adj[i][d] = -1
			}
		}
	}

	// Place initial spawns so we know our startHive and enemy hives/bees even outside FOV.
	w.enemyHives = nil
	for _, sp := range m.Spawns {
		id, ok := w.coordID[sp.Coords]
		if !ok {
			continue
		}
		if sp.Kind == arena.HIVE {
			if sp.Player == player {
				w.startHive = id
			} else {
				w.enemyHives = append(w.enemyHives, id)
			}
		} else if sp.Kind == arena.BEE && sp.Player != player {
			w.enemyStartSpawn[id] = true
		}
		w.entity[id] = &arena.Entity{Type: sp.Kind, Player: sp.Player}
	}
	sort.Ints(w.enemyHives)

	// Precompute all-pairs static walk distances (rocks and enemy hives are permanently impassable).
	w.computeStaticDistances()

	// Collect all fields reachable from our starting hive.
	w.fields = nil
	w.d2Home = 0
	for i := 0; i < n; i++ {
		if w.startHive >= 0 && w.distStatic(w.startHive, i) >= 0 {
			w.reachable[i] = true
			if w.isField[i] {
				w.fields = append(w.fields, i)
				if w.distStatic(w.startHive, i) == 2 {
					w.d2Home++
				}
			}
		}
	}
	w.computeCoverHubs()
}

// cloneStaticFrom initializes a rollout World by sharing immutable map topology and
// precomputed distance tables from src, avoiding O(N^2) recomputation per rollout.
func (w *World) cloneStaticFrom(src *World) {
	w.player = src.player
	w.numPlayers = src.numPlayers
	w.rules = src.rules
	w.mapKnown = true
	w.knownMap = src.knownMap
	w.n = src.n
	w.coords = src.coords
	w.coordID = src.coordID
	w.terrain = src.terrain
	w.adj = src.adj
	w.fields = src.fields
	w.isField = src.isField
	w.reachable = src.reachable
	w.coverHubs = src.coverHubs
	w.d2Home = src.d2Home
	w.startHive = src.startHive
	w.enemyHives = src.enemyHives
	w.staticDist = src.staticDist

	w.resources = make([]uint, src.n)
	for _, fid := range src.fields {
		w.resources[fid] = src.rules.FieldFlowers
	}
	w.visible = make([]bool, src.n)
	w.entity = make([]*arena.Entity, src.n)
	for _, sp := range src.knownMap.Spawns {
		if id, ok := src.coordID[sp.Coords]; ok {
			w.entity[id] = &arena.Entity{Type: sp.Kind, Player: sp.Player}
		}
	}
	w.bfsDistBuf = make([]int, src.n)
	w.bfsQueueBuf = make([]int, src.n)
	w.bfsParentBuf = make([]int, src.n)
	w.enemyStartSpawn = src.enemyStartSpawn
	w.enemyActive = false
	w.enemyBeeLastSeen = make([]int, src.n)
	w.enemyStay = make([]int, src.n)
	w.ourStay = make([]int, src.n)
	w.prey = make([]float64, src.n)
	w.adjEnemy = make([]int, src.n)
}

// computeCoverHubs greedily computes a compact non-overlapping set of non-field,
// non-disconnecting hive sites covering all reachable fields within d <= 2.
func (w *World) computeCoverHubs() {
	w.coverHubs = make([]bool, w.n)
	if w.startHive < 0 || len(w.fields) == 0 {
		return
	}
	uncov := make([]bool, w.n)
	uncovCnt := 0
	for _, fid := range w.fields {
		if w.distStatic(w.startHive, fid) > 2 {
			uncov[fid] = true
			uncovCnt++
		}
	}
	for uncovCnt > 0 {
		bestS := -1
		bestScore := 0.0
		for s := 0; s < w.n; s++ {
			if !w.reachable[s] || w.terrain[s] == arena.ROCK || w.coverHubs[s] || s == w.startHive {
				continue
			}
			if w.distStatic(w.startHive, s) < 2 {
				continue
			}
			sc := 0.0
			for _, fid := range w.fields {
				if !uncov[fid] {
					continue
				}
				d := w.distStatic(s, fid)
				if d == 1 {
					sc += 1.6
				} else if d == 2 {
					sc += 1.0
				}
			}
			if w.isField[s] {
				sc *= 0.65
			}
			if sc <= bestScore+1e-9 {
				continue
			}
			if w.wouldDisconnect(s) {
				continue
			}
			bestScore = sc
			bestS = s
		}
		if bestS < 0 || bestScore <= 0 {
			break
		}
		w.coverHubs[bestS] = true
		for _, fid := range w.fields {
			if uncov[fid] {
				d := w.distStatic(bestS, fid)
				if d >= 0 && d <= 2 {
					uncov[fid] = false
					uncovCnt--
				}
			}
		}
	}
}

func (w *World) computeStaticDistances() {
	n := w.n
	w.staticDist = make([]int, n*n)
	for i := range w.staticDist {
		w.staticDist[i] = -1
	}

	blocked := make([]bool, n)
	for i := 0; i < n; i++ {
		if w.terrain[i] == arena.ROCK {
			blocked[i] = true
		}
	}
	for _, eh := range w.enemyHives {
		blocked[eh] = true
	}

	q := w.bfsQueueBuf
	for src := 0; src < n; src++ {
		if w.terrain[src] == arena.ROCK {
			continue
		}
		row := w.staticDist[src*n : (src+1)*n]
		row[src] = 0
		head, tail := 0, 0
		q[tail] = src
		tail++
		for head < tail {
			u := q[head]
			head++
			du := row[u] + 1
			for d := 0; d < 6; d++ {
				v := w.adj[u][d]
				if v < 0 || row[v] >= 0 || blocked[v] {
					continue
				}
				row[v] = du
				q[tail] = v
				tail++
			}
		}
	}
}

func (w *World) distStatic(a, b int) int {
	if a < 0 || b < 0 || a >= w.n || b >= w.n {
		return -1
	}
	return w.staticDist[a*w.n+b]
}

// update synchronizes World with the current turn's GameState.
func (w *World) update(s *arena.GameState, player int, mapNames func() []string) {
	w.player = player
	w.numPlayers = s.NumPlayers
	w.rules = s.Rules
	prevTurn := w.turn
	w.turn = s.Turn
	if player >= 0 && player < len(s.PlayerResources) {
		w.bank = s.PlayerResources[player]
	}

	if !w.mapKnown && s.Turn == 0 && mapNames != nil {
		w.tryKnowMap(mapNames(), s, player)
	}
	if !w.mapKnown {
		w.ensureUnknownHexes(s, player)
	}

	// Simulate regrowth for out-of-FOV fields when crossing a regrowth turn.
	if w.rules.RegrowInterval > 0 && s.Turn > prevTurn {
		for t := prevTurn + 1; t <= s.Turn; t++ {
			if t%w.rules.RegrowInterval == 0 {
				for _, fid := range w.fields {
					if w.resources[fid] > 0 && w.resources[fid] < w.rules.FieldFlowers {
						w.resources[fid]++
					}
				}
			}
		}
	}

	// Reset visibility and clear stale friendly entities; keep known stationary
	// enemy entities outside FOV until stale timeout.
	for i := 0; i < w.n; i++ {
		w.visible[i] = false
		w.adjEnemy[i] = 0
		if w.entity[i] != nil && w.entity[i].Player == player {
			w.entity[i] = nil
		}
	}
	if !w.enemyActive && s.Turn > 0 {
		for p, res := range s.PlayerResources {
			if p != player && res > 0 {
				w.enemyActive = true
				break
			}
		}
	}
	if w.enemyActive && s.Turn > prevTurn {
		for i := 0; i < w.n; i++ {
			if w.prey[i] > 0 {
				w.prey[i] *= 0.97
				if w.prey[i] < 0.01 {
					w.prey[i] = 0
				}
			}
		}
	}

	// Apply visible hexes from s.Hexes and detect active opponent behavior.
	for c, h := range s.Hexes {
		id, ok := w.coordID[c]
		if !ok {
			continue
		}
		w.visible[id] = true
		if !w.mapKnown {
			w.terrain[id] = h.Terrain
		}
		if s.Turn > 0 && !w.enemyActive {
			if h.Terrain == arena.FIELD && h.Resources < w.resources[id] && w.ourStay[id] == 0 && (h.Entity == nil || h.Entity.Player != player) {
				w.enemyActive = true
			}
			if h.Entity != nil && h.Entity.Player != player {
				switch h.Entity.Type {
				case arena.WALL:
					w.enemyActive = true
				case arena.HIVE:
					if !slices.Contains(w.enemyHives, id) {
						w.enemyActive = true
					}
				case arena.BEE:
					if h.Entity.HasFlower || !w.enemyStartSpawn[id] {
						w.enemyActive = true
					}
				}
			}
		}
		w.resources[id] = h.Resources
		if h.Entity != nil {
			ec := *h.Entity
			w.entity[id] = &ec
		} else {
			w.entity[id] = nil
		}
	}

	// Collect our hives/bees and enemy units in deterministic ID order.
	w.ourHives = w.ourHives[:0]
	w.ourBees = w.ourBees[:0]
	w.enemyBees = w.enemyBees[:0]
	w.enemyCarriers = w.enemyCarriers[:0]
	w.enemyAllHives = w.enemyAllHives[:0]
	w.enemyWalls = w.enemyWalls[:0]
	curTurn := int(w.turn)
	for i := 0; i < w.n; i++ {
		e := w.entity[i]
		if e == nil {
			w.ourStay[i] = 0
			w.enemyStay[i] = 0
			continue
		}
		if e.Player == player {
			w.enemyStay[i] = 0
			switch e.Type {
			case arena.HIVE:
				w.ourHives = append(w.ourHives, i)
				if w.startHive < 0 {
					w.startHive = i
				}
				w.ourStay[i] = 0
			case arena.BEE:
				w.ourBees = append(w.ourBees, i)
				w.ourStay[i]++
			default:
				w.ourStay[i] = 0
			}
			continue
		}
		w.ourStay[i] = 0
		switch e.Type {
		case arena.HIVE:
			w.enemyAllHives = append(w.enemyAllHives, i)
			w.enemyStay[i] = 0
		case arena.WALL:
			w.enemyWalls = append(w.enemyWalls, i)
			w.enemyStay[i] = 0
		case arena.BEE:
			if w.visible[i] {
				w.enemyBees = append(w.enemyBees, i)
				w.enemyStay[i]++
				w.enemyBeeLastSeen[i] = curTurn
				if e.HasFlower {
					w.enemyCarriers = append(w.enemyCarriers, i)
					if w.enemyActive {
						w.prey[i] += 1.0
					}
				}
				for d := 0; d < 6; d++ {
					if nb := w.adj[i][d]; nb >= 0 {
						w.adjEnemy[nb]++
					}
				}
			} else {
				age := curTurn - w.enemyBeeLastSeen[i]
				if age > 4 && (w.enemyStay[i] < 5 || age > 30) {
					w.entity[i] = nil
					w.enemyStay[i] = 0
				}
			}
		}
	}
}

// ensureUnknownHexes is a fallback when the map seed is unavailable (e.g., static map files).
func (w *World) ensureUnknownHexes(s *arena.GameState, player int) {
	added := false
	var newCoords []arena.Coords
	for c := range s.Hexes {
		if _, ok := w.coordID[c]; !ok {
			newCoords = append(newCoords, c)
			added = true
		}
	}
	if !added {
		return
	}
	all := make([]arena.Coords, 0, len(w.coords)+len(newCoords))
	all = append(all, w.coords...)
	all = append(all, newCoords...)
	sort.Slice(all, func(i, j int) bool { return coordsLess(all[i], all[j]) })

	// Rebuild compact arrays preserving previously known terrain/resources.
	oldCoordID := w.coordID
	oldTerrain := w.terrain
	oldRes := w.resources
	oldEnt := w.entity

	n := len(all)
	w.n = n
	w.coords = all
	w.coordID = make(map[arena.Coords]int, n)
	w.terrain = make([]arena.Terrain, n)
	w.adj = make([][6]int, n)
	w.resources = make([]uint, n)
	w.visible = make([]bool, n)
	w.entity = make([]*arena.Entity, n)
	w.isField = make([]bool, n)
	w.reachable = make([]bool, n)
	w.bfsDistBuf = make([]int, n)
	w.bfsQueueBuf = make([]int, n)
	w.bfsParentBuf = make([]int, n)
	w.enemyStartSpawn = make([]bool, n)
	w.enemyBeeLastSeen = make([]int, n)
	w.enemyStay = make([]int, n)
	w.ourStay = make([]int, n)
	w.prey = make([]float64, n)
	w.adjEnemy = make([]int, n)
	w.fields = nil
	w.enemyHives = nil

	for i, c := range all {
		w.coordID[c] = i
		if oldID, ok := oldCoordID[c]; ok {
			w.terrain[i] = oldTerrain[oldID]
			w.resources[i] = oldRes[oldID]
			w.entity[i] = oldEnt[oldID]
		}
		if h, ok := s.Hexes[c]; ok {
			w.terrain[i] = h.Terrain
			w.resources[i] = h.Resources
			if h.Entity != nil {
				ec := *h.Entity
				w.entity[i] = &ec
			}
		}
		if w.terrain[i] == arena.FIELD {
			w.isField[i] = true
			w.fields = append(w.fields, i)
		}
		if w.entity[i] != nil && w.entity[i].Type == arena.HIVE {
			if w.entity[i].Player == player && w.startHive < 0 {
				w.startHive = i
			} else if w.entity[i].Player != player {
				w.enemyHives = append(w.enemyHives, i)
			}
		}
		w.reachable[i] = w.terrain[i] != arena.ROCK
	}
	for i, c := range all {
		for d, dir := range allDirs {
			if id, ok := w.coordID[c.Neighbour(dir)]; ok {
				w.adj[i][d] = id
			} else {
				w.adj[i][d] = -1
			}
		}
	}
	w.computeStaticDistances()
}

// isStaticBlocked returns true if a hex cannot be walked through (rock, any hive, wall, or enemy entity).
func (w *World) isBlockedForMove(id int) bool {
	if id < 0 || id >= w.n {
		return true
	}
	if w.terrain[id] == arena.ROCK {
		return true
	}
	e := w.entity[id]
	if e == nil {
		return false
	}
	if e.Type == arena.HIVE || e.Type == arena.WALL {
		return true
	}
	// Enemy bees are also obstacles.
	if e.Player != w.player {
		return true
	}
	return false
}

// multiSourceBFS computes shortest walk distances from sources (sources have dist 0)
// through hexes where !isBlockedForMove(v). Returns a fresh slice of length w.n (-1 if unreachable).
func (w *World) multiSourceBFS(sources []int) []int {
	return w.multiSourceBFSBlocked(sources, nil)
}

// multiSourceBFSBlocked computes shortest walk distances from sources (sources have dist 0)
// through hexes where !isBlockedForMove(v) and (blocked == nil || !blocked[v]).
func (w *World) multiSourceBFSBlocked(sources []int, blocked []bool) []int {
	dist := make([]int, w.n)
	for i := range dist {
		dist[i] = -1
	}
	q := w.bfsQueueBuf
	head, tail := 0, 0
	for _, s := range sources {
		if s >= 0 && s < w.n && dist[s] < 0 {
			dist[s] = 0
			q[tail] = s
			tail++
		}
	}
	for head < tail {
		u := q[head]
		head++
		du := dist[u] + 1
		for d := 0; d < 6; d++ {
			v := w.adj[u][d]
			if v < 0 || dist[v] >= 0 || w.isBlockedForMove(v) || (blocked != nil && blocked[v]) {
				continue
			}
			dist[v] = du
			q[tail] = v
			tail++
		}
	}
	return dist
}

// distFromSource computes shortest walk distances from a single source (treating rocks, hives, walls, enemy entities as blocked).
func (w *World) distFromSource(src int) []int {
	return w.multiSourceBFS([]int{src})
}

// weightedMultiSourceBFS runs deterministic Dijkstra from sources (dist 0).
// When wallCost > 0, enemy walls are traversable at that step cost. When adjPenalty > 0,
// distances are scaled by 4 and stepping onto hexes adjacent to visible enemy bees adds adjPenalty * adjEnemy[v].
func (w *World) weightedMultiSourceBFS(sources []int, blocked []bool, wallCost, adjPenalty int) []int {
	dist := make([]int, w.n)
	for i := range dist {
		dist[i] = -1
	}
	scale := 1
	if adjPenalty > 0 {
		scale = 4
	}
	type pqNode struct {
		d  int
		id int
	}
	heap := make([]pqNode, 0, 64)
	push := func(n pqNode) {
		heap = append(heap, n)
		idx := len(heap) - 1
		for idx > 0 {
			p := (idx - 1) / 2
			if heap[p].d < heap[idx].d || (heap[p].d == heap[idx].d && heap[p].id <= heap[idx].id) {
				break
			}
			heap[p], heap[idx] = heap[idx], heap[p]
			idx = p
		}
	}
	pop := func() pqNode {
		top := heap[0]
		last := len(heap) - 1
		heap[0] = heap[last]
		heap = heap[:last]
		idx := 0
		for {
			l, r := 2*idx+1, 2*idx+2
			best := idx
			if l < len(heap) && (heap[l].d < heap[best].d || (heap[l].d == heap[best].d && heap[l].id < heap[best].id)) {
				best = l
			}
			if r < len(heap) && (heap[r].d < heap[best].d || (heap[r].d == heap[best].d && heap[r].id < heap[best].id)) {
				best = r
			}
			if best == idx {
				break
			}
			heap[idx], heap[best] = heap[best], heap[idx]
			idx = best
		}
		return top
	}

	for _, s := range sources {
		if s >= 0 && s < w.n && dist[s] < 0 {
			dist[s] = 0
			push(pqNode{d: 0, id: s})
		}
	}
	for len(heap) > 0 {
		cur := pop()
		if cur.d != dist[cur.id] {
			continue
		}
		for d := 0; d < 6; d++ {
			v := w.adj[cur.id][d]
			if v < 0 || w.terrain[v] == arena.ROCK || (blocked != nil && blocked[v]) {
				continue
			}
			step := scale
			if e := w.entity[v]; e != nil {
				if e.Type == arena.HIVE || (e.Player != w.player && e.Type == arena.BEE) {
					continue
				}
				if e.Type == arena.WALL {
					if e.Player == w.player || wallCost <= 0 {
						continue
					}
					step = wallCost * scale
				}
			}
			if adjPenalty > 0 && w.adjEnemy[v] > 0 {
				step += adjPenalty * w.adjEnemy[v]
			}
			nd := cur.d + step
			if dist[v] < 0 || nd < dist[v] {
				dist[v] = nd
				push(pqNode{d: nd, id: v})
			}
		}
	}
	return dist
}

// multiSourceBFSWalls computes walk distances from sources allowing enemy walls at wallCost.
func (w *World) multiSourceBFSWalls(sources []int, wallCost int) []int {
	if len(w.enemyWalls) == 0 {
		return w.multiSourceBFS(sources)
	}
	return w.weightedMultiSourceBFS(sources, nil, wallCost, 0)
}

// dangerReturnDist computes 4x-scaled return distances around persistent blockers and adjacent enemy bees.
func (w *World) dangerReturnDist(sources []int, blocked []bool, wallCost int) []int {
	return w.weightedMultiSourceBFS(sources, blocked, wallCost, 10)
}

// dirBetween returns the direction from a to adjacent hex b, and whether they are adjacent.
func (w *World) dirBetween(a, b int) (arena.Direction, bool) {
	for d := 0; d < 6; d++ {
		if w.adj[a][d] == b {
			return allDirs[d], true
		}
	}
	return "", false
}

// isAdjacentToOurHive returns true if hex id has an adjacent friendly hive.
func (w *World) isAdjacentToOurHive(id int) bool {
	for d := 0; d < 6; d++ {
		nb := w.adj[id][d]
		if nb >= 0 && w.entity[nb] != nil && w.entity[nb].Type == arena.HIVE && w.entity[nb].Player == w.player {
			return true
		}
	}
	return false
}

// fieldNeed returns how many flowers must be harvested from field id to bring it to <= 1.
// Fields under any hive return 0.
func (w *World) fieldNeed(id int) int {
	if !w.isField[id] || !w.reachable[id] {
		return 0
	}
	if w.entity[id] != nil && w.entity[id].Type == arena.HIVE {
		return 0
	}
	if w.resources[id] <= 1 {
		return 0
	}
	return int(w.resources[id] - 1)
}
