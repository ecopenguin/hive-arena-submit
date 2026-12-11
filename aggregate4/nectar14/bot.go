// Package nectar: a bot that plays the map by scores. Every turn it puts a
// value, in flowers, on every thing a bee could do (collect on a field,
// stand on a field, build a hive on a hex, rob a bee next to it, wall a
// hex), from the state of the map alone: what each field still holds and
// will regrow, how far it is from each side's hives, and where the other
// side's bees are and have been. The bees are then given the best set of
// options, and the turn's orders are sorted so that what must come before
// the other side's orders does. Nothing in it names an opponent or a plan:
// what the opponent does only changes the numbers. See NOTES.md.
package nectarstable14

import (
	"fmt"
	"os"
	"sort"
	"time"

	"github.com/hivehelsinki/hive-arena/arena"
)

// Config: every weight of the scoring. The bench takes nectar:Key=value.
type Config struct {
	// Fields. A flower we bank is worth 1; one the other side does not get
	// is worth Deny (divided among the other players when there are
	// several). A field with flowers left regrows, so its last flower
	// carries the value of that stream to whoever can use it.
	Keep         int // flowers left on a field worth keeping alive
	KeepLate     int // from turn KeepFrom on, this many instead of Keep (0: Keep all game): a sniper then needs two collects to kill a field
	KeepFrom     int
	KeepLateHeat float64 // KeepLate only on fields colder than this (heatAt: their bees seen near lately; 0: on every field)
	Deny         float64 // a flower the other side loses, in flowers of ours
	OmegaRoot    float64 // share of a field's regrowth its owner banks when it is next to a hive of theirs
	OmegaTrip    float64 // the same for a field one step from a hive, falling to 0 at OmegaRange steps
	OmegaRange   float64
	ShareRange   float64 // loose flowers go to the nearer side: half and half at equal distance, all at this many steps nearer
	KillMargin   float64 // a last flower is taken when 1 + Deny x their stream - our stream is above this
	EnemyBank    float64 // chance that a flower their bee takes is banked
	GrowMin      float64 // weight of regrowth to come against flowers now, until turn GrowStart; 1 from turn GrowEnd
	GrowStart    int
	GrowEnd      int
	Churn0       float64 // chance a turn that a target is gone before the bee walking to it arrives; Churn1: more under heat 1
	Churn1       float64

	// Pressure: a hex has heat 1 next to one of their bees, falling to 0
	// HeatRange steps away, and fading by HeatDecay a turn after the bee
	// is gone; BaseHeat next to their hives, falling to 0 at BaseRange.
	HeatRange int
	HeatDecay float64
	BaseHeat  float64
	BaseRange float64
	PreyDecay float64
	// PreyHome: a loaded bee of theirs makes prey (rob posts) only on its way
	// home (preyCounts), not one that waits or steps back and forth next to
	// our bees (a decoy: StealRaid leaves its flower, and posts by it pin our
	// bees for nothing)
	PreyHome   bool
	HazPrior   float64 // chance a turn that a field of one flower under heat 1 is taken while nobody stands on it: the first guess, and its weight in heat-turns; the rest is counted during the game
	HazWeight  float64
	HazLow     int     // only fields of at most this many flowers count for that rate: taking from a full field is collecting, not sniping
	EsHaz      float64 // their share of a field's loose flowers grows by this times the chance a turn that they take one here
	RobPrior   float64 // chance that one of their bees next to a flower of ours takes it in a turn: first guess and weight in bee-turns
	RobWeight  float64
	RobCost    float64 // a flower robbed, in flowers they bank from it
	Vuln2      float64 // the same risk for a field of two flowers, of three
	Vuln3      float64
	Danger     float64 // steps a bee with a flower will walk round to avoid one of their bees next to its path
	DangerPath bool    // a bee with a flower takes the way that is cheapest counting Danger (round their bees when that is short, else through); false: it waits for a safer step

	// Standing on fields
	DenyHorizon float64 // turns over which what a blocked field denies is counted
	DenyW       float64 // weight of what a field we stand on denies them
	GrabPrior   float64 // chance a turn that a field under heat 1 with nobody on it gets one of their bees on it: first guess and weight
	GrabWeight  float64
	HoldHorizon float64 // a standing post d steps away is worth H/(H+d) of one under the bee
	GuardHaz    float64 // chance a turn that one of their empty bees on the move, next to a field of ours with one flower and nobody on it, steps onto it: the first guess, and its weight in such field-turns; the rest is counted during the game (0: their bees near a field count through the heat alone)
	GuardWeight float64
	GuardFall   float64 // with that bee one step further from the field the chance is this much of it; none beyond GuardRange steps
	GuardRange  int
	GuardGrow   float64 // early, a bee-turn of collecting buys more than a field kept does: the chance counts by the share of the way from GrowStart to GrowEnd, to this power (0: in full from the start)
	GuardFair   bool    // an exposure that ended with our own bee stepping onto the field first is left out of the count (false: it counts as one where their bee did not step on)
	GuardPri    float64 // place of a guard's step among the first orders of the turn (11: before everything; 10 is a hand-in next to their bees, 5-8 the attacks on their loaded bees)
	RootBias    float64 // a bee on a field next to our hive stays unless something pays this much a turn
	Stick       float64 // the option a bee already had counts this much more
	Rob         float64 // weight of standing where their loaded bees pass (0: no such posts): flowers seen a turn next to the hex, times StealP, times what a stolen flower is worth
	StealP      float64
	RobPosts    int // posts looked at a turn
	// RobOpen: Rob times this on an open map (0: off): 1v1 on a known map, a
	// turn-0 cut between the start hives (openCut) of RobOpenCut hexes or more.
	// Rob 1.5 against rl-experiment2-stable1 (2026-12-06, 2x512 maps): about
	// -3 a game on maps cut at 8 or less, +7 to +13 on maps cut at 9 or more
	RobOpen    float64
	RobOpenCut int
	// RobMulti: Rob in games of 3 or more players (0: Rob). 2026-12-07: Rob 1.5
	// was adopted on 1v1 benches; in 4-player games (991001-991200) it cost
	// 17 wins of 200 and 31 flowers a game against Rob 1.
	RobMulti  float64
	RobSpread float64 // a post counts the flowers that pass a hex which a better post already stands next to this much (1: in full, every post by itself; 0.5: a second bee on the same prey is worth half)
	RootPrey  float64 // weight of the flowers that will pass, not only those seen: a bee of theirs standing on a live field takes its regrowth, one flower every RegrowInterval turns (0: only loaded bees seen count)
	// RootSpread: as RobSpread for a hex whose worth is a bee of theirs standing
	// on a live field (RootPrey): one of ours keeps it stunned, and while it is
	// stunned it takes nothing, so a second post on it is worth little (0:
	// RobSpread). 2026-12-07, map 996007 (hornet-stable2): four rob posts
	// and two harvesters round one of their bees on our field for hundreds of
	// turns.
	RootSpread float64

	// Hives and bees
	BeeTurn       float64 // value of a bee-turn, for what a shorter trip saves
	StreamW       float64 // weight of the regrowth a hive site would bring next to a hive
	HiveMin       float64 // a hive is built when its site is worth this much more than hive and builder cost
	HiveLate      float64 // the same for a site with no fresh fields next to it
	HiveMinFields int     // on a known map of fewer fields, HiveMin and HiveLate (the site search after the opening) shrink by fields / this (0: off)
	PayMax        float64 // a site that pays back within this many turns is chosen by that
	HiveNear      float64 // weight of fields two steps from a site
	SiteEs        float64 // a free field next to a hive site counts less by this much of their share of it
	WorkEs        float64 // the same for the loose flowers counted as work for one more bee
	BuildWait     int     // turns a builder may have to wait on the site for the flowers
	BuildOwn      bool    // the departure test leaves out what the would-be builder itself brings in (its share of the income of late, the income over our bees): once it walks off, that income stops (false: the income of late, its own part in it)
	SiteKeep      float64 // a site with a builder on its way is kept while it is worth at least this (below -1e8: sites are chosen anew every turn)
	SiteOnField   bool    // a hive may be built on a field (the field is lost: its worth is taken off the site's)
	PayField      float64 // a site on a live field counts this share of the field's loose flowers as cost in its payback too (it loses them; 0: only in its worth)
	SiteWalkW     float64 // the loose flowers of a site's fresh fields count (1-q)^walk of themselves, walk the steps of the bee that would build it, q the share of such flowers others took a turn while a builder of ours walked to its site (counted, first guess 0 with this weight in loose-flower-turns; 0: off)
	SiteWalkMin   int     // ... with at least this many players
	SiteWalkGap   bool    // ... and a field seen again after turns out of view counts what it lost meanwhile, over its loose flowers times those turns (false: only fields in view two turns running count)
	SiteWalkAge   float64 // ... and the walk counts this many turns more for each turn since the field was last seen (0: the walk alone)
	SiteWalkAll   bool    // ... q counted on every field seen again after turns out of view that is not next to a hive (ours or theirs) and has none of ours on it, not only those next to the site a builder walks to (false: only those)
	SiteWalkSelf  bool    // ... the builder's own steps are not counted, only the turns since the field was seen (SiteWalkAge; false: both)
	SiteWalkQMin  float64 // ... q is at least this (0: as counted), once SiteWalkFrom holds
	SiteWalkQMax  float64 // ... q is at most this (0: as counted)
	SiteWalkCap   int     // ... the turns since a field was seen count at most this many (0: all)
	SiteWalkDh    int     // ... a field at most this many steps from a hive of ours is not discounted (0: every field)
	SiteWalkIn    int     // ... where: 0 the kept site and the search for a new one, 1 the kept site only, 2 the search only
	SiteWalkFrom  int     // ... only once we have this many hives (0: from the start)
	SiteWalkKill  float64 // a fresh field next to a site not in view counts its regrowth to come (1-k)^t, t the turns since it was seen (at most SiteWalkCap), k the share of fields not next to a hive found emptied a turn they were out of view (counted on every field seen again, first guess 0 with this weight in field-turns; 0: off; with SiteWalkMin and SiteWalkFrom)
	HarvestDeny   float64 // share of Deny counted for a loose flower taken before they take it
	MaxHives      int
	SpawnHorizon  float64 // a bee is made when its best option's rate times this pays for it
	SpawnMargin   float64
	RaceW         float64 // weight of the fields nobody stands on, per bee on the map, as the worth of one more bee (0: off)
	RaceOmega     float64 // share of such a field's regrowth counted
	PostLife      float64 // a bee made for a rob post is worth its rate over this many turns, or the turns left: a post does not run out like the flowers of a field (0: SpawnHorizon, like any bee)
	PostStable    float64 // ... only for the share of the post's flowers that pass because their bees stand on live fields next to it (they come for as long as the field lives); flowers seen on the move count over SpawnHorizon (1: so; 0: every flower over PostLife)
	SpawnPref     float64 // with a hive planned, a bee comes first when it pays back within this many times the hive's payback
	MaxBees       int
	SpawnUntil    int // no bees in the last turns

	// Orders
	Pad        bool    // fill the order list to the server's limit, late orders last
	Walls      float64 // weight of what a wall saves (0: no walls): a wall goes on a free hex next to a bee of ours that collects by a hive, when what their bees standing there would rob is worth more than the wall
	WallHeat   float64 // a hex under heat 1 counts as visited this much, before any bee of theirs stood on it
	WallDecay  float64
	IdleAttack bool // bees with nothing to do attack a bee of theirs next to them
	// the order of the first things in a turn when bees meet (the higher
	// first): an attack on a loaded bee of theirs (StealPri), on one next to
	// a hive of theirs about to hand in (StealHive), a hand-in of ours with
	// their bees next to it (HandInPri), a step home with a flower away from
	// their bees (HomePri; 0: 4, as any step home)
	StealPri, StealHive, HandInPri, HomePri float64
	// OneThief: one attack a turn on each loaded bee of theirs; the next bee
	// of ours beside it goes for another or does its own work (false: every
	// empty bee beside it attacks it)
	OneThief bool
	// StealKill: a loaded bee of theirs (not next to their hive) is not
	// attacked when what it would take from our fields, emptied, weighs
	// StealKill x at least the flower we take (stealCost: the nearest field
	// within StealRange steps, StealFall a step; its stake when it has one
	// flower left). 0: off
	// SiteHome: a planned hive whose builder is on its way and that is up
	// within this many turns takes the flowers of the fields near it in a
	// bee's reckoning of a trip (from the turn it is up); 0: off
	SiteHome int
	// SiteHomeAll: SiteHome for every planned hive (false: only the first
	// new one, while we have one hive; later sites are contested more often
	// and their builds slip)
	SiteHomeAll bool
	// SiteHomeBank: SiteHome only once the bank holds the hive's flowers.
	// 2026-12-05, the user on map 996164 (4 players): from turn 46 our two
	// bees worked the fields next to the site 11,23, to hand in at the hive
	// due there, which waited from turn 52 to 61 one flower short: what
	// was still to come was theirs, and they did not bring it home.
	SiteHomeBank bool
	// SiteHomeShort: with the bank short of the hive's flowers, SiteHome
	// waits until enough flowers are on their way to a hive that stands: the
	// bees carrying one, then the bees given a trip home first (the best of
	// them takes it), one a flower short. 2026-12-05, the user on map 996164:
	// 15 banked for a hive of 16, and both bees planned trips to hand in at
	// the hive that could not go up without one of them handing in at home.
	SiteHomeShort bool
	// ShuttleHold: a field at most TripClaim steps from a hive is held by
	// the empty bee given it, as TripClaim holds it for the bee carrying its
	// flower home (else a second bee queues on it while the first walks back
	// to it and is shut out once it stands there: 996164 turns 15-17, a bee
	// turned to it and away every turn).
	ShuttleHold bool
	// HeadOn: an empty bee whose way leads onto a bee of ours with a flower
	// that wants its hex steps aside at once (even a step back), off that
	// bee's way, instead of both waiting MoveSlack turns. 996164 turns 20-22:
	// in a one-hex corridor both stood two turns.
	HeadOn bool
	// HeadOnOnly: HeadOn only when the loaded bee has no other free step
	// within its limit (a deadlock, as in 996164's corridor). The screen of
	// 2026-12-05 had HeadOn change the play in every game (3, 4, 6 players
	// -2.5, -2.5, -7.5 win points): it stepped aside in common traffic.
	HeadOnOnly bool
	// ShuttleOpen: ShuttleHold only until our first new hive stands (the
	// turn-0 queue of 996164). Screen of 2026-12-05, ShuttleHold always:
	// -11, -12, -1 flowers at 3, 4, 6 players.
	ShuttleOpen bool
	// SiteSave: with a builder on its way, a bee is made only when the bank
	// less the bee, plus this share of the income over the builder's steps
	// left, still pays for the hive (1: all of it, as before). 2026-12-05,
	// map 996145 (4 players): the builder walked 30 turns to 8,22 (then
	// 19,11) while the income over its walk paid for six bees, the income
	// fell from 1.8 to 0.3 a turn, and the hive stood at turn 120.
	SiteSave float64
	// SiteFog: a site nearer to a hive of theirs than to ours whose fields
	// next to it have none been seen for more than this many turns is not
	// planned (0: off). 2026-12-05, map 996197 (4 players): from turn 47 to
	// 70 the plan went to 7,35, 8,36 and 6,34 by a hive of theirs built at
	// turn 28 out of our sight; bees were made and a builder walked there
	// while our second new hive waited to turn 85.
	SiteFog int
	// SiteFogFrom: SiteFog only in games of at least this many players (0:
	// all). Screen of 2026-12-05 (40 seeds each, SiteFog 20): 3 players
	// -2.5 win points, 4 +6.2, 6 +10.0 and +19.5 flowers: the more of them,
	// the more hives go up out of sight.
	SiteFogFrom int
	// SiteHaz: the chance a turn that the planned site is lost to them when
	// their hives are as near it as ours, falling to none when ours are
	// SiteHazR steps nearer (0: off). While that hazard over the turns a
	// bee delays the hive (BeeCost of the site's worth) outweighs what the
	// bee brings in over the turns the hive would delay it (HiveCost of its
	// rate), no bee is made before the hive, and the builder does not wait
	// for the bees of fresh fields next to our hives (canAfford). 2026-12-06,
	// against rl-experiment2-stable1: in turns 60-99 a site is planned with
	// no builder 17 turns a game, the bank about 6 (the flowers go to bees);
	// 0.6 races a game lost to their hive on our planned site, in 30 of 35
	// the bank never reached 16 meanwhile.
	SiteHaz  float64
	SiteHazR float64
	// SiteHazGo: with SiteHaz, the builder's departure test leaves out the
	// bees of the fresh fields next to our hives as well (false: only the
	// spawn holds)
	SiteHazGo bool
	// SiteERoot: a hive site counts this share of the loose flowers it
	// remembers on a field next to it that is next to a hive of theirs and
	// out of view (1: all, as before). 2026-12-06, against rl2: 41 builders
	// in 128 games went to a site next to a hive of theirs already seen,
	// the site worth its fields' flowers as last seen, and dropped it on
	// arrival; SiteWalk (q counted on fields next to no hive) changed it to 40.
	SiteERoot float64
	// ForageLast: a collect next to one of their bees is the last order of
	// the list (after our own late attacks; false: first of the late ones).
	// The server takes the players' orders round by round (the n-th of each,
	// shuffled) and both lists are padded to its limit (2 units + 16): a
	// collect before their attack is robbed when the attack stuns, one after
	// it is not made (stunned) or is safe (missed). 2026-12-06, against rl2:
	// 48 collects a game robbed the same turn, our collect 4-12 orders from
	// the end, their attack a median of 7 rounds after it, past the end of
	// our list in 47%. On (2026-12-06): robbed at collect 45 -> 34 a game
	// against rl2, but the late tail of our list has a fixed length, so our
	// late steal attacks move earlier and take fewer flowers (36 -> 29):
	// banked +1, gap +3 ± 3; gauntlet 998001 +0.0 ± 0.7 points. Recheck it
	// when the order list changes (Pad, the late priorities, new late orders).
	ForageLast bool
	// CoverStun (cover.go): a collect of ours next to an empty bee of theirs
	// (a would-be robber) and another bee of ours next to that bee, walking
	// or collecting: the other bee attacks the would-be robber early in our
	// list (CoverPri among the early orders; an idle bee's attack on it too)
	// when StunChance x the counted rob rate of a collect next to such a bee
	// (CoverPrior, CoverWeight: first guess and weight in collects) x the
	// flower's worth, shared among the would-be robbers next to the collect,
	// is more than CoverK x the coverer's rate (a turn of its own plan; a
	// collector next to our hive keeps holding its field). CoverPri 2 is the
	// idle attacks' place, after the steals: above them (4, 6) the steals
	// come later and take fewer flowers (2026-12-08, NOTES.md).
	CoverStun               bool
	CoverK, CoverPri        float64
	CoverPrior, CoverWeight float64
	// CoverPlace: a collect whose every would-be robber gets an early attack
	// of ours: 0 last as ForageLast puts it, 1 first of the late orders, 2
	// among the normal orders
	CoverPlace int
	// CarryCover (cover.go): a carrier of ours next to an empty bee of
	// theirs whose step or hand-in comes CarryRound or more orders down
	// our list (it cannot get away first): a bee of ours next to that bee
	// (idle, collecting, or walking with nobody stepping onto its hex)
	// attacks it at CarryPri among the early orders (20: first of all),
	// when StunChance x the counted rob rate of such carriers (CarryPrior,
	// CarryWeight: first guess and weight in carriers) x the flower's worth,
	// shared among the would-be robbers next to each carrier, is more than
	// CarryK x what the coverer loses: a turn's delay costs nothing, but a
	// collect on a full field just before the regrowth tick loses that
	// regrowth (1 flower).
	CarryCover bool
	// CarryMove: with CarryCover, an attack of ours on such a bee already
	// (an idle one, the carrier's own) moves up to CarryPri too
	CarryMove               bool
	CarryRound              int
	CarryPri, CarryK        float64
	CarryPrior, CarryWeight float64
	// WindowStats (stats only): count what each bee does by window of turns
	// (w000 ... w500), task and order
	WindowStats bool
	// BuildNoSteal: the bee on its way to build the planned hive does not
	// attack a loaded bee of theirs next to it (a flower taken makes it a
	// bee going home; on map 970176 the builder at 7,25 attacked on turn
	// 121, and the site was given up)
	BuildNoSteal bool
	// BuildRace: with one of their bees within BuildRaceR steps of the
	// planned site, its builder sets off when the flowers will be there
	// within this many turns more of its arrival (siteRace); 0: off
	BuildRace  int
	BuildRaceR int
	// BuildRaceD: the planned site is raced for as well when their hives are
	// at most this many steps farther from it than ours (-100: only with a
	// bee of theirs near it)
	BuildRaceD int
	// SitePayBand: among the sites that pay back within this many turns of
	// the soonest, the one worth most (map 970158: 10,14 on a field of 8,
	// worth 4.3, paid back in 20.5 turns, 12,14, worth 9.5, in 21.8, the
	// difference one step of the nearest free bee); 0: the soonest
	SitePayBand float64
	// SiteNear: the soonest-paying hive site may move one step to the next
	// hex worth most (the user, 2026-12-10)
	SiteNear bool
	// SealWhole: a seal of 2+ hexes is posted only with the bees for all its
	// hexes and this many more (1040052: one bee on one of two seal hexes,
	// turns 8-185, blocking nothing)
	SealWhole int
	// PlugAheadBack: the plug chain goes forward again to a further cut with
	// nothing of theirs in its half when our bees reach each of its hexes this
	// many steps before theirs (982453: a bee one step from the far cut on
	// turn 13 went to the near one); 0: only back
	PlugAheadBack int
	// EcoBeesPlus: the sealed half's plan makes this many bees more than it
	// wants (980625: 8 harvesters for 23 fields, the far ones left full)
	EcoBeesPlus int
	// EcoSafe: a field behind the standing plug is ours alone (their share,
	// their worth, their bees near it nil; 980625: fields next to the plug
	// left full, counted near their hive through our pluggers); also with
	// PlugOwnHalf: 1045310 vs gemini-stable1, the corridor fields behind the
	// plug left at 6-8 flowers, rated 0.01 a turn
	EcoSafe bool
	// PlugEnough: plug only when the plug's half holds at least this share of
	// the fields nearer us than them; else the normal game (0: always)
	PlugEnough float64
	// PlugAheadOn: a cut of the plug chain with a bee of theirs on one of its
	// hexes is lost: the chain falls back past it (981873)
	PlugAheadOn bool
	// EcoFullBees: once a regrowth interval while a field of our half has sat full
	// that long, the plan may make one bee more, up to this many (the user,
	// 2026-12-10: the plan makes bees enough to keep the fields growing, not
	// to empty them); none with EcoFullBeesLeft turns or fewer left
	EcoFullBees     int
	EcoFullBeesLeft int
	// EcoTripK, EcoTripAdd: the plan's trips take this many times their
	// shortest walk, plus EcoTripAdd turns (0: the shortest walk): the bees
	// it plans for are the bees play needs (crowding, waits, detours)
	EcoTripK   float64
	EcoTripAdd int
	// EcoFreeSpawn (experiment): with the plan on, bees are made as without it
	EcoFreeSpawn bool
	// PlugOwnHalf: 1v1, Eco off, while the plug holds: no hive site, field or
	// post beyond it; PlugRaid raid posts there once no field of our half is
	// full (no regrowth lost). A bee that takes a raid post is a raider from
	// then on: beyond the plug it steals nothing, and loaded it stands on a
	// live field of theirs, attacking their bees next to it (the user,
	// 2026-12-10)
	PlugOwnHalf bool
	// PlugBeeK: with PlugOwnHalf, while the plug holds, bees are made only
	// while we have fewer than the plug's hexes, the raiders and this many
	// times the bees our half's regrowth keeps busy (ownNeed; 0: off)
	PlugBeeK float64
	// PlugSiteSat: with PlugOwnHalf, while the plug holds and no field of
	// our half is full, no new hive site (the user, 2026-12-10: 1046602 vs
	// pathbot-stable15, a hive at 9,5 on turn 241 next to fields of one
	// flower, worth 30.2 against PlugHive 30, never paying back)
	PlugSiteSat bool
	// SiteLow, SiteLowK: with a plug planned, a field with SiteLow flowers or
	// fewer counts SiteLowK of its worth to a new hive site (siteGain): the
	// hives we have strip it already (1043444: a hive on turn 184 with our
	// fields at 1 flower lost the game by 1). 0: off
	SiteLow  int
	SiteLowK float64
	// HalfFromStart: our half (eco plan, plug checks) is what our start hive
	// reaches without the plug, not every hive of ours (1042136)
	HalfFromStart bool
	// PayWalkCut: a site's payback counts the steps of the nearest free bee
	// to it at this much less (0: every step a turn; 0.5: half; 1: the walk
	// not at all): the farther sites against the nearer
	PayWalkCut float64
	// HiveNow: the builder on its site builds on the turn the hand-ins of
	// that turn bring the bank to the hive's cost (its order after theirs;
	// with the bank paid up already its order keeps its place: never later)
	HiveNow   bool
	StealKill float64
	// StealRaid: once 1 to RaidMax of their bees have stayed on our side
	// (nearer a hive of ours than theirs) this many turns in a row, a loaded
	// one of them is not robbed (nor its flower knocked out) while a field
	// of ours on its last flower is within StealRange steps of it: emptied,
	// it would kill the field (the user, 2026-12-04, map 983135 against
	// hornet-stable2: one bee on our side from turn 34, robbed 23 times,
	// killed 8 fields of ours by turn 107). StealKill for those few bees
	// only, and only for a field's last flower. 0: off. RaidUntil: not
	// from this turn on (0: the whole game). RaidPer: each bee of theirs
	// counts its own stay (a bee on our side carries on the count of the
	// hex it stood on or next to last turn; a bee moves one step a turn),
	// and RaidMax counts only those that stayed StealRaid turns: bees of
	// theirs passing near the middle no longer reset it (983135, turn 107:
	// two passing bees made three, the raider was robbed and killed 5,5)
	StealRaid  int
	RaidMax    int
	RaidUntil  int
	RaidPer    bool
	StealRange int
	StealFall  float64
	MoveSlack  int // turns a blocked bee waits before it may step back
	// WaitDetour: an empty bee whose way is longer by more than this many
	// steps only because units stand in it this turn (ours handing in,
	// theirs passing) waits, up to WaitMax turns in a row, instead of
	// walking the detour (0: off; seed 2 against pathbot-stable14: a new bee
	// on a hex with one short way out stepped away and back for 9 turns
	// while our carriers took turns on that way)
	WaitDetour int
	WaitMax    int
	// CampPillar: besides a bee that has stood PillarTurns, a bee of ours
	// that stands on a field with 2 flowers or more is a pillar at once (it
	// collects there; not one with a flower away from our hives, which is
	// passing), so the others' ways and their fields' distances go round it
	// and nobody waits for it to move (the user, 2026-12-06: "bee that has
	// been there for a long time: yes, an obstacle; bee that has just moved
	// there (and there being a field with >1 flowers under that bee): yes,
	// an obstacle". 998024: from turn 42 our bee on 7,11 waited three turns
	// to walk to 8,8 through our collector on 7,9 while 7,13 with 5 flowers
	// was a step away)
	CampPillar bool
	// QueueOn: a bee of ours collecting on a field that is not next to a
	// hive does not keep the others off it: they queue for its flowers
	// (else a bee queued behind it loses its target when it arrives, and
	// turns back to the next best: seed 2, a bee walking to and fro
	// between two targets)
	QueueOn bool
	// CoRoot: a field next to a hive of ours and one of theirs goes to the
	// side that stands on it first, which then empties it from there: what
	// they would take of it (all its loose flowers and its stream) is
	// denied by standing on it over this many turns, not over the rest of
	// the game (0: off; seed 33 against rl-experiment2: the new hive's first
	// bees went to its fields that were not theirs too, they took the two
	// between the hives)
	CoRoot float64
	// SpawnRing: a new bee's option counts the way to it with the other
	// hexes next to our hives closed (our carriers hand in there): its rate
	// times (d+2)/(d+2+SpawnRing*extra), extra the steps that adds (6 at
	// most, or with no such way) (0: off; seed 2 against pathbot-stable14:
	// the 4th bee was made on a corner hex whose only ways out were the
	// hand-in hexes, and stood in the carriers' way)
	SpawnRing float64
	// SpawnTie: only among the hexes for a new bee whose option is within
	// this share of the best one's rate, the one whose way to its option
	// best keeps off the hexes next to our hives (as SpawnRing) is chosen;
	// (0: off)
	SpawnTie float64
	// SpawnStep: a new bee's first step, in the turn it is made, follows
	// the way to its option that keeps off the hexes next to our hives (as
	// SpawnRing, which implies it); else the plain way, onto a free hex
	SpawnStep bool
	// PoolH: the bees working the fields at most TripClaim steps from a
	// hive but not next to it (collecting there, or carrying a flower from
	// there) take what they will collect in this many turns there, their
	// own field first: any other bee's option on those fields counts only
	// what is left
	// (0: off; map 940043 against nectar-stable3: a bee back from the far
	// fields turned to the three next to the first hive, which the three
	// bees on them would empty anyway, and stood in their way: the first
	// new hive came 4 turns later; on the pool -0.5 flowers a game with
	// PoolOpen 1 against CoRoot's +3: NOTES.md)
	PoolH float64
	// HomeHive (homehive.go; p-aggregate1, user 2026-12-10): with two hives
	// or more each harvesting bee has a home hive, shared out by the work the
	// fields nearest each hive need; its options on another hive's fields
	// count only 1 - HomeHive of their worth (1: none; 0: off). HomeDrain:
	// the turns over which the flowers standing above a field's keep are
	// counted as work; HomeSlack: a bee changes hive only when that evens
	// the split by more than 1 + HomeSlack bees.
	HomeHive  float64
	HomeDrain int
	HomeSlack float64
	PoolOpen  int // PoolH only while we have at most this many hives (0: always; with 1, the first hive's three fields on map 940043)
	// IdleBoxed: an idle bee boxed in (every hex next to it off the map,
	// rock, a wall, a hive or a bee of theirs) does not hold back new bees,
	// as an idle bee otherwise does (map 970007 against hei10: two of
	// theirs parked by our bee in the corner beside our first hive, and no
	// bee was made from turn 14 to the end)
	IdleBoxed bool
	// RingSeal: after this many turns in a row with at most one hex next to
	// our hives open (not a wall, not a bee of theirs), the walls next to
	// our hives are where a loaded bee's way home ends, one step away: it
	// attacks them (0: off; map 970017 against hei10: two loaded bees
	// walked round the ring for 950 turns beside its wall, the builder
	// waiting on its site 2 flowers short)
	RingSeal int
	// SpawnSwap: a new bee whose field is farther from it than the field a
	// bee of ours is stepping towards this turn takes that one, the other
	// bee the new bee's, when that makes the two walks shorter together and
	// the other's no longer (false: off; map 970035 against
	// rl-experiment2-stable1, turn 8: the bee leaving the hive took the one
	// field next to the new bee, which had another as near)
	SpawnSwap bool
	// BuildOffCoRoot: a bee on a field next to a hive of ours and one of
	// theirs, with flowers on it, neither builds the next hive nor counts as
	// the bee nearest its site (false: off; map 970035 against
	// rl-experiment2-stable1, turn 46: the bee on such a field with 7 flowers
	// left it to build, the bank 10 flowers short, while a bee as near was
	// handing in)
	BuildOffCoRoot bool
	TripClaim      int     // a bee walking home with the flower of a field at most this many steps from a hive keeps that field for its return (0: off)
	PillarTurns    int     // a bee that has stood on its hex this long counts as an obstacle for the ways of the others
	WallSteps      int     // steps a wall in the way counts as: the attacks it takes to break it (one in six works), and the step
	BreakW         float64 // weight of what breaking a wall of theirs is worth, as an option of an empty bee (0: off; a wall is attacked only when a step lands on it): the field under it back in play (ours to use, less what it gives them) and a hand-in hex for a hive of ours with few free; a bee takes it at that worth over the steps to the wall, the wall's counting WallSteps
	AccessW        float64 // with BreakW: flowers a free hex next to a hive of ours is worth when the hive has none; with k free, 1/(1+k)^2 of it
	BreakMax       int     // walls looked at a turn (the most worth first)
	EarlyMove      bool    // a step that starts or ends next to one of their bees comes first in the turn's orders: before the attack that would stop it, and before their step onto the same hex (false: only the steps of bees with a flower do)
	EarlyMovePri   float64 // with EarlyMove: such a step comes at least this early among the early orders (0: off, its own priority; idle attacks are 2, steals StealPri): their bee stepping onto the same hex from an earlier round wins the race
	Yield          bool    // among its equally short steps a bee leaves the hex that is another bee's only step forward, and does not step onto a bee of ours that has to come through its own hex (false: the first of them, whoever else needs it)

	// Seals (seal.go): the fewest hexes, at most SealMax, that separate every
	// live field our bees can reach from their hives are posts worth SealW x
	// (the counted chance a turn that one of their bees empties a field of
	// ours: first guess SealRisk, weight SealWeight field-turns) x what those
	// fields are worth to us, shared among the hexes (SealW 0: off)
	SealW   float64
	SealMax int
	// SealInside: no seal while at least this many of their bees stand on
	// our side of it, or a hive of theirs does (the user, 2026-12-04: "maybe
	// it's good if there's at most 2 bees on our side of the seal, and if
	// there's ever more, or there is a hive on our side, seal gets
	// dropped": a bee inside can build a hive there and make bees from it,
	// and the seal ties up to 5 bees of ours). 0: off. SealGone: once
	// dropped so, no seal for the rest of the game
	SealInside int
	SealGone   bool
	SealRisk   float64
	SealWeight float64
	// SealKeep: a bee of ours at its post on a seal hex that carries a
	// flower (it took it from a bee of theirs) keeps the post: it stays,
	// and attacks a loaded bee of theirs next to it (they lose that flower),
	// instead of walking its flower home and leaving the seal open (false:
	// it goes home like any loaded bee; the user, 2026-12-04: "that's the
	// behavior that currently breaks the whole walling strategy")
	SealKeep bool
	// SealKeepNear: SealKeep only while a bee of theirs is within this many
	// hexes of the post (else it walks its flower home and another bee
	// takes the post: a flower kept at the post is never banked); 0: always
	SealKeepNear int
	// SealRelay (with SealKeep): an empty bee of ours with nothing to do
	// next to such a bee takes its flower (an attack after its order: a
	// stun lasts only the rest of the turn, see relay.go) and walks it home
	SealRelay bool
	// SealPass: our own seal lets our bees through (the user, 2026-12-05,
	// map 983992: our robbers outside the seal could not take a flower
	// home, the way home counting our seal bees as pillars). A hex of the
	// seal held by our bee is no pillar while it has SealPassRoom free
	// hexes next to it (room for the swap; with less it is as shut to us
	// as to them). An empty bee of ours next to it that walks through:
	// the seal bee steps off (onto the side the bee walks to) and the bee
	// steps on after it, the same turn: the two change jobs. A loaded
	// one: the seal bee steps aside and the loaded bee steps on after it;
	// next turn the loaded bee steps on and the seal bee back after it.
	// Each step only with no bee of theirs next to the hexes where a stun
	// or a step of theirs would leave the seal open; else they wait.
	SealPass     bool
	SealPassRoom int
	// SealHold: turns the last seal keeps its posts (at its last worth)
	// when it drops out of the plan for a reason that passes: a field next
	// to their hive regrows within our reach, or the cut needs one hex too
	// many for a turn (the user, 2026-12-05, map 983098: the seal bee went
	// harvesting on those turns and left the seal open). Not when their
	// bees are inside (SealInside) or the seal is gone for good.
	SealHold int

	// Opening alternatives (open.go), forced for measuring what the choice
	// of opening is worth on a map; all off by default (the bot's own play)
	OpenRank  int  // the first new hive on the k-th best site by planHive's own ranking (payback, then net; a site closer than OpenApart to a better one is the same site) (0: off)
	OpenWorth bool // the first new hive on the site worth most (net) instead of the one that pays back soonest
	OpenApart int
	OpenBees  int // exactly this many bees are made before the first new hive (-1: off)
	OpenHex   int // the first new hive on this hex (its grid index + 1; 0: off; the scheduler's forced sites)
	// OpenFix: the forced opening gives way where own play would: once the
	// OpenBees are made, bees come by the usual rules again while the bank
	// holds a bee and the hive; a forced site is dropped when it is worth less
	// than SiteKeep; the bees counted are those that appeared, not the spawn
	// orders (false: the hold lasts until the hive stands, the site is kept
	// at any worth, spawn orders count)
	OpenFix     bool
	OpenHiveMin bool // with OpenFix: a forced site no builder walks to yet is also dropped when worth less than HiveMin
	PlanOpen    int  // the opening planner (plan.go): in the first turns (PlanPer) the bot plays the map alone from turn 0 with each opening alternative and keeps the one with the most assets at this turn (0: off)
	PlanHalf    bool // with PlanOpen: on a split map with a plug planned, an opening whose first new hive is off our half is not kept
	// PlanMs: the planner starts no rollout once the time since the start of
	// the turn's Think plus its slowest rollout so far is over this many ms
	// (0: no cap, as in the lab, where play must not depend on the clock; the
	// real client sets it). The server allows 2 s a turn. CPU time of the
	// whole first turn with PlanOpen=100, one core of an Apple M5 under a load
	// of about 40, seat 0 (the slowest): 6 players median 0.38 s, worst of
	// 120 maps 0.81 s (with the lab's sim.Play as the rollout loop 0.80 and
	// 1.57 s); 4 players worst of 60 0.49 s, 3 players 0.37 s, 2 players
	// 0.19 s
	PlanMs int
	// PlanCombos: the planner also tries the 2nd and 3rd site and the site
	// worth most with one bee fewer and one more before the first new hive
	// (12 alternatives instead of 6)
	PlanCombos bool
	// PlanPer: the planner plays this many rollouts a turn from the first
	// turn and chooses when they are done, by turn PlanBy at the latest (the
	// rest then at once, under PlanMs); the bot plays its own opening until
	// then (0: all at the first turn)
	PlanPer int
	PlanBy  int
	// PlanProj: the opening planner first plays its own opening alone and
	// notes every field's flowers on the turn its first new hive stands;
	// the openings with a forced site then rank the sites on those flowers
	// (what the fields will hold when the hive goes up, as far as our own
	// bees go) instead of on the full fields of turn 0, and three more are
	// played: the best site on them, with its own bees and one fewer or
	// more. The bot then builds on the site the chosen rollout picked.
	PlanProj bool
	// PlanLate: each rollout's assets less this much a turn its first new
	// hive stands after the earliest of the rollouts' (none by PlanOpen:
	// PlanOpen). Alone nobody takes a site; with others, a later hive loses
	// the race for it (0: off). 2026-12-05, maps 996018 and 996164 (4
	// players): the chosen rollouts built at turn 76 and 60 alone; in the
	// game rl-experiment2-stable1 built next to the site at 53 and 61.
	PlanLate float64
	// Sched: the opening scheduler (sched.go, with PlanOpen): the planner's
	// alternatives are the SchedSites sites worth most (and any contested
	// site worth SchedRaceShare of the best), each forced by its hex, with
	// the bot's own count of bees before it and one fewer or more (two fewer
	// on a contested site), played alone to turn SchedTo. A site is
	// contested when it is no more than SchedRace2 steps (SchedRaceN with 3
	// or more players) farther from our hives than from theirs. When the
	// best spot (a site worth SchedRaceShare of the best one) is contested,
	// the rollouts that build it first soonest are chosen from (the race for
	// it decides; SchedRaceSlack); else the one with the
	// most assets at SchedTo plus SchedHiveW a turn the second new hive
	// stood before SchedTo. The user, 2026-12-05: a site closer to them, as
	// close, or at most one step closer to us must be taken fast (more
	// strictly with more players); on our side, assets decide, and the plan
	// that leads to the 3rd and 4th hive fastest.
	Sched          bool
	SchedSites     int
	SchedRaceShare float64
	SchedRaceSlack int // racing: the most value among the rollouts that build the site within this many turns of the soonest
	SchedRace2     int
	SchedRaceN     int
	SchedTo        int
	SchedHiveW     float64
	// SchedMirror: in the scheduler's rollouts the other seats play this bot
	// too (its own opening, no planning), so a site left alone can be lost to
	// them; a rollout's value is then our assets less SchedMargin times their
	// average (the user, 2026-12-05: the best spot between us and the
	// there-mirrored enemy often decides the game)
	SchedMirror bool
	SchedMargin float64
	// SchedOne: the user's design (2026-12-06): no other sites, no opponent
	// in the rollouts; the site is the best spot by the map (the site worth
	// most), and only its timing is played: contested (at most SchedRace2
	// steps nearer us than them), the bot's own count of bees before it or
	// one or two fewer, the soonest build (within SchedRaceSlack); on our
	// side, its own count or one or two more, the most value
	SchedOne bool
	// SchedEco: the opening that makes the most economy (the user,
	// 2026-12-06): our side's SchedSites sites by payback and the sites on
	// the divide (steps to our hives and to theirs, walked, at most
	// SchedBand apart), each forced by its hex with the bot's own count of
	// bees before it, one fewer on the divide, one or two more on our side,
	// and the bot's own opening; never a site nearer them than that band,
	// never more than SchedBeesMax bees before the first new hive. The most
	// assets at SchedTo plus SchedHiveW a turn of the second new hive wins,
	// a site on the divide adding SchedDivideW (half one step off the
	// middle) times the share of SchedTo still to come when it stands
	SchedEco     bool
	SchedBand    int
	SchedDivideW float64
	SchedBeesMax int
	// SchedEcoMargin: SchedEco changes the planner's own choice only for a
	// run worth this much more; SchedDivideShare: the divide's bonus only
	// for a site worth this share of the best
	SchedEcoMargin   float64
	SchedDivideShare float64
	// SchedMirrorN: with 3+ players only the seats whose start hives are
	// nearest ours, this many, play in the rollouts (0: all; the cost of a
	// rollout grows with every seat that thinks), and their average is theirs
	SchedMirrorN int
	// SchedScore (with SchedEco; user, 2026-12-06): the first new hive's
	// site by the map alone (schedScore: the fields next to it and two steps
	// off by our share of them, less the field it stands on and the steps
	// to it, the divide adding SchedDivideS); the rollouts only time it:
	// the bot's own count of bees before it, one or two more on our side,
	// one fewer on the divide. A field counts in full when the hive brings
	// it SchedNearer steps nearer (less by as much as less); a site has at
	// least SchedAdjMin fields next to it; on our side the rollouts try up to
	// SchedMore bees more than the own count. The field it stands on costs
	// SchedFieldW (the user: enough to move the site a step aside, never to
	// another place). Fields count whole (the map is mirrored: a site off
	// the middle nearer us is the better of the pair by its steps), a field
	// two steps off nearer their hand-in than the site SchedTheirRing of one;
	// SchedShare: every field by our share of it (the first version).
	// SchedDivideS only on the middle of the map: at most SchedMidSlack steps
	// off the shortest way between our hand-in and theirs. SchedKeepPlan:
	// the planner's own choice stands (its alternatives played too) unless
	// the score's site has more fields next to it and is not 2 steps further
	// from us (the user, 2026-12-06: keep what makes the good changes, prune
	// the bad); SchedKeepFar: also when it is 2+ steps further
	SchedScore     bool
	SchedRing      float64
	SchedStepW     float64
	SchedDivideS   float64
	SchedNearer    int
	SchedAdjMin    int
	SchedMore      int
	SchedFieldW    float64
	SchedShare     bool
	SchedTheirRing float64
	SchedMidSlack  int
	SchedKeepPlan  bool
	SchedKeepFar   bool

	// Relays (relay.go): a bee of ours standing next to one of our hives with
	// nothing to do attacks a loaded bee of ours next to it, after that bee's
	// own order (an attack has no owner check: with the stun chance the
	// flower goes to the empty attacker), and hands the flower in next turn
	Relay       float64 // weight of what a relay saves: the counted chance it works x the carrier's turns saved x its rate (0: off)
	RelayPrior  float64 // first guess of that chance (0: the rules' StunChance), and its weight in tries; the rest is counted
	RelayWeight float64
	RelayWalk   bool // a hex next to a free relayer counts as a hand-in hex for a loaded bee, by the expected wait there
	RelayField  bool // a collect on a field next to a relayer is valued at the relay's pace (the relayer booked for it)
	RelayHome   int  // in the distances home, a hex next to one of our bees standing by a hive counts as one step from a hand-in hex: 1 by a hive with no free hex to hand in on, 2 by every hive (0: off)
	// RelayIdle: a bee of ours with nothing to do (idle) relays away from
	// the hives too, from a loaded bee of ours next to it that is farther
	// from home; it then carries the flower home itself (its walk counted
	// at its own rate). The user, 2026-12-05, map 983098: our robber held a
	// flower next to their bee for turns with an idle bee of ours beside
	// it, nearer home, until they took it back.
	RelayIdle bool
	// fixes of the relay code (bits; 0: the relays as first written): 1 a
	// relayer booked for a bee made this turn is not counted on by the next
	// bee made; 2 a carrier whose flower our relayer took counts its turn
	// next to their bees in robRate whatever its order was; 4 a relayer with
	// their bees next to it relays only when the relay is worth more than its
	// attack on them (idleWorth); 8 the turns a relay saves count the way the
	// carrier would walk home round their bees (dangerMap, quarter steps);
	// 16 the relay on a waiting carrier keeps its early place when the
	// carrier attacks; 32 a bee that wanted to walk somewhere but stays this
	// turn (boxed in) may relay too (without it such a bee on a hand-in hex
	// never takes the flower of a carrier waiting next to it); 64 no relay
	// on a carrier that is on a hand-in hex (it saves only its hand-in,
	// which the relayer then makes) when the relayer has a field of its own
	// to harvest (2026-12-06, the user's 998024: from turn 42 our bee on
	// 7,11 attacked our collectors on 7,9 and 8,12 next to the hive while
	// 7,13 with 5 flowers was a step away)
	RelayFix   int
	IdlePrior  float64 // with RelayFix 4: first guess of the chance that a late attack on a bee of theirs standing on flowers takes a flower, and its weight in tries; the rest is counted
	IdleWeight float64

	// Split maps (split.go; all off with SplitCut 0): a map whose start
	// hives a terrain cut of at most SplitCut hexes separates (looked at
	// once, at turn 0); their bees standing SplitStand turns on hexes that
	// shrink that cut close the way. From then, a hive site beyond the
	// chokes still open, while we have no hive there, is worth SplitW x the
	// regrowth to come of the fields beyond next to it (OmegaTrip's share
	// two steps off), and while the way is open it comes before the sites
	// that pay back; SplitGo: its builder leaves without waiting for the
	// flowers; SplitIdle: once the way has closed behind it and the bank
	// cannot pay within BuildWait turns, its build option counts this share
	// of itself, so it does what else it can there meanwhile (0: it waits)
	SplitCut   int
	SplitStand int
	SplitW     float64
	SplitGo    bool
	SplitIdle  float64
	SplitPre   float64 // before their bees close anything, the sites beyond the turn-0 cut count this share of SplitW's worth, and come first as when closing (0: only once closing)
	SplitLife  bool    // stats only: what our bees and hives made after turn 0 hand in by the end, by the turn they were made
	SealSplit  int     // on a split map the seal's cut may have this many hexes (0: SealMax)
	SealStand  int     // on a split map a bee of theirs standing this many turns shuts us out for the seal, as a pillar does (0: pillars only, PillarTurns)
	// SplitPlug: on a split map whose turn-0 cut is at most this many hexes,
	// our seal stands from turn 0 on the fewest hexes between our half and
	// theirs nearest ours (our start hive's hexes and the fields nearer it
	// than their start hives on one side, theirs on the other), each a post
	// worth PlugW flowers a turn, for the whole game; not on a turn a bee of
	// theirs stands on one of them (the seal as usual then). 0: off. The
	// user, 2026-12-09: on 1-gap maps pathbot-stable15 stands a bee on its
	// end of the corridor by turn 3-9, 9-13 steps from our hive and out of
	// our sight, so we never see it closing and our seal never forms; its
	// raiders walk in at turns 39-89, and in every loss looked at it built a
	// hive in our half by turn 71
	SplitPlug int
	PlugW     float64
	// PlugMin: the plug stands only while we have at least this many bees
	// besides its hexes (0: from turn 0). 2026-12-09: with 3 hexes the
	// plug took all 3 starting bees at turn 0 and they stood there all game
	// (986090: 0 flowers)
	PlugMin int
	// PlugFrom: the plug stands from this turn (0: from turn 0). 2026-12-10:
	// without a plug, pathbot-stable15's raiders first stood on our plug hex
	// at turns 42-64; from turn 0 the plug cost close games, its bee taken
	// from the 3 starting bees
	PlugFrom int
	// PlugHive: with a plug planned (SplitPlug), a hive site must be worth at
	// least this much over its cost (HiveMin and HiveLate, if they are less;
	// 0: as they are), and with PlugNoField no hive is built on a field.
	// 2026-12-10: in 12 losses on 1-gap maps sealed all game our bees had
	// no order 55-84% of the time, the fields their regrowth; we built 2-5
	// hives more, pathbot-stable15 1-3 (16 flowers and a bee each, about
	// the 46 flowers a game we lost by)
	PlugHive    float64
	PlugNoField bool
	// PlugQuiet: with a plug planned (SplitPlug), bees are made with
	// SpawnQuietM and SpawnQuietH (with SpawnQuietSeal only while their bees
	// close the cut otherwise). 2026-12-10: with PlugHive, 981343 kept 9
	// bees with no order 44% of the time
	PlugQuiet bool
	// PlugHiveUp: PlugHive and PlugNoField act only on turns the plug stands
	// (false: from turn 0 on a map with a plug). 2026-12-10: on 2-3 gap maps
	// with PlugMin 5 the plug waits for 8 bees; with no hives, longer
	PlugHiveUp bool
	// PlugWide: a plug as SplitPlug also on a split map whose turn-0 cut is
	// above SplitPlug and at most this many hexes, standing only while we
	// have PlugWideMin bees besides its hexes, and PlugHive and PlugNoField
	// act only on turns it stands (as PlugHiveUp; 0: off). 2026-12-10, 2-3
	// gap maps vs pathbot-stable15: a plug of 2-3 hexes from turn 0 takes
	// all 3 starting bees (986090: 0 flowers); with 5 bees to spare and the
	// hive bar only while it stands, won 79.5% -> 87.0% of 200 games (as
	// nectar-stable12 before), +31 a game; on 1-gap maps the plug and the
	// bar from turn 0 are better (PlugHiveUp there: won 79% -> 63%)
	PlugWide    int
	PlugWideMin int
	// PlugFar: on a map cut at 1 the plug is the furthest hex towards their
	// hive that alone parts the halves and that our start bees reach at least
	// PlugLead steps before theirs; a bee of theirs seen on it or on such a
	// hex behind it: the plug falls back to the next one behind that bee.
	// The user, 2026-12-10 (980993: 7,17 rather than 11,21; 980407: 6,16
	// rather than 12,22): the whole way is ours, and they need two bees to
	// shut us in
	PlugFar  bool
	PlugLead int
	// Eco: with the plug standing on a map cut at 1 (SplitPlug, not
	// PlugWide), hives and bees by the sealed-half economy plan (eco.go):
	// made at turn 0 from at most EcoSites candidate sites, up to EcoHives
	// new hives each adding at least EcoGain flowers as played out; the bee
	// counts searched again every EcoEvery turns; a trip to a field at 8
	// counts EcoFull flowers more in the play-out (it starts its regrowth)
	Eco      bool
	EcoEvery int
	EcoSites int
	EcoHives int
	EcoGain  int
	EcoFull  float64
	// EcoTap: with Eco, the first flower of a full field is worth this many
	// flowers more (its regrowth starts), whatever its steps to a hive (0:
	// the usual growth() * omega() only, next to nothing early and far off)
	EcoTap float64
	// EcoTapPlan: the plan chooses it (0, 1, 2, 3 or 5, as plays out best;
	// the user, 2026-12-10: early bees may be worth more than regrowth)
	EcoTapPlan bool
	// EcoTapOff: EcoTap also with Eco off, 1v1 once the plug stands (planned
	// only: speed first; p-aggregate1, user 2026-12-10) (1043630: the far
	// fields of our side sat full, their regrowth lost)
	EcoTapOff bool
	// EcoNoPlug: with Eco, the plan as planned but no bee on the plug (no
	// seal, no raid), and no bee of ours goes beyond our half (a test
	// opponent: the same plan with one bee more at work; the user, 2026-12-10)
	EcoNoPlug bool
	// EcoWide: with Eco, a plug of PlugWide too: the plan runs once it has
	// stood (it goes up with PlugWideMin bees besides its hexes)
	EcoWide bool
	// PlugGaps: when the fields nearer each side cannot be parted in PlugWide
	// hexes, the plug goes on the map's own gaps between the start hives
	PlugGaps bool
	// PlugMove: a PlugWide plug not yet stood is found again whenever a hive
	// is built (theirs kept on their side)
	PlugMove bool
	// PlugWide3Min: PlugWideMin for a plug of 3 hexes or more (0: PlugWideMin)
	PlugWide3Min int
	// PlugInside, PlugInsideT (a PlugWide plug): PlugInside or more of their bees in our half
	// (inside the plug) PlugInsideT turns in a row: the plug is dropped for
	// good, the plain game from then on (0: never)
	PlugInside  int
	PlugInsideT int
	// PlugInsideAfter: PlugInside also once the plug has stood (their bees
	// inside then are trapped: the 10 turns always pass)
	PlugInsideAfter bool
	// PlugInsideAll: PlugInside on a plug of any size, not only a PlugWide one
	// (1043444 vs hornet-stable2: their bee came past the 1-hex plug on turn
	// 6; the plug stood on and kept it in our half, stripping our fields)
	PlugInsideAll bool
	// PlugAhead, PlugAheadLead: a PlugWide plug as far toward their hives as
	// our bees reach every hex of it PlugAheadLead steps first (from the start
	// hives); a bee or hive of theirs between it and the plug nearest our
	// hive: back to that one (the user, 2026-12-10: middle fields given away)
	// PlugRace: before the plug has its bees, a plug hex a bee of theirs has
	// come PlugRace steps nearer to (than their start hives) is posted at
	// once (the user, 2026-12-10: 980589, the plugger came after their hive)
	PlugRace int
	// EcoKeep: with the plan on, the fields of our half keep their last flower
	// until the last regrowth (the user, 2026-12-10: 981607, bees the plan
	// does not need emptied our own fields)
	EcoKeep bool
	// PlugKeepPosts: a plug already up keeps all its posts while a bee of
	// theirs stands on one of its hexes (980537: the pluggers left them)
	PlugKeepPosts bool
	// PlugKeep: SealKeep for the plug: a plugger that took a flower (from a
	// bee of theirs) stays at its post (980537, 980589: it walked the flower
	// home, a worker trekked out to take its place)
	PlugKeep bool
	// PlugWalkIn: the way to a plug hex does not cross the other plug hexes
	// (980589: the plugger for 15,17 went over 9,19 and round by their side)
	PlugWalkIn bool
	// EcoSiteBank: the plan's builder sets out only with the hive paid for
	// (980537: it waited on the site with 14 flowers while the one worker
	// left could not bring the rest)
	EcoSiteBank bool
	// EcoStayIn: with the plan on, our bees take no field beyond the plug
	// (980537: the one worker went out and stayed out)
	EcoStayIn bool
	// PlugDropFree: a 2-3 gap plug dropped for good frees its bees at once: no
	// SealHold of it, no seal after (980589: they stood there 34 turns more)
	PlugDropFree bool
	// PlugHeldSwap: when the plug comes back up (a bee of theirs left a hex of
	// it), a hex of it none of ours stands on is swapped for the hex next to
	// it a bee of ours holds on last turn's seal, if the line still shuts
	// their side off and keeps as many of our fields; for good (156857 vs
	// pathbot-stable15: 13,9 held for 17 turns while their bee stood on
	// 14,10; it left, the plug went back to 14,10, and the loaded bee on 13,9
	// walked home)
	PlugHeldSwap bool
	// PlugReCut: a broken 2-3 gap plug is cut again round their bees and hives
	// on our side, at most this many hexes (0: dropped, as before)
	PlugReCut int
	// PlugBreachKeep (experiment): a broken 2-3 gap plug is kept (2: all but
	// its hex nearest their bees inside)
	PlugBreachKeep int
	// PlugPassShut: a seal hex of ours with a bee of theirs next to it is no
	// way through for our paths (SealPass waits there anyway; 980537: a
	// loaded bee took the way home through their side and was shut out)
	PlugPassShut  int // 1: every plug; 2: wide plugs only (2-3 gap maps)
	PlugAhead     bool
	PlugAheadLead int
	// PlugRaid: with Eco and the plug standing, posts worth PlugRaidW flowers a
	// turn on up to PlugRaid live fields of their half, nearest the plug first: a
	// bee of ours on their field takes it from them for good (nothing moves
	// a bee); our bees pass the plug by SealPass, a bee of theirs next to it
	// or not. None while their standing bees cut every live field of their
	// half off from the plug (a full counterplug): the fields we hold keep
	// their posts. Also with PlugOwnHalf. Bees are made for them beyond the plan's
	// count. The user, 2026-12-10
	PlugRaid  int
	PlugRaidW float64
	// PlugRaidStrip: a raider on its field takes its flowers, one a trip, while
	// the field has at most this many (an emptied field is dead; the raider
	// hands in and goes on to the next); on a fuller field it sits (0: sits;
	// the user, 2026-12-10)
	PlugRaidStrip int
	// SealOnFields: a live field of ours may be a hex of the seal (a bee
	// standing on it keeps theirs off it). The user, 2026-12-05, map
	// 983098: their bees stood on the three chokes, a field of ours next to
	// one of them, and with fields never in the cut there was no seal at
	// all; their harasser walked in at turn 95.
	SealOnFields bool
	// PlugForage: an empty bee on a plug hex that is a live field collects
	// there without leaving it, SealPass's relay taking the flower inward;
	// once their bees steal from it there, only while the stealers they can
	// fit next to it (and have near) are fewer than our relayers (the user,
	// 2026-12-10: 1045424, 41 of 64 regrowths lost were the plug hex 8,16)
	PlugForage bool
	// SealEarly: on a split map, once their bees start closing the chokes
	// (split: closing), the seal counts what lies past the chokes still
	// open as theirs: our seal goes up on those chokes (or next to them)
	// before theirs is shut, not after. The user, 2026-12-05, map 984559:
	// their seal closed at turn 63, their harasser came in at 61, ours went
	// up at 63. Not with a hive of ours beyond. Only while the cut is
	// smaller than at turn 0 (split.beyond is only fresh then): a bee of
	// theirs standing on our side one turn once latched it, and the seal
	// shrank round our own hive for the rest of the game (hei12 984553).
	SealEarly bool
	// SealShare: while every hex of our seal holds a bee of ours, the
	// fields behind it add no regrowth gain to a hive site (siteGain): the
	// regrowth is ours wherever the hive stands. The user, 2026-12-05, map
	// 983042: with the map split and sealed we built a hive at 9,5 on turn
	// 180 that gained nothing and lost the game.
	SealShare bool
	// Intercept: a loaded bee of theirs in view is followed down its
	// shortest way home (12 steps at most); the first hex next to that way
	// that an empty bee of ours reaches in time is a post for one shot at
	// the flower, worth Intercept x StealP x the flower's worth over the
	// turns to wait (0: off). Taken from nectar-think (EXPERIMENTS.md,
	// 2026-12-05: with RobPosts 40, +2.0 and +2.2 points on two 128-map
	// gauntlets, mostly against rl-experiment2-stable1). In nectar-dev
	// against nectar-stable7 (with RobPosts 40): +1.5 ± 0.9 points on maps
	// from 998001, +1.1 ± 0.8 from 999001 (rl-experiment2-stable1 +10.5 and
	// +11.7, pathbot-stable15 and hornet-stable2 about -1). On by default.
	// InterceptBFS: walks counted a turn at most (0: 24)
	Intercept    float64
	InterceptBFS int
	// SpawnLife: a new bee's worth is counted over this many turns (at
	// most the turns left), not SpawnHorizon: its option's rate, the
	// regrowth of the fields we keep in the work left for it and a held
	// field's worth (0: SpawnHorizon). 2026-12-05, the multiplayer losses to
	// rl-experiment2-stable1 (996029, 6 players): it kept making bees
	// until turn 300 (52 bees, 9 hives) and banked the regrowth for 700
	// turns; we stopped at 27 bees, turning down bees that would hold a
	// field at 0.33 flowers a turn (worth 5.7 over 100 turns, under the
	// 7.2 a bee must bring).
	SpawnLife float64
	// SpawnQuietM / SpawnQuietH: on a 1v1 split map (the split's turn-0 cut, SplitCut),
	// until a bee of theirs is first seen nearer our hives than theirs, a bee
	// is made with this SpawnMargin and SpawnHorizon (0: off / SpawnHorizon).
	// 2026-12-07 (user): more bees lose split maps of little conflict to the
	// weaker bots; rl2's spawn values on maps cut at 4 or less lost 11 and
	// won 2 of 165 against pathbot-stable15, nectar-stable3 and hornet-stable2.
	SpawnQuietM    float64
	SpawnQuietH    float64
	SpawnQuietAll  bool // ... for the whole game: no contact ends it
	SpawnQuietSeal bool // ... only while their bees close the cut (split closing or closed), from then on
	// SiteStick: the site planned last turn (no builder on its way yet)
	// stays while its payback is at most this many turns longer than the
	// best one's (0: 3, as before). 996029: the site flipped between 12,16
	// and 26,24 five times in turns 167-216.
	SiteStick float64
	// SiteEsAt: a hive site's worth counts their share of each field next
	// to it (SiteEs) from the field's steps to the site, not to our hives
	// now (0: as now). 2026-12-05, the user on map 996191 (3 players): we
	// banked 17 -> 51 flowers in turns 80-107 with good sites left; every
	// field of a site far from our hives counted as theirs (es 1, so 40%
	// of its worth), even full ones three to five steps from their hive
	// and one from the site: no site reached HiveMin.
	SiteEsAt bool

	// The second-hive stall on sparse maps (2026-12-08, stall.go): while
	// we have only the start hive (not in the planner's rollouts), from
	// turn SiteGrowFrom a site's regrowth counts at least SiteGrow of its
	// worth (siteGain; growth() is 0.3 until turn 50 and 1 from 200), and
	// from turn HiveFloorT the site bars (HiveMin, HiveLate) fall by
	// HiveFloorK a turn. SpawnSave: with one hive from turn SpawnSaveFrom,
	// while the best site's worth is within SpawnSave of its bar, no bee
	// is made that would take the bank under the hive's cost. All 0: off.
	SiteGrow      float64
	SiteGrowFrom  int
	SiteGrowAll   bool // SiteGrow for every new hive, not only the first
	HiveFloorT    int
	HiveFloorK    float64
	SpawnSave     float64
	SpawnSaveFrom int
	// SpawnCal (beeval.go): a new bee's worth is cut by what our bees made
	// from turn SpawnCalFrom have collected against their worth so far,
	// times this (at most down to SpawnCalMin of it; 0: off)
	SpawnCal     float64
	SpawnCalFrom int
	SpawnCalMin  float64

	// For3 .. For6: settings for games of 3, 4, 5 and 6 players,
	// "Key=value/Key=value", applied at the first turn and then cleared
	// (forcount.go; "": none, as before)
	For3, For4, For5, For6 string

	Trace string // "from-to": print the bees' choices on these turns
	Panic bool   // let a panic through (tests)
}

