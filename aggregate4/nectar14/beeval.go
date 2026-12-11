package nectarstable14

import (
	"fmt"
	"math"
)

// Stats only (2026-12-08, the sparse-map stall): the worth the spawn rule
// put on each bee it made (its option's rate over the horizon, capped by
// the work left) against what the bee brought in: its collects (and
// flowers taken off their bees) over the first BeeValTurns turns of its
// life. By the turn it was made. Nothing here changes the play.

const beeValTurns = 151 // SpawnHorizon, about

type beeVal struct {
	turn int
	val  float64
	task uint8
	site bool    // a hive site was planned when it was made
	net  float64 // that site's worth
	born int
	got  int // its collects in its first beeValTurns turns
}

func beeValBucket(t int) string {
	switch {
	case t < 30:
		return "a<30"
	case t < 90:
		return "b30-89"
	case t < 150:
		return "c90-149"
	case t < 300:
		return "d150-299"
	}
	return ""
}

// beeBorn: a bee of ours seen for the first time: the spawn of last turn
// that made it (the first not yet matched)
func (b *Bot) beeBorn(m *beeMem) {
	for i, v := range b.beeVals {
		if v.turn == b.turn-1 {
			v.born = b.turn
			m.bv = &v
			if b.cfg.SpawnCal > 0 && b.preMap == nil {
				b.calBees = append(b.calBees, &v)
			}
			b.beeVals = append(b.beeVals[:i], b.beeVals[i+1:]...)
			k := beeValBucket(v.turn)
			if k == "" {
				return
			}
			b.stats["beeval: "+k+" bees"]++
			b.stats["beeval: "+k+" worth x10"] += int(10*v.val + 0.5)
			b.stats[fmt.Sprintf("beeval: %s %s bees", k, taskNames[v.task])]++
			b.stats[fmt.Sprintf("beeval: %s %s worth x10", k, taskNames[v.task])] += int(10*v.val + 0.5)
			if b.hives != nil && len(b.hives) == 1 {
				b.stats["beeval: "+k+" one-hive bees"]++
			}
			break
		}
	}
	// spawns that made no bee
	j := 0
	for _, v := range b.beeVals {
		if v.turn >= b.turn-1 {
			b.beeVals[j] = v
			j++
		}
	}
	b.beeVals = b.beeVals[:j]
}

// beeGot: bee m brought in a flower
func (b *Bot) beeGot(m *beeMem) {
	v := m.bv
	if v == nil || b.turn-v.born > beeValTurns {
		return
	}
	v.got++
	k := beeValBucket(v.turn)
	if k == "" {
		return
	}
	b.stats["beeval: "+k+" got"]++
	b.stats[fmt.Sprintf("beeval: %s %s got", k, taskNames[v.task])]++
}

// spawnCal (SpawnCal, SpawnCalFrom, SpawnCalMin): what our bees made from
// turn SpawnCalFrom on have collected so far against the worth the spawn
// rule put on them, pro rata over their first beeValTurns turns (bees at
// least 20 turns old, worth at least 10 flowers of them in all), times
// SpawnCal: a new bee's worth is cut by it (at most to SpawnCalMin of it,
// never raised). 1: no cut (too few bees yet, or SpawnCal off).
func (b *Bot) spawnCal() float64 {
	k := b.cfg.SpawnCal
	if k <= 0 || b.preMap != nil {
		return 1
	}
	got, due := 0.0, 0.0
	for _, v := range b.calBees {
		age := b.turn - v.born
		if v.turn < b.cfg.SpawnCalFrom || age < 20 {
			continue
		}
		got += float64(v.got)
		due += v.val * float64(min(age, beeValTurns)) / beeValTurns
	}
	if due < 10 {
		return 1
	}
	f := math.Max(b.cfg.SpawnCalMin, math.Min(1, k*got/due))
	if f < 1 {
		b.stats["spawn cal: turns cut"]++
	}
	return f
}
