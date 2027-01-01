package gameserver

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kn-lim/chattingway/v3/aws"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	listCommand  = `docker exec 'mc' rcon-cli 'players'`
	startCommand = `docker start 'mc'`
	stopCommand  = `docker stop -t 120 'mc'`

	nobodyOnline = "\n"
)

// testGame is a game that reports the names of its players, separated by spaces.
var testGame = Game{
	RCONCLI:        "rcon-cli",
	PlayersCommand: "players",
	ParsePlayers: func(output string) (*int, []string) {
		if output == "" {
			return new(0), nil
		}
		players := strings.Fields(output)
		return new(len(players)), players
	},
}

// result is the outcome of a shell command on the fake Host.
// An empty status means that the command never finishes.
type result struct{ status, stdout, stderr string }

// fakeWorld is a Host with an SSM agent, and the DNS zone of its Address.
type fakeWorld struct {
	mu sync.Mutex

	hostState string
	// settle is the number of state reads before a starting or stopping Host reaches its final state.
	settle int
	// states, if set, gives the result of each state read.
	// The last one repeats.
	states []string
	starts int
	// run executes a shell command on the Host.
	run func(command string) result

	commands []string
	results  []result
	records  map[string]string
	denySSM  bool
}

func (f *fakeWorld) readHostState() string {
	if len(f.states) > 0 {
		f.hostState = f.states[0]
		if len(f.states) > 1 {
			f.states = f.states[1:]
		}
		return f.hostState
	}
	if f.hostState == "pending" || f.hostState == "stopping" {
		if f.settle--; f.settle <= 0 {
			f.hostState = map[string]string{"pending": "running", "stopping": "stopped"}[f.hostState]
		}
	}
	return f.hostState
}

func (f *fakeWorld) serveEC2(w http.ResponseWriter, r *http.Request) {
	switch action := r.FormValue("Action"); action {
	case "DescribeInstances":
		_, _ = fmt.Fprintf(w, `<DescribeInstancesResponse><reservationSet><item><instancesSet><item>
			<instanceId>i-123</instanceId><instanceState><name>%s</name></instanceState><ipAddress>2.2.2.2</ipAddress>
			</item></instancesSet></item></reservationSet></DescribeInstancesResponse>`, f.readHostState())
	case "StartInstances":
		f.starts++
		f.hostState, f.settle = "pending", 2
		_, _ = fmt.Fprint(w, `<StartInstancesResponse></StartInstancesResponse>`)
	case "StopInstances":
		f.hostState, f.settle = "stopping", 2
		_, _ = fmt.Fprint(w, `<StopInstancesResponse></StopInstancesResponse>`)
	default:
		http.Error(w, "unexpected action "+action, http.StatusNotImplemented)
	}
}

