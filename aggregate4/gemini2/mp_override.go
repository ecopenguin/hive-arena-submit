package geministable2

import (
	"reflect"
	"strconv"
	"strings"
)

// applyMPOverrides: test switch GEM_MP="Key=value,Key=value" changes pvpConfig
// fields in games of 3+ players only ("3:Key=value" for one player count).
// Unset, it changes nothing. 1v1 games never read it. "c:Key=value" /
// "s:Key=value": only on a contested / safe map (applyCrowdOverrides, at
// turn 0 once the map is classified).
func applyMPOverrides(cfg *pvpConfig, players int) {
	setMP(cfg, players, "")
}

// crowdMP: GEM_MP has c: or s: settings
var crowdMP = strings.Contains(","+"", ",c:") || strings.Contains(","+"", ",s:")

func applyCrowdOverrides(cfg *pvpConfig, players int, contested bool) {
	if contested {
		setMP(cfg, players, "c")
	} else {
		setMP(cfg, players, "s")
	}
}

// setMP: the GEM_MP settings with this crowd prefix ("": none)
func setMP(cfg *pvpConfig, players int, crowd string) {
	spec := ""
	if spec == "" {
		return
	}
	v := reflect.ValueOf(cfg).Elem()
	for _, kv := range strings.Split(spec, ",") {
		pre := ""
		if strings.HasPrefix(kv, "c:") || strings.HasPrefix(kv, "s:") {
			pre, kv = kv[:1], kv[2:]
		}
		if pre != crowd {
			continue
		}
		if i := strings.Index(kv, ":"); i > 0 {
			if n, err := strconv.Atoi(kv[:i]); err == nil {
				if n != players {
					continue
				}
				kv = kv[i+1:]
			}
		}
		k, val, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		f := v.FieldByName(k)
		if !f.IsValid() {
			panic("GEM_MP: no setting " + k)
		}
		switch f.Kind() {
		case reflect.Float64:
			x, err := strconv.ParseFloat(val, 64)
			if err != nil {
				panic(err)
			}
			f.SetFloat(x)
		case reflect.Int:
			x, err := strconv.Atoi(val)
			if err != nil {
				panic(err)
			}
			f.SetInt(int64(x))
		case reflect.Bool:
			f.SetBool(val == "true" || val == "1")
		}
	}
}
