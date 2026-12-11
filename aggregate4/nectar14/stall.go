package nectarstable14

// The second-hive stall on sparse maps (2026-12-08). On some sparse maps
// in 4 and 6 players no hive site clears the bar for the first 100+ turns
// (the best touch three fields), the bank goes into bees that end up
// idle, and the second hive comes after turn 150 or never. These settings
// act only before our first new hive stands (openBuilt) and not in the
// opening planner's rollouts; all 0 (the default): off.

// stallLive: before our first new hive, in the live game
func (b *Bot) stallLive() bool {
	return !b.openBuilt && b.preMap == nil
}

// stallFire: a stall setting changes a value this turn (stats; the turn
// of the first)
func (b *Bot) stallFire(what string) {
	if !b.stallOn {
		b.stallOn = true
		b.stats["stall: first turn"] = b.turn
	}
	b.stats["stall: "+what+" turns"]++
}

// siteGrowth (SiteGrow, SiteGrowFrom): the weight of a site's regrowth in
// siteGain: growth(), or at least SiteGrow before our first new hive from
// turn SiteGrowFrom
func (b *Bot) siteGrowth() float64 {
	g := b.growth()
	if s := b.cfg.SiteGrow; s > g && b.turn >= b.cfg.SiteGrowFrom && b.preMap == nil && (b.cfg.SiteGrowAll || !b.openBuilt) {
		if b.stallTurn != b.turn {
			b.stallTurn = b.turn
			b.stallFire("site grow")
		}
		return s
	}
	return g
}

// hiveFloor (HiveFloorT, HiveFloorK): bar lowered by HiveFloorK a turn
// past turn HiveFloorT before our first new hive
func (b *Bot) hiveFloor(bar float64) float64 {
	t := b.cfg.HiveFloorT
	if t <= 0 || b.turn <= t || !b.stallLive() {
		return bar
	}
	if b.stallFloorTurn != b.turn {
		b.stallFloorTurn = b.turn
		b.stallFire("floor")
	}
	return bar - b.cfg.HiveFloorK*float64(b.turn-t)
}

// spawnSave (SpawnSave, SpawnSaveFrom): before our first new hive, from
// turn SpawnSaveFrom, no site planned and the best site's worth within
// SpawnSave of its bar: the bank keeps the hive's flowers
func (b *Bot) spawnSave() bool {
	if b.cfg.SpawnSave <= 0 || b.turn < b.cfg.SpawnSaveFrom || !b.stallLive() || b.site >= 0 {
		return false
	}
	return b.siteAny >= -b.cfg.SpawnSave
}
