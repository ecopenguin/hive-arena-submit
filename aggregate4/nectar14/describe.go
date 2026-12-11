package nectarstable14

import (
	"fmt"
	"strings"

	"team-bot/aggregate4/client"
)

// describe: the bee notes for the replay viewer (only when ARENA_DEBUG_FILE
// names a file: play.ps1 sets it; changes nothing in the play). Each bee:
// its task and target, whether it carries a flower and stands on the seal,
// and what the seal fix (SealKeep, SealRelay) did with it; turn notes
// with the seal's hexes and the raiders left their flower (StealRaid).
func (b *Bot) describe() {
	if !client.Debugging() || b.preMap != nil {
		return // (a rollout's bot, preMap: its bees are not the game's)
	}
	for i := range b.bees {
		be := &b.bees[i]
		note := taskNames[be.task]
		if be.thex >= 0 {
			note += " " + b.hexName(be.thex)
		}
		if be.flower {
			note += ", carrying"
		}
		for _, c := range b.sealHexes {
			if c == be.at {
				note += ", on the seal"
			}
		}
		if be.held != "" {
			note = be.held + " (" + note + ")"
		}
		client.Describe(b.hexName(be.at), client.Unit{Note: note})
	}
	for _, n := range b.raidSpared {
		if b.cfg.RaidPer {
			client.Note(fmt.Sprintf("raid: their loaded bee at %s left its flower (on our side %d turns; raiders that stayed %d)", b.hexName(n), b.raidStay[n], b.raidIn))
			continue
		}
		client.Note(fmt.Sprintf("raid: their loaded bee at %s left its flower (raiders on our side %d, %d turns in a row)", b.hexName(n), b.raidIn, b.raidTurns))
	}
	if len(b.sealHexes) > 0 {
		names := make([]string, len(b.sealHexes))
		for i, c := range b.sealHexes {
			names[i] = b.hexName(c)
		}
		client.Note("seal: " + strings.Join(names, " "))
	}
}
