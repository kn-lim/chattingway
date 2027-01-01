// Package minecraft describes the itzg/minecraft-server container to the gameserver package.
//
// Container: https://github.com/itzg/docker-minecraft-server
package minecraft

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/kn-lim/chattingway/v3/gameserver"
)

// Game is a Minecraft server in an itzg/minecraft-server container.
var Game = gameserver.Game{
	RCONCLI:        "rcon-cli",
	PlayersCommand: "list",
	ParsePlayers:   parsePlayers,
}

var (
	playersPattern = regexp.MustCompile(`(?s)There are (\d+).*?players online(.*)`)

	// colorPattern matches Minecraft color codes.
	colorPattern = regexp.MustCompile(`§.`)
)

// parsePlayers reads the output of the RCON "list" command: the vanilla format, and the plugin format with one "group: names" line per group.
func parsePlayers(output string) (*int, []string) {
	match := playersPattern.FindStringSubmatch(colorPattern.ReplaceAllString(output, ""))
	if match == nil {
		return nil, nil
	}

	count, err := strconv.Atoi(match[1])
	if err != nil {
		return nil, nil
	}

	var players []string
	for line := range strings.Lines(strings.TrimLeft(match[2], ".:")) {
		for name := range strings.SplitSeq(line[strings.LastIndex(line, ":")+1:], ",") {
			if name = strings.TrimSpace(name); name != "" {
				players = append(players, name)
			}
		}
	}

	return &count, players
}
