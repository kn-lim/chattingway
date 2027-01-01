// Package gameserver orchestrates the lifecycle of a game server that runs in a container on a Host, coordinating the Host, the container, and the Address.
// It sends every command through AWS SSM, so the RCON port can stay closed.
// Each game has its own package that provides its Game, for example minecraft.
package gameserver

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/ec2/types"
	"github.com/kn-lim/chattingway/v3/aws"
	"github.com/kn-lim/chattingway/v3/cloudflare"
)

// stopTimeout is the time, in seconds, that the Server has to save and exit before Docker kills it.
const stopTimeout = 120

// finalCheckTimeout limits the last check of the Host, which Start does after its deadline.
const finalCheckTimeout = 5 * time.Second

var (
	// pollInterval is the delay between checks of the Host or the Server.
	pollInterval = 5 * time.Second

	// probeTimeout limits how long one check waits for the Server to answer.
	probeTimeout = 20 * time.Second

	// terminalColorPattern matches the color codes that rcon-cli adds for a terminal.
	terminalColorPattern = regexp.MustCompile(`\x1b\[[0-9;]*m`)
)

var (
	// ErrHostNotRunning is returned by RCON when the Host is not running.
	ErrHostNotRunning = errors.New("gameserver: host is not running")

	// ErrHostStopped is returned by Start when the Host goes down before the Server is online.
	ErrHostStopped = errors.New("gameserver: host stopped before the server was online")

	// ErrInvalidCommand is returned when rcon-cli would read an RCON command as one of its own flags.
	ErrInvalidCommand = errors.New("gameserver: RCON command must not start with a dash")
)

// State is the combined state of the Host and the Server.
type State string

const (
	// StateHostStopped means that the Host is turned off.
	StateHostStopped State = "host stopped"

	// StateHostChanging means that the Host is starting or stopping.
	StateHostChanging State = "host starting or stopping"

	// StateLoading means that the Host is running, but the Server does not answer yet.
	StateLoading State = "server loading"

	// StateOnline means that players can connect to the Server.
	StateOnline State = "online"
)

// Status describes the Host and the Server at one moment.
type Status struct {
	State State

	// PlayerCount is nil if the Server is not online, or if the format of its player list is unknown.
	PlayerCount *int

	// Players holds the names that the Server reported, which can be fewer than PlayerCount.
	Players []string

	// Cause is the reason that the Server does not answer, if State is StateLoading.
	Cause error
}

// Game holds what differs between the containers of the games.
type Game struct {
	// RCONCLI is the shell command in the container that sends its last argument to the Server over RCON.
	RCONCLI string

	// PlayersCommand is the RCON command that lists the players.
	PlayersCommand string

	// ParsePlayers returns the player count and names in the output of PlayersCommand.
	// The count is nil if the format is unknown.
	ParsePlayers func(output string) (*int, []string)
}

// Server identifies a game server, the Host it runs on, and its Address.
type Server struct {
	Game Game

	// InstanceID and Region identify the Host.
	InstanceID string
	Region     string

	// Container is the name of the Docker container on the Host.
	Container string

	// Address is the DNS name that players connect to.
	Address string

	// CloudflareAPIToken and CloudflareZoneID are for the DNS zone of the Address.
	CloudflareAPIToken string
	CloudflareZoneID   string
}

