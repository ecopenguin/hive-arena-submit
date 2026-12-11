package geministable2

import (
	"math"
	"runtime"
	"sync"

	"github.com/hivehelsinki/hive-arena/arena"
)

// rolloutStage1Portfolio returns 8 aggressive/diverse core macro configs for Stage 1 search.
func rolloutStage1Portfolio(base Config) []Config {
	base.UseRollout = false
	return []Config{
		// 1. Balanced default
		base,
		// 2. Fast 3-bee rush (no EarlyDOldCap handicap)
		func() Config {
			c := base
			c.MinBeesHive2 = 3
			c.BeesPerHive = 1.65
			c.EarlyDOldCap = 9
			c.LocalWorkPerBee = 4.0
			c.MinHiveSavedEarly = 45
			c.MinHiveSavedLate = 30
			return c
		}(),
		// 3. Fast 4-bee rush
		func() Config {
			c := base
			c.MinBeesHive2 = 4
			c.BeesPerHive = 1.85
			c.EarlyDOldCap = 9
			c.LocalWorkPerBee = 4.2
			c.MinHiveSavedEarly = 45
			c.MinHiveSavedLate = 32
			return c
		}(),
		// 4. Fast 4-bee + close hub
		func() Config { c := base; c.MinBeesHive2 = 4; c.BeesPerHive = 2.0; c.EarlyDOldCap = 6; return c }(),
		// 5. Aggressive cover-guided midgame + 3 concurrent sites
		func() Config {
			c := base
			c.MinBeesHive2 = 4
			c.BeesPerHive = 1.55
			c.CoverHubBoost = 1.35
			c.MinHiveSavedEarly = 42
			c.MinHiveSavedLate = 30
			c.MaxConcurrentSites = 3
			return c
		}(),
		// 6. Balanced cover-guided
		func() Config {
			c := base
			c.MinBeesHive2 = 5
			c.BeesPerHive = 2.1
			c.CoverHubBoost = 1.35
			c.MinHiveSavedEarly = 45
			c.MinHiveSavedLate = 32
			return c
		}(),
		// 7. High bees/hive macro
		func() Config {
			c := base
			c.MinBeesHive2 = 5
			c.BeesPerHive = 2.9
			c.MinHiveSavedEarly = 60
			c.MinHiveSavedLate = 42
			return c
		}(),
		// 8. Rich-home 6-bee opening
		func() Config {
			c := base
			c.MinBeesHive2 = 6
			c.BeesPerHive = 2.3
			c.CoverHubBoost = 1.25
			return c
		}(),
	}
}

