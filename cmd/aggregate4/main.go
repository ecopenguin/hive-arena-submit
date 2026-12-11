// aggregate4: frozen 2026-12-11 (aggregate3 with the opening planner off for nectar in 6-player games): each map played
// by the bot best on its kind of map (see team-bot/aggregate4)
package main

import (
	"team-bot/aggregate4"
	"team-bot/aggregate4/client"
)

func main() {
	aggregate4.SetServer()
	b := aggregate4.New()
	b.SetMapNames(client.MapNames) // the map's seed, from the server's list of games
	client.Run(b.Think)
}
