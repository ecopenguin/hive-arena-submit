// Package aggregate1 plays each map as the bot that is best on its kind of
// map: at its first turn it measures the map (team-bot/mapclass, from the
// map's seed as the server names it, "random:<seed>"), finds its bucket and
// player count in Picks, and from then on is that bot. Without a seed (or a
// bucket not in Picks) it plays as Fallback's bot for the player count.
package aggregate4

import (
	"fmt"
	"strconv"
	"strings"

	"team-bot/aggregate4/mapclass"

	"github.com/hivehelsinki/hive-arena/arena"
)

// Bot: one game's aggregate1
type Bot struct {
	names  func() []string
	sub    *sub
	Pick   string // the bot it plays as (after the first turn)
	Bucket string // the map's bucket ("" without a seed)
	Failed string // the last panic caught (setup or the bot), "" if none
	// Override, if set, replaces the table: the bot for a player count and
	// bucket ("" or unknown: the table's). For tests of other picks.
	Override func(players int, bucket string) string
}

// New: an aggregate1
func New() *Bot { return &Bot{} }

// SetMapNames: where the game's map name comes from (client.MapNames on a
// server; the simulator gives "random:<seed>")
func (b *Bot) SetMapNames(f func() []string) { b.names = f }

// Choose: the bot for a player count and bucket
func Choose(players int, bucket string) string {
	if n := Picks[players][bucket]; Known(n) {
		return n
	}
	if n := Fallback[players]; Known(n) {
		return n
	}
	return Safe
}

// Safe: the bot played whenever anything goes wrong (no seed, no bucket, a
// pick aggregate1 cannot play, a failure while setting up; user, 2026-12-10)
const Safe = "gemini-stable2"

// seed: the map's seed from its name. The server lists every game it runs,
// so a name counts only if its map fits what we see on the first turn
// (terrain, and the hives with their players at turn 0), as nectar's
// learnMapSeed does.
func (b *Bot) seed(s *arena.GameState) (int64, bool) { return fitSeed(b.names, s) }

// fitSeed: the seed of the name in names whose map fits s (Bot.seed)
func fitSeed(names func() []string, s *arena.GameState) (int64, bool) {
	if names == nil || len(s.Hexes) == 0 {
		return 0, false
	}
	for _, n := range names() {
		rest, ok := strings.CutPrefix(n, "random:")
		if !ok {
			continue
		}
		seed, err := strconv.ParseInt(rest, 10, 64)
		if err != nil {
			continue
		}
		m, err := arena.GenerateMap(s.NumPlayers, seed, arena.DefaultMapSettings())
		if err != nil {
			continue
		}
		fit := true
		for c, h := range s.Hexes {
			if t, ok := m.Map[c]; !ok || t != h.Terrain {
				fit = false
				break
			}
			if e := h.Entity; e != nil && e.Type == arena.HIVE && s.Turn == 0 {
				found := false
				for _, sp := range m.Spawns {
					if sp.Kind == arena.HIVE && sp.Coords == c && sp.Player == e.Player {
						found = true
					}
				}
				if !found {
					fit = false
					break
				}
			}
		}
		if fit {
			return seed, true
		}
	}
	return 0, false
}

// Think: the orders of a turn. At the first turn the map's bucket picks the
// bot; whatever fails there (no seed, a bucket not measured, a panic) makes
// it Safe. A panic of the bot later costs that turn's orders only (a fresh
// bot cannot start mid-game), not the game.
func (b *Bot) Think(s *arena.GameState, p int) (orders []arena.Order) {
	if b.sub == nil {
		b.setup(s)
		if b.sub == nil {
			b.Pick, b.Bucket = Safe, ""
			sb := bots[Safe]()
			if sb.mapNames != nil {
				sb.mapNames(b.names)
			}
			b.sub = &sb
		}
		if s.Turn == 0 {
			// the picked bot fails on the first turn: Safe from the start
			defer func() {
				if r := recover(); r != nil && b.Pick != Safe {
					b.Failed = fmt.Sprint(r)
					b.Pick = Safe
					sb := bots[Safe]()
					if sb.mapNames != nil {
						sb.mapNames(b.names)
					}
					b.sub = &sb
					orders = b.safeThink(s, p)
				}
			}()
			return b.sub.think(s, p)
		}
	}
	return b.safeThink(s, p)
}

// safeThink: the bot's orders, none if it panics
func (b *Bot) safeThink(s *arena.GameState, p int) (orders []arena.Order) {
	defer func() {
		if r := recover(); r != nil {
			b.Failed = fmt.Sprint(r)
			orders = nil
		}
	}()
	return b.sub.think(s, p)
}

// setup: the bucket, the pick and its bot; on a panic b.sub stays nil
func (b *Bot) setup(s *arena.GameState) {
	defer func() {
		if r := recover(); r != nil {
			b.Failed = fmt.Sprint(r)
			b.sub = nil
		}
	}()
	b.Bucket = ""
	if seed, ok := b.seed(s); ok {
		if bk, err := mapclass.Bucket(s.NumPlayers, seed); err == nil {
			b.Bucket = bk
		}
	}
	if b.Bucket == "" {
		return // no seed or no bucket: Safe
	}
	b.Pick = Choose(s.NumPlayers, b.Bucket)
	if b.Override != nil {
		if n := b.Override(s.NumPlayers, b.Bucket); Known(n) {
			b.Pick = n
		}
	}
	b.Pick = planOff(s.NumPlayers, b.Pick)
	sb, _ := newSub(b.Pick)
	if sb.mapNames != nil {
		sb.mapNames(b.names)
	}
	b.sub = &sb
}

// planOff: in 6-player games a nectar pick plays without its opening planner
// (PlanOpen=0; user, 2026-12-11). Its rollouts play the map alone, so on
// seed 1866839426985859146 seat 1 it moved the first hive from our own
// fields to the next player's start; without it, 126 paired games on 6p
// lean-contested maps against our bots were level (+0.9 +- 12.9 margin) and
// three games against the ladder's bots each finished ahead.
func planOff(players int, pick string) string {
	if players != 6 || !strings.HasPrefix(pick, "nectar-stable1") {
		return pick
	}
	n := pick + ":PlanOpen=0"
	if strings.Contains(pick, ":") {
		n = pick + ",PlanOpen=0"
	}
	if !Known(n) {
		return pick
	}
	return n
}

// Known: whether aggregate1 can play as that bot
func Known(name string) bool {
	_, ok := newSub(name)
	return ok
}

// Player: a bot of aggregate1's by name (a plain one or plugfall:...), for
// botreg
func Player(name string) (think func(*arena.GameState, int) []arena.Order, mapNames func(func() []string), ok bool) {
	if sb, ok := newSub(name); ok {
		return sb.think, sb.mapNames, true
	}
	return nil, nil, false
}
