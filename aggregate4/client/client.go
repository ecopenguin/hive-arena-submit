package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hivehelsinki/hive-arena/arena"
)

// request GETs url; an error when the server cannot be reached or does not
// answer 200
func request(url string) (string, error) {
	resp, err := http.Get(url)
	if err != nil {
		return "", fmt.Errorf("could not get %s: %w", url, err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)
	body := string(bodyBytes)

	if resp.StatusCode != 200 {
		return "", fmt.Errorf("%s", body)
	}
	return body, nil
}

type JoinResponse struct {
	Id    int
	Token string
}

type WebSocketMessage struct {
	Turn     uint
	GameOver bool
}

func joinGame(host string, id string, name string) JoinResponse {

	query := url.Values{"id": {id}, "name": {name}}
	// The server may not answer yet when the container starts: retry a
	// failed connection for a while (a refusal by the server is final)
	var body string
	for attempt := 0; ; attempt++ {
		resp, err := http.Get("http://" + host + "/join?" + query.Encode())
		if err != nil {
			if attempt < 100 {
				time.Sleep(200 * time.Millisecond)
				continue
			}
			fmt.Println("Could not join:", err)
			os.Exit(1)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			fmt.Println("Error:", string(b))
			os.Exit(1)
		}
		body = string(b)
		break
	}

	var response JoinResponse
	json.Unmarshal([]byte(body), &response)

	fmt.Printf("Joined game %s as player %d\n", id, response.Id)

	return response
}

func startWebSocket(host string, id string) *websocket.Conn {

	url := "ws://" + host + fmt.Sprintf("/ws?id=%s", id)

	ws, _, err := websocket.DefaultDialer.Dial(url, nil)

	if err != nil {
		fmt.Println("Websocket error: ", err)
		os.Exit(1)
	}

	return ws
}

// getState: the game as the player sees it (a few tries); an error when it
// could not be read: the turn is then skipped, never the game
func getState(host string, id string, token string) (arena.GameState, error) {
	url := "http://" + host + fmt.Sprintf("/game?id=%s&token=%s", id, token)
	var lastErr error
	for try := 0; try < 5; try++ {
		if try > 0 {
			time.Sleep(50 * time.Millisecond)
		}
		body, err := request(url)
		if err != nil {
			lastErr = err
			continue
		}
		var response arena.GameState
		if err := json.Unmarshal([]byte(body), &response); err != nil {
			lastErr = fmt.Errorf("could not decode the state: %w", err)
			continue
		}
		return response, nil
	}
	return arena.GameState{}, lastErr
}

// sendOrders posts the turn's orders; an error when they did not go through
// (for instance the turn had already moved on: the server rejects late
// orders, and the game goes on without them)
func sendOrders(host string, id string, token string, turn uint, orders []arena.Order) error {
	url := "http://" + host + fmt.Sprintf("/orders?id=%s&token=%s&turn=%d", id, token, turn)
	payload, err := json.Marshal(orders)
	if err != nil {
		return fmt.Errorf("could not encode orders: %w", err)
	}

	resp, err := http.Post(url, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("could not post to %s: %w", url, err)
	}
	defer resp.Body.Close()

	bodyBytes, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return fmt.Errorf("%s", string(bodyBytes))
	}
	return nil
}

// The server of the game being played (Play)
var playHost string

// MapNames: the maps of the server's games still running, as GET /status
// lists them (a random map as "random:<seed>"); nil if the server does not
// answer within a second
func MapNames() []string {
	if playHost == "" {
		return nil
	}
	c := http.Client{Timeout: time.Second}
	resp, err := c.Get("http://" + playHost + "/status")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var status struct {
		Games []struct {
			Map      string `json:"map"`
			GameOver bool   `json:"gameOver"`
		} `json:"games"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&status) != nil {
		return nil
	}
	var out []string
	for _, g := range status.Games {
		if !g.GameOver {
			out = append(out, g.Map)
		}
	}
	return out
}

func Play(host string, id string, name string, callback func(*arena.GameState, int) []arena.Order) {
	playHost = host

	playerInfo := joinGame(host, id, name)
	ws := startWebSocket(host, id)
	lastPlayedTurn := -1

	// A turn that fails (the state cannot be fetched, the orders are
	// rejected or lost) is skipped: the bot plays on from the next turn.
	// Exiting before the game is over counts as a crash on the ladder.
	run := func(turnStart time.Time) {
		state, err := getState(host, id, playerInfo.Token)
		if err != nil {
			fmt.Println("Turn skipped, no state:", err)
			return
		}
		lastPlayedTurn = int(state.Turn)

		thinkStart := time.Now()
		orders := callback(&state, playerInfo.Id)
		think := time.Since(thinkStart)
		if err := sendOrders(host, id, playerInfo.Token, state.Turn, orders); err != nil {
			fmt.Printf("Turn %d: orders not taken (thought %s): %v\n", state.Turn, think.Round(time.Millisecond), err)
		}
		writeDebug(state.Turn, think, time.Since(turnStart))
	}

	for {
		var message WebSocketMessage
		err := ws.ReadJSON(&message)
		if err != nil {
			// The connection dropped: dial again for a while before giving up
			fmt.Println("Websocket error:", err)
			ws.Close()
			ws = nil
			for attempt := 0; attempt < 50 && ws == nil; attempt++ {
				time.Sleep(200 * time.Millisecond)
				ws, _, _ = websocket.DefaultDialer.Dial("ws://"+host+fmt.Sprintf("/ws?id=%s", id), nil)
			}
			if ws == nil {
				fmt.Println("Could not reconnect")
				os.Exit(1)
			}
			// A turn may have started while the connection was down: play
			// it from the state (or stop if the game is over)
			if state, err := getState(host, id, playerInfo.Token); err == nil {
				if state.GameOver {
					fmt.Println("Game is over")
					break
				}
				if int(state.Turn) > lastPlayedTurn {
					run(time.Now())
				}
			}
			continue
		}
		received := time.Now()

		if message.GameOver {
			fmt.Println("Game is over")
			break
		} else if int(message.Turn) > lastPlayedTurn {
			fmt.Printf("Starting turn %d\n", message.Turn)
			run(received)
		}
	}
}

// Think is what an agent writes: it gets the state of the game (only what
// the player can see) and the player's number, and returns the orders for
// the turn
type Think func(state *arena.GameState, player int) []arena.Order

// Run joins the game given on the command line (<host> <game id> <name>),
// or by the ARENA_HOST, ARENA_GAME_ID and ARENA_NAME environment variables,
// and plays it to the end with think
func Run(think Think) {
	var host, id, name string
	if len(os.Args) > 3 {
		host, id, name = os.Args[1], os.Args[2], os.Args[3]
	} else {
		host, id, name = os.Getenv("ARENA_HOST"), os.Getenv("ARENA_GAME_ID"), os.Getenv("ARENA_NAME")
	}

	if host == "" || id == "" || name == "" {
		fmt.Println("Usage: agent <host> <game id> <name>")
		fmt.Println("or set the ARENA_HOST, ARENA_GAME_ID and ARENA_NAME environment variables")
		os.Exit(1)
	}

	Play(host, id, name, think)
}