func (f *fakeWorld) serveSSM(w http.ResponseWriter, r *http.Request) {
	fail := func(name string) {
		w.Header().Set("X-Amzn-ErrorType", name)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"__type":%q,"message":"fake"}`, name)
	}

	var input struct {
		CommandId  string
		Parameters map[string][]string
	}
	_ = json.NewDecoder(r.Body).Decode(&input)
	w.Header().Set("Content-Type", "application/x-amz-json-1.1")

	switch {
	case f.denySSM:
		fail("AccessDeniedException")
	case r.Header.Get("X-Amz-Target") == "AmazonSSM.SendCommand":
		if f.hostState != "running" {
			fail("InvalidInstanceId")
			return
		}
		command := input.Parameters["commands"][0]
		f.commands = append(f.commands, command)
		f.results = append(f.results, f.run(command))
		_, _ = fmt.Fprintf(w, `{"Command":{"CommandId":"%036d"}}`, len(f.results)-1)
	default:
		var id int
		_, _ = fmt.Sscanf(input.CommandId, "%d", &id)
		res := f.results[id]
		if res.status == "" {
			res.status = "InProgress"
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"Status": res.status, "StandardOutputContent": res.stdout, "StandardErrorContent": res.stderr,
		})
	}
}

func (f *fakeWorld) serveDNS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	var body struct{ Content string }
	_ = json.NewDecoder(r.Body).Decode(&body)

	var res any = map[string]string{"id": id}
	switch r.Method {
	case http.MethodGet:
		list := []map[string]string{}
		for id, ip := range f.records {
			list = append(list, map[string]string{"id": id, "type": "A", "content": ip})
		}
		res = list
	case http.MethodPost:
		f.records["new"] = body.Content
	case http.MethodPut:
		f.records[id] = body.Content
	case http.MethodDelete:
		delete(f.records, id)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": res})
}

func (f *fakeWorld) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case strings.HasPrefix(r.URL.Path, "/zones/"):
		f.serveDNS(w, r)
	case strings.HasPrefix(r.Header.Get("X-Amz-Target"), "AmazonSSM."):
		f.serveSSM(w, r)
	default:
		f.serveEC2(w, r)
	}
}

// start serves the world and returns the Server that lives in it.
func (f *fakeWorld) start(t *testing.T) Server {
	t.Helper()

	if f.records == nil {
		f.records = map[string]string{}
	}

	server := httptest.NewServer(f)
	t.Cleanup(server.Close)
	t.Setenv("AWS_ENDPOINT_URL", server.URL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
	t.Setenv("CLOUDFLARE_BASE_URL", server.URL)

	poll, probe := pollInterval, probeTimeout
	pollInterval, probeTimeout = time.Millisecond, time.Second
	t.Cleanup(func() { pollInterval, probeTimeout = poll, probe })

	return Server{
		Game:               testGame,
		InstanceID:         "i-123",
		Region:             "us-west-2",
		Container:          "mc",
		Address:            "mc.example.com",
		CloudflareAPIToken: "token",
		CloudflareZoneID:   "zone",
	}
}

// always returns a run function that gives the same result for every command.
func always(res result) func(string) result {
	return func(string) result { return res }
}

var (
	online  = always(result{status: "Success", stdout: nobodyOnline})
	loading = always(result{status: "Failed", stderr: "connection refused"})
)

// testContext returns a context that ends a test that hangs.
func testContext(t *testing.T) context.Context {
	t.Helper()
	return deadline(t, 10*time.Second)
}

func deadline(t *testing.T, timeout time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), timeout)
	t.Cleanup(cancel)
	return ctx
}

func TestQuoteKeepsTextAsOneShellArgument(t *testing.T) {
	tests := map[string]string{
		"plain":                `say hello world`,
		"single quote":         `say it's fine`,
		"only a quote":         `'`,
		"semicolon":            `list; touch pwned`,
		"command substitution": "say $(whoami) `whoami` $HOME",
		"newline":              "say a\ntouch pwned",
		"double quote":         `say "hi" \ \n`,
		"empty":                ``,
		"json":                 `give @a stick{a:{b:{c:1}}} 1`,
		"SSM parameter":        `say {{ssm:secret}} {{{ssm:secret}}}`,
	}
	for name, text := range tests {
		t.Run(name, func(t *testing.T) {
			quoted := quote(text)

			output, err := exec.Command("sh", "-c", "printf '<%s>' "+quoted).Output()

			require.NoError(t, err)
			assert.Equal(t, "<"+text+">", string(output))
			// SSM replaces {{ssm:name}} in the command before the shell runs
			assert.NotContains(t, quoted, "{{")
		})
	}
}

func TestStatus(t *testing.T) {
	tests := map[string]struct {
		world *fakeWorld
		want  Status
	}{
		"Host is stopped":  {&fakeWorld{hostState: "stopped"}, Status{State: StateHostStopped}},
		"Host is starting": {&fakeWorld{hostState: "pending", settle: 9}, Status{State: StateHostChanging}},
		"Host is stopping": {&fakeWorld{hostState: "stopping", settle: 9}, Status{State: StateHostChanging}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			server := test.world.start(t)

			status, err := server.Status(testContext(t))

			require.NoError(t, err)
			assert.Equal(t, test.want, status)
		})
	}
}

func TestStatusReportsWhyTheServerDoesNotAnswer(t *testing.T) {
	tests := map[string]struct {
		run  func(string) result
		want error
	}{
		"command fails":          {loading, aws.ErrCommandFailed},
		"command never finishes": {always(result{}), context.DeadlineExceeded},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			world := &fakeWorld{hostState: "running", run: test.run}

			status, err := world.start(t).Status(testContext(t))

			require.NoError(t, err)
			assert.Equal(t, StateLoading, status.State)
			assert.ErrorIs(t, status.Cause, test.want)
		})
	}
}

func TestStatusReportsPlayers(t *testing.T) {
	world := &fakeWorld{hostState: "running", run: always(result{status: "Success", stdout: "Alice Bob\n"})}

	status, err := world.start(t).Status(testContext(t))

	require.NoError(t, err)
	assert.Equal(t, Status{State: StateOnline, PlayerCount: new(2), Players: []string{"Alice", "Bob"}}, status)
}

