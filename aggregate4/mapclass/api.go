// Package mapclass measures a random map (arena.GenerateMap's, as cmd/match
// and the server make it) and sorts it into an archetype bucket; the
// command tools/mapclass writes the seed lists. See
// tools/mapclass/README.md for the measures and the buckets.
package mapclass

import (
	"fmt"

	"github.com/hivehelsinki/hive-arena/arena"
)

// Measures: one map's measures
type Measures = measures

// Meter measures maps; it keeps its buffers between maps (one a goroutine)
type Meter = meter

// NewMeter: a meter; allSeats measures the cut for every seat (the maps are
// symmetric: seat 0 alone by default)
func NewMeter(allSeats bool) *Meter { return &meter{allSeats: allSeats} }

// Measure: the map of that player count and seed, measured
func (mt *meter) Measure(players int, seed int64) (Measures, error) {
	return mt.measure(players, seed)
}

// Bucket: the bucket name of a map (as the seed lists p<N>-<bucket>.txt
// name it; "" for a player count without buckets)
func Bucket(players int, seed int64) (string, error) {
	m, err := NewMeter(false).measure(players, seed)
	if err != nil {
		return "", err
	}
	return classify(&m).name(), nil
}

// HomeCut: the narrowest terrain cut walling the hive of seat off from the
// other start hives (the one nearest it, as the measures' cut), if it is at
// most limit hexes: its hexes and the walk to each from the hive (steps, 1
// next to it). nil when the cut is wider.
func HomeCut(players int, seed int64, seat, limit int) (cut []arena.Coords, walk []int, err error) {
	m, err := arena.GenerateMap(players, seed, arena.DefaultMapSettings())
	if err != nil {
		return nil, nil, err
	}
	hives := make([]C, players)
	for _, s := range m.Spawns {
		if s.Kind == arena.HIVE {
			hives[s.Player] = s.Coords
		}
	}
	if seat < 0 || seat >= players {
		return nil, nil, fmt.Errorf("seat %d of %d", seat, players)
	}
	mt := NewMeter(false)
	mt.load(m, hives)
	n := len(mt.cells)
	mt.setNeighbours(mt.src, hives[seat], false)
	clear(mt.snk)
	for q, hq := range hives {
		if q != seat {
			mt.setNeighbours(mt.snk, hq, true)
		}
	}
	if mt.minCut(limit+1, true) > limit {
		return nil, nil, nil
	}
	d := make([]int32, n)
	mt.walk(hives[seat], d)
	for _, v := range mt.cut {
		cut = append(cut, mt.cells[v])
		walk = append(walk, int(d[v]))
	}
	return cut, walk, nil
}