func Default() Config {
	return Config{
		Keep:       1,
		Deny:       1,
		OmegaRoot:  0.9,
		OmegaTrip:  0.5,
		OmegaRange: 8,
		ShareRange: 5,
		KillMargin: 2,
		EnemyBank:  0.8,
		GrowMin:    0.3,
		GrowStart:  50,
		GrowEnd:    200,
		Churn0:     0.01,
		Churn1:     0.08,

		HeatRange:  6,
		HeatDecay:  0.97,
		BaseHeat:   0.5,
		BaseRange:  6,
		PreyDecay:  0.98,
		PreyHome:   true, // 2026-12-07: gap a game 993001 / 989001: hornet-stable2 +33 / +42, rl2 +2 / +15, pathbot-stable15 +13 / +7, nectar-stable3 +4 / +12, claude-tuned-stable2 +5 (989001)
		HazPrior:   0.003,
		HazWeight:  3000,
		HazLow:     2,
		EsHaz:      10,
		RobPrior:   0.1,
		RobWeight:  3,
		RobCost:    0.7,
		Vuln2:      0.35,
		Vuln3:      0.1,
		Danger:     1.5,
		DangerPath: true,

		DenyHorizon: 150,
		DenyW:       1,
		GrabPrior:   0.001,
		GrabWeight:  3000,
		HoldHorizon: 30,
		GuardHaz:    0.35,
		GuardWeight: 30,
		GuardFall:   0.4,
		GuardRange:  2,
		GuardGrow:   2,
		GuardFair:   false,
		GuardPri:    11,
		RootBias:    0.02,
		Stick:       0.15,
		Rob:         1.5, // 2026-12-07 (user): rl2 wins +4.7%, +8.5%, +10% on three ranges; gauntlet 995001 +1.0 ± 0.6 points
		StealP:      0.25,
		RobPosts:    40, // 16 before Intercept
		RobSpread:   0.5,
		RootPrey:    1,

		BeeTurn:      0.07264, // 2026-12-07: rl-experiment2-stable1's tuned spawn values (with SpawnHorizon, SpawnMargin, SpawnPref, BeeTurn); 986001 / 985001, gap a game: rl2 +15 / +18 (won 157 -> 184, 139 -> 178 of 256), claude-tuned-stable2 +12 / +18, nectar-stable3 +2 / +1, pathbot-stable15 -11 / +0, hornet-stable2 -0
		StreamW:      1,
		HiveMin:      4,
		HiveLate:     4,
		PayMax:       150,
		HiveNear:     0.3,
		SiteEs:       0.6,
		WorkEs:       1,
		BuildWait:    3,
		BuildOwn:     true,
		SiteKeep:     -4,
		SiteOnField:  true,
		SiteWalkW:    30,
		SiteWalkMin:  6,
		SiteWalkAll:  true,
		SiteWalkAge:  1,
		SiteWalkSelf: true,
		SiteWalkFrom: 2,
		SiteWalkKill: 300,
		HarvestDeny:  0.3,
		MaxHives:     12,
		SpawnHorizon: 151.4,
		SpawnMargin:  0.9636,
		// 2026-12-07: leaner spawning on 1v1 split maps once their bees close the cut;
		// split seeds 970001-973000 / 974001-977000, gap a game: rl2 -1 / +5,
		// claude-tuned-stable2 +5 / +1, pathbot-stable15 +32 / +16 (won 174 -> 200,
		// 162 -> 179), nectar-stable3 -2 / +4, hornet-stable2 +7 / +8; other maps as before
		SpawnQuietM:    1.2,
		SpawnQuietH:    100,
		SpawnQuietSeal: true,
		RaceW:          0,
		RaceOmega:      0.5,
		PostLife:       300,
		PostStable:     1,
		SpawnPref:      1.889,
		MaxBees:        60,
		SpawnUntil:     120,

		Pad:        true,
		Walls:      0,
		WallHeat:   0.3,
		WallDecay:  0.95,
		IdleAttack: true,
		// 2026-12-08: steals right after the carriers (was 5; on the old
		// order, above the hand-ins, it lost -40 a game to
		// claude-tuned-stable2); gap a game, 989001 / 990001: gemini +8 / +5,
		// claude-tuned-stable2 +7 / +4, rl2 +6 / +3, pathbot-stable15 -4 / -2,
		// nectar-stable3 +4 / -3, hornet-stable2 -5 / -9; wins +22 in 3072
		StealPri: 14,
		// 2026-12-08: hive steals, then hand-ins, then steps home (was 12/10/9),
		// as gemini-stable1 orders them; gap a game vs the old order, 989001 /
		// 990001: gemini +2 / +2, rl2 +5 / +10, claude-tuned-stable2 +5 / +4,
		// pathbot-stable15 +0 / +2, nectar-stable3 +3 / +5, hornet-stable2 +4 / +5
		// (983001: gemini +9, rl2 +8, claude-tuned-stable2 +8)
		StealHive:   17,
		HandInPri:   16,
		HomePri:     15,
		OneThief:    true,
		MoveSlack:   2,
		PillarTurns: 6,
		TripClaim:   2,
		HomeDrain:   100,
		HomeSlack:   0.5,
		WaitDetour:  2,
		WaitMax:     3,
		CoRoot:      60,
		WallSteps:   7,
		BreakW:      1,
		AccessW:     8,
		BreakMax:    12,
		EarlyMove:   true,
		// 2026-12-08: a contested step before the idle attacks (blocked by
		// their bee 350 -> 138 a game vs gemini); gap a game vs carriers-first
		// alone, 989001 / 990001: gemini +10 / +9, rl2 +8 / +6,
		// claude-tuned-stable2 +7 / +7, pathbot-stable15 +6 / +3,
		// nectar-stable3 +6 / +4, hornet-stable2 +1 / +0 (4 and 6: worse)
		EarlyMovePri: 2.5,
		Yield:        true,

		SealW:        8,
		SealMax:      3,
		SealRisk:     0.0005,
		SealPassRoom: 2,
		SealWeight:   20000,

		OpenApart:        3,
		SchedSites:       4,
		SchedRaceShare:   0.9,
		SchedRaceSlack:   2,
		SchedRace2:       1,
		SchedRaceN:       2,
		SchedTo:          120,
		SchedHiveW:       0.5,
		SchedMargin:      1,
		SchedMirrorN:     2,
		SchedBand:        1,
		SchedDivideW:     20,
		SchedBeesMax:     5,
		SchedEcoMargin:   10,
		SchedDivideShare: 0.7,
		SchedRing:        0.5,
		SchedStepW:       0.25,
		SchedNearer:      3,
		SchedAdjMin:      3,
		SchedMore:        2,
		SchedFieldW:      0.25,
		SchedTheirRing:   0.5,
		SchedMidSlack:    2,
		OpenBees:         -1,
		OpenFix:          true,

		PlanOpen:   100,
		PlanCombos: true,
		PlanPer:    3,
		PlanBy:     6,

		Relay:       1,
		RelayPrior:  0,
		RelayWeight: 20,
		RelayWalk:   true,
		RelayField:  true,
		RelayHome:   2,
		RelayFix:    63,
		IdlePrior:   0.25,
		IdleWeight:  10,

		SplitStand: 3,
		StealRange: 3,
		BuildRaceR: 4,
		BuildRaceD: -100,
		StealFall:  0.5,
		// persistent raiders left their flower (NOTES.md, "Persistent raiders")
		StealRaid: 20,
		RaidPer:   true,
		RaidMax:   2,

		// 2026-12-04 (NOTES.md, "The loss maps of 2026-12-04"): together
		// +0.2 ± 0.4 points on the pool (128 maps); they win the loss maps
		IdleBoxed: true,
		RingSeal:  3,
		SpawnSwap: true,
		SplitCut:  4,
		SealSplit: 5,
		SealStand: 3,

		// 2026-12-05 (NOTES.md, "Seal follow-ups from the hornet and
		// pathbot losses"): on both split-map sets (115 and 138 maps, six
		// opponents, both seats) +28 and +40 wins; the pool +0.4 ± 0.6
		SealPass:     true,
		SealHold:     10,
		RelayIdle:    true,
		SealOnFields: true,
		PlugW:        2,
		// SplitPlug 1, PlugHive 30: 2026-12-10, 1-gap maps vs pathbot-stable15 from
		// both seats, against the same with neither: maps of 980001-999999 (246
		// games) won 57.7% -> 79.3% (as nectar-stable12 before), margin +95 a
		// game; 1020001-1030000 (162) won 61.1% -> 76.5%, +116. The plug alone:
		// +86 / +85 (wins +2 / +4 points); PlugHive 30 over the plug alone: +9 / +32
		// (wins +20 / +12 points)
		SplitPlug: 1,
		EcoEvery:  50,
		EcoSites:  16,
		EcoHives:  3,
		EcoGain:   3,
		EcoFull:   1,
		EcoTap:    3,
		PlugLead:  -99,
		// Eco, PlugFar, EcoTapPlan, PlugRaid 2 (0.5), PlugRaidStrip 1: 2026-12-10,
		// 1-gap maps only (1v1): 15 maps both seats vs thestinger, codex-stable3,
		// nectar-stable12, hei12, gemini-stable1, hornet-stable2 and the same plan
		// without a plug (EcoNoPlug): 208/210 won, margin +208 (vs the plug and
		// PlugHive 30 alone: 85% won before Eco on another 30 maps); the raid
		// sitting +187, stripping all +225 (one more loss)
		// nectar-stable14 (2026-12-10): nectar-stable13 (Eco off, PlugNoField)
		// plus HalfFromStart, PlugOwnHalf (no hives or harvesting beyond a
		// holding plug, raiders once our half is worked), PlugInsideAll,
		// PlugEnough 0.8, EcoSafe, PlanHalf and PlugBeeK 1.5: on 24 fresh 1-3
		// gap maps, both seats vs gemini-stable1, pathbot-stable15,
		// hornet-stable2, nectar-stable12, hei12, hei16: 286/288 won, margin
		// +242 (nectar-stable13 271/288, +269)
		Eco: false, PlugNoField: true, PlugFar: true, EcoTapPlan: true, PlugRaid: 2, PlugRaidW: 0.5, PlugRaidStrip: 1,
		HalfFromStart: true, PlugOwnHalf: true, PlugInsideAll: true, PlugEnough: 0.8, EcoSafe: true, PlanHalf: true, PlugBeeK: 1.5,
		// PlugDropFree and PlugHeldSwap: 2026-12-11, the plug bugs of 1046445 (vs
		// hei12: a breached plug kept its bee on 8,36 to turn 320) and 156857
		// (vs pathbot-stable15: the line moved off the hex we held)
		PlugDropFree: true, PlugHeldSwap: true,
		// PlugWide 2 (PlugGaps, PlugMove, EcoWide, PlugWideMin 1): 2026-12-10, 2-gap
		// maps (1v1): 8 maps both seats vs nectar-stable12, thestinger,
		// codex-stable3, hei12, gemini-stable1: 77/80 won (64 before); 8 more vs
		// those, pathbot-stable15 and hornet-stable2: 109/112 (96). PlugWide 3,
		// PlugInside 1 (10 turns; 1 turn by the user: a bee inside stays or
		// builds a hive, the plug falls either way): 3-gap maps, 16 maps both seats vs those
		// but pathbot: 175/192 (163 with no plug, 172 without PlugInside); on
		// 16 2-gap maps PlugInside 185/192 (185), margin +194 (+176)
		PlugWide: 3, PlugGaps: true, PlugMove: true, EcoWide: true, PlugWideMin: 1, PlugInside: 1, PlugInsideT: 1, PlugInsideAfter: true, PlugAhead: true, PlugAheadLead: 16, EcoKeep: true, PlugKeep: true, PlugWalkIn: true, EcoStayIn: true,
		PlugHive:    30,
		SealEarly:   true,
		SealShare:   true,
		SiteSave:    1,
		SiteHazR:    6,
		SiteERoot:   1,
		ForageLast:  true, // 2026-12-06; recheck when the order list changes
		CoverK:      1,
		CoverPri:    2,
		CoverPrior:  0.1,
		CoverWeight: 30,
		CarryRound:  2,
		CarryPri:    20,
		CarryK:      1,
		CarryPrior:  0.3,
		CarryWeight: 30,
		Intercept:   0.5, // with RobPosts 40 (2026-12-05: +1.5 and +1.1 points on two gauntlets)

		// 2026-12-04 (NOTES.md, "The planned hive's fields, the builder
		// not stealing"): together +1.3 ± 1.1 points, +13.0 ± 4.5 flowers
		// on 128 fresh maps, none of the pool worse
		SiteHome:     10,
		BuildNoSteal: true,
		// a turn earlier or as before (NOTES.md, the same section)
		HiveNow: true,

		// 2026-12-07 (nectar-stable11): stable9's two 1v1 changes (Rob 1.5,
		// ForageLast) off with 3 or more players. Measured on nectar-dev
		// (stable9 + PreyHome), fresh 150-map confirms against the
		// free-for-all pool: own flowers +12.2 ± 8.3 (4p), +20.3 ± 11.3
		// (6p, 100 maps), 3p null (points -1.3 ± 4.6); the user's ladder
		// pool showed stable9 placing worse than stable8 at 3, 4 and 6.
		// A bench spec that sets RobMulti or ForageLast for 3+ players
		// must set it here too (For4=...), or these win at the first turn.
		For3: forMulti,
		// 2026-12-09: 4 players, SpawnCal (a new bee's worth cut by what our
		// bees have collected against their worth): 600 fresh maps
		// (896001-896600, the repeating pool) points +2.5 +- 2.6, place
		// -0.05 +- 0.03, margin +8.1 +- 3.9, own +21.0 +- 2.8, first 392 ->
		// 408 (chosen on 890001-890400: +2.5 +- 3.0 points, margin +11.2 +-
		// 4.9). 3 players: worse (-4.9 +- 2.8 points), so not there.
		For4: forMulti + "/SpawnCal=1/SpawnCalFrom=30/SpawnCalMin=0.4",
		For5: forMulti,
		// 2026-12-08: 6 players, stable9's spawn values back (before
		// rl-experiment2-stable1's): 600 fresh maps (860001-860600) against
		// the free-for-all pool, points +6.7 +- 4.3, own flowers +20.6 +- 6.4,
		// margin +14.0 +- 9.8, first 360 -> 399 (an earlier 150 maps: +1.7
		// +- 7.9 points, +15.1 +- 14.4 own). And SiteGrow 1 from turn 60
		// (the first new hive's regrowth in full: the sparse-map stall):
		// fresh sparse 6p maps (sbest <= 3) +6.9 +- 4.6 points, +8.5 +- 3.4
		// own (333 maps), +5.1 +- 4.5 / +7.3 +- 3.6 (254, the wider pool);
		// 600 random 6p maps +0.3 +- 1.2 / +0.5 +- 1.1 (47 games changed).
		For6: forMulti + "/" + forSpawn9 + "/SiteGrow=1/SiteGrowFrom=60",
	}
}

