package aws

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/ssm"
	"github.com/aws/aws-sdk-go-v2/service/ssm/types"
)

// commandDeliveryTimeout is the time, in seconds, after which SSM drops an undelivered command, so that the command does not run on a later boot.
const commandDeliveryTimeout = 60

// errorOutputLimit is the most error output, in bytes, that an error includes, so that it fits in a chat message.
const errorOutputLimit = 1000

var (
	// registerPollInterval is the delay between attempts to send a command while the SSM agent is not registered.
	registerPollInterval = 5 * time.Second

	// commandPollInterval is the delay between checks while waiting for a command to finish.
	commandPollInterval = 2 * time.Second
)

// ErrCommandFailed is returned when SSM accepted a command, but the command did not finish successfully.
var ErrCommandFailed = errors.New("aws: command failed")

// RunCommand runs a shell command as root on the EC2 instance identified by instanceID in the given region and returns its standard output without the trailing newline.
// It waits until the SSM agent is registered and the command finishes, so use ctx to limit the wait.
// It returns ErrCommandFailed if the command does not finish successfully.
func RunCommand(ctx context.Context, instanceID, region, command string) (string, error) {
	cfg, err := loadConfig(ctx, region)
	if err != nil {
		return "", err
	}

	client := ssm.NewFromConfig(cfg)

	commandID, err := sendCommand(ctx, client, instanceID, command)
	if err != nil {
		return "", err
	}

	input := &ssm.GetCommandInvocationInput{
		CommandId:  aws.String(commandID),
		InstanceId: aws.String(instanceID),
	}

	for {
		output, err := client.GetCommandInvocation(ctx, input)

		// The invocation does not exist until a short time after SSM accepts the command
		var notFound *types.InvocationDoesNotExist
		if err != nil && ctx.Err() == nil && !errors.As(err, &notFound) {
			return "", fmt.Errorf("aws: get command invocation: %w", err)
		}

		if err == nil {
			switch output.Status {
			case types.CommandInvocationStatusSuccess:
				return strings.TrimSuffix(aws.ToString(output.StandardOutputContent), "\n"), nil
			case types.CommandInvocationStatusFailed, types.CommandInvocationStatusTimedOut, types.CommandInvocationStatusCancelled:
				err := fmt.Errorf("%w (%s)", ErrCommandFailed, output.Status)
				if errorOutput := cutErrorOutput(aws.ToString(output.StandardErrorContent)); errorOutput != "" {
					err = fmt.Errorf("%w: %s", err, errorOutput)
				}

				return "", err
			}
		}

		if err := waitForPoll(ctx, commandPollInterval); err != nil {
			return "", fmt.Errorf("aws: wait for command to finish: %w", err)
		}
	}
}

// sendCommand sends command to the instance and returns its ID.
// It retries while the SSM agent is not registered.
func sendCommand(ctx context.Context, client *ssm.Client, instanceID, command string) (string, error) {
	input := &ssm.SendCommandInput{
		DocumentName:   aws.String("AWS-RunShellScript"),
		InstanceIds:    []string{instanceID},
		Parameters:     map[string][]string{"commands": {command}},
		TimeoutSeconds: aws.Int32(commandDeliveryTimeout),
	}

	var registerErr error
	for {
		output, err := client.SendCommand(ctx, input)
		if err == nil {
			return aws.ToString(output.Command.CommandId), nil
		}

		var notRegistered *types.InvalidInstanceId
		if errors.As(err, &notRegistered) {
			registerErr = err
		} else if registerErr == nil || ctx.Err() == nil {
			return "", fmt.Errorf("aws: send command: %w", err)
		}

		if err := waitForPoll(ctx, registerPollInterval); err != nil {
			return "", fmt.Errorf("aws: SSM agent is not registered: %w: %w", err, registerErr)
		}
	}
}

// cutErrorOutput cuts the error output of a command to errorOutputLimit.
func cutErrorOutput(output string) string {
	output = strings.TrimSpace(output)
	if len(output) <= errorOutputLimit {
		return output
	}

	// ToValidUTF8 removes a character that the cut split
	return strings.ToValidUTF8(output[:errorOutputLimit], "") + "..."
}

// waitForPoll waits for interval, or returns the error of ctx if ctx ends first.
func waitForPoll(ctx context.Context, interval time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(interval):
		return nil
	}
}
