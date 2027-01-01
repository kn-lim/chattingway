// Package projectzomboid describes the indifferentbroccoli/projectzomboid-server-docker container to the gameserver package.
//
// Container: https://github.com/indifferentbroccoli/projectzomboid-server-docker
package projectzomboid

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/kn-lim/chattingway/v3/gameserver"
)

// Game is a Project Zomboid server in an indifferentbroccoli/projectzomboid-server-docker container.
var Game = gameserver.Game{
	// The container writes the RCON address and password to this file when it starts
	RCONCLI:        "rcon-cli -c /home/steam/server/rcon.yml",
	PlayersCommand: "players",
	ParsePlayers:   parsePlayers,
}

var playersPattern = regexp.MustCompile(`(?s)Players connected \((\d+)\):(.*)`)

// parsePlayers reads the output of the RCON "players" command, which has one "-name" line per player.
func parsePlayers(output string) (*int, []string) {
	match := playersPattern.FindStringSubmatch(output)
	if match == nil {
		return nil, nil
	}

	count, err := strconv.Atoi(match[1])
	if err != nil {
		return nil, nil
	}

	var players []string
	for line := range strings.Lines(match[2]) {
		if name, ok := strings.CutPrefix(strings.TrimSpace(line), "-"); ok {
			players = append(players, name)
		}
	}

	return &count, players
}