// forMulti: the default settings of games of 3 or more players (For3 .. For6)
const forMulti = "RobMulti=1/ForageLast=false/" + forOrder10

// forOrder10: nectar-stable10's order of moves (nectar-side1's 1v1 order,
// learned from gemini-stable1, was measured in 1v1 only; 2026-12-08)
const forOrder10 = "StealPri=5/StealHive=12/HandInPri=10/HomePri=9/EarlyMovePri=0"

// forSpawn9: nectar-stable9's spawn values (before rl-experiment2-stable1's
// tuned ones), used in 6-player games
const forSpawn9 = "SpawnHorizon=100/SpawnMargin=1.2/SpawnPref=1.5/BeeTurn=0.06"

const (
	tIdle = iota
	tHome
	tHarvest
	tHold
	tBuild
	tExplore
	tRob
	tBreak
)

var taskNames = []string{"idle", "home", "harvest", "hold", "build", "explore", "rob", "break"}

const (
	aStay = iota
	aMove
	aForage
	aDeliver
	aAttack
	aWall
	aHive
)

const (
	sNormal = iota
	sEarly
	sLate
)

type field struct {
	hex     int32
	stock   int
	fullFor int // EcoFull: turns it has been full (its regrowth lost)
	alive   bool
	seen    int
	prev    int // its count as we knew it before this turn's view
	ourTake int // flowers our bees took from it last turn
	seenNow bool
	cared   bool // last turn it was a field of ours worth keeping, with nobody on it

	root, eroot bool
	dh, de      int
	occ         int8 // 0 nobody, 1 our bee, 2 theirs
	heat        float64
	wUs, wThem  float64
	es          float64
	keep        int
	pSafe       float64
	protect     float64
	hz          float64 // chance a turn that they take a flower here while nobody stands on it
	near        float64 // chance a turn that one of their bees near it steps onto it (GuardHaz)
	stake       float64 // what we lose with the field
	gExp        bool    // last turn it had one flower, nobody on it and one of their bees on the move next to it
	deny        float64
	holdVal     float64
	claims      int
	holder      int
	enemyOn     int
	enemyFor    int // turns in a row one of their bees has stood on it
	grabCared   bool
	queued      int
	pool        float64 // PoolH: flowers the bees working the fields near the hive will take from it
	onHarv      bool    // QueueOn: a bee of ours on it collects this turn, first in its queue
	sealIn      bool    // inside a seal this turn (SealW)

	// site walk (SiteWalkW)
	took     int // ourTake of last turn, kept after recall
	lastSeen int // the turn it was last in view before this turn
}

