package aws

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeSSM answers each SSM action with the next response in its list, and repeats the last one.
type fakeSSM struct {
	send  []string
	get   []string
	sends []map[string]any
}

func awsError(name string) string { return "!" + name }

func (f *fakeSSM) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	next := func(list *[]string) string {
		response := (*list)[0]
		if len(*list) > 1 {
			*list = (*list)[1:]
		}
		return response
	}

	var response string
	switch action := r.Header.Get("X-Amz-Target"); action {
	case "AmazonSSM.SendCommand":
		body, _ := io.ReadAll(r.Body)
		input := map[string]any{}
		_ = json.Unmarshal(body, &input)
		f.sends = append(f.sends, input)
		response = next(&f.send)
	case "AmazonSSM.GetCommandInvocation":
		response = next(&f.get)
	default:
		http.Error(w, "unexpected action "+action, http.StatusNotImplemented)
		return
	}

	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	if name, ok := strings.CutPrefix(response, "!"); ok {
		w.Header().Set("X-Amzn-ErrorType", name)
		w.WriteHeader(http.StatusBadRequest)
		response = `{"__type":"` + name + `","message":"fake"}`
	}
	_, _ = io.WriteString(w, response)
}

func startFakeSSM(t *testing.T, fake *fakeSSM) {
	t.Helper()

	startFakeAWS(t, fake)

	register, command := registerPollInterval, commandPollInterval
	registerPollInterval, commandPollInterval = time.Millisecond, time.Millisecond
	t.Cleanup(func() { registerPollInterval, commandPollInterval = register, command })
}

const sent = `{"Command":{"CommandId":"11111111-2222-3333-4444-555555555555"}}`

func TestRunCommandReturnsOutput(t *testing.T) {
	fake := &fakeSSM{
		send: []string{sent},
		get: []string{
			awsError("InvocationDoesNotExist"),
			`{"Status":"Pending"}`,
			`{"Status":"InProgress"}`,
			`{"Status":"Success","StandardOutputContent":"hello\n"}`,
		},
	}
	startFakeSSM(t, fake)

	output, err := RunCommand(t.Context(), "i-123", "us-west-2", "echo hello")

	require.NoError(t, err)
	assert.Equal(t, "hello", output)
	require.Len(t, fake.sends, 1)
	assert.Equal(t, "AWS-RunShellScript", fake.sends[0]["DocumentName"])
	assert.Equal(t, []any{"i-123"}, fake.sends[0]["InstanceIds"])
	assert.Equal(t, map[string]any{"commands": []any{"echo hello"}}, fake.sends[0]["Parameters"])
}

func TestRunCommandRetriesWhileAgentIsNotRegistered(t *testing.T) {
	fake := &fakeSSM{
		send: []string{awsError("InvalidInstanceId"), awsError("InvalidInstanceId"), sent},
		get:  []string{`{"Status":"Success","StandardOutputContent":"ok"}`},
	}
	startFakeSSM(t, fake)

	output, err := RunCommand(t.Context(), "i-123", "us-west-2", "true")

	require.NoError(t, err)
	assert.Equal(t, "ok", output)
	assert.Len(t, fake.sends, 3)
}

func TestRunCommandReportsFailedCommand(t *testing.T) {
	for _, status := range []string{"Failed", "TimedOut", "Cancelled"} {
		t.Run(status, func(t *testing.T) {
			startFakeSSM(t, &fakeSSM{
				send: []string{sent},
				get:  []string{`{"Status":"` + status + `","StandardErrorContent":"No such container: mc"}`},
			})

			_, err := RunCommand(t.Context(), "i-123", "us-west-2", "false")

			require.ErrorIs(t, err, ErrCommandFailed)
			assert.EqualError(t, err, "aws: command failed ("+status+"): No such container: mc")
		})
	}
}

func TestRunCommandReportsFailedCommandWithoutOutput(t *testing.T) {
	startFakeSSM(t, &fakeSSM{send: []string{sent}, get: []string{`{"Status":"TimedOut"}`}})

	_, err := RunCommand(t.Context(), "i-123", "us-west-2", "false")

	assert.EqualError(t, err, "aws: command failed (TimedOut)")
}

func TestRunCommandCutsLongErrorOutput(t *testing.T) {
	// The leading "x" makes the cut fall inside a two-byte character
	startFakeSSM(t, &fakeSSM{
		send: []string{sent},
		get:  []string{`{"Status":"Failed","StandardErrorContent":"x` + strings.Repeat("é", 5000) + `"}`},
	})

	_, err := RunCommand(t.Context(), "i-123", "us-west-2", "false")

	require.ErrorIs(t, err, ErrCommandFailed)
	assert.ErrorContains(t, err, "xééé")
	assert.Less(t, len(err.Error()), 1200)
	assert.True(t, utf8.ValidString(err.Error()))
}

func TestRunCommandReturnsAPIErrors(t *testing.T) {
	tests := map[string]*fakeSSM{
		"send": {send: []string{awsError("AccessDeniedException")}},
		"get":  {send: []string{sent}, get: []string{awsError("AccessDeniedException")}},
	}
	for name, fake := range tests {
		t.Run(name, func(t *testing.T) {
			startFakeSSM(t, fake)

			_, err := RunCommand(t.Context(), "i-123", "us-west-2", "true")

			require.ErrorContains(t, err, "AccessDeniedException")
			assert.NotErrorIs(t, err, ErrCommandFailed)
		})
	}
}

func TestRunCommandStopsAtDeadline(t *testing.T) {
	run := func(t *testing.T, fake *fakeSSM) error {
		startFakeSSM(t, fake)
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()

		_, err := RunCommand(ctx, "i-123", "us-west-2", "true")

		return err
	}

	t.Run("agent never registers", func(t *testing.T) {
		err := run(t, &fakeSSM{send: []string{awsError("InvalidInstanceId")}})

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.ErrorContains(t, err, "SSM agent is not registered")
	})

	t.Run("command never finishes", func(t *testing.T) {
		err := run(t, &fakeSSM{send: []string{sent}, get: []string{`{"Status":"InProgress"}`}})

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.ErrorContains(t, err, "wait for command to finish")
	})
}
