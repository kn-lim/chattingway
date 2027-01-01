package counter_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kn-lim/chattingway/v3/counter"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	table  = "counters"
	region = "us-west-2"
	guild  = "guild"

	pizza  = `{"name":{"S":"pizza"},"count":{"N":"5"},"message":{"S":"{count} pizzas"}}`
	denied = `{"__type":"AccessDeniedException"}`
)

// request holds the parts of a DynamoDB request that the tests check.
type request struct {
	TableName                           string
	Key                                 map[string]map[string]string
	KeyConditionExpression              string
	UpdateExpression                    string
	ConditionExpression                 string
	ExpressionAttributeNames            map[string]string
	ExpressionAttributeValues           map[string]map[string]string
	ReturnValues                        string
	ReturnValuesOnConditionCheckFailure string
	ExclusiveStartKey                   map[string]map[string]string
}

// fakeDynamoDB gives its responses in order, and records the requests.
// A response with a "__type" is an error.
type fakeDynamoDB struct {
	responses []string
	requests  []request
}

func (f *fakeDynamoDB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req request
	_ = json.NewDecoder(r.Body).Decode(&req)
	f.requests = append(f.requests, req)

	response := f.responses[0]
	f.responses = f.responses[1:]

	var failure struct {
		Type string `json:"__type"`
	}
	_ = json.Unmarshal([]byte(response), &failure)
	w.Header().Set("Content-Type", "application/x-amz-json-1.0")
	if failure.Type != "" {
		w.WriteHeader(http.StatusBadRequest)
	}
	_, _ = io.WriteString(w, response)
}

func startFakeDynamoDB(t *testing.T, responses ...string) *fakeDynamoDB {
	t.Helper()

	fake := &fakeDynamoDB{responses: responses}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	t.Setenv("AWS_ENDPOINT_URL", server.URL)
	t.Setenv("AWS_ACCESS_KEY_ID", "test")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "test")

	return fake
}

func TestIncrement(t *testing.T) {
	fake := startFakeDynamoDB(t, `{"Attributes":`+pizza+`}`)

	c, err := counter.Increment(t.Context(), table, region, guild, "pizza", 0)

	require.NoError(t, err)
	assert.Equal(t, counter.Counter{Name: "pizza", Count: 5, Message: "{count} pizzas"}, c)

	sent := fake.requests[0]
	assert.Equal(t, table, sent.TableName)
	assert.Equal(t, map[string]map[string]string{"guild_id": {"S": guild}, "name": {"S": "pizza"}}, sent.Key)
	assert.Equal(t, "ADD #c :one SET last_incremented_at = :now", sent.UpdateExpression)
	assert.Equal(t, map[string]string{"#c": "count"}, sent.ExpressionAttributeNames)
	assert.Equal(t, "1", sent.ExpressionAttributeValues[":one"]["N"])
	assert.Equal(t, "ALL_NEW", sent.ReturnValues)
	assert.Empty(t, sent.ConditionExpression)
	assert.NotContains(t, sent.ExpressionAttributeValues, ":cutoff", "DynamoDB rejects a value that no expression uses")
}

func TestIncrementWithCooldown(t *testing.T) {
	fake := startFakeDynamoDB(t, `{"Attributes":`+pizza+`}`)

	_, err := counter.Increment(t.Context(), table, region, guild, "pizza", time.Minute)

	require.NoError(t, err)
	sent := fake.requests[0]
	assert.Equal(t, "attribute_not_exists(last_incremented_at) OR last_incremented_at < :cutoff", sent.ConditionExpression)
	assert.Equal(t, "ALL_OLD", sent.ReturnValuesOnConditionCheckFailure, "the time left comes from the old item")

	var now, cutoff int64
	_, _ = fmt.Sscan(sent.ExpressionAttributeValues[":now"]["N"], &now)
	_, _ = fmt.Sscan(sent.ExpressionAttributeValues[":cutoff"]["N"], &cutoff)
	assert.Equal(t, int64(60), now-cutoff)
}