// Start brings the Server online from any state: it starts the Host, points the Address at its public IP, starts the container if the Server does not answer, and waits until it does.
// If the Server is still loading at the deadline of ctx, Start returns StateLoading without an error.
// If the Host goes down again, Start returns ErrHostStopped and does not restart it, so that it does not undo a Stop.
func (s Server) Start(ctx context.Context) (Status, error) {
	if err := s.startHost(ctx); err != nil {
		return Status{}, err
	}

	// The Host gets a new public IP on each start
	publicIP, err := aws.InstancePublicIP(ctx, s.InstanceID, s.Region)
	if err != nil {
		return Status{}, err
	}

	if err := cloudflare.UpsertDNSRecord(ctx, s.CloudflareAPIToken, s.CloudflareZoneID, s.Address, publicIP); err != nil {
		return Status{}, err
	}

	containerStarted := false
	var cause error

	for {
		status, err := s.Status(ctx)
		if err == nil {
			switch status.State {
			case StateLoading:
				cause = status.Cause

				if !containerStarted {
					startErr := s.startContainer(ctx)
					containerStarted = startErr == nil
					if startErr != nil && ctx.Err() == nil {
						cause = startErr
					}
				}
			case StateOnline:
				return status, nil
			case StateHostStopped, StateHostChanging:
				return Status{}, ErrHostStopped
			}

			err = wait(ctx)
		}

		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return s.statusAtDeadline(ctx, cause)
		}
		if err != nil {
			return Status{}, err
		}
	}
}

// startHost turns on the Host and waits until it runs.
// If the Host is stopping, startHost waits for that first.
func (s Server) startHost(ctx context.Context) error {
	requested := false
	booting := false

	for {
		state, err := s.hostState(ctx)
		if err != nil {
			return err
		}

		switch state {
		case types.InstanceStateNameRunning:
			return nil
		case types.InstanceStateNamePending:
			booting = true
		case types.InstanceStateNameStopping:
			if requested || booting {
				return ErrHostStopped
			}
		case types.InstanceStateNameStopped:
			if booting {
				return ErrHostStopped
			}

			// EC2 can still report the old state after the request, so send it only once
			if !requested {
				if err := aws.StartInstance(ctx, s.InstanceID, s.Region); err != nil {
					return err
				}
				requested = true
			}
		}

		if err := wait(ctx); err != nil {
			return err
		}
	}
}

// statusAtDeadline returns the result of Start when ctx ends before the Server is online.
// It checks the Host again, because the Host can go down during the last check of the Server.
func (s Server) statusAtDeadline(ctx context.Context, cause error) (Status, error) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), finalCheckTimeout)
	defer cancel()

	if s.hostIsDown(ctx) {
		return Status{}, ErrHostStopped
	}

	return Status{State: StateLoading, Cause: cause}, nil
}

// startContainer starts the container, which a Stop that failed can leave stopped.
// It does nothing if the container already runs.
func (s Server) startContainer(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	_, err := aws.RunCommand(ctx, s.InstanceID, s.Region, "docker start "+quote(s.Container))

	return err
}

// Status reports the state of the Host and the Server, and the connected players.
func (s Server) Status(ctx context.Context) (Status, error) {
	state, err := s.hostState(ctx)
	if err != nil {
		return Status{}, err
	}

	switch state {
	case types.InstanceStateNameRunning:
		return s.probe(ctx)
	case types.InstanceStateNameStopped:
		return Status{State: StateHostStopped}, nil
	default:
		return Status{State: StateHostChanging}, nil
	}
}

// RCON sends a command to the Server and returns its output.
// It returns ErrHostNotRunning if the Host is not running, and ErrInvalidCommand if command starts with a dash.
func (s Server) RCON(ctx context.Context, command string) (string, error) {
	// A flag such as --host can send the RCON password to another machine
	if strings.HasPrefix(command, "-") {
		return "", ErrInvalidCommand
	}

	state, err := s.hostState(ctx)
	if err != nil {
		return "", err
	}

	if state != types.InstanceStateNameRunning {
		return "", ErrHostNotRunning
	}

	return s.rcon(ctx, command)
}