// selectBestConfigOnTurn0 runs fast, branch-and-bound deterministic rollouts on the
// known Turn-0 map (assuming idle opponents) and picks the config that clears all
// reachable fields to <= 1 flower fastest on this seed.
func (b *Bot) selectBestConfigOnTurn0(player int) {
	w := b.w
	if !w.mapKnown || len(w.knownMap.Map) == 0 || len(w.fields) == 0 {
		return
	}

	fieldCoords := make([]arena.Coords, len(w.fields))
	for i, fid := range w.fields {
		fieldCoords[i] = w.coords[fid]
	}

	bestCfg := b.cfg
	bestCfg.UseRollout = false
	bestCleared := 230
	bestRemFl := 1 << 30
	bestBank := -1
	seen := make(map[Config]bool)

	type rolloutRes struct {
		ok      bool
		cleared int
		remFl   int
		bank    int
		cfg     Config
	}

	evalBatch := func(cfgs []Config, maxAllowed int) {
		stopAt := min(bestCleared, maxAllowed)
		if stopAt <= 0 || len(cfgs) == 0 {
			return
		}
		var todo []Config
		for _, c := range cfgs {
			c.UseRollout = false
			if seen[c] {
				continue
			}
			seen[c] = true
			todo = append(todo, c)
		}
		if len(todo) == 0 {
			return
		}

		results := make([]rolloutRes, len(todo))
		workers := runtime.GOMAXPROCS(0)
		if workers > 6 {
			workers = 6
		}
		if workers > len(todo) {
			workers = len(todo)
		}
		if workers < 1 {
			workers = 1
		}

		jobs := make(chan int, len(todo))
		for i := range todo {
			jobs <- i
		}
		close(jobs)

		var wg sync.WaitGroup
		wg.Add(workers)
		for wi := 0; wi < workers; wi++ {
			go func() {
				defer wg.Done()
				for idx := range jobs {
					cfg := todo[idx]
					g := arena.NewGame(w.knownMap, w.numPlayers, w.rules, 1)
					if g == nil {
						continue
					}
					simW := newWorld()
					simW.cloneStaticFrom(w)
					simBot := &Bot{
						cfg:       cfg,
						w:         simW,
						beeIDAt:   make(map[int]int),
						nextBeeID: 1,
						isSim:     true,
					}

					clearedTurn := 999
					remFl := 0
					for int(g.Turn) < stopAt && !g.GameOver {
						// Safe to pass g directly because simW.mapKnown is true and only player acts.
						raw := simBot.Think(g, player)
						orders := make([][]*arena.Order, w.numPlayers)
						if len(raw) > 0 {
							orders[player] = make([]*arena.Order, len(raw))
							for i := range raw {
								o := raw[i]
								orders[player][i] = &o
							}
						}
						if _, err := g.ProcessOrders(orders); err != nil {
							break
						}

						remFl = 0
						for _, fc := range fieldCoords {
							h := g.Hexes[fc]
							if h != nil && (h.Entity == nil || h.Entity.Type != arena.HIVE) && h.Resources > 1 {
								remFl += int(h.Resources - 1)
							}
						}
						if remFl == 0 {
							clearedTurn = int(g.Turn)
							break
						}
					}

					if clearedTurn > maxAllowed {
						continue
					}
					bank := 0
					if player >= 0 && player < len(g.PlayerResources) {
						bank = int(g.PlayerResources[player])
					}
					results[idx] = rolloutRes{
						ok:      true,
						cleared: clearedTurn,
						remFl:   remFl,
						bank:    bank,
						cfg:     cfg,
					}
				}
			}()
		}
		wg.Wait()

		for _, r := range results {
			if !r.ok {
				continue
			}
			better := false
			if r.cleared < bestCleared {
				better = true
			} else if r.cleared == bestCleared && (r.remFl < bestRemFl || (r.remFl == bestRemFl && r.bank > bestBank)) {
				better = true
			}
			if better {
				bestCleared = r.cleared
				bestRemFl = r.remFl
				bestBank = r.bank
				bestCfg = r.cfg
			}
		}
	}

	// Stage 1: Evaluate diverse core macro configurations.
	stage1 := rolloutStage1Portfolio(b.cfg)
	if w.numPlayers > 2 && len(stage1) > 4 {
		stage1 = stage1[:4]
	}
	evalBatch(stage1, bestCleared)

	stage1Best := bestCfg
	siteLimit := 4
	if w.numPlayers > 2 {
		siteLimit = 2
	}
	sites := w.topHive2Candidates(siteLimit, b.cfg.AdjFieldWeight)
	var stage2a []Config
	for idx, s := range sites {
		c := stage1Best
		c.ForcedHive2Plus1 = s + 1
		stage2a = append(stage2a, c)
		if idx < 2 && w.numPlayers == 2 {
			for _, mb := range []int{3, 4, 5} {
				if mb != stage1Best.MinBeesHive2 {
					c2 := c
					c2.MinBeesHive2 = mb
					stage2a = append(stage2a, c2)
				}
			}
		}
	}
	evalBatch(stage2a, bestCleared)

	bestEmptyCleared := bestCleared
	bestEmptyHexPlus1 := bestCfg.ForcedHive2Plus1
	maxFieldAllowedTurn := bestCleared
	if b.cfg.FieldHive2MinGain > 0 {
		fieldLimit := 3
		if w.numPlayers > 2 {
			fieldLimit = 1
		}
		fsites := w.topFieldHive2Candidates(fieldLimit)
		if len(fsites) > 0 {
			gateLimit := bestEmptyCleared - b.cfg.FieldHive2MinGain
			var stage2b []Config
			for _, fs := range fsites {
				if gateLimit <= 1 {
					break
				}
				c := stage1Best
				c.ForcedHive2Plus1 = fs + 1
				stage2b = append(stage2b, c)
				if w.numPlayers == 2 {
					for _, mb := range []int{3, 4, 5} {
						if mb != stage1Best.MinBeesHive2 {
							c2 := c
							c2.MinBeesHive2 = mb
							stage2b = append(stage2b, c2)
						}
					}
				}
			}
			evalBatch(stage2b, gateLimit)
		}
		if bestCfg.ForcedHive2Plus1 != bestEmptyHexPlus1 && bestCfg.ForcedHive2Plus1 > 0 && w.isField[bestCfg.ForcedHive2Plus1-1] {
			maxFieldAllowedTurn = bestEmptyCleared - b.cfg.FieldHive2MinGain
		}
	}

	if w.numPlayers == 2 {
		stage2Best := bestCfg
		stage2IsField := stage2Best.ForcedHive2Plus1 > 0 && w.isField[stage2Best.ForcedHive2Plus1-1]
		limitTurn := bestCleared
		if stage2IsField && b.cfg.FieldHive2MinGain > 0 {
			limitTurn = min(bestCleared, maxFieldAllowedTurn)
		}
		var stage3 []Config
		if stage2Best.MinBeesHive2 > 3 {
			c := stage2Best
			c.MinBeesHive2--
			stage3 = append(stage3, c)
		}
		if stage2Best.MinBeesHive2 < 6 {
			c := stage2Best
			c.MinBeesHive2++
			stage3 = append(stage3, c)
		}
		for _, bph := range []float64{1.35, 1.50, 2.20} {
			if math.Abs(stage2Best.BeesPerHive-bph) > 0.15 {
				c := stage2Best
				c.BeesPerHive = bph
				stage3 = append(stage3, c)
			}
		}
		if stage2Best.LocalWorkPerBee > 4.0 {
			c := stage2Best
			c.LocalWorkPerBee = 3.5
			stage3 = append(stage3, c)
		}
		evalBatch(stage3, limitTurn)
	}

	b.cfg = bestCfg
}