func TestIncrementDuringCooldown(t *testing.T) {
	incremented := func(ago time.Duration) string {
		return fmt.Sprintf(`,"Item":{"last_incremented_at":{"N":"%d"}}`, time.Now().Add(-ago).Unix())
	}
	tests := map[string]struct {
		item string
		want time.Duration
	}{
		"reports the time left":                       {incremented(20 * time.Second), 40 * time.Second},
		"is never negative":                           {incremented(time.Hour), 0},
		"reports the full cooldown without an item":   {"", time.Minute},
		"reports the full cooldown for a broken item": {`,"Item":{"last_incremented_at":{"S":"?"}}`, time.Minute},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			startFakeDynamoDB(t, `{"__type":"ConditionalCheckFailedException"`+test.item+`}`)

			_, err := counter.Increment(t.Context(), table, region, guild, "pizza", time.Minute)

			var cooldown *counter.CooldownError
			require.ErrorAs(t, err, &cooldown)
			assert.InDelta(t, test.want, cooldown.Remaining, float64(2*time.Second))
		})
	}
}

func TestSet(t *testing.T) {
	// A new counter has no message
	fake := startFakeDynamoDB(t, `{"Attributes":{"name":{"S":"pizza"},"count":{"N":"7"}}}`)

	c, err := counter.Set(t.Context(), table, region, guild, "pizza", 7)

	require.NoError(t, err)
	assert.Equal(t, counter.Counter{Name: "pizza", Count: 7}, c)
	assert.Equal(t, "SET #c = :v", fake.requests[0].UpdateExpression)
	assert.Equal(t, map[string]string{"#c": "count"}, fake.requests[0].ExpressionAttributeNames)
	assert.Equal(t, "ALL_NEW", fake.requests[0].ReturnValues)
	assert.Equal(t, "7", fake.requests[0].ExpressionAttributeValues[":v"]["N"])
}

func TestSetMessage(t *testing.T) {
	fake := startFakeDynamoDB(t, `{"Attributes":`+pizza+`}`)

	c, err := counter.SetMessage(t.Context(), table, region, guild, "pizza", "{count} pizzas")

	require.NoError(t, err)
	assert.Equal(t, counter.Counter{Name: "pizza", Count: 5, Message: "{count} pizzas"}, c)
	assert.Equal(t, "SET #m = :m", fake.requests[0].UpdateExpression)
	assert.Equal(t, map[string]string{"#m": "message"}, fake.requests[0].ExpressionAttributeNames)
	assert.Equal(t, "ALL_NEW", fake.requests[0].ReturnValues)
	assert.Equal(t, "{count} pizzas", fake.requests[0].ExpressionAttributeValues[":m"]["S"])
}

func TestListReadsEveryPage(t *testing.T) {
	fake := startFakeDynamoDB(t,
		`{"Items":[`+pizza+`],"LastEvaluatedKey":{"guild_id":{"S":"guild"},"name":{"S":"pizza"}}}`,
		`{"Items":[{"name":{"S":"tacos"},"count":{"N":"2"}}]}`)

	counters, err := counter.List(t.Context(), table, region, guild)

	require.NoError(t, err)
	assert.Equal(t, []counter.Counter{{Name: "pizza", Count: 5, Message: "{count} pizzas"}, {Name: "tacos", Count: 2}}, counters)
	assert.Equal(t, "guild_id = :g", fake.requests[0].KeyConditionExpression)
	assert.Equal(t, guild, fake.requests[0].ExpressionAttributeValues[":g"]["S"])
	assert.Equal(t, "pizza", fake.requests[1].ExclusiveStartKey["name"]["S"])
}

func TestReturnsAPIErrors(t *testing.T) {
	calls := map[string]func() error{
		"Increment": func() error {
			_, err := counter.Increment(t.Context(), table, region, guild, "pizza", time.Minute)
			return err
		},
		"Set": func() error { _, err := counter.Set(t.Context(), table, region, guild, "pizza", 7); return err },
		"SetMessage": func() error {
			_, err := counter.SetMessage(t.Context(), table, region, guild, "pizza", "hi")
			return err
		},
		"List": func() error { _, err := counter.List(t.Context(), table, region, guild); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			startFakeDynamoDB(t, denied)

			assert.ErrorContains(t, call(), "AccessDeniedException")
		})
	}
}
