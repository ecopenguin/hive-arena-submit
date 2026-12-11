package aggregate4

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	geministable2 "team-bot/aggregate4/gemini2"
	nectarstable14 "team-bot/aggregate4/nectar14"

	"github.com/hivehelsinki/hive-arena/arena"
)

// sub: a bot aggregate1 can play as: its Think and where it learns the
// map's name
type sub struct {
	think    func(*arena.GameState, int) []arena.Order
	mapNames func(func() []string)
}

// planMs: the opening planner's time cap for the bots that have one (the
// server's: cmd/aggregate1 sets 1000, as their own commands do; 0 in-process)
var planMs = 0

// SetServer: aggregate1 plays on a server (the planners' time caps as their
// own commands set them)
func SetServer() { planMs = 1000 }

// bots: every bot a bucket picks, from p-aggregate1's own copies (user,
// 2026-12-10: everything it needs inside it). Only two bots' code is kept:
// gemini-stable2 also plays every 2-player game exactly as gemini-stable1
// (212 games of every 2-player bucket, 2026-12-10: gemini-stable1 is gone,
// its picks are gemini-stable2's), and nectar-stable12 is nectar-stable14
// with its plug and economy settings off (nectar12Config: the same games on
// 106 2-player and 9 4-player maps).
var bots = map[string]func() sub{
	"gemini-stable2": func() sub { b := geministable2.New(); return sub{b.Think, b.SetMapNames} },
	"nectar-stable12": func() sub {
		b := nectarstable14.New(nectar12Config())
		return sub{b.Think, b.SetMapNames}
	},
	"nectar-stable14": func() sub {
		c := nectarstable14.Default()
		c.PlanMs = planMs
		b := nectarstable14.New(c)
		return sub{b.Think, b.SetMapNames}
	},
}

// nectar12Config: nectar-stable14 playing as nectar-stable12, whose settings
// it has all of, with the same values: the ones it added (the 3-gap plug,
// the wall economy) off
func nectar12Config() nectarstable14.Config {
	c := nectarstable14.Default()
	c.PlanMs = planMs
	c.Eco, c.EcoTapPlan, c.EcoSafe, c.EcoWide, c.EcoKeep, c.EcoStayIn = false, false, false, false, false, false
	c.EcoEvery, c.EcoFull, c.EcoGain, c.EcoHives, c.EcoSites, c.EcoTap = 0, 0, 0, 0, 0, 0
	c.PlugNoField, c.PlugFar, c.PlugOwnHalf, c.PlugInsideAll, c.PlugGaps, c.PlugMove = false, false, false, false, false, false
	c.PlugInsideAfter, c.PlugAhead, c.PlugKeep, c.PlugWalkIn = false, false, false, false
	c.PlugRaid, c.PlugRaidStrip, c.PlugHive, c.PlugLead, c.PlugWide, c.PlugWideMin = 0, 0, 0, 0, 0, 0
	c.PlugInside, c.PlugInsideT, c.PlugAheadLead = 0, 0, 0
	c.PlugRaidW, c.PlugEnough, c.PlugBeeK, c.PlugW = 0, 0, 0, 0
	c.HalfFromStart, c.PlanHalf = false, false
	c.SplitPlug = 0
	return c
}

// newSub: the bot of that name: a plugfall:..., one of bots, or
// nectar-stable14:Key=value,... / nectar-stable12:Key=value,... (its
// settings changed, for tests of p-aggregate1's own nectar14 copy)
func newSub(name string) (sub, bool) {
	if pf, ok := newPlugFall(name); ok {
		return pf, true
	}
	if mk := bots[name]; mk != nil {
		return mk(), true
	}
	base, spec, ok := strings.Cut(name, ":")
	if !ok {
		return sub{}, false
	}
	var c nectarstable14.Config
	switch base {
	case "nectar-stable14":
		c = nectarstable14.Default()
		c.PlanMs = planMs
	case "nectar-stable12":
		c = nectar12Config()
	default:
		return sub{}, false
	}
	if setFields(&c, spec) != nil {
		return sub{}, false
	}
	b := nectarstable14.New(c)
	return sub{b.Think, b.SetMapNames}, true
}

// setFields: Key=value,... into the fields of c (bool, int, float)
func setFields(c *nectarstable14.Config, spec string) error {
	v := reflect.ValueOf(c).Elem()
	for _, kv := range strings.Split(spec, ",") {
		if kv == "" {
			continue
		}
		k, val, ok := strings.Cut(kv, "=")
		f := v.FieldByName(k)
		if !ok || !f.IsValid() || !f.CanSet() {
			return fmt.Errorf("bad setting %q", kv)
		}
		switch f.Kind() {
		case reflect.Bool:
			x, err := strconv.ParseBool(val)
			if err != nil {
				return err
			}
			f.SetBool(x)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			x, err := strconv.ParseInt(val, 10, 64)
			if err != nil {
				return err
			}
			f.SetInt(x)
		case reflect.Float32, reflect.Float64:
			x, err := strconv.ParseFloat(val, 64)
			if err != nil {
				return err
			}
			f.SetFloat(x)
		default:
			return fmt.Errorf("setting %q: not a bool, int or float", k)
		}
	}
	return nil
}
