# aggregate4 (frozen 2026-12-11, ladder v9)

aggregate3 with one change (user, 2026-12-11): in 6-player games a nectar
pick (nectar-stable12, the 6p lean-contested bucket's) plays with its
opening planner off (`PlanOpen=0`, `planOff` in bot.go). The planner's
rollouts play the map alone (every other seat idle), so on the ladder game
of seed 1866839426985859146 (seat 1) it overrode the bot's own first site
(2,24, four steps from our start) with 7,9, four steps from the next
player's start; we held 2 hives and came last. Without it:

- seed 1866839426985859146, seat 1, the ladder game's lineup on the local
  server: 2nd (207 vs 239) instead of 5th (119 vs 288); first hive 2,24.
- 126 paired serverless games (21 lean-contested 6p maps x 6 seats vs
  gemini-stable2, nectar-stable14, pathbot-stable15, hornet-stable2,
  fieldbot): level, +0.9 +- 12.9 margin, 43 vs 44 wins, 43 identical.
- 6p lean-contested seeds 199642 and 199650 vs the ladder pool on the
  local server, same seats: 1st and 1st (+156, +11) instead of 1st and 2nd
  (+90, -30).

Everything else plays aggregate3's games (checked: 2, 3, 4 players and a
6p gemini map, move for move).

## aggregate3's notes

aggregate2 with the two plug fixes of 2026-12-11 in nectar14 (`PlugDropFree`,
`PlugHeldSwap`, both on in Default; benched in p-aggregate1 against
aggregate2: identical off the 2-player gap maps, 449 of 449 games; on the
cut1-3 maps 1353 firsts against 1351 in 1400 pairs, none lost, margin +0.2).
Never edit this folder; work goes on in `p-aggregate1`. Package
`aggregate3`, bot `aggregate3` (botreg, `cmd/aggregate3`), with its own
copies of everything it plays. The notes below are aggregate2's.

# aggregate2 (frozen 2026-12-11)

p-aggregate1 frozen as pushed on 2026-12-11 (user): never edit this folder;
work goes on in `p-aggregate1`. Package `aggregate2`, bot `aggregate2`
(botreg, `cmd/aggregate2`), with its own copies of everything it plays
(`aggregate2/gemini2`, `nectar14`, `mapclass`, `client`). It plays
aggregate1's games exactly (its picks; Safe is gemini-stable2, which differs
only at 3+ players after a failure); nectar14's HomeHive is in it, off. The
notes below are p-aggregate1's as of the freeze.

# p-aggregate1

The working copy of aggregate1 (user, 2026-12-10): aggregate1 is frozen as it
was pushed on 2026-12-10 (`team-bot/aggregate1`, its NOTES.md the history of
its picks and tests); all work on it from then on is done here. Same code,
package `paggregate1`, bot `p-aggregate1` (botreg, `cmd/p-aggregate1`).
`tools/bucketcup/picks.py` writes this copy's `picks.go` now.

## Self-contained (user, 2026-12-10)

p-aggregate1 holds all the code it plays and changes only what is inside
it: its own copies of the bots (`gemini2`, `nectar14`), the map bucketing
(`mapclass`) and the server client (`client`, whose debug hooks the bots
call). `go list -deps ./cmd/p-aggregate1` lists no other team-bot package.
Pruned on copying, checked game by game against frozen aggregate1 (one map
of every bucket at 2, 3, 4 and 6 players, 186 games, all identical):

- gemini-stable1 is gone: gemini-stable2 plays every 2-player game exactly
  as it (212 games, one map of every 2-player bucket twice, against
  nectar-stable12 and rl-experiment2-stable1). Its picks, Safe, Fallback and
  plugfall's fallback are gemini-stable2. Only Safe at 3+ players plays
  differently from aggregate1 (gemini-stable2's multiplayer work), and only
  when something goes wrong.
- nectar-stable12 is nectar-stable14 with its plug and wall-economy
  settings off (`nectar12Config` in bots.go): the same games on 106
  2-player and 9 4-player maps. nectar-stable14's Default has every one of
  nectar-stable12's settings at the same value.
- plugfall always plays nectar-stable14 (the `n14` rule is required; the
  nectar-stable13 primary is gone), and the bots no bucket picks are gone.
- the mapclass copy lost the measuring tool's output and replay check
  (`team-bot/mapclass` keeps them for `tools/mapclass`).
- nectar14's two test files that need the simulator and the waller test
  harness (bot_test.go, plan_test.go) are not copied: they test
  `team-bot/nectar-stable14`, which still has them.

The same game is not the same code path everywhere: a later change to the
nectar-stable12 setting changes nectar-stable14's copy too (one copy now).

## Open (user: after the freeze)

- nectar-stable14's losses on 3-gap maps with the plug planned: 199963
  (cut3-rich) and 184902 (cut3-lean) lose with plugfall too (the fallback
  at turn 18-79 comes too late, or the map is bad for us: gemini-stable2 on
  its own wins 199963 3 of 4, 184902 2 of 4); 185937 wins 4 of 4 with the
  fallback (n14 alone 2 of 4).
- Bees walk from hive to hive (seed 163322): the extra bees harvest the
  fields not next to a hive. RootBias keeps them home but costs flowers
  (0.1: -27 a game on 20 maps; 0.2: 706 vs 781 on 163322). One bee per hive
  needs a home-hive assignment in nectar14's field choice.
- Ladder, 6 players (21 games, 2026-12-10 22:50): first 19, 2nd 1 (199435,
  swarmofone), 4th 1 (199543, 60-153, beemaster won).
