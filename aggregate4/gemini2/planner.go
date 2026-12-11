package geministable2

import (
	"math"
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

type hiveCandidate struct {
	hex        int
	score      float64
	savedTurns float64
	adjFields  int
	onField    bool
}

// wouldDisconnect checks whether placing a permanent obstacle (hive) at hex s
// would disconnect any walkable neighbors of s from each other.
func (w *World) wouldDisconnect(s int) bool {
	// Gather walkable, non-blocked neighbors of s.
	var nbs [6]int
	cnt := 0
	for d := 0; d < 6; d++ {
		v := w.adj[s][d]
		if v >= 0 && !w.isBlockedForMove(v) {
			nbs[cnt] = v
			cnt++
		}
	}
	if cnt <= 1 {
		return false
	}
	// Quick check: if all walkable neighbors form a single contiguous arc around s,
	// they are already connected through each other without s.
	transitions := 0
	for d := 0; d < 6; d++ {
		a := w.adj[s][d]
		b := w.adj[s][(d+1)%6]
		aOpen := a >= 0 && !w.isBlockedForMove(a)
		bOpen := b >= 0 && !w.isBlockedForMove(b)
		if aOpen != bOpen {
			transitions++
		}
	}
	if transitions <= 2 {
		return false
	}

	// Full BFS from nbs[0] avoiding s to verify all other nbs are still reachable.
	dist := w.bfsDistBuf
	for i := 0; i < w.n; i++ {
		dist[i] = -1
	}
	q := w.bfsQueueBuf
	head, tail := 0, 0
	dist[nbs[0]] = 0
	q[tail] = nbs[0]
	tail++
	found := 1
	for head < tail && found < cnt {
		u := q[head]
		head++
		for d := 0; d < 6; d++ {
			v := w.adj[u][d]
			if v < 0 || v == s || dist[v] >= 0 || w.isBlockedForMove(v) {
				continue
			}
			dist[v] = 1
			q[tail] = v
			tail++
			for k := 1; k < cnt; k++ {
				if v == nbs[k] {
					found++
				}
			}
		}
	}
	return found < cnt
}

// chooseNextHiveSite picks the best hex to build our next hive on, or -1 if no
// new hive provides enough benefit to justify the 16-flower + 1-bee cost.
//
// Fields under hives do not need emptying, so building on a field is allowed
// ONLY when it provides a significant advantage over the best empty hex.
func (w *World) chooseNextHiveSite(hiveDist []int, plannedHives []int, cfg Config) hiveCandidate {
	// Effective distance from any existing or already-planned hive to each field.
	effDist := make([]int, w.n)
	copy(effDist, hiveDist)
	for _, ph := range plannedHives {
		for i := 0; i < w.n; i++ {
			d := w.distStatic(ph, i)
			if d >= 0 && (effDist[i] < 0 || d < effDist[i]) {
				effDist[i] = d
			}
		}
	}

	ticksLeft := 0
	if w.enemyActive {
		remTurns := 1000 - int(w.turn)
		if w.rules.MaxTurns > 0 {
			remTurns = int(w.rules.MaxTurns) - int(w.turn)
		}
		ri := int(w.rules.RegrowInterval)
		if ri <= 0 {
			ri = 40
		}
		if remTurns > 0 {
			ticksLeft = remTurns / ri
		}
		if ticksLeft < 4 {
			return hiveCandidate{hex: -1}
		}
	}

	// Pre-collect active fields (need > 0, plus live regrowth fields in PvP).
	type activeField struct {
		id   int
		need int
		dOld int
		live bool
	}
	active := make([]activeField, 0, len(w.fields))
	totalNeed := 0
	for _, fid := range w.fields {
		need := w.fieldNeed(fid)
		live := w.enemyActive && w.isField[fid] && w.resources[fid] >= 1 && (w.entity[fid] == nil || w.entity[fid].Type != arena.HIVE)
		if need <= 0 && !live {
			continue
		}
		dOld := effDist[fid]
		if dOld <= 1 {
			// Already adjacent to a hive — cannot be improved further.
			totalNeed += need
			continue
		}
		active = append(active, activeField{id: fid, need: need, dOld: dOld, live: live})
		totalNeed += need
	}
	if len(active) == 0 {
		return hiveCandidate{hex: -1}
	}

	// Minimum distance from any of our current bees to each hex (approx travel time).
	beeDist := w.multiSourceBFS(w.ourBees)

	isPlanned := make([]bool, w.n)
	for _, ph := range plannedHives {
		isPlanned[ph] = true
	}

	// Growth phase:
	// numPlannedTotal == 1 -> Hive #2; == 2 -> Hive #3; >= 3 -> Hive #4+
	numPlannedTotal := len(w.ourHives) + len(plannedHives)
	earlyMode := numPlannedTotal == 1
	waveEarly := numPlannedTotal <= 2

	bestEmpty := hiveCandidate{hex: -1}
	bestField := hiveCandidate{hex: -1}
	grow := 0.30
	if w.turn >= 200 {
		grow = 1.0
	} else if w.turn > 50 {
		grow = 0.30 + 0.70*float64(w.turn-50)/150.0
	}

	for s := 0; s < w.n; s++ {
		if !w.reachable[s] || w.terrain[s] == arena.ROCK || isPlanned[s] {
			continue
		}
		if hiveDist[s] < 2 {
			// Don't build on or directly adjacent to an existing hive.
			continue
		}
		if e := w.entity[s]; e != nil {
			if e.Type == arena.HIVE || e.Type == arena.WALL || e.Player != w.player {
				continue
			}
		}
		travel := beeDist[s]
		if travel < 0 {
			continue
		}

		// Score how many bee-turns this hive saves within its local service radius (dNew <= 4).
		localSaved := 0.0
		weightedLocal := 0.0
		netFlowers := 0.0
		adjFields := 0
		for _, af := range active {
			if af.id == s {
				continue
			}
			dNew := w.distStatic(s, af.id)
			if dNew <= 0 || dNew >= af.dOld || dNew > 4 {
				continue
			}
			effDOld := af.dOld
			if (waveEarly || w.enemyActive) && cfg.EarlyDOldCap > 0 && effDOld > cfg.EarlyDOldCap {
				effDOld = cfg.EarlyDOldCap
			}
			if w.enemyActive && effDOld > 7 {
				effDOld = 7
			}
			saved := float64(af.need * 2 * (effDOld - dNew))
			rateGain := float64(af.need) * (1.0/float64(dNew) - 1.0/float64(effDOld))

			var wgt float64
			adjW := cfg.AdjFieldWeight
			if adjW <= 0 {
				adjW = 1.0
			}
			switch dNew {
			case 1:
				adjFields++
				localSaved += saved
				if earlyMode {
					wgt = adjW * (1.0*saved + 42.0*rateGain)
				} else {
					wgt = adjW * (1.0*saved + 28.0*rateGain)
				}
			case 2:
				localSaved += saved
				wgt = 0.75*saved + 16.0*rateGain
			case 3:
				localSaved += saved
				wgt = 0.45*saved + 8.0*rateGain
			default: // dNew == 4
				localSaved += 0.25 * saved
				wgt = 0.15 * saved
			}
			if !waveEarly && !earlyMode && af.dOld >= 5 {
				// Prioritize eliminating long makespan walks once core hubs are pumping.
				wgt *= 1.0 + 0.08*float64(af.dOld-4)
			}
			dEn := 999
			hasEnemyHives := w.enemyActive && len(w.enemyAllHives) > 0
			if hasEnemyHives {
				dEn = w.minEnemyAllDist(af.id)
				if af.need > 0 {
					looseFl := float64(af.need*(effDOld-dNew)) * 0.22
					if dEn >= 0 && dEn < dNew {
						wgt *= 0.20
						localSaved -= 0.75 * saved
						looseFl *= 0.20
					} else if dEn >= 0 && dEn <= 2 && dEn < af.dOld {
						wgt *= 0.30
						localSaved -= 0.65 * saved
						looseFl *= 0.30
					} else if dEn == dNew {
						wgt *= 0.55
						localSaved -= 0.40 * saved
						looseFl *= 0.55
					}
					netFlowers += looseFl
				}
			}
			if w.enemyActive && af.live {
				omegaOld := 0.50 * math.Max(0.0, 1.0-float64(af.dOld-1)/8.0)
				regrowFl := 0.0
				regrowTurns := 0.0
				if dNew == 1 {
					gain := math.Max(0.55, 0.90-omegaOld)
					regrowFl = gain * float64(ticksLeft)
					regrowTurns = regrowFl * (1.8 + 0.8*grow)
				} else if dNew == 2 {
					omegaNew := 0.50 * (7.0 / 8.0)
					if omegaNew > omegaOld {
						regrowFl = 0.45 * (omegaNew - omegaOld) * float64(ticksLeft)
						regrowTurns = regrowFl * 1.4
					}
				}
				if hasEnemyHives && dEn >= 0 {
					if dEn < dNew || dEn == 1 {
						regrowFl *= 0.15
						regrowTurns *= 0.15
					} else if dEn == dNew {
						regrowFl *= 0.50
						regrowTurns *= 0.50
					}
				}
				localSaved += regrowTurns
				wgt += regrowTurns
				netFlowers += regrowFl
			}
			weightedLocal += wgt
		}

		if w.enemyActive && adjFields == 0 {
			continue
		}
		// Also check if s is on a field.
		onField := w.isField[s]
		selfSaved := 0.0
		if onField {
			if need := w.fieldNeed(s); need > 0 && effDist[s] > 0 {
				cappedDist := effDist[s]
				if cappedDist > 6 {
					cappedDist = 6
				}
				selfSaved = 0.35 * float64(need*2*cappedDist)
			}
			if w.enemyActive && w.resources[s] >= 1 {
				regrowLoss := 0.90 * float64(ticksLeft)
				netFlowers -= regrowLoss + 0.5*float64(w.fieldNeed(s))
				weightedLocal -= 0.85 * float64(ticksLeft)
			}
		}

		if w.enemyActive && netFlowers-22.0 < 6.0 {
			continue
		}
		if localSaved == 0 && selfSaved == 0 {
			continue
		}

		// Quick upper-bound pruning before the articulation-point check.
		rawScore := weightedLocal + selfSaved
		if w.enemyActive {
			if adjFields >= 3 {
				rawScore *= 1.0 + 0.14*float64(adjFields-2)
			}
		} else if adjFields >= 4 {
			rawScore *= 1.0 + 0.08*float64(adjFields-3)
		}
		if !waveEarly && cfg.CoverHubBoost > 1.0 && len(w.coverHubs) == w.n && w.coverHubs[s] {
			rawScore *= cfg.CoverHubBoost
		}
		if waveEarly && w.startHive >= 0 && len(w.enemyAllHives) > 0 {
			if dOwn := w.distStatic(w.startHive, s); dOwn >= 0 && dOwn > w.minEnemyAllDist(s) {
				rawScore *= 0.20
			}
		}
		if w.enemyActive && len(w.enemyAllHives) > 0 {
			dEnSite := w.minEnemyAllDist(s)
			dOurSite := hiveDist[s]
			if dEnSite >= 0 && dEnSite < dOurSite {
				if dEnSite <= 4 {
					rawScore *= 0.20
				} else {
					rawScore *= 0.55
				}
			}
		}

		// Factor in travel time so core hubs (#2, #3) land quickly nearby instead of marching across the map.
		var score float64
		if earlyMode {
			score = rawScore / (float64(travel)*1.35 + 3.0)
		} else if waveEarly {
			if w.enemyActive {
				score = rawScore / (float64(travel)*0.95 + 4.5)
			} else {
				score = rawScore / (float64(travel)*0.75 + 6.5)
			}
		} else {
			if w.enemyActive {
				score = rawScore / (float64(travel)*0.85 + 5.0)
			} else {
				score = rawScore / (float64(travel)*0.30 + 9.0)
			}
		}

		betterCand := func(cand, prev hiveCandidate) bool {
			if cand.score > prev.score+1e-6 {
				return true
			}
			if prev.score > cand.score+1e-6 {
				return false
			}
			if cand.adjFields != prev.adjFields {
				return cand.adjFields > prev.adjFields
			}
			if cand.savedTurns != prev.savedTurns {
				return cand.savedTurns > prev.savedTurns
			}
			return prev.hex < 0 || cand.hex < prev.hex
		}

		totalLocalSaved := localSaved + selfSaved
		tmp := hiveCandidate{hex: s, score: score, savedTurns: totalLocalSaved, adjFields: adjFields, onField: onField}
		if onField {
			if !betterCand(tmp, bestField) {
				continue
			}
		} else {
			if !betterCand(tmp, bestEmpty) {
				continue
			}
		}

		// Avoid trapping any fields or splitting the map, and avoid turning an empty neighbor into a dead-end.
		if w.wouldDisconnect(s) {
			continue
		}
		if w.createsEmptyDeadEnd(s) && !onField {
			// Penalize creating dead-end pockets around the hive.
			score *= 0.65
			tmp.score = score
			if !betterCand(tmp, bestEmpty) {
				continue
			}
		}

		if onField {
			bestField = tmp
		} else {
			bestEmpty = tmp
		}
	}

	// Minimum savings threshold to justify 16 flowers + 1 bee.
	minSaved := cfg.MinHiveSavedEarly
	if len(w.ourBees) >= 10 {
		minSaved = cfg.MinHiveSavedLate
	}
	if w.enemyActive && numPlannedTotal >= 3 && minSaved > 24.0 {
		minSaved = 24.0
	}

	// Only choose a field hex if it provides a SIGNIFICANT advantage over the best empty hex.
	chosen := bestEmpty
	if w.enemyActive {
		if bestField.hex >= 0 && bestField.savedTurns >= minSaved &&
			(bestEmpty.hex < 0 || bestEmpty.savedTurns < minSaved || bestField.score > bestEmpty.score) {
			chosen = bestField
		}
	} else if bestField.hex >= 0 && bestField.savedTurns >= minSaved {
		if bestEmpty.hex < 0 || bestEmpty.savedTurns < minSaved {
			// No viable empty hex exists, and field hex is genuinely worthwhile.
			if bestField.savedTurns >= minSaved*1.25 {
				chosen = bestField
			}
		} else if (bestField.adjFields > bestEmpty.adjFields && bestField.score >= bestEmpty.score*1.05) ||
			(bestField.score >= bestEmpty.score*1.30 && bestField.savedTurns >= bestEmpty.savedTurns+35.0) {
			chosen = bestField
		}
	}

	if chosen.hex < 0 || chosen.savedTurns < minSaved {
		return hiveCandidate{hex: -1}
	}
	return chosen
}

func (w *World) minEnemyDist(hex int) int {
	best := 999
	for _, eh := range w.enemyHives {
		d := w.distStatic(eh, hex)
		if d >= 0 && d < best {
			best = d
		}
	}
	return best
}

func (w *World) minEnemyAllDist(hex int) int {
	best := 999
	for _, eh := range w.enemyAllHives {
		d := w.distStatic(eh, hex)
		if d >= 0 && d < best {
			best = d
		}
	}
	return best
}

// createsEmptyDeadEnd returns true if placing a hive at s leaves any empty non-field
// neighbor with <= 1 walkable exit (a dead-end pocket where bees can get trapped).
func (w *World) createsEmptyDeadEnd(s int) bool {
	for d := 0; d < 6; d++ {
		nb := w.adj[s][d]
		if nb < 0 || w.isBlockedForMove(nb) || w.isField[nb] {
			continue
		}
		exits := 0
		for d2 := 0; d2 < 6; d2++ {
			v := w.adj[nb][d2]
			if v >= 0 && v != s && !w.isBlockedForMove(v) {
				exits++
			}
		}
		if exits <= 1 {
			return true
		}
	}
	return false
}

// topHive2Candidates returns up to limit distinct, non-field, non-disconnecting
// Hive #2 candidates ordered deterministically for Turn-0 rollout search.
func (w *World) topHive2Candidates(limit int, adjW float64) []int {
	if limit <= 0 || w.startHive < 0 || len(w.fields) == 0 {
		return nil
	}
	if adjW <= 0 {
		adjW = 1.0
	}

	type cand2 struct {
		hex       int
		dStart    int
		adjFields int
		localVal  float64
		score     float64
	}
	var homeCands []cand2
	var allCands []cand2

	for s := 0; s < w.n; s++ {
		if !w.reachable[s] || w.terrain[s] == arena.ROCK || w.isField[s] || s == w.startHive {
			continue
		}
		dStart := w.distStatic(w.startHive, s)
		if dStart < 2 {
			continue
		}
		if e := w.entity[s]; e != nil {
			if e.Type == arena.HIVE || e.Type == arena.WALL || e.Player != w.player {
				continue
			}
		}

		adjF := 0
		localVal := 0.0
		for _, fid := range w.fields {
			dHome := w.distStatic(w.startHive, fid)
			dNew := w.distStatic(s, fid)
			if dNew <= 0 || dNew >= dHome || dNew > 3 {
				continue
			}
			switch dNew {
			case 1:
				adjF++
				localVal += 2.4 * adjW
			case 2:
				localVal += 0.70
			case 3:
				localVal += 0.25
			}
		}
		if localVal <= 0 {
			continue
		}
		if len(w.coverHubs) == w.n && w.coverHubs[s] {
			localVal *= 1.15
		}
		sc := localVal / (float64(dStart) + 4.5)
		item := cand2{
			hex:       s,
			dStart:    dStart,
			adjFields: adjF,
			localVal:  localVal,
			score:     sc,
		}
		allCands = append(allCands, item)
		if len(w.enemyHives) == 0 || dStart <= w.minEnemyDist(s) {
			homeCands = append(homeCands, item)
		}
	}
	cands := homeCands
	if len(cands) == 0 {
		cands = allCands
	}
	if len(cands) == 0 {
		return nil
	}

	// Closest adjFields>=4 (within dStart <= 10) and closest adjFields>=3 (within dStart <= 7).
	closestRich4 := cand2{hex: -1, dStart: 999}
	closestRich3 := cand2{hex: -1, dStart: 999}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].hex < cands[j].hex
	})

	selected := make([]int, 0, limit)
	validChecked := make(map[int]bool, len(cands))
	isValid := func(s int) bool {
		if ok, seen := validChecked[s]; seen {
			return ok
		}
		ok := !w.wouldDisconnect(s) && !w.createsEmptyDeadEnd(s)
		validChecked[s] = ok
		return ok
	}

	betterClosest := func(c, prev cand2) bool {
		return prev.hex < 0 ||
			c.dStart < prev.dStart ||
			(c.dStart == prev.dStart && (c.adjFields > prev.adjFields ||
				(c.adjFields == prev.adjFields && (c.localVal > prev.localVal ||
					(c.localVal == prev.localVal && c.hex < prev.hex)))))
	}

	for _, c := range cands {
		if c.adjFields >= 4 && c.dStart <= 10 && betterClosest(c, closestRich4) && isValid(c.hex) {
			closestRich4 = c
		}
		if c.adjFields >= 3 && c.dStart <= 7 && betterClosest(c, closestRich3) && isValid(c.hex) {
			closestRich3 = c
		}
	}
	if closestRich4.hex >= 0 {
		selected = append(selected, closestRich4.hex)
	}
	if closestRich3.hex >= 0 && len(selected) < limit {
		diverse := true
		for _, prev := range selected {
			d := w.distStatic(closestRich3.hex, prev)
			if d >= 0 && d < 3 {
				diverse = false
				break
			}
		}
		if diverse {
			selected = append(selected, closestRich3.hex)
		}
	}

	for _, c := range cands {
		if len(selected) >= limit {
			break
		}
		if !isValid(c.hex) {
			continue
		}
		diverse := true
		for _, prev := range selected {
			d := w.distStatic(c.hex, prev)
			if d >= 0 && d < 2 {
				diverse = false
				break
			}
		}
		if !diverse {
			continue
		}
		selected = append(selected, c.hex)
	}
	return selected
}