func TestStatusReportsErrors(t *testing.T) {
	t.Run("SSM denies access", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", denySSM: true}

		_, err := world.start(t).Status(testContext(t))

		assert.ErrorContains(t, err, "AccessDeniedException")
	})

	t.Run("Host is terminated", func(t *testing.T) {
		world := &fakeWorld{hostState: "terminated"}

		_, err := world.start(t).Status(testContext(t))

		assert.ErrorContains(t, err, "terminated")
	})
}

func TestRCON(t *testing.T) {
	t.Run("sends the text as one argument and returns the output", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", run: always(result{status: "Success", stdout: "done\n"})}

		output, err := world.start(t).RCON(testContext(t), "say hi; rm -rf /")

		require.NoError(t, err)
		assert.Equal(t, "done", output)
		assert.Equal(t, []string{`docker exec 'mc' rcon-cli 'say hi; rm -rf /'`}, world.commands)
	})

	t.Run("removes terminal colors from the output", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", run: always(result{status: "Success", stdout: "\x1b[33mgold\x1b[0m\n"})}

		output, err := world.start(t).RCON(testContext(t), "list")

		require.NoError(t, err)
		assert.Equal(t, "gold", output)
	})

	t.Run("fails at once when the Host does not run", func(t *testing.T) {
		world := &fakeWorld{hostState: "stopped"}

		_, err := world.start(t).RCON(testContext(t), "list")

		assert.ErrorIs(t, err, ErrHostNotRunning)
	})

	t.Run("does not send rcon-cli flags", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", run: online}

		_, err := world.start(t).RCON(testContext(t), "--host=attacker.example.com")

		require.ErrorIs(t, err, ErrInvalidCommand)
		assert.Empty(t, world.commands)
	})

	t.Run("reports a failed command", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", run: loading}

		_, err := world.start(t).RCON(testContext(t), "list")

		assert.ErrorIs(t, err, aws.ErrCommandFailed)
	})
}

func TestStartBringsTheServerOnline(t *testing.T) {
	starts := map[string]int{"stopped": 1, "stopping": 1, "pending": 0, "running": 0}
	for state, wantStarts := range starts {
		t.Run("from "+state, func(t *testing.T) {
			attempts := 0
			world := &fakeWorld{hostState: state, settle: 3, records: map[string]string{"old": "1.1.1.1"}}
			world.run = func(command string) result {
				if command == startCommand {
					return result{status: "Success", stdout: "mc\n"}
				}
				if attempts++; attempts < 3 {
					return result{status: "Failed", stderr: "connection refused"}
				}
				return result{status: "Success", stdout: nobodyOnline}
			}

			status, err := world.start(t).Start(testContext(t))

			require.NoError(t, err)
			assert.Equal(t, Status{State: StateOnline, PlayerCount: new(0)}, status)
			assert.Equal(t, map[string]string{"old": "2.2.2.2"}, world.records)
			assert.Equal(t, []string{listCommand, startCommand, listCommand, listCommand}, world.commands)
			assert.Equal(t, wantStarts, world.starts)
		})
	}
}

func TestStartStartsAStoppedContainer(t *testing.T) {
	// Docker is not ready for the first start, so Start must try again
	starts := 0
	world := &fakeWorld{hostState: "running"}
	world.run = func(command string) result {
		if command == startCommand {
			starts++
		}
		if starts < 2 {
			return result{status: "Failed", stderr: "container is not running"}
		}
		return result{status: "Success", stdout: nobodyOnline}
	}

	status, err := world.start(t).Start(testContext(t))

	require.NoError(t, err)
	assert.Equal(t, StateOnline, status.State)
	assert.Equal(t, 2, starts)
}

func TestStartDoesNotUndoAStop(t *testing.T) {
	serverLoads := make(chan struct{})
	var once sync.Once
	world := &fakeWorld{hostState: "stopped"}
	world.run = func(command string) result {
		if command == stopCommand {
			return result{status: "Success", stdout: "mc\n"}
		}
		once.Do(func() { close(serverLoads) })
		return result{status: "Failed", stderr: "connection refused"}
	}
	server := world.start(t)
	ctx := testContext(t)

	startErr := make(chan error, 1)
	go func() {
		_, err := server.Start(ctx)
		startErr <- err
	}()
	<-serverLoads
	stopErr := server.Stop(ctx)

	require.NoError(t, stopErr)
	require.ErrorIs(t, <-startErr, ErrHostStopped)
	assert.Equal(t, 1, world.starts)
	assert.Contains(t, []string{"stopping", "stopped"}, world.hostState)
	assert.Empty(t, world.records)
}

