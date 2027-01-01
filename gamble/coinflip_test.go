package gamble_test

import (
	"testing"

	"github.com/kn-lim/chattingway/v3/gamble"
	"github.com/stretchr/testify/assert"
)

func TestCoinFlip(t *testing.T) {
	// 1000 flips make it practically impossible to miss a side by chance
	seen := map[string]bool{}
	for range 1000 {
		seen[gamble.CoinFlip()] = true
	}

	assert.Equal(t, map[string]bool{"Heads": true, "Tails": true}, seen)
}