type beeMem struct {
	task    uint8
	thex    int32
	stuck   int
	waited  int     // turns in a row it waited for its way to clear (WaitDetour)
	rate    float64 // of its option last turn
	lastAt  int32
	to      int32 // the hex it meant to step onto (-1: it meant to stay)
	moved   bool
	expect  bool // it should have a flower next turn
	forage  int  // field it was told to collect on (-1: none), and the count then
	fstock  int
	trip    int // the field of its last collect, while it carries that flower (-1: none)
	adj     int // their bees next to it when it was given its order
	deliver bool
	counted bool

	work     float64 // rate of its last collect option (Relay)
	relPart  *beeMem // the carrier it attacked to take the flower (Relay)
	relHex   int32
	relSave  float64
	relDone  bool    // its flower was taken by our relayer last turn
	relGot   bool    // it holds a flower taken from our carrier
	relDel   bool    // it handed such a flower in last turn
	bv       *beeVal // stats only (beeval.go): the worth the spawn rule put on it
	idleL    bool    // it attacked a bee of theirs standing on flowers, last thing in the turn, empty (RelayFix 4)
	tid      int     // trace only: the bee's number, in the order our bees were first seen
	raider   bool    // PlugOwnHalf: it took a raid post: it raids from then on
	plugHad  bool    // PlugForage: on a plug hex, loaded or collecting, staying
	plugGive bool    // PlugForage: our relayer took its flower this turn
	cov      uint8   // its collect's cover (cover.go)
	covCat   string  // what the bee that could cover it did
	ccov     uint8   // as cov, for a carrier (cover.go)
	ccat     string
	cAct     uint8 // what it did with its flower (caMove...)
	cPos     int   // its order's place in our list (-1: none)
	home     int32 // HomeHive: the hex of its home hive (when homeSet)
	homeSet  bool
}

