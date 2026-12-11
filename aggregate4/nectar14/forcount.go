package nectarstable14

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
)

// Settings by player count (2026-12-07). Config's For3 .. For6 hold
// settings for games of that many players as "Key=value/Key=value" (a
// slash between settings, as commas separate them in a bench spec, e.g.
// `nectar-dev:For4=RobMulti=1/Deny=0.5`). They are applied once, at the
// first turn, when the player count is known, and then cleared, so that
// the opening planner's and the scheduler's rollouts (which copy b.cfg)
// play with the same settings as the live bot and do not apply them again.
// Empty (the default): nothing changes.

// forSpec: the spec for a game of n players
func (c *Config) forSpec(n int) string {
	switch n {
	case 3:
		return c.For3
	case 4:
		return c.For4
	case 5:
		return c.For5
	case 6:
		return c.For6
	}
	return ""
}

// applyFor: the settings of the spec for n players into c, and the For
// specs cleared. A setting that is not in Config or does not parse is
// skipped (and returned as an error, after the others are set).
func (c *Config) applyFor(n int) error {
	spec := c.forSpec(n)
	c.For3, c.For4, c.For5, c.For6 = "", "", "", ""
	return setSpec(c, spec)
}

// setSpec: "Key=value/Key=value" into c (no For settings)
func setSpec(c *Config, spec string) error {
	v := reflect.ValueOf(c).Elem()
	var bad []string
	for _, kv := range strings.Split(spec, "/") {
		if kv = strings.TrimSpace(kv); kv == "" {
			continue
		}
		k, val, ok := strings.Cut(kv, "=")
		k, val = strings.TrimSpace(k), strings.TrimSpace(val)
		f := v.FieldByName(k)
		if !ok || !f.IsValid() || isForKey(k) || !f.CanSet() {
			bad = append(bad, kv)
			continue
		}
		var err error
		switch f.Kind() {
		case reflect.Int:
			var x int64
			if x, err = strconv.ParseInt(val, 10, 64); err == nil {
				f.SetInt(x)
			}
		case reflect.Float64:
			var x float64
			if x, err = strconv.ParseFloat(val, 64); err == nil {
				f.SetFloat(x)
			}
		case reflect.Bool:
			var x bool
			if x, err = strconv.ParseBool(val); err == nil {
				f.SetBool(x)
			}
		case reflect.String:
			f.SetString(val)
		default:
			err = fmt.Errorf("unsupported kind %s", f.Kind())
		}
		if err != nil {
			bad = append(bad, kv)
		}
	}
	if len(bad) > 0 {
		return fmt.Errorf("nectar-dev: settings not applied: %s", strings.Join(bad, ", "))
	}
	return nil
}

// CheckFor: an error if a For spec of c names a setting that does not
// exist or does not parse (for benches and tests; the bot itself skips such
// a setting and counts it in "for: bad settings")
func CheckFor(c Config) error {
	for _, n := range []int{3, 4, 5, 6} {
		d := c
		if err := setSpec(&d, d.forSpec(n)); err != nil {
			return fmt.Errorf("For%d: %v", n, err)
		}
	}
	return nil
}

// isForKey: k is one of the For settings themselves (not ForageLast)
func isForKey(k string) bool {
	return k == "For3" || k == "For4" || k == "For5" || k == "For6"
}