// topFieldHive2Candidates returns up to limit distinct non-disconnecting FIELD hexes
// with very high adjacent-field clusters (adjFields >= 5, or strictly above the best
// nearby non-field cluster when adjFields >= 4) within dStart <= 10.
func (w *World) topFieldHive2Candidates(limit int) []int {
	if limit <= 0 || w.startHive < 0 || len(w.fields) == 0 {
		return nil
	}

	maxEmptyAdj := 0
	for s := 0; s < w.n; s++ {
		if !w.reachable[s] || w.terrain[s] == arena.ROCK || w.isField[s] || s == w.startHive {
			continue
		}
		dStart := w.distStatic(w.startHive, s)
		if dStart < 2 || dStart > 10 {
			continue
		}
		adjF := 0
		for d := 0; d < 6; d++ {
			nb := w.adj[s][d]
			if nb >= 0 && w.isField[nb] && w.reachable[nb] && w.distStatic(w.startHive, nb) > 1 {
				adjF++
			}
		}
		if adjF > maxEmptyAdj {
			maxEmptyAdj = adjF
		}
	}

	type fc struct {
		hex       int
		adjFields int
		dStart    int
	}
	var homeFC []fc
	var allFC []fc
	for s := 0; s < w.n; s++ {
		if !w.reachable[s] || !w.isField[s] || s == w.startHive {
			continue
		}
		dStart := w.distStatic(w.startHive, s)
		if dStart < 2 || dStart > 10 {
			continue
		}
		if e := w.entity[s]; e != nil {
			if e.Type == arena.HIVE || e.Type == arena.WALL || e.Player != w.player {
				continue
			}
		}
		adjF := 0
		for d := 0; d < 6; d++ {
			nb := w.adj[s][d]
			if nb >= 0 && w.isField[nb] && w.reachable[nb] && w.distStatic(w.startHive, nb) > 1 {
				adjF++
			}
		}
		if adjF >= 5 || (adjF >= 4 && adjF > maxEmptyAdj) {
			item := fc{hex: s, adjFields: adjF, dStart: dStart}
			allFC = append(allFC, item)
			if len(w.enemyHives) == 0 || dStart <= w.minEnemyDist(s) {
				homeFC = append(homeFC, item)
			}
		}
	}
	cands := homeFC
	if len(cands) == 0 {
		cands = allFC
	}
	minNear5D := 999
	for _, c := range cands {
		if c.adjFields >= 5 && c.dStart < minNear5D {
			minNear5D = c.dStart
		}
	}
	if minNear5D <= 7 {
		filtered := cands[:0]
		for _, c := range cands {
			if c.dStart <= minNear5D+1 {
				filtered = append(filtered, c)
			}
		}
		if len(filtered) > 0 {
			cands = filtered
		}
	}

	sort.Slice(cands, func(i, j int) bool {
		ri := float64(cands[i].adjFields) / (float64(cands[i].dStart) + 3.5)
		rj := float64(cands[j].adjFields) / (float64(cands[j].dStart) + 3.5)
		if math.Abs(ri-rj) > 1e-9 {
			return ri > rj
		}
		if cands[i].dStart != cands[j].dStart {
			return cands[i].dStart < cands[j].dStart
		}
		if cands[i].adjFields != cands[j].adjFields {
			return cands[i].adjFields > cands[j].adjFields
		}
		return cands[i].hex < cands[j].hex
	})

	selected := make([]int, 0, limit)
	for _, c := range cands {
		if len(selected) >= limit {
			break
		}
		if w.wouldDisconnect(c.hex) {
			continue
		}
		diverse := true
		for _, prev := range selected {
			d := w.distStatic(c.hex, prev)
			if d >= 0 && d < 2 {
				diverse = false
				break
			}
		}
		if !diverse {
			continue
		}
		selected = append(selected, c.hex)
	}
	return selected
}
