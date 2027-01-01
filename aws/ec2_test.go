package aws

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeEC2 is an EC2 API with one instance.
// An empty state means that the instance does not exist.
type fakeEC2 struct {
	state   string
	ip      string
	failOn  string
	changes []string
}

func (f *fakeEC2) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	action := r.FormValue("Action")
	switch {
	case action == f.failOn:
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `<Response><Errors><Error><Code>UnauthorizedOperation</Code></Error></Errors></Response>`)
	case action != "DescribeInstances":
		f.changes = append(f.changes, action+" "+r.FormValue("InstanceId.1"))
		_, _ = fmt.Fprintf(w, `<%[1]sResponse></%[1]sResponse>`, action)
	case r.FormValue("InstanceId.1") != "i-123":
		http.Error(w, "wrong instance", http.StatusBadRequest)
	case f.state == "":
		_, _ = fmt.Fprint(w, `<DescribeInstancesResponse></DescribeInstancesResponse>`)
	default:
		ip := ""
		if f.ip != "" {
			ip = "<ipAddress>" + f.ip + "</ipAddress>"
		}
		_, _ = fmt.Fprintf(w, `<DescribeInstancesResponse><reservationSet><item><instancesSet><item>
			<instanceId>i-123</instanceId><instanceState><name>%s</name></instanceState>%s
			</item></instancesSet></item></reservationSet></DescribeInstancesResponse>`, f.state, ip)
	}
}

// startFakeAWS sends all AWS requests of the test to handler.
func startFakeAWS(t *testing.T, handler http.Handler) {
	t.Helper()

	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	t.Setenv("AWS_ENDPOINT_URL", server.URL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")
}

func TestStartInstance(t *testing.T) {
	tests := map[string][]string{
		"stopped":  {"StartInstances i-123"},
		"stopping": nil,
		"pending":  nil,
		"running":  nil,
	}
	for state, want := range tests {
		t.Run(state, func(t *testing.T) {
			fake := &fakeEC2{state: state}
			startFakeAWS(t, fake)

			require.NoError(t, StartInstance(t.Context(), "i-123", "us-west-2"))
			assert.Equal(t, want, fake.changes)
		})
	}
}

func TestStopInstance(t *testing.T) {
	tests := map[string][]string{
		"running":  {"StopInstances i-123"},
		"pending":  nil,
		"stopping": nil,
		"stopped":  nil,
	}
	for state, want := range tests {
		t.Run(state, func(t *testing.T) {
			fake := &fakeEC2{state: state}
			startFakeAWS(t, fake)

			require.NoError(t, StopInstance(t.Context(), "i-123", "us-west-2"))
			assert.Equal(t, want, fake.changes)
		})
	}
}

func TestInstancePublicIP(t *testing.T) {
	startFakeAWS(t, &fakeEC2{state: "running", ip: "2.2.2.2"})

	ip, err := InstancePublicIP(t.Context(), "i-123", "us-west-2")

	require.NoError(t, err)
	assert.Equal(t, "2.2.2.2", ip)
}

func TestInstancePublicIPWithoutAnAddress(t *testing.T) {
	startFakeAWS(t, &fakeEC2{state: "stopped"})

	_, err := InstancePublicIP(t.Context(), "i-123", "us-west-2")

	assert.ErrorIs(t, err, ErrNoPublicIP)
}

func TestInstanceState(t *testing.T) {
	startFakeAWS(t, &fakeEC2{state: "stopping"})

	state, err := InstanceState(t.Context(), "i-123", "us-west-2")

	require.NoError(t, err)
	assert.Equal(t, "stopping", state)
}

func TestInstanceErrors(t *testing.T) {
	t.Run("without an instance", func(t *testing.T) {
		startFakeAWS(t, &fakeEC2{})

		_, err := InstanceState(t.Context(), "i-123", "us-west-2")

		assert.ErrorIs(t, err, ErrInstanceNotFound)
	})

	t.Run("without access", func(t *testing.T) {
		startFakeAWS(t, &fakeEC2{failOn: "DescribeInstances"})

		_, err := InstanceState(t.Context(), "i-123", "us-west-2")

		assert.ErrorContains(t, err, "UnauthorizedOperation")
	})
}

func TestStartInstanceReportsAFailedStart(t *testing.T) {
	startFakeAWS(t, &fakeEC2{state: "stopped", failOn: "StartInstances"})

	assert.ErrorContains(t, StartInstance(t.Context(), "i-123", "us-west-2"), "UnauthorizedOperation")
}

func TestStopInstanceReportsAFailedStop(t *testing.T) {
	startFakeAWS(t, &fakeEC2{state: "running", failOn: "StopInstances"})

	assert.ErrorContains(t, StopInstance(t.Context(), "i-123", "us-west-2"), "UnauthorizedOperation")
}