// selectOpeningWorkersOnTurn0 simulates ONLY the first X turns (b.cfg.OpeningSimTurns)
// for 0, 1, 2, and 3 extra bees before Hive #2 (MinBeesHive2 in {3, 4, 5, 6}) and
// selects the count maximizing early harvest expansion on this map.
func (b *Bot) selectOpeningWorkersOnTurn0(player int) {
	w := b.w
	x := b.cfg.OpeningSimTurns
	if !w.mapKnown || len(w.knownMap.Map) == 0 || len(w.fields) == 0 || x <= 0 {
		return
	}

	fieldCoords := make([]arena.Coords, len(w.fields))
	for i, fid := range w.fields {
		fieldCoords[i] = w.coords[fid]
	}

	candidates := []int{3, 4, 5, 6}
	type openRes struct {
		minBees     int
		clearedTurn int
		handins     int
		recent10    int
		bank        int
	}
	results := make([]openRes, len(candidates))

	prevCut := x - 10
	if prevCut < 0 {
		prevCut = 0
	}

	var wg sync.WaitGroup
	wg.Add(len(candidates))
	for idx, mb := range candidates {
		go func(i int, minBees int) {
			defer wg.Done()
			cfg := b.cfg
			cfg.MinBeesHive2 = minBees
			cfg.OpeningSimTurns = 0
			cfg.UseRollout = false

			g := arena.NewGame(w.knownMap, w.numPlayers, w.rules, 1)
			if g == nil {
				results[i] = openRes{minBees: minBees, clearedTurn: 999}
				return
			}
			simW := newWorld()
			simW.cloneStaticFrom(w)
			simBot := &Bot{
				cfg:       cfg,
				w:         simW,
				beeIDAt:   make(map[int]int),
				nextBeeID: 1,
				isSim:     true,
			}

			simCarry := make(map[arena.Coords]bool)
			handins := 0
			handinsPrev := 0
			clearedTurn := 999

			for int(g.Turn) < x && !g.GameOver {
				if int(g.Turn) == prevCut {
					handinsPrev = handins
				}
				raw := simBot.Think(g, player)
				for _, o := range raw {
					switch o.Type {
					case arena.SPAWN:
						simCarry[o.Coords.Neighbour(o.Direction)] = false
					case arena.BUILD_HIVE:
						delete(simCarry, o.Coords)
					case arena.FORAGE:
						if simCarry[o.Coords] {
							handins++
							simCarry[o.Coords] = false
						} else {
							simCarry[o.Coords] = true
						}
					case arena.MOVE:
						dst := o.Coords.Neighbour(o.Direction)
						cv := simCarry[o.Coords]
						delete(simCarry, o.Coords)
						simCarry[dst] = cv
					}
				}
				orders := make([][]*arena.Order, w.numPlayers)
				if len(raw) > 0 {
					orders[player] = make([]*arena.Order, len(raw))
					for oi := range raw {
						o := raw[oi]
						orders[player][oi] = &o
					}
				}
				if _, err := g.ProcessOrders(orders); err != nil {
					break
				}
				remFl := 0
				for _, fc := range fieldCoords {
					h := g.Hexes[fc]
					if h != nil && (h.Entity == nil || h.Entity.Type != arena.HIVE) && h.Resources > 1 {
						remFl += int(h.Resources - 1)
					}
				}
				if remFl == 0 {
					clearedTurn = int(g.Turn)
					break
				}
			}

			recent10 := handins - handinsPrev
			bank := 0
			if player >= 0 && player < len(g.PlayerResources) {
				bank = int(g.PlayerResources[player])
			}
			results[i] = openRes{
				minBees:     minBees,
				clearedTurn: clearedTurn,
				handins:     handins,
				recent10:    recent10,
				bank:        bank,
			}
		}(idx, mb)
	}
	wg.Wait()

	best := results[0]
	for _, r := range results[1:] {
		better := false
		if r.clearedTurn < best.clearedTurn {
			better = true
		} else if r.clearedTurn == best.clearedTurn {
			if r.handins != best.handins {
				better = r.handins > best.handins
			} else if r.recent10 != best.recent10 {
				better = r.recent10 > best.recent10
			} else if r.bank != best.bank {
				better = r.bank > best.bank
			} else {
				better = r.minBees < best.minBees
			}
		}
		if better {
			best = r
		}
	}
	b.cfg.MinBeesHive2 = best.minBees
}
