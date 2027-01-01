package healthcheck_test

import (
	"testing"

	"github.com/kn-lim/chattingway/v3/healthcheck"
	"github.com/stretchr/testify/assert"
)

func TestEcho(t *testing.T) {
	assert.Equal(t, "Received Echo from Alice: `hello`", healthcheck.Echo("Alice", "hello"))
}