type bee struct {
	at     int32
	flower bool
	held   string // the bee notes (describe): what the seal fix did with it this turn
	mem    *beeMem

	task uint8
	thex int32
	fi   int
	rate float64
	done bool // has a task

	act    uint8
	dir    int8
	to     int32
	seg    uint8
	goal   int32 // where it walks: a hex, -1 a hand-in hex, -2 nowhere
	pri    float64
	static bool
	depth  int
	dep    int      // the bee whose hex it steps onto (-1: none)
	wanted bool     // it had somewhere to walk to this turn
	waits  bool     // its steps are those of the way with nothing standing in it (WaitDetour)
	asker  int      // the bee whose step onto this bee's hex had it resolved first (-1: none; HeadOn)
	fw     [6]int32 // the hexes of its best step, before any step is taken (Yield)
	nfw    int8
	state  uint8 // move resolution: 0 open, 1 in progress, 2 settled

	rel     int // the bee it attacks to take its flower, +1 (0: none; Relay)
	relHex  int32
	relSave float64
	idleL   bool   // its idle attack comes last in the turn
	cov     uint8  // its collect's cover (cover.go)
	covCat  string // what the bee that could cover it does
	ccov    uint8  // as cov, for a carrier (cover.go)
	ccat    string
	cAct    uint8 // what it does with its flower (caMove...)
	pos     int   // its order's place in our list (-1: none)
}

