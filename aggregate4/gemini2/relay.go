package geministable2

import (
	"sort"

	"github.com/hivehelsinki/hive-arena/arena"
)

// planRelays pairs stationary idle empty bees closer to a hive (especially dock/root campers)
// with friendly bees ending their turn carrying a flower adjacent to them, attacking immediately
// after the donor's order so the flower jumps closer to the hive at zero cost to the donor.
func planRelays(
	w *World,
	hiveDist []int,
	acted, moved, justForaged, deposited, holding, isBuilder []bool,
	destHex []int,
	beeNote map[int]string,
) (earlyRelays []taggedOrder, inlineAfter map[int]arena.Order) {
	if len(w.ourBees) < 2 {
		return nil, nil
	}

	type donorInfo struct {
		from   int
		endHex int
		kind   int // 0=move, 1=forage, 2=wait, 3=chained relayer
	}
	var donors []donorInfo
	var relayers []int

	for _, bee := range w.ourBees {
		e := w.entity[bee]
		if e == nil || isBuilder[bee] {
			continue
		}
		if !e.HasFlower && !acted[bee] && w.adjEnemy[bee] == 0 && hiveDist[bee] >= 1 {
			relayers = append(relayers, bee)
			continue
		}
		if deposited[bee] {
			continue
		}
		if moved[bee] && e.HasFlower {
			end := destHex[bee]
			if end >= 0 {
				donors = append(donors, donorInfo{from: bee, endHex: end, kind: 0})
			}
		} else if justForaged[bee] && w.adjEnemy[bee] == 0 {
			donors = append(donors, donorInfo{from: bee, endHex: bee, kind: 1})
		} else if !moved[bee] && e.HasFlower && !holding[bee] && hiveDist[bee] >= 2 {
			donors = append(donors, donorInfo{from: bee, endHex: bee, kind: 2})
		}
	}
	if len(relayers) == 0 || len(donors) == 0 {
		return nil, nil
	}

	type relayPair struct {
		relayer int
		donor   donorInfo
		dir     arena.Direction
		val     float64
	}
	usedR := make(map[int]bool, len(relayers))
	usedD := make(map[int]bool, len(donors))
	curDonors := donors
	for hop := 0; hop < 3 && len(curDonors) > 0; hop++ {
		var pairs []relayPair
		for _, r := range relayers {
			if usedR[r] {
				continue
			}
			dhR := hiveDist[r]
			if dhR < 1 {
				continue
			}
			for _, dn := range curDonors {
				if dn.from == r || usedD[dn.from] {
					continue
				}
				dhX := hiveDist[dn.endHex]
				if dhX <= dhR {
					continue
				}
				dir, ok := w.dirBetween(r, dn.endHex)
				if !ok {
					continue
				}
				val := float64(dhX - dhR)
				if dhR == 1 {
					val += 2.0 // dock relay deposits immediately on T+1
				}
				pairs = append(pairs, relayPair{
					relayer: r,
					donor:   dn,
					dir:     dir,
					val:     val,
				})
			}
		}
		if len(pairs) == 0 {
			break
		}

		sort.Slice(pairs, func(i, j int) bool {
			if pairs[i].val != pairs[j].val {
				return pairs[i].val > pairs[j].val
			}
			if pairs[i].relayer != pairs[j].relayer {
				return pairs[i].relayer < pairs[j].relayer
			}
			return pairs[i].donor.from < pairs[j].donor.from
		})

		var nextDonors []donorInfo
		for _, p := range pairs {
			if usedR[p.relayer] || usedD[p.donor.from] {
				continue
			}
			usedR[p.relayer] = true
			usedD[p.donor.from] = true
			acted[p.relayer] = true
			ord := arena.Order{
				Type:      arena.ATTACK,
				Coords:    w.coords[p.relayer],
				Direction: p.dir,
			}
			if p.donor.kind == 2 {
				earlyRelays = append(earlyRelays, taggedOrder{pri: 4.5, order: ord})
			} else {
				if inlineAfter == nil {
					inlineAfter = make(map[int]arena.Order)
				}
				inlineAfter[p.donor.from] = ord
			}
			beeNote[p.relayer] = "relay"
			if hiveDist[p.relayer] >= 2 {
				nextDonors = append(nextDonors, donorInfo{
					from:   p.relayer,
					endHex: p.relayer,
					kind:   3,
				})
			}
		}
		curDonors = nextDonors
	}
	return earlyRelays, inlineAfter
}
