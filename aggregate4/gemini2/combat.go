package geministable2

import (
	"math"
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

type taggedOrder struct {
	pri   float64
	order arena.Order
}

type robPost struct {
	hex  int
	val  float64
	dist []int
}

type pvpContext struct {
	ticksLeft      int
	enemyHiveDist  []int
	enemyEmptyDist []int
	fieldKeep      []int
	isOwnField     []bool
	stripVal       []float64
	guardVal       []float64
	urgentGuard    []bool
	robPosts       []robPost
	ownLiveFields  int
}

func fieldVuln(res uint) float64 {
	switch {
	case res <= 1:
		return 1.0
	case res == 2:
		return 0.55
	case res == 3:
		return 0.25
	default:
		return 0.10
	}
}

// computePvPContext evaluates field ownership (keep=1 vs strip=0), enemy proximity threats,
// root regrowth anchoring, and profitable carrier/farmer rob-camping posts.
func computePvPContext(w *World, hiveDist []int) *pvpContext {
	regrow := int(w.rules.RegrowInterval)
	ticksLeft := 0
	if regrow > 0 && w.rules.MaxTurns > 0 {
		ticksLeft = int((w.rules.MaxTurns-1)/uint(regrow)) - int(w.turn/uint(regrow))
		if ticksLeft < 0 {
			ticksLeft = 0
		}
	}

	enemyHiveDist := w.multiSourceBFS(w.enemyAllHives)

	var emptyEnemies []int
	var movingEmptyEnemies []int
	for _, eb := range w.enemyBees {
		if e := w.entity[eb]; e != nil && !e.HasFlower {
			emptyEnemies = append(emptyEnemies, eb)
			if w.enemyStay[eb] < 2 {
				movingEmptyEnemies = append(movingEmptyEnemies, eb)
			}
		}
	}
	var enemyEmptyDist []int
	if len(emptyEnemies) > 0 {
		enemyEmptyDist = w.multiSourceBFS(emptyEnemies)
	}
	var movingEnemyEmptyDist []int
	if len(movingEmptyEnemies) > 0 {
		movingEnemyEmptyDist = w.multiSourceBFS(movingEmptyEnemies)
	}

	grow := 0.30
	if w.turn >= 200 {
		grow = 1.0
	} else if w.turn > 50 {
		grow = 0.30 + 0.70*float64(w.turn-50)/150.0
	}
	guardScale := 0.0
	if w.turn > 50 {
		g := math.Min(1.0, float64(w.turn-50)/150.0)
		guardScale = g * g
	}

	ctx := &pvpContext{
		ticksLeft:      ticksLeft,
		enemyHiveDist:  enemyHiveDist,
		enemyEmptyDist: enemyEmptyDist,
		fieldKeep:      make([]int, w.n),
		isOwnField:     make([]bool, w.n),
		stripVal:       make([]float64, w.n),
		guardVal:       make([]float64, w.n),
		urgentGuard:    make([]bool, w.n),
	}

	for _, fid := range w.fields {
		if w.resources[fid] == 0 {
			continue
		}
		if e := w.entity[fid]; e != nil && e.Type == arena.HIVE {
			continue
		}
		dOwn := hiveDist[fid]
		dEn := enemyHiveDist[fid]
		isOwn := dOwn >= 1 && (dEn < 0 || dOwn <= dEn)
		ctx.isOwnField[fid] = isOwn
		if isOwn {
			ctx.ownLiveFields++
		}

		// Liquidate all 1-flower fields after last regrowth (T960+), and strip enemy-side fields to 0.
		if ticksLeft == 0 {
			ctx.fieldKeep[fid] = 0
		} else if !isOwn && dEn >= 1 && dEn <= 4 {
			ctx.fieldKeep[fid] = 0
			ctx.stripVal[fid] = (1.0 + 0.65*float64(ticksLeft)) / float64(max(1, int(w.resources[fid])))
		} else {
			ctx.fieldKeep[fid] = 1
		}

		if isOwn && ticksLeft > 0 {
			// Calibrate guardVal in true flowers/turn so unthreatened root holding (~0.050 fl/turn
			// at dBee=0) beats robPosts while losing to loose harvests, and blocks 1-2 step snipes.
			omegaOwn := 0.50 * math.Max(0.0, 1.0-float64(dOwn-1)/8.0)
			if dOwn == 1 {
				omegaOwn = 0.90
				ctx.guardVal[fid] = 0.045
			}
			stake := grow*float64(ticksLeft)*omegaOwn + 1.0
			if enemyEmptyDist != nil && enemyEmptyDist[fid] == 1 {
				effScale := guardScale
				if w.resources[fid] == 1 && effScale < 0.45 {
					effScale = 0.45
				}
				ctx.guardVal[fid] += 0.35 * effScale * fieldVuln(w.resources[fid]) * stake
				if w.resources[fid] <= 2 {
					ctx.urgentGuard[fid] = true
				}
			} else {
				ed2 := false
				if w.resources[fid] == 1 {
					ed2 = enemyEmptyDist != nil && enemyEmptyDist[fid] == 2
				} else {
					ed2 = movingEnemyEmptyDist != nil && movingEnemyEmptyDist[fid] == 2
				}
				if ed2 {
					effScale2 := guardScale
					if w.resources[fid] == 1 && effScale2 < 0.25 {
						effScale2 = 0.25
					}
					if effScale2 > 0 {
						ctx.guardVal[fid] += 0.14 * effScale2 * fieldVuln(w.resources[fid]) * stake
						if w.resources[fid] == 1 {
							ctx.urgentGuard[fid] = true
						}
					}
				}
			}
		}
	}

	ctx.robPosts = findRobPosts(w, hiveDist, enemyHiveDist)
	return ctx
}

// findRobPosts identifies up to 12 high-value ambush/camp hexes adjacent to enemy carrier lanes
// or stationary enemy farmers, calibrated in true flowers/turn.
func findRobPosts(w *World, hiveDist, enemyHiveDist []int) []robPost {
	_ = enemyHiveDist
	type cand struct {
		hex int
		val float64
	}
	const per = 0.03
	reg := float64(w.rules.RegrowInterval)
	if reg <= 0 {
		reg = 40.0
	}
	flow := make([]float64, w.n)
	hasFlow := false
	for i := 0; i < w.n; i++ {
		f := w.prey[i] * per
		if w.isField[i] && w.resources[i] > 0 && w.visible[i] {
			if e := w.entity[i]; e != nil && e.Player != w.player && e.Type == arena.BEE {
				if 1.0/reg > f {
					f = 1.0 / reg
				}
			}
		}
		if f >= 0.004 {
			flow[i] = f
			hasFlow = true
		}
	}
	if !hasFlow {
		return nil
	}

	var cands []cand
	for c := 0; c < w.n; c++ {
		if w.isBlockedForMove(c) || !w.reachable[c] || hiveDist[c] == 0 {
			continue
		}
		home := 0.0
		if d := hiveDist[c]; d >= 0 && d < 60 {
			home = math.Exp(-float64(d) * 0.08)
		}
		rawSum := 0.0
		for d := 0; d < 6; d++ {
			nb := w.adj[c][d]
			if nb >= 0 && flow[nb] > 0 {
				rawSum += flow[nb]
			}
		}
		val := rawSum * 0.25 * (0.80 + home)
		if val >= 0.005 && !(w.adjEnemy[c] >= 2 && val < 0.025) {
			cands = append(cands, cand{hex: c, val: val})
		}
	}
	if len(cands) == 0 {
		return nil
	}
	sort.Slice(cands, func(i, j int) bool {
		if math.Abs(cands[i].val-cands[j].val) > 1e-9 {
			return cands[i].val > cands[j].val
		}
		return cands[i].hex < cands[j].hex
	})

	// Greedy spread deduplication so we don't stack all campers around the same enemy hex.
	cover := make([]int, w.n)
	picked := make([]robPost, 0, 12)
	used := make([]bool, len(cands))
	for len(picked) < 12 {
		bestIdx := -1
		bestVal := 0.0
		for i, c := range cands {
			if used[i] {
				continue
			}
			home := 0.0
			if d := hiveDist[c.hex]; d >= 0 && d < 60 {
				home = math.Exp(-float64(d) * 0.08)
			}
			rawSum := 0.0
			for d := 0; d < 6; d++ {
				nb := w.adj[c.hex][d]
				if nb >= 0 && flow[nb] > 0 {
					rawSum += flow[nb] * math.Pow(0.5, float64(cover[nb]))
				}
			}
			v := rawSum * 0.25 * (0.80 + home)
			if v > bestVal+1e-9 {
				bestVal = v
				bestIdx = i
			}
		}
		if bestIdx < 0 || bestVal < 0.005 {
			break
		}
		used[bestIdx] = true
		hx := cands[bestIdx].hex
		for d := 0; d < 6; d++ {
			if nb := w.adj[hx][d]; nb >= 0 {
				cover[nb]++
			}
		}
		picked = append(picked, robPost{
			hex:  hx,
			val:  bestVal,
			dist: w.distFromSource(hx),
		})
	}
	return picked
}

// planReflexAttacks runs before task assignment so unassigned empty bees adjacent to visible
// carrying enemies immediately try to stun and steal their flowers in early round order.
func planReflexAttacks(w *World, enemyHiveDist []int, assigned, locked []bool, beeNote map[int]string) []taggedOrder {
	if len(w.enemyCarriers) == 0 {
		return nil
	}
	aimed := make([]int, w.n)
	var early []taggedOrder
	for _, bee := range w.ourBees {
		if assigned[bee] {
			continue
		}
		e := w.entity[bee]
		if e == nil || e.HasFlower {
			continue
		}
		bestTgt := -1
		bestDir := arena.E
		bestScore := -1e9
		for d := 0; d < 6; d++ {
			nb := w.adj[bee][d]
			if nb < 0 || !w.visible[nb] {
				continue
			}
			ne := w.entity[nb]
			if ne == nil || ne.Player == w.player || ne.Type != arena.BEE || !ne.HasFlower {
				continue
			}
			sc := 10.0 - float64(aimed[nb])*6.0
			if enemyHiveDist != nil && enemyHiveDist[nb] == 1 {
				sc += 4.0 // about to hand in!
			}
			if sc > bestScore+1e-9 {
				bestScore = sc
				bestTgt = nb
				bestDir = allDirs[d]
			}
		}
		if bestTgt >= 0 {
			assigned[bee] = true
			locked[bee] = true
			aimed[bestTgt]++
			pri := 6.0
			if enemyHiveDist != nil && enemyHiveDist[bestTgt] == 1 {
				pri = 14.0
			}
			early = append(early, taggedOrder{
				pri: pri,
				order: arena.Order{
					Type:      arena.ATTACK,
					Coords:    w.coords[bee],
					Direction: bestDir,
				},
			})
			beeNote[bee] = "steal"
		}
	}
	return early
}

// planIdleAttacks assigns leftover bees that did not act or move this turn to attack adjacent
// visible enemies (early pre-emptive stuns, or late ambush steals on empty enemy foragers).
func planIdleAttacks(w *World, acted, locked []bool, beeNote map[int]string) (early, late []taggedOrder) {
	if len(w.enemyBees) == 0 {
		return nil, nil
	}
	for _, bee := range w.ourBees {
		if acted[bee] || w.adjEnemy[bee] == 0 {
			continue
		}
		e := w.entity[bee]
		if e == nil {
			continue
		}
		bestLateTgt := -1
		var bestLateDir arena.Direction
		bestEarlyTgt := -1
		var bestEarlyDir arena.Direction
		bestEarlyPri := -1.0

		for d := 0; d < 6; d++ {
			nb := w.adj[bee][d]
			if nb < 0 || !w.visible[nb] {
				continue
			}
			ne := w.entity[nb]
			if ne == nil || ne.Player == w.player || ne.Type != arena.BEE {
				continue
			}
			if ne.HasFlower {
				// Carrying enemy: destroy/steal early.
				pri := 8.0
				if pri > bestEarlyPri {
					bestEarlyPri = pri
					bestEarlyTgt = nb
					bestEarlyDir = allDirs[d]
				}
			} else if !e.HasFlower && w.isField[nb] && w.resources[nb] > 0 {
				// Empty enemy on a live field: attack AFTER they forage so we steal the fresh flower!
				if bestLateTgt < 0 || nb < bestLateTgt {
					bestLateTgt = nb
					bestLateDir = allDirs[d]
				}
			} else {
				// Check if enemy threatens one of our carriers/foragers adjacent to nb.
				hasAdjacentThreatened := false
				pri := 4.5
				for d2 := 0; d2 < 6; d2++ {
					nb2 := w.adj[nb][d2]
					if nb2 >= 0 {
						if oe := w.entity[nb2]; oe != nil && oe.Player == w.player && oe.Type == arena.BEE && (oe.HasFlower || locked[nb2]) {
							pri = 6.5
							hasAdjacentThreatened = true
							break
						}
					}
				}
				if !hasAdjacentThreatened && w.enemyStay[nb] == 0 && !w.isField[nb] {
					continue
				}
				if pri > bestEarlyPri {
					bestEarlyPri = pri
					bestEarlyTgt = nb
					bestEarlyDir = allDirs[d]
				}
			}
		}

		// Prefer late ambush steal if we are empty and they stand on a live field;
		// otherwise execute early pre-emptive stun.
		if bestLateTgt >= 0 {
			acted[bee] = true
			late = append(late, taggedOrder{
				pri: 9.0,
				order: arena.Order{
					Type:      arena.ATTACK,
					Coords:    w.coords[bee],
					Direction: bestLateDir,
				},
			})
			beeNote[bee] = "ambush steal"
		} else if bestEarlyTgt >= 0 {
			acted[bee] = true
			early = append(early, taggedOrder{
				pri: bestEarlyPri,
				order: arena.Order{
					Type:      arena.ATTACK,
					Coords:    w.coords[bee],
					Direction: bestEarlyDir,
				},
			})
			beeNote[bee] = "harass"
		}
	}
	return early, late
}