// post: a hex to stand on next to where their loaded bees pass
type post struct {
	hex    int32
	val    float64 // flowers a turn
	stable float64 // share of them that pass next to it because one of their bees stands on a live field there (PostStable)
	dist   []int16
	taken  bool
	kind   byte // trace only: r rob, i intercept, p plug, R raid
	raid   bool // a PlugRaid post (beyond the plug: PlugOwnHalf lets raiders there)
}

type spawnOrder struct {
	hive int32
	dir  int8
	act  uint8 // what the new bee does in the same turn (aStay: nothing)
	adir int8
}

type Bot struct {
	cfg         Config
	tidN        int    // trace only: bees seen so far
	plugStolen  []bool // PlugForage: plug hexes where their bees stole from our plug bee
	me          int
	players     int
	forDone     bool // the For settings of the player count applied
	mapNames    func() []string
	mapKnown    bool
	openCutRead bool // openCut: the turn-0 cut read
	openCutK    int

	W, H, N int
	terr    []uint8
	nb      [][6]int32
	row     []int16
	col     []int16
	fieldID []int32
	poolW   []bool // PoolH: the bee works the fields near a hive
	sealT   int    // RingSeal: turns in a row the hexes next to our hives were shut
	sealed  bool   // RingSeal: they have been for RingSeal turns
	fields  []field
	fd      [][]int16
	fdVer   []int

	turn, maxTurn, bank int
	rules               arena.Rules
	lastRegrow          int
	structVer           int

	ent        []ent
	visible    []bool
	pass       []bool
	bees       []bee
	hives      []int32
	fieldHive  []int      // HomeHive: the hive (index of hiveAreas) each field belongs to this turn (-1: none)
	hiveAreas  []hiveArea // HomeHive
	homeSrc    []int32
	homeNeed   float64 // HomeHive: harvesting bees the fields of our side need, all hives
	ehives     []int32
	ebees      []int32
	beeAt      []int16
	adjE       []int8
	home       []int16
	ehome      []int16
	heat       []float32
	prey       []float32
	preyPrev1  []bool    // PreyHome: their loaded bees last turn
	preyPrev2  []bool    // ... and the turn before
	enemyAt    []float32 // how much of the last turns one of their bees stood on each hex
	pillar     []bool    // a bee has stood here for PillarTurns turns: an obstacle
	wall       []bool    // a wall stands here: ground that costs WallSteps steps
	anyWall    bool
	buckets    [][]int32
	standFor   []uint8
	standOwner []int8
	standSeen  []int32 // the turn their bee on a hex was last seen
	wallDist   []int16
	pendWalls  []int32

	memAt map[int32]*beeMem
	memTo map[int32]*beeMem // by the hex a bee meant to step onto

	// counted during the game
	expo, taken       float64 // heat-turns of fields of ours nobody stood on, and flowers they took from fields
	expoLow           float64 // the same heat-turns, of fields of at most HazLow flowers
	grabbed           float64 // times one of their bees came to stand on such a field
	maxEnemy          int     // most of their bees seen in one turn
	quietContact      bool    // SpawnQuietM: a bee of theirs has been seen nearer our hives than theirs
	carryExpo, robbed float64 // bee-turns our flowers spent next to their bees, and flowers lost there
	gExpo, gEnter     float64 // turns a field of one flower of ours had nobody on it and one of their bees on the move next to it, and times that bee stepped onto it
	raid              []int16 // steps of their nearest empty bee on the move to each hex

	// macro
	site       int32 // planned hive site (-1: none)
	siteNet    float64
	sitePay    float64
	siteDist   []int16
	siteVer    int
	siteTaken  bool
	siteNear   int       // steps of the nearest free bee to the planned site
	siteETA    int       // SiteHome: turns until the planned hive is up (inf: not soon)
	siteNeed   int       // SiteHomeShort: flowers still to be sent home before SiteHome counts
	siteCands  []payCand // SitePayBand: this turn's sites
	pendHive   int32     // where a hive was ordered this turn (-1: none)
	sealGone   bool      // SealGone: the seal dropped for good
	sealLast   []int32   // SealHold: the last seal of the plan, its post worth, its turn
	sealLastV  float64
	sealLastT  int
	sealHeld   bool     // every hex of this turn's seal holds a bee of ours
	eco        *ecoPlan // Eco: the sealed half's plan
	ecoIn      []bool   // Eco: our half, as of the last plan
	raids      int      // Raid: this turn's raid posts
	raidWant   int      // PlugRaid: raiders wanted (bees made for them)
	plugUp     bool     // the plug (SplitPlug) is this turn's seal
	plugStood  bool     // the plug has stood (EcoWide: the plan from then on)
	insideT    int      // PlugInside: turns in a row with that many of their bees in our half
	ecoDue     bool     // the plan's next site has its bees (its flowers are kept)
	plugGone   bool     // PlugDropFree: a wide plug dropped for good
	ecoExtra   int      // EcoFull: bees added to the plan's count
	ownIn      []bool   // PlugOwnHalf: our half this turn
	ownTurn    int
	ownEnough  bool  // PlugOwnHalf: bees enough at home this turn
	midPost    int32 // PlugBreachKeep=4: the middle plug hex kept as a post
	midSet     bool
	sealOurs   []bool        // SealInside: our side of the last seal that stood
	passes     []sealPassRec // SealPass: loaded bees half way through our seal
	passed     []int32       // SealPass: seal hexes a pass went over last turn (stats)
	raidIn     int           // StealRaid: their bees on our side this turn
	raidSpared []int32       // StealRaid: their loaded bees left their flower this turn (bee notes)
	raidTurns  int           // StealRaid: turns in a row with 1 to RaidMax of them there
	raidStay   []int16       // RaidPer: turns the bee of theirs on a hex has been on our side
	raidPrev   []int16       // RaidPer: last turn's raidStay
	hiveAfter  bool          // HiveNow: this turn's hive needs this turn's hand-ins (its order after theirs)
	spawnHex   []int32
	posts      []post
	cover      []uint8 // posts chosen so far this turn next to each hex
	postDist   [][]int16
	breaks     []post // walls of theirs worth breaking (BreakW): val in flowers, dist the steps to break it
	breakDist  [][]int16
	cutOff     bool    // no hive of ours has an empty hex next to it (a count only)
	hit        []int32 // walls our bees attacked last turn to break them
	resvNow    []bool
	income     float64 // flowers banked a turn, lately
	lastBank   int
	spent      int // flowers our orders of last turn would spend if they worked
	delivered  int
	spawns     []spawnOrder
	reserve    int // flowers kept for the planned hive

	// site walk (SiteWalkW): loose-flower-turns of the fresh fields next to
	// the site while a builder of ours walked to it (SiteWalkAll: of every
	// field seen again), and the flowers others took from them
	walkExpo, walkLost float64
	// (SiteWalkKill) field-turns out of view of fields not next to a hive,
	// and those found emptied when seen again
	killExpo, killSeen float64
	// stats only: the site a builder set off for, the turn, and the turns
	// a bee was not made to keep its flowers
	walkSite            int32
	walkStart, walkHeld int
	walkNet0, walkNet1  float64
	// stats only: last turn's site choice, the site picked and the site
	// worth most among those past the bars (net, payback)
	lastPick sitePick

	// movement
	blockS     []bool
	resv       []int16
	sole       []int8 // bees that have no other step forward than onto this hex (Yield)
	goalMaps   map[int32][]int16
	dangerMaps map[int32][]int16
	freeMaps   [][]int16

	queue []int32
	src   []int32

	traceFrom, traceTo int
	stats              map[string]int

	// seals (seal.go)
	sealReach          []int16
	sealSrc, sealSnk   []bool
	sealCap            []bool
	sealFint           []int16
	sealFlow           [][6]int16
	sealVis            []bool
	sealPrev           []int32
	sealTag            []int8
	sealHexes          []int32
	sealKill, sealExpo float64 // fields of ours inside a seal their bees emptied, and field-turns inside

	// opening (open.go)
	openInit, openBuilt, openLost bool
	startHives                    int
	startHive                     int32
	openMade                      int            // bees made before the first new hive (spawn orders)
	openNoBee                     int            // of those, spawns seen to make no bee (OpenFix)
	openSite                      int32          // the forced site (-1: none yet)
	planned                       bool           // the opening planner has run (PlanOpen)
	plan                          *planState     // the planner between turns (PlanPer)
	sched                         *schedState    // the opening scheduler between turns (Sched)
	schedSum, schedSumTurn        int            // SchedScore: the fewest steps from our hand-in to theirs through one hex, and its turn (+1)
	lastBeeRate                   float64        // SiteHaz: the rate of the best option for one more bee, when last weighed
	beeVals                       []beeVal       // stats only (beeval.go): this turn's spawns and their worth
	siteAny                       float64        // planHive: the best site's worth less its bar, under the bar too (stall.go)
	stallOn                       bool           // stall.go: a stall setting changed a value this game (stats)
	stallTurn, stallFloorTurn     int            // stall.go: the turn counted last (stats)
	newMost                       int            // stats only: the most new hives we have had
	calBees                       []*beeVal      // SpawnCal: our bees made and what they collected
	mapData                       *arena.MapData // the map, when known from its seed (setup)
	mapSeed                       int64
	preMap                        *arena.MapData // a rollout's bot: the map, given (no names to match)
	ringD                         []int16        // SpawnRing
	ringBlk                       []bool
	ringFor                       int32 // the hex ringD is from, in turn ringTurn with ringHives hives (SpawnRing)
	ringTurn, ringHives           int
	aimed                         []bool               // their loaded bees one of ours attacks this turn (OneThief)
	projStock                     map[arena.Coords]int // a rollout's bot: the fields' flowers to rank forced sites on (PlanProj)

	// relays (relay.go)
	relSucc, relTries float64 // relay attacks on a loaded bee that moved the flower, and all of them
	relStand          []int16 // the bee standing here free to relay (-1: none)
	relBook           []int32 // the bee a relayer is booked for, +1
	relHexes          []int32 // hexes next to free relayers, this turn
	homeTmp           []int16

	// late attacks of our empty bees on bees of theirs standing on flowers,
	// and those that took a flower (RelayFix 4)
	idleTries, idleGot float64

	// collects next to an empty bee of theirs with no early attack of ours
	// on every one, and those robbed (cover.go)
	colTries, colRobbed float64
	// carriers next to an empty bee of theirs, their step CarryRound or more
	// orders down our list, with no attack of ours on every such bee, and
	// those robbed (CarryCover)
	carTries, carRobbed float64

	split *splitState // split maps (split.go)
	lives *splitLives // SplitLife (stats only)
}