// Stop turns off the Server and the Host from any state: it stops the container so that the Server saves, stops the Host, and deletes the Address.
// If the container does not stop, Stop returns an error and leaves the Host running.
func (s Server) Stop(ctx context.Context) error {
	state, err := s.hostState(ctx)
	for err == nil && state == types.InstanceStateNamePending {
		if err := wait(ctx); err != nil {
			return err
		}

		state, err = s.hostState(ctx)
	}
	if err != nil {
		return err
	}

	if state == types.InstanceStateNameRunning {
		if err := s.stopContainer(ctx); err != nil {
			return err
		}

		// This does nothing if the Host already shuts itself down
		if err := aws.StopInstance(ctx, s.InstanceID, s.Region); err != nil {
			return err
		}
	}

	err = cloudflare.DeleteDNSRecord(ctx, s.CloudflareAPIToken, s.CloudflareZoneID, s.Address)
	if err != nil && !errors.Is(err, cloudflare.ErrDNSRecordNotFound) {
		return err
	}

	return nil
}

// stopContainer stops the container.
// The Host can shut itself down when the container exits, and SSM then never reports the result, so a Host that goes down counts as success.
func (s Server) stopContainer(ctx context.Context) error {
	commandCtx, cancel := context.WithCancel(ctx)

	var watcher sync.WaitGroup
	defer watcher.Wait()
	defer cancel()

	watcher.Go(func() {
		for wait(commandCtx) == nil {
			if s.hostIsDown(commandCtx) {
				cancel()
			}
		}
	})

	command := fmt.Sprintf("docker stop -t %d %s", stopTimeout, quote(s.Container))
	if _, err := aws.RunCommand(commandCtx, s.InstanceID, s.Region, command); err != nil && !s.hostIsDown(ctx) {
		return err
	}

	return nil
}

// hostIsDown reports whether the Host is stopping or stopped.
// It returns false if the state is unknown.
func (s Server) hostIsDown(ctx context.Context) bool {
	state, err := s.hostState(ctx)

	return err == nil && (state == types.InstanceStateNameStopping || state == types.InstanceStateNameStopped)
}

// hostState returns the EC2 state of the Host.
// It returns an error for a Host that is terminated.
func (s Server) hostState(ctx context.Context) (types.InstanceStateName, error) {
	output, err := aws.InstanceState(ctx, s.InstanceID, s.Region)
	if err != nil {
		return "", err
	}

	switch state := types.InstanceStateName(output); state {
	case types.InstanceStateNamePending, types.InstanceStateNameRunning,
		types.InstanceStateNameStopping, types.InstanceStateNameStopped:
		return state, nil
	default:
		return "", fmt.Errorf("gameserver: host is %s", state)
	}
}

// probe asks the Server for its players.
// A Server that does not answer is still loading.
func (s Server) probe(ctx context.Context) (Status, error) {
	probeCtx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	output, err := s.rcon(probeCtx, s.Game.PlayersCommand)
	if err != nil {
		if ctx.Err() == nil && (errors.Is(err, aws.ErrCommandFailed) || probeCtx.Err() != nil) {
			return Status{State: StateLoading, Cause: err}, nil
		}

		return Status{}, err
	}

	count, players := s.Game.ParsePlayers(output)

	return Status{State: StateOnline, PlayerCount: count, Players: players}, nil
}

// rcon runs rcon-cli in the container and returns its output.
func (s Server) rcon(ctx context.Context, command string) (string, error) {
	output, err := aws.RunCommand(ctx, s.InstanceID, s.Region,
		fmt.Sprintf("docker exec %s %s %s", quote(s.Container), s.Game.RCONCLI, quote(command)))
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(terminalColorPattern.ReplaceAllString(output, "")), nil
}

// quote returns text as a single shell argument.
// It also splits each "{{", because SSM expands {{ssm:name}} before the shell runs.
func quote(text string) string {
	return "'" + strings.NewReplacer("'", `'\''`, "{", "{''").Replace(text) + "'"
}

// wait waits for pollInterval, or returns the error of ctx if ctx ends first.
func wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return fmt.Errorf("gameserver: wait for host or server: %w", ctx.Err())
	case <-time.After(pollInterval):
		return nil
	}
}
