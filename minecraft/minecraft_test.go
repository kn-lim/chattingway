package minecraft_test

import (
	"testing"

	"github.com/kn-lim/chattingway/v3/minecraft"
	"github.com/stretchr/testify/assert"
)

func TestParsePlayers(t *testing.T) {
	tests := map[string]struct {
		output  string
		count   *int
		players []string
	}{
		"nobody": {
			"There are 0 of a max of 20 players online: \n",
			new(0), nil,
		},
		"vanilla": {
			"There are 2 of a max of 20 players online: Alice, Bob_1\n",
			new(2), []string{"Alice", "Bob_1"},
		},
		"old vanilla": {
			"There are 2/20 players online:\nAlice, Bob_1\n",
			new(2), []string{"Alice", "Bob_1"},
		},
		"plugin": {
			"There are 2 out of maximum 20 players online.\ndefault: Alice, Bob_1\n",
			new(2), []string{"Alice", "Bob_1"},
		},
		"plugin with groups and colors": {
			"There are 2 out of maximum §c20§6 players online.\n§6admins§r: Alice\ndefault: Bob_1\n",
			new(2), []string{"Alice", "Bob_1"},
		},
		"count without names": {
			"There are 3 of a max of 20 players online",
			new(3), nil,
		},
		"unknown format": {
			"Online (2): Alice, Bob_1",
			nil, nil,
		},
		"no output": {
			"",
			nil, nil,
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			count, players := minecraft.Game.ParsePlayers(test.output)

			assert.Equal(t, test.count, count)
			assert.Equal(t, test.players, players)
		})
	}
}