func New(cfg Config) *Bot {
	b := &Bot{cfg: cfg, site: -1, pendHive: -1, walkSite: -1, lastPick: sitePick{pick: -1, rich: -1}, stats: map[string]int{}, memAt: map[int32]*beeMem{}, memTo: map[int32]*beeMem{}, traceFrom: -1, traceTo: -1, income: 0.3, openSite: -1}
	if cfg.Trace != "" {
		fmt.Sscanf(cfg.Trace, "%d-%d", &b.traceFrom, &b.traceTo)
		if b.traceTo < b.traceFrom {
			b.traceTo = b.traceFrom
		}
	}
	return b
}

// SetMapNames: where the map's name comes from ("random:<seed>", as the
// server lists its games)
func (b *Bot) SetMapNames(f func() []string) { b.mapNames = f }

// Stats: the bot's own counts over the game
func (b *Bot) Stats() map[string]int { return b.stats }

func (b *Bot) tracing() bool { return b.turn >= b.traceFrom && b.turn <= b.traceTo }

func (b *Bot) tracef(format string, args ...any) {
	if b.tracing() {
		fmt.Fprintf(os.Stderr, format, args...)
	}
}

func (b *Bot) hexName(i int32) string {
	if i < 0 {
		return "-"
	}
	return fmt.Sprintf("%d,%d", i/int32(b.W), i%int32(b.W))
}

// Think: one turn
func (b *Bot) Think(s *arena.GameState, player int) (orders []arena.Order) {
	if !b.cfg.Panic {
		defer func() {
			if r := recover(); r != nil {
				b.stats["panics"]++
				orders = nil
			}
		}()
	}
	b.me = player
	if !b.forDone {
		b.forDone = true
		if err := b.cfg.applyFor(s.NumPlayers); err != nil {
			b.stats["for: bad settings"]++
		}
	}
	var t0 time.Time
	if b.cfg.PlanOpen > 0 && b.cfg.PlanMs > 0 && !b.planned {
		t0 = time.Now() // the planner's time cap (real client only)
	}
	if b.N == 0 {
		b.setup(s)
	}
	b.planOpen(s, t0)
	b.observe(s)
	b.openSeen()
	b.maps()
	b.splitPrep()
	if (b.turn == b.maxTurn-1 || (b.tracing() && b.turn%100 == 50)) && len(b.ehives) > 0 {
		b.endLeft() // stats only
	}
	b.recall()
	b.evalFields()
	b.guardStats()
	b.reflex()
	b.relayPrep()
	b.findPosts()
	b.sealPosts()
	if b.midSet && !b.isPost(b.midPost) {
		b.tracef("t%d middle post kept:", b.turn)
		b.addSealPosts([]int32{b.midPost}, 2)
	}
	b.raidPosts()
	b.intercepts()
	b.findBreaks()
	b.ecoReplan()
	b.planHive()
	b.assign()
	b.act()
	b.sealPass()
	b.coverPick()
	b.resolveMoves()
	b.relays()
	b.spawn()
	b.walls()
	b.sealRelays()
	b.idleAttacks()
	b.carryCover()
	b.coverPlace()
	orders = b.orderList()
	b.coverStats()
	if b.cfg.WindowStats {
		b.windowStats()
	}
	b.describe()
	b.splitLife()
	b.remember()
	return orders
}

