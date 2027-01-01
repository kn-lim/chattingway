package projectzomboid_test

import (
	"testing"

	"github.com/kn-lim/chattingway/v3/projectzomboid"
	"github.com/stretchr/testify/assert"
)

func TestParsePlayers(t *testing.T) {
	tests := map[string]struct {
		output  string
		count   *int
		players []string
	}{
		"nobody":              {"Players connected (0): \n", new(0), nil},
		"players":             {"Players connected (2): \n-Alice\n-Bob the Builder\n", new(2), []string{"Alice", "Bob the Builder"}},
		"name with a dash":    {"Players connected (1): \n--Alice-\n", new(1), []string{"-Alice-"}},
		"Windows line breaks": {"Players connected (1): \r\n-Alice\r\n", new(1), []string{"Alice"}},
		"unknown format":      {"Online: Alice", nil, nil},
		"no output":           {"", nil, nil},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			count, players := projectzomboid.Game.ParsePlayers(test.output)

			assert.Equal(t, test.count, count)
			assert.Equal(t, test.players, players)
		})
	}
}
