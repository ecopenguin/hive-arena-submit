package mapclass

import "fmt"

// The bucket edges, chosen from the distributions of seeds 1-200000 of each
// player count (README.md: the reasoning and the sizes). They are fixed
// here so that the same seeds always land in the same buckets.

// edges: one player count's edges
type edges struct {
	// food: fields per seat (fields / players) below leanBelow is lean, from
	// richFrom on rich, mid between (about the tertiles)
	leanBelow, richFrom float64
	// clumped: effective clusters (1/hhi) below this (about the median);
	// scattered otherwise
	clumpBelow float64
	// 3+ players: walled when the cut walling a start hive off from all the
	// others is at most this many hexes (about the narrowest 5-10% of maps)
	walledMax int
	// 3+ players: safe when safeShare (fields 4+ steps nearer us than any
	// other hive, per seat's fair part) is at least this (about the median)
	safeFrom float64
	// flags, about the quartiles: homepoor at most homePoorMax and homerich
	// at least homeRichFrom of walk10Share (fields within 10 steps per fair
	// part); clumpy at most clumpyMax and spread at least spreadFrom of
	// effective clusters
	homePoorMax, homeRichFrom float64
	clumpyMax, spreadFrom     float64
}

var bucketEdges = map[int]edges{
	2: {leanBelow: 21.5, richFrom: 26, clumpBelow: 5.4, homePoorMax: 1, homeRichFrom: 1.41, clumpyMax: 3.88, spreadFrom: 7.16},
	3: {leanBelow: 20.5, richFrom: 26, clumpBelow: 7.57, walledMax: 6, safeFrom: 0.635, homePoorMax: 1.12, homeRichFrom: 1.57, clumpyMax: 5.26, spreadFrom: 10.16},
	4: {leanBelow: 18, richFrom: 22, clumpBelow: 7.09, walledMax: 6, safeFrom: 0.583, homePoorMax: 1.26, homeRichFrom: 1.73, clumpyMax: 4.7, spreadFrom: 9.95},
	6: {leanBelow: 15.5, richFrom: 19, clumpBelow: 9.26, walledMax: 6, safeFrom: 0.357, homePoorMax: 1.8, homeRichFrom: 2.25, clumpyMax: 4.15, spreadFrom: 14.3},
}

// 2 players: the narrowest terrain cut between the start hives (split.go's)
// is the first axis, exact up to twoOpenFrom-1 hexes; from twoOpenFrom on a
// map is open. halfFrom: the cut divides the fields into halves when the
// fields on our side of it (pocketOfAll: the cut nearest our hive, the cut
// included, of all the fields) are at least this share; else it hugs a
// start hive (home).
const (
	twoOpenFrom = 9
	halfFrom    = 0.4
)

// twoSplits: how each 2-player cut class is split further, so that every
// bucket keeps 500+ seeds in 1-200000: "food2" lean / fed (fed: mid and
// rich), "food" lean / mid / rich, "pos" half / home, "clump" clumped /
// scattered; "pos>" applies the rest to the half maps only (the home maps
// of that cut stay one bucket).
var twoSplits = map[int][]string{
	1:           {"food2"},
	2:           {"food2"},
	3:           {"food"},
	4:           {"pos>", "food"},
	5:           {"pos", "food", "clump>half"},
	6:           {"pos", "food"},
	7:           {"pos", "food", "clump"},
	8:           {"pos", "food", "clump>home"},
	twoOpenFrom: {"food", "clump"},
}

type bucket struct {
	parts []string
	flags []string
}

func (b bucket) name() string {
	s := ""
	for i, p := range b.parts {
		if i > 0 {
			s += "-"
		}
		s += p
	}
	return s
}

func food(e edges, m *measures) string {
	switch {
	case m.fieldsPerSeat < e.leanBelow:
		return "lean"
	case m.fieldsPerSeat >= e.richFrom:
		return "rich"
	}
	return "mid"
}

func clump(e edges, m *measures) string {
	if m.effClu < e.clumpBelow {
		return "clumped"
	}
	return "scattered"
}

// classify: a map's bucket and flags (no bucket for a player count without
// edges)
func classify(m *measures) bucket {
	e, ok := bucketEdges[m.players]
	if !ok {
		return bucket{}
	}
	var b bucket
	if m.players == 2 {
		k := int(m.mean.cut)
		class := min(k, twoOpenFrom)
		if class == twoOpenFrom {
			b.parts = append(b.parts, "open")
		} else {
			b.parts = append(b.parts, fmt.Sprintf("cut%d", k))
		}
		pos := "home"
		if m.mean.pocket/float64(m.fields) >= halfFrom {
			pos = "half"
		}
		for _, s := range twoSplits[class] {
			switch s {
			case "food2":
				if f := food(e, m); f == "lean" {
					b.parts = append(b.parts, f)
				} else {
					b.parts = append(b.parts, "fed")
				}
			case "food":
				b.parts = append(b.parts, food(e, m))
			case "pos":
				b.parts = append(b.parts, pos)
			case "pos>":
				b.parts = append(b.parts, pos)
				if pos == "home" {
					return addFlags(e, m, b)
				}
			case "clump":
				b.parts = append(b.parts, clump(e, m))
			case "clump>half", "clump>home":
				if pos == s[len("clump>"):] {
					b.parts = append(b.parts, clump(e, m))
				}
			}
		}
		return addFlags(e, m, b)
	}
	if int(m.mean.cut) <= e.walledMax {
		b.parts = []string{"walled", food(e, m)}
	} else {
		crowd := "contested"
		if m.mean.safe/m.fieldsPerSeat >= e.safeFrom {
			crowd = "safe"
		}
		b.parts = []string{food(e, m), crowd}
	}
	return addFlags(e, m, b)
}

func addFlags(e edges, m *measures, b bucket) bucket {
	home := m.mean.walk10 / m.fieldsPerSeat
	if home <= e.homePoorMax {
		b.flags = append(b.flags, "homepoor")
	}
	if home >= e.homeRichFrom {
		b.flags = append(b.flags, "homerich")
	}
	if m.effClu <= e.clumpyMax {
		b.flags = append(b.flags, "clumpy")
	}
	if m.effClu >= e.spreadFrom {
		b.flags = append(b.flags, "spread")
	}
	return b
}
