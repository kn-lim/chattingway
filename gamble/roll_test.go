package gamble_test

import (
	"strings"
	"testing"

	"github.com/kn-lim/chattingway/v3/gamble"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRoll(t *testing.T) {
	// A die with one side always rolls 1
	tests := map[string]struct {
		output string
		total  int
	}{
		"d1":         {"(1)", 1},
		"1":          {"(1)", 1},
		"3d1":        {"(1) + (1) + (1)", 3},
		"2d1+3":      {"(1) + (1) + (3)", 5},
		"d1+5-2":     {"(1) + (5) + (-2)", 4},
		" 2 D1 + 3 ": {"(1) + (1) + (3)", 5},
		"d1-5":       {"(1) + (-5)", -4},
		"d1+999999":  {"(1) + (999999)", 1000000},
	}
	for input, test := range tests {
		t.Run(input, func(t *testing.T) {
			output, total, err := gamble.Roll(input)

			require.NoError(t, err)
			assert.Equal(t, test.output, output)
			assert.Equal(t, test.total, total)
		})
	}
}

func TestRollUsesEverySide(t *testing.T) {
	// 1000 rolls make it practically impossible to miss a side by chance
	seen := map[int]bool{}
	for range 1000 {
		_, total, err := gamble.Roll("d6")
		require.NoError(t, err)
		seen[total] = true
	}

	assert.Equal(t, map[int]bool{1: true, 2: true, 3: true, 4: true, 5: true, 6: true}, seen)
}

func TestRollRejectsInvalidInput(t *testing.T) {
	const (
		format = "gamble: use a format like `2d6+3`"
		dice   = "gamble: number of dice must be from 1 to 100"
		sides  = "gamble: number of sides must be from 1 to 1000"
	)
	tests := map[string]struct{ input, want string }{
		"empty":               {"", format},
		"text":                {"dice", format},
		"no sides":            {"2d", format},
		"unfinished modifier": {"d6+", format},
		"multiplication":      {"d6*2", format},
		"modifier too large":  {"d6+1000000", format},
		"no dice":             {"0d6", dice},
		"too many dice":       {"101d6", dice},
		"dice overflow":       {"99999999999999999999d6", dice},
		"zero sides":          {"d0", sides},
		"too many sides":      {"d1001", sides},
		"sides overflow":      {"d99999999999999999999", sides},
		"input too long":      {"d6" + strings.Repeat("+1", 50), "gamble: input is longer than 100 characters"},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			_, _, err := gamble.Roll(test.input)

			assert.EqualError(t, err, test.want)
		})
	}
}

func TestLargestRollFitsInADiscordMessage(t *testing.T) {
	output, _, err := gamble.Roll("100d1000" + strings.Repeat("-1", 46))

	require.NoError(t, err)
	assert.Less(t, len(output), 1900)
}
