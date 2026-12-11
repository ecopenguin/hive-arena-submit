package client

import (
	"encoding/json"
	"os"
	"sync"
	"time"
)

// Debug files: what a bot knows that the replay does not (its bees' IDs,
// what each one is doing, how long each turn took), for the replay viewer.
//
// They are written only when the ARENA_DEBUG_FILE environment variable names
// a file: play.ps1 sets it, the ladder never does. Nothing goes into the
// server's replays, nor into the bot's output (which the ladder publishes).
// One JSON object per line, per turn:
//
//	{"turn":12,"thinkMs":3.1,"turnMs":5.4,"units":{"4,10":{"id":7,"note":"wall 6,14"}}}
//
// thinkMs: the bot's own thinking; turnMs: from the start of the turn (the
// server's message) to the orders sent, as the server counts it, about.

// Unit is what a bot tells about one of its units, by its coordinates: its
// ID, what it does, and the route it means to take ("row,col" hexes, from
// its next step to its goal)
type Unit struct {
	ID    int      `json:"id,omitempty"`
	Note  string   `json:"note,omitempty"`
	Route []string `json:"route,omitempty"`
}

type debugLine struct {
	Turn    uint            `json:"turn"`
	ThinkMs float64         `json:"thinkMs"`
	TurnMs  float64         `json:"turnMs"`
	Units   map[string]Unit `json:"units,omitempty"`
	Notes   []string        `json:"notes,omitempty"`
}

var debug struct {
	sync.Mutex
	file  *os.File
	units map[string]Unit
	notes []string
}

func init() {
	if path := os.Getenv("ARENA_DEBUG_FILE"); path != "" {
		if f, err := os.Create(path); err == nil {
			debug.file = f
		}
	}
}

// Debugging: whether debug information is wanted (no need to gather it else)
func Debugging() bool {
	return debug.file != nil
}

// Describe tells the viewer about a unit this turn ("row,col")
func Describe(coords string, unit Unit) {
	if debug.file == nil {
		return
	}
	debug.Lock()
	defer debug.Unlock()
	if debug.units == nil {
		debug.units = map[string]Unit{}
	}
	debug.units[coords] = unit
}

// Note adds a line about this turn
func Note(text string) {
	if debug.file == nil {
		return
	}
	debug.Lock()
	defer debug.Unlock()
	debug.notes = append(debug.notes, text)
}

// writeDebug ends a turn's line: think is the time spent in the bot's think,
// turn the time from the turn's start to the orders sent
func writeDebug(turn uint, think, total time.Duration) {
	if debug.file == nil {
		return
	}
	debug.Lock()
	defer debug.Unlock()
	data, _ := json.Marshal(debugLine{
		Turn:    turn,
		ThinkMs: float64(think.Microseconds()) / 1000,
		TurnMs:  float64(total.Microseconds()) / 1000,
		Units:   debug.units,
		Notes:   debug.notes,
	})
	debug.file.Write(append(data, '\n'))
	debug.units, debug.notes = nil, nil
}