func TestStartEndsWhenTheHostGoesDown(t *testing.T) {
	t.Run("while the Server loads", func(t *testing.T) {
		world := &fakeWorld{hostState: "stopped"}
		world.run = func(string) result {
			world.hostState, world.settle = "stopping", 2
			return result{status: "Failed", stderr: "container is not running"}
		}

		_, err := world.start(t).Start(testContext(t))

		require.ErrorIs(t, err, ErrHostStopped)
		assert.Equal(t, 1, world.starts)
	})

	t.Run("while the Host boots", func(t *testing.T) {
		// EC2 can still report the old state after the start, so Start must not send it again
		world := &fakeWorld{states: []string{"stopped", "stopped", "stopped", "stopped", "pending", "stopping", "stopped"}}

		_, err := world.start(t).Start(testContext(t))

		require.ErrorIs(t, err, ErrHostStopped)
		assert.Equal(t, 1, world.starts)
		assert.Empty(t, world.records)
	})

	t.Run("at the deadline", func(t *testing.T) {
		world := &fakeWorld{hostState: "running"}
		world.run = func(string) result {
			world.hostState, world.settle = "stopping", 1_000_000
			return result{}
		}

		_, err := world.start(t).Start(deadline(t, time.Second))

		assert.ErrorIs(t, err, ErrHostStopped)
	})
}

func TestStartAtTheDeadline(t *testing.T) {
	t.Run("reports a loading Server without an error", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", run: loading}

		status, err := world.start(t).Start(deadline(t, time.Second))

		require.NoError(t, err)
		assert.Equal(t, StateLoading, status.State)
		assert.ErrorContains(t, status.Cause, "connection refused")
		assert.Equal(t, map[string]string{"new": "2.2.2.2"}, world.records)
	})

	t.Run("reports an error when the Host does not run", func(t *testing.T) {
		world := &fakeWorld{hostState: "stopping", settle: 1_000_000}

		_, err := world.start(t).Start(deadline(t, time.Second))

		assert.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Empty(t, world.records)
	})
}

func TestStartReportsErrors(t *testing.T) {
	world := &fakeWorld{hostState: "running", denySSM: true}

	_, err := world.start(t).Start(testContext(t))

	assert.ErrorContains(t, err, "AccessDeniedException")
}

func TestStop(t *testing.T) {
	stopped := always(result{status: "Success", stdout: "mc\n"})
	address := map[string]string{"a": "2.2.2.2"}

	tests := map[string]struct {
		hostState string
		records   map[string]string
		commands  []string
	}{
		"from running":       {"running", address, []string{stopCommand}},
		"from starting":      {"pending", address, []string{stopCommand}},
		"from stopping":      {"stopping", address, nil},
		"from stopped":       {"stopped", address, nil},
		"without an Address": {"running", nil, []string{stopCommand}},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			world := &fakeWorld{hostState: test.hostState, settle: 3, run: stopped, records: map[string]string{}}
			for id, ip := range test.records {
				world.records[id] = ip
			}

			err := world.start(t).Stop(testContext(t))

			require.NoError(t, err)
			assert.Equal(t, test.commands, world.commands)
			assert.Contains(t, []string{"stopping", "stopped"}, world.hostState)
			assert.Empty(t, world.records)
		})
	}
}

func TestStopWhenTheHostShutsItselfDown(t *testing.T) {
	// The Host shuts down when the container exits, so SSM never reports the result of docker stop
	world := &fakeWorld{hostState: "running", records: map[string]string{"a": "2.2.2.2"}}
	world.run = func(string) result {
		world.hostState, world.settle = "stopping", 3
		return result{}
	}

	err := world.start(t).Stop(testContext(t))

	require.NoError(t, err)
	assert.Empty(t, world.records)
}

func TestStopReportsErrors(t *testing.T) {
	t.Run("docker stop fails", func(t *testing.T) {
		world := &fakeWorld{
			hostState: "running",
			run:       always(result{status: "Failed", stderr: "No such container: mc"}),
			records:   map[string]string{"a": "2.2.2.2"},
		}

		err := world.start(t).Stop(testContext(t))

		require.ErrorIs(t, err, aws.ErrCommandFailed)
		assert.ErrorContains(t, err, "No such container: mc")
		assert.Equal(t, "running", world.hostState)
		assert.Len(t, world.records, 1)
	})

	t.Run("docker stop never finishes", func(t *testing.T) {
		world := &fakeWorld{hostState: "running", run: always(result{})}

		err := world.start(t).Stop(deadline(t, time.Second))

		assert.ErrorIs(t, err, context.DeadlineExceeded)
	})
}
