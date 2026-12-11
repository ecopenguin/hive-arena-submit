package geministable2

import (
	"math"
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

type wallBreakTarget struct {
	hex    int
	val    float64
	urgent bool
	dist   []int
}

type wallBreakPlan struct {
	targets  []wallBreakTarget
	walledIn bool
	wallDist []int
}

// findWallBreaks scores enemy walls blocking our fields, choking our hives, or sealing our
// bees away from hand-in docks, returning top targets and a wall-aware hive return distance map.
func findWallBreaks(w *World, allHives, hiveDist []int, ticksLeft int, ctx *pvpContext) *wallBreakPlan {
	if len(w.enemyWalls) == 0 {
		return nil
	}

	freeAdj := func(h int) int {
		n := 0
		for d := 0; d < 6; d++ {
			nb := w.adj[h][d]
			if nb >= 0 && !w.isBlockedForMove(nb) {
				n++
			}
		}
		return n
	}

	walledIn := false
	for _, h := range allHives {
		if freeAdj(h) == 0 {
			walledIn = true
			break
		}
	}
	if !walledIn {
		for _, bee := range w.ourBees {
			if e := w.entity[bee]; e != nil && e.HasFlower && hiveDist[bee] < 0 {
				walledIn = true
				break
			}
		}
	}

	plan := &wallBreakPlan{
		walledIn: walledIn,
		wallDist: w.multiSourceBFSWalls(allHives, 7),
	}

	blockedFields := 0
	for _, fid := range w.fields {
		if w.resources[fid] == 0 {
			continue
		}
		isFriendly := ctx == nil || ctx.isOwnField[fid] || (ctx.enemyHiveDist != nil && ctx.enemyHiveDist[fid] < 0)
		if isFriendly && (hiveDist[fid] < 0 || (plan.wallDist[fid] > 0 && hiveDist[fid] > plan.wallDist[fid]+3)) {
			blockedFields++
		}
	}

	for _, wl := range w.enemyWalls {
		val := 0.0
		urgent := false

		// Field covered by enemy wall: recover loose flowers & regrowth value.
		if w.isField[wl] && w.resources[wl] > 0 {
			if ctx == nil || ctx.isOwnField[wl] || (ctx.enemyHiveDist != nil && ctx.enemyHiveDist[wl] < 0) {
				val += float64(w.resources[wl]) + 0.45*float64(ticksLeft)
			} else {
				val += 0.5 * float64(w.resources[wl])
			}
		}

		// Enclosing one of our hives: urgently reopen adjacent dock hexes!
		for d := 0; d < 6; d++ {
			nb := w.adj[wl][d]
			if nb < 0 {
				continue
			}
			if e := w.entity[nb]; e != nil && e.Type == arena.HIVE && e.Player == w.player {
				fa := freeAdj(nb)
				val += 18.0 / float64((1+fa)*(1+fa))
				if fa <= 1 {
					urgent = true
				}
			}
		}

		// Blocking wall separating our hive-side hexes from cut-off or severely detoured hexes/fields.
		minReach := 999
		maxDetour := 0
		hasUnreach := false
		for d := 0; d < 6; d++ {
			nb := w.adj[wl][d]
			if nb < 0 || w.terrain[nb] == arena.ROCK {
				continue
			}
			if hd := hiveDist[nb]; hd >= 0 {
				if hd < minReach {
					minReach = hd
				}
				if hd > maxDetour {
					maxDetour = hd
				}
			} else if !w.isBlockedForMove(nb) {
				hasUnreach = true
			}
		}
		if minReach <= 8 && (hasUnreach || (blockedFields > 0 && maxDetour >= minReach+4)) {
			val += 12.0
			if hasUnreach {
				urgent = true
			}
		}

		if walledIn && plan.wallDist != nil && plan.wallDist[wl] > 0 && plan.wallDist[wl] <= 12 {
			val += 16.0
			urgent = true
		}

		if val > 0.5 {
			plan.targets = append(plan.targets, wallBreakTarget{
				hex:    wl,
				val:    val,
				urgent: urgent,
			})
		}
	}

	sort.Slice(plan.targets, func(i, j int) bool {
		if math.Abs(plan.targets[i].val-plan.targets[j].val) > 1e-9 {
			return plan.targets[i].val > plan.targets[j].val
		}
		return plan.targets[i].hex < plan.targets[j].hex
	})
	if len(plan.targets) > 6 {
		plan.targets = plan.targets[:6]
	}
	for i := range plan.targets {
		plan.targets[i].dist = w.multiSourceBFSWalls([]int{plan.targets[i].hex}, 7)
	}
	return plan
}