// recall: which bee is which, from where each was going last turn; what
// came of last turn's orders; what they took from the fields
func (b *Bot) recall() {
	gain := 0
	if b.turn > 0 {
		gain = max(0, b.bank-b.lastBank+b.spentSeen())
		b.income = 0.92*b.income + 0.08*float64(gain)
		b.stats["banked"] += gain
	}
	b.lastBank = b.bank
	delivers, deliverAdj := 0, 0
	for _, m := range b.memAt {
		if m.deliver && !m.counted {
			m.counted = true
			delivers++
			deliverAdj += m.adj
		}
	}
	b.relayRecall()
	made := 0
	defer func() {
		// spawn orders of last turn that made no bee (an enemy bee stepped on
		// the hex first): what OpenFix leaves out of the opening's count
		if n := len(b.spawns) - made; n > 0 && b.turn > 0 && !b.openBuilt {
			b.openNoBee += n
			if b.cfg.OpenBees >= 0 {
				b.stats["open: spawns that made no bee"] += n
			}
		}
	}()
	if lost := delivers - gain; delivers > 0 {
		b.carryExpo += float64(deliverAdj)
		if lost > 0 && deliverAdj > 0 {
			b.robbed += float64(lost)
			b.stats["robbed at hand-in"] += lost
		}
	}
	for i := range b.bees {
		be := &b.bees[i]
		m := b.memOf(be.at)
		if m == nil {
			m = &beeMem{thex: -1, lastAt: -1, forage: -1, to: -1, trip: -1}
			b.tidN++
			m.tid = b.tidN
			b.stats["bees made"]++
			made++
			b.beeBorn(m)
			// a bee made last turn that collected at once
			if id := b.fieldID[be.at]; be.flower && id >= 0 {
				b.fields[id].ourTake++
				b.stats["collects"]++
				b.beeGot(m)
			}
		}
		if m.moved && m.lastAt == be.at {
			m.stuck++
		} else {
			m.stuck = 0
		}
		if m.idleL {
			// a late attack on a bee of theirs standing on flowers (RelayFix 4)
			m.idleL = false
			b.idleTries++
			b.stats["late idle attacks"]++
			if be.flower {
				b.idleGot++
				b.stats["late idle attacks that took a flower"]++
			}
		}
		if m.plugHad && be.at == m.lastAt && !be.flower && !m.plugGive && !m.relDone {
			// PlugForage: our plug bee lost its flower (or its collect) and
			// not to our relay: their bees steal there
			if len(b.plugStolen) != b.N {
				b.plugStolen = make([]bool, b.N)
			}
			b.plugStolen[be.at] = true
			b.stats["plug: flowers stolen from the plug bee (PlugForage)"]++
		}
		m.plugHad, m.plugGive = false, false
		if m.relDone {
			// our relayer took its flower: nobody robbed it
			m.relDone = false
			if m.forage >= 0 {
				b.stats["collects"]++
				b.beeGot(m)
				b.fields[m.forage].ourTake++
				b.carryExpo += float64(m.adj)
			} else if m.expect && b.cfg.RelayFix&2 != 0 {
				// it walked or waited with the flower next to their bees until
				// the relay, as a carrier whose flower nobody takes does
				b.carryExpo += float64(m.adj)
			}
			m.trip = -1
		} else if m.forage >= 0 {
			f := &b.fields[m.forage]
			b.carryExpo += float64(m.adj)
			if m.cov > covAttack && (be.flower || f.stock < f.prev) {
				b.colTries++
				if !be.flower {
					b.colRobbed++
				}
			}
			switch {
			case be.flower:
				b.stats["collects"]++
				b.beeGot(m)
				f.ourTake++
				m.trip = m.forage
			case f.stock < f.prev:
				b.stats["robbed at collect"]++
				if m.cov != covNone {
					b.coverCount("cover: robbed collects next to an empty bee of theirs", m.cov, m.covCat)
				}
				f.ourTake++
				b.robbed++
			default:
				b.stats["collect blocked"]++
			}
		} else if be.flower && !m.expect {
			m.trip = -1 // a flower taken off one of their bees
			b.beeGot(m)
		} else if m.expect {
			b.carryExpo += float64(m.adj)
			if m.cAct == caMove && m.cPos >= b.cfg.CarryRound && m.ccov > covAttack {
				b.carTries++
				if !be.flower {
					b.carRobbed++
				}
			}
			if !be.flower {
				b.stats["robbed carrying"]++
				b.carryRobbed(m, be.at)
				if m.adj > 0 {
					b.robbed++
				}
			}
		}
		m.forage, m.expect, m.deliver = -1, false, false
		m.cov = covNone
		m.cAct = caNone
		be.mem = m
	}
	for i := range b.fields {
		f := &b.fields[i]
		if f.seenNow {
			drop := f.prev - f.stock - f.ourTake
			b.sealCount(f, drop > 0 && f.stock == 0)
			if drop > 0 && b.turn > 0 && f.cared {
				if f.prev <= b.cfg.HazLow {
					b.taken += float64(drop)
				}
				b.stats["flowers they took from fields"] += drop
				if f.stock == 0 {
					b.stats[fmt.Sprintf("fields they emptied, turns %d-%d", b.turn/100*100, b.turn/100*100+99)]++
					b.tracef("t%d KILLED field %s root %v dh %d prev %d occ-last %d heat %.2f\n", b.turn, b.hexName(f.hex), f.root, f.dh, f.prev, f.occ, f.heat)
					switch {
					case f.root:
						b.stats["fields they emptied by our hives"]++
					case f.dh <= 2:
						b.stats["fields they emptied 1-2 steps from our hives"]++
					default:
						b.stats["fields they emptied farther off"]++
					}
				}
			}
		}
		f.took, f.ourTake = f.ourTake, 0
	}
}

// hazRate: the chance a turn that they take from a field under heat 1
// that nobody stands on
func (b *Bot) hazRate() float64 {
	return (b.taken + b.cfg.HazPrior*b.cfg.HazWeight) / (b.expoLow + b.cfg.HazWeight)
}

// grabRate: the chance a turn that one of their bees comes to stand on a
// field under heat 1 that nobody stands on
func (b *Bot) grabRate() float64 {
	return (b.grabbed + b.cfg.GrabPrior*b.cfg.GrabWeight) / (b.expo + b.cfg.GrabWeight)
}

// guardRate: the chance a turn that one of their empty bees on the move,
// next to a field of one flower of ours with nobody on it, steps onto it
func (b *Bot) guardRate() float64 {
	return (b.gEnter + b.cfg.GuardHaz*b.cfg.GuardWeight) / (b.gExpo + b.cfg.GuardWeight)
}

// robRate: the chance that one of their bees next to a flower of ours
// takes it in a turn
func (b *Bot) robRate() float64 {
	return (b.robbed + b.cfg.RobPrior*b.cfg.RobWeight) / (b.carryExpo + b.cfg.RobWeight)
}

// memOf: the memory of the bee now on hex p. Two bees may have meant to be
// here: the one that stood here (if it did not get away) and the one that
// meant to step in behind it.
func (b *Bot) memOf(p int32) *beeMem {
	return b.memChain(p, 0)
}

// memChain: memOf, d hexes down a chain of bees that each meant to step
// where the next stood. A chain of distinct bees is at most as long as
// there are bees remembered; a longer one goes round a ring of bees (a
// swap or a cycle of steps that all failed, or orders not ours), where
// nobody moved: each is the bee that stood there. Without the bound the
// recursion on a ring never ends (a fatal stack overflow).
func (b *Bot) memChain(p int32, d int) *beeMem {
	at, to := b.memAt[p], b.memTo[p]
	if to == nil {
		return at
	}
	if at == nil {
		return to
	}
	if d > len(b.memAt) {
		return at
	}
	if q := at.to; q >= 0 && q != p && b.beeAt[q] >= 0 && b.memChain(q, d+1) == at {
		return to
	}
	return at
}

// spentSeen: the flowers last turn's spawns and builds took, by what
// stands on the map now
func (b *Bot) spentSeen() int {
	n := 0
	for _, sp := range b.spawns {
		t := b.nb[sp.hive][sp.dir]
		if sp.act == aMove {
			if t2 := b.nb[t][sp.adir]; t2 >= 0 && b.ent[t2].kind == eBee && int(b.ent[t2].owner) == b.me && b.memAt[t2] == nil && b.memTo[t2] == nil {
				t = t2
			}
		}
		if t >= 0 && b.ent[t].kind == eBee && int(b.ent[t].owner) == b.me && b.memAt[t] == nil && b.memTo[t] == nil {
			n += int(b.rules.BeeCost)
		}
	}
	if b.pendHive >= 0 && b.ent[b.pendHive].kind == eHive && int(b.ent[b.pendHive].owner) == b.me {
		n += int(b.rules.HiveCost)
	}
	for _, w := range b.pendWalls {
		if b.ent[w].kind == eWall && int(b.ent[w].owner) == b.me {
			n += int(b.rules.WallCost)
		}
	}
	b.pendWalls = b.pendWalls[:0]
	return n
}

// remember: where each bee will be next turn
func (b *Bot) remember() {
	next := make(map[int32]*beeMem, len(b.bees))
	nextTo := make(map[int32]*beeMem, len(b.bees))
	b.spent = 0
	for i := range b.bees {
		be := &b.bees[i]
		m := be.mem
		m.task, m.thex, m.rate = be.task, be.thex, be.rate
		m.lastAt = be.at
		m.moved = be.act == aMove || be.wanted // it meant to walk, whether or not it found a step
		m.forage, m.to = -1, -1
		m.expect, m.deliver, m.counted = false, false, false
		m.adj = int(b.adjE[be.at])
		if !be.flower && be.task == tHarvest && be.rate > 0 {
			m.work = be.rate
		}
		m.relPart = nil
		if be.rel > 0 {
			m.relPart, m.relHex, m.relSave = b.bees[be.rel-1].mem, be.relHex, be.relSave
		}
		if be.act == aDeliver && m.relGot {
			m.relDel = true
		}
		m.relGot = m.relGot && be.flower && be.act != aDeliver
		m.ccov, m.ccat, m.cAct, m.cPos = be.ccov, be.ccat, be.cAct, be.pos
		m.idleL = be.idleL && be.act == aAttack && !be.flower
		m.plugHad = b.cfg.PlugForage && be.act != aMove && b.onPlugHex(be.at) && (be.flower || be.act == aForage)
		switch be.act {
		case aForage:
			m.forage, m.fstock = be.fi, b.fields[be.fi].stock
			m.cov, m.covCat = be.cov, be.covCat
		case aDeliver:
			m.deliver = true
		case aHive:
			continue
		case aMove:
			m.expect = be.flower
			m.adj = int(b.adjE[be.to])
		default:
			m.expect = be.flower
		}
		next[be.at] = m
	}
	for i := range b.bees {
		be := &b.bees[i]
		if be.act == aMove {
			be.mem.to = be.to
			nextTo[be.to] = be.mem
		}
	}
	b.memAt, b.memTo = next, nextTo
}

// orderList: the turn's orders. The server runs every player's first
// orders (in a random order), then the second ones, and so on: what must
// come before the other side's orders goes first, what should come after
// them goes last, behind padding up to the server's limit.
func (b *Bot) orderList() []arena.Order {
	var early, normal, late []int
	for i := range b.bees {
		b.bees[i].pos = -1
	}
	// a relayer's attack comes right after the order of the bee it takes the
	// flower from (Relay)
	var follow map[int][]int
	for i := range b.bees {
		be := &b.bees[i]
		if be.act == aStay {
			continue
		}
		// (a waiting carrier that attacks a bee of theirs: with RelayFix 16 the
		// relay keeps its own early place, before their attacks)
		if be.rel > 0 && b.bees[be.rel-1].act == aAttack {
			b.stats["relays on a waiting carrier that attacks"]++
		}
		if be.rel > 0 && b.bees[be.rel-1].act != aStay && (b.cfg.RelayFix&16 == 0 || b.bees[be.rel-1].act != aAttack) {
			if follow == nil {
				follow = map[int][]int{}
			}
			follow[be.rel-1] = append(follow[be.rel-1], i)
			continue
		}
		switch be.seg {
		case sEarly:
			early = append(early, i)
		case sLate:
			late = append(late, i)
		default:
			normal = append(normal, i)
		}
	}
	sort.SliceStable(early, func(i, j int) bool { return b.bees[early[i]].pri > b.bees[early[j]].pri })
	sort.SliceStable(normal, func(i, j int) bool {
		x, y := &b.bees[normal[i]], &b.bees[normal[j]]
		if (x.act == aMove) != (y.act == aMove) {
			return x.act == aMove
		}
		if b.hiveAfter && (x.act == aHive) != (y.act == aHive) {
			return y.act == aHive // the hive after the hand-ins
		}
		return x.depth < y.depth
	})
	sort.SliceStable(late, func(i, j int) bool { return b.bees[late[i]].pri < b.bees[late[j]].pri })
	var out []arena.Order
	emit := func(i int) {
		be := &b.bees[i]
		be.pos = len(out)
		o := arena.Order{Coords: b.coord(be.at)}
		switch be.act {
		case aMove:
			o.Type, o.Direction = arena.MOVE, dirNames[be.dir]
		case aForage, aDeliver:
			o.Type = arena.FORAGE
		case aAttack:
			o.Type, o.Direction = arena.ATTACK, dirNames[be.dir]
		case aWall:
			o.Type, o.Direction = arena.BUILD_WALL, dirNames[be.dir]
		case aHive:
			o.Type = arena.BUILD_HIVE
		}
		out = append(out, o)
		b.stats["orders "+string(o.Type)]++
	}
	if follow != nil {
		plain := emit
		emit = func(i int) {
			plain(i)
			for _, j := range follow[i] {
				plain(j)
			}
		}
	}
	// moves that free a hex an early move needs come with it
	for _, i := range early {
		emit(i)
	}
	for _, i := range normal {
		emit(i)
	}
	for _, sp := range b.spawns {
		out = append(out, arena.Order{Type: arena.SPAWN, Coords: b.coord(sp.hive), Direction: dirNames[sp.dir]})
	}
	for _, sp := range b.spawns {
		at := b.coord(b.nb[sp.hive][sp.dir])
		switch sp.act {
		case aForage:
			out = append(out, arena.Order{Type: arena.FORAGE, Coords: at})
		case aMove:
			out = append(out, arena.Order{Type: arena.MOVE, Coords: at, Direction: dirNames[sp.adir]})
		}
	}
	limit := 2*(len(b.bees)+len(b.hives)) + 16
	if b.cfg.Pad && len(late) > 0 {
		// padding: orders that fail at once (a hive cannot move)
		pad := arena.Order{Type: arena.MOVE, Direction: arena.E}
		if len(b.hives) > 0 {
			pad.Coords = b.coord(b.hives[0])
		}
		nlate := len(late)
		for _, i := range late {
			nlate += len(follow[i])
		}
		for len(out)+nlate < limit {
			out = append(out, pad)
		}
	}
	for _, i := range late {
		emit(i)
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// payCand: a hive site of this turn (SitePayBand)
type payCand struct {
	h        int32
	net, pay float64
}
