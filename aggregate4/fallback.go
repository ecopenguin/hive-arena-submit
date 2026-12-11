package aggregate4

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	geministable2 "team-bot/aggregate4/gemini2"
	"team-bot/aggregate4/mapclass"
	nectarstable14 "team-bot/aggregate4/nectar14"

	"github.com/hivehelsinki/hive-arena/arena"
)

// Plug, then fall back (user, 2026-12-10): on 3-gap maps play
// nectar-stable13 with its plug; gemini-stable1 thinks along every turn in
// the shadow (it sees the real state, its orders are not sent), and once
// the plug has failed it plays the rest of the game.
//
// Name: "plugfall:<rule>[,<rule>...]", a rule one of
//
//	drop     the plug was dropped for good (a hive or bees of theirs inside)
//	held<N>  a plug was planned and has not held by turn N
//	built<K> a plug was planned and has not held by T4 + W + K: T4 the turn
//	         our 4th bee is first seen, W the longest walk from our hive to a
//	         hex of our home cut (mapclass.HomeCut, at most 3 hexes; user,
//	         2026-12-10: the plug should stand then)
//	n14      nectar-stable14 plays, so it must be given (aggregate1 also
//	         had nectar-stable13 without it; p-aggregate1 keeps only the
//	         copies it plays); drop also takes its PlugEnough drop (too
//	         little behind the plug)
//	K=V      a nectar-stable14 setting (any field of its Config)
//	fresh    gemini-stable1 starts at the fallback turn (no shadow before):
//	         it is shown the game's turn 0 first (kept from then; its orders
//	         dropped), as it learns the map and sets up only at turn 0
//
// The fallback is for good once taken.

func newPlugFall(name string) (sub, bool) {
	rules, ok := strings.CutPrefix(name, "plugfall:")
	if !ok {
		return sub{}, false
	}
	drop, heldBy, fresh, n14 := false, 0, false, false
	var sets []string // Key=value: nectar-stable14 settings (bots.go setFields)
	builtK := -1
	for _, r := range strings.Split(rules, ",") {
		switch {
		case r == "drop":
			drop = true
		case r == "n14":
			n14 = true
		case r == "fresh":
			fresh = true
		case strings.HasPrefix(r, "built"):
			k, err := strconv.Atoi(r[len("built"):])
			if err != nil {
				return sub{}, false
			}
			builtK = k
		case strings.HasPrefix(r, "held"):
			n, err := strconv.Atoi(r[len("held"):])
			if err != nil {
				return sub{}, false
			}
			heldBy = n
		case strings.Contains(r, "="):
			sets = append(sets, r)
		default:
			return sub{}, false
		}
	}
	logAt, _ := strconv.Atoi(os.Getenv("PLUGFALL_LOG"))
	if !n14 {
		return sub{}, false
	}
	c := nectarstable14.Default()
	c.PlanMs = planMs
	if setFields(&c, strings.Join(sets, ",")) != nil {
		return sub{}, false
	}
	var prim primary = nectarstable14.New(c)
	shadow := geministable2.New()
	fell := false
	turn := 0
	var first *arena.GameState
	loggedHeld := false
	t4, walkW := -1, -1 // the 4th bee's turn; the longest walk to the home cut (-1: no cut)
	var names func() []string
	think := func(s *arena.GameState, p int) []arena.Order {
		turn++
		if first == nil {
			first = s.Clone()
			if seed, ok := fitSeed(names, s); ok {
				if cut, walk, err := mapclass.HomeCut(s.NumPlayers, seed, p, 3); err == nil && len(cut) > 0 {
					walkW = slices.Max(walk)
				}
			}
		}
		if t4 < 0 {
			bees := 0
			for _, h := range s.Hexes {
				if e := h.Entity; e != nil && e.Type == arena.BEE && e.Player == p {
					bees++
				}
			}
			if bees >= 4 {
				t4 = int(s.Turn)
			}
		}
		if fell {
			return shadow.Think(s, p)
		}
		var so []arena.Order
		if !fresh {
			so = shadow.Think(s, p)
		}
		po := prim.Think(s, p)
		st := prim.Stats()
		if logAt > 0 && turn == logAt {
			// PLUGFALL_LOG=<turn>: nectar-stable13's plug counts then (stderr)
			var ks []string
			for k, v := range st {
				if strings.HasPrefix(k, "plug:") || strings.HasPrefix(k, "split:") {
					ks = append(ks, fmt.Sprintf("%s=%d", k, v))
				}
			}
			sort.Strings(ks)
			fmt.Fprintf(os.Stderr, "PLUGFALL seat %d turn %d t4 %d walk %d bank %v: %s\n", p, turn, t4, walkW, s.PlayerResources, strings.Join(ks, "; "))
		}
		planned := st["plug: hexes"] > 0
		_, held := st["plug: held from turn"]
		late := builtK >= 0 && planned && !held && walkW >= 0 && t4 >= 0 && int(s.Turn) > t4+walkW+builtK
		if logAt > 0 && held && !loggedHeld {
			loggedHeld = true
			fmt.Fprintf(os.Stderr, "PLUGFALL held at turn %d: t4 %d walk %d slack %d\n", st["plug: held from turn"], t4, walkW, st["plug: held from turn"]-t4-walkW)
		}
		if late || drop && (st["plug: dropped for good (a hive of theirs inside)"] > 0 || st["plug: dropped for good (their bees inside, PlugInside)"] > 0 || st["plug: dropped, too little behind the fallback (PlugEnough)"] > 0) ||
			heldBy > 0 && planned && !held && turn >= heldBy {
			fell = true
			if logAt > 0 {
				fmt.Fprintf(os.Stderr, "PLUGFALL fell at turn %d (planned %v, held %v, t4 %d, walk %d)\n", s.Turn, planned, held, t4, walkW)
			}
			if fresh {
				shadow = geministable2.New()
				shadow.SetMapNames(names)
				shadow.Think(first, p)
				so = shadow.Think(s, p)
			}
			return so
		}
		return po
	}
	mapNames := func(f func() []string) {
		names = f
		prim.SetMapNames(f)
		shadow.SetMapNames(f)
	}
	return sub{think, mapNames}, true
}

// primary: the plugging bot plugfall plays first
type primary interface {
	Think(*arena.GameState, int) []arena.Order
	Stats() map[string]int
	SetMapNames(func() []string)
}
