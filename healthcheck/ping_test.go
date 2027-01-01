package healthcheck_test

import (
	"testing"

	"github.com/kn-lim/chattingway/v3/healthcheck"
	"github.com/stretchr/testify/assert"
)

func TestPing(t *testing.T) {
	assert.Equal(t, "Pong!", healthcheck.Ping())
}
