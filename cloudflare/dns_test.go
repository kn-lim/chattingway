package cloudflare_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kn-lim/chattingway/v3/cloudflare"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	zoneID     = "zone"
	recordName = "mc.example.com"
)

// fakeDNS holds the A records of one zone, by record ID.
type fakeDNS struct {
	records map[string]string
	nextID  int
	failOn  string
}

func (f *fakeDNS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method == f.failOn {
		w.WriteHeader(http.StatusForbidden)
		_, _ = fmt.Fprint(w, `{"success":false,"errors":[{"code":10000,"message":"Authentication error"}]}`)
		return
	}

	id := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/zones/"+zoneID+"/dns_records"), "/")
	var body struct {
		Name, Content, Type string
		Proxied             bool
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	query := r.URL.Query()
	validList := query.Get("name.exact") == recordName && query.Get("type") == "A"
	validRecord := body.Name == recordName && body.Type == "A" && !body.Proxied
	if r.Method == http.MethodGet && !validList || (r.Method == http.MethodPost || r.Method == http.MethodPut) && !validRecord {
		http.Error(w, "wrong record", http.StatusBadRequest)
		return
	}

	var result any = map[string]string{"id": id}
	switch r.Method {
	case http.MethodGet:
		list := []map[string]string{}
		for id, ip := range f.records {
			list = append(list, map[string]string{"id": id, "name": recordName, "type": "A", "content": ip})
		}
		result = list
	case http.MethodPost:
		f.nextID++
		f.records[fmt.Sprintf("new-%d", f.nextID)] = body.Content
	case http.MethodPut:
		f.records[id] = body.Content
	case http.MethodDelete:
		delete(f.records, id)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": result})
}

func startFakeDNS(t *testing.T, records map[string]string) *fakeDNS {
	t.Helper()

	fake := &fakeDNS{records: records}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)
	t.Setenv("CLOUDFLARE_BASE_URL", server.URL)

	return fake
}

func TestUpsertDNSRecord(t *testing.T) {
	tests := map[string]struct {
		before map[string]string
		after  map[string]string
	}{
		"creates a missing record":    {map[string]string{}, map[string]string{"new-1": "2.2.2.2"}},
		"updates the existing record": {map[string]string{"a": "1.1.1.1"}, map[string]string{"a": "2.2.2.2"}},
		"replaces duplicate records": {
			map[string]string{"a": "1.1.1.1", "b": "3.3.3.3"},
			map[string]string{"new-1": "2.2.2.2"},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			fake := startFakeDNS(t, test.before)

			err := cloudflare.UpsertDNSRecord(t.Context(), "token", zoneID, recordName, "2.2.2.2")

			require.NoError(t, err)
			assert.Equal(t, test.after, fake.records)
		})
	}
}

func TestUpsertDNSRecordReportsTheFailedStep(t *testing.T) {
	tests := map[string]struct {
		failOn  string
		records map[string]string
	}{
		"cloudflare: list records":  {http.MethodGet, map[string]string{}},
		"cloudflare: create record": {http.MethodPost, map[string]string{}},
		"cloudflare: update record": {http.MethodPut, map[string]string{"a": "1.1.1.1"}},
		"cloudflare: delete record": {http.MethodDelete, map[string]string{"a": "1.1.1.1", "b": "3.3.3.3"}},
	}
	for message, test := range tests {
		t.Run(message, func(t *testing.T) {
			fake := startFakeDNS(t, test.records)
			fake.failOn = test.failOn

			err := cloudflare.UpsertDNSRecord(t.Context(), "token", zoneID, recordName, "2.2.2.2")

			assert.ErrorContains(t, err, message)
		})
	}
}

func TestDeleteDNSRecord(t *testing.T) {
	t.Run("deletes the record", func(t *testing.T) {
		fake := startFakeDNS(t, map[string]string{"a": "1.1.1.1"})

		require.NoError(t, cloudflare.DeleteDNSRecord(t.Context(), "token", zoneID, recordName))
		assert.Empty(t, fake.records)
	})

	t.Run("reports a missing record", func(t *testing.T) {
		startFakeDNS(t, map[string]string{})

		err := cloudflare.DeleteDNSRecord(t.Context(), "token", zoneID, recordName)

		require.ErrorIs(t, err, cloudflare.ErrDNSRecordNotFound)
		assert.EqualError(t, err, "cloudflare: DNS record not found: mc.example.com")
	})

	t.Run("does not delete duplicate records", func(t *testing.T) {
		fake := startFakeDNS(t, map[string]string{"a": "1.1.1.1", "b": "3.3.3.3"})

		err := cloudflare.DeleteDNSRecord(t.Context(), "token", zoneID, recordName)

		require.ErrorContains(t, err, "multiple A records")
		assert.NotErrorIs(t, err, cloudflare.ErrDNSRecordNotFound)
		assert.Len(t, fake.records, 2)
	})
}
