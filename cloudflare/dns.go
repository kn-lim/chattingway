// Package cloudflare provides helpers for managing Cloudflare DNS records used by the chat bots.
package cloudflare

import (
	"context"
	"errors"
	"fmt"

	"github.com/cloudflare/cloudflare-go/v7"
	"github.com/cloudflare/cloudflare-go/v7/dns"
	"github.com/cloudflare/cloudflare-go/v7/option"
)

// ErrDNSRecordNotFound is returned when no A record matches the given name.
var ErrDNSRecordNotFound = errors.New("cloudflare: DNS record not found")

// DeleteDNSRecord finds and deletes the A record named recordName in the given zone.
// It returns ErrDNSRecordNotFound if no matching record exists, and an error if more than one is found.
func DeleteDNSRecord(ctx context.Context, apiToken, zoneID, recordName string) error {
	client := cloudflare.NewClient(option.WithAPIToken(apiToken))

	records, err := listARecords(ctx, client, zoneID, recordName)
	if err != nil {
		return err
	}

	if len(records) == 0 {
		return fmt.Errorf("%w: %s", ErrDNSRecordNotFound, recordName)
	} else if len(records) > 1 {
		return fmt.Errorf("cloudflare: found multiple A records for %s", recordName)
	}

	_, err = client.DNS.Records.Delete(ctx, records[0].ID, dns.RecordDeleteParams{
		ZoneID: cloudflare.F(zoneID),
	})
	if err != nil {
		return fmt.Errorf("cloudflare: delete record: %w", err)
	}

	return nil
}

// UpsertDNSRecord points the unproxied A record named recordName in the given zone to ipAddress with an automatic TTL.
// It creates the record if none exists.
// If more than one exists, it replaces them all with a single record.
func UpsertDNSRecord(ctx context.Context, apiToken, zoneID, recordName, ipAddress string) error {
	client := cloudflare.NewClient(option.WithAPIToken(apiToken))

	records, err := listARecords(ctx, client, zoneID, recordName)
	if err != nil {
		return err
	}

	body := dns.ARecordParam{
		Type:    cloudflare.F(dns.ARecordTypeA),
		Name:    cloudflare.F(recordName),
		Content: cloudflare.F(ipAddress),
		Proxied: cloudflare.F(false),
		TTL:     cloudflare.F(dns.TTL(1)),
	}

	if len(records) == 1 {
		_, err = client.DNS.Records.Update(ctx, records[0].ID, dns.RecordUpdateParams{
			ZoneID: cloudflare.F(zoneID),
			Body:   body,
		})
		if err != nil {
			return fmt.Errorf("cloudflare: update record: %w", err)
		}

		return nil
	}

	for _, record := range records {
		_, err = client.DNS.Records.Delete(ctx, record.ID, dns.RecordDeleteParams{
			ZoneID: cloudflare.F(zoneID),
		})
		if err != nil {
			return fmt.Errorf("cloudflare: delete record: %w", err)
		}
	}

	_, err = client.DNS.Records.New(ctx, dns.RecordNewParams{
		ZoneID: cloudflare.F(zoneID),
		Body:   body,
	})
	if err != nil {
		return fmt.Errorf("cloudflare: create record: %w", err)
	}

	return nil
}

// listARecords returns the A records named recordName in the given zone.
func listARecords(ctx context.Context, client *cloudflare.Client, zoneID, recordName string) ([]dns.RecordResponse, error) {
	page, err := client.DNS.Records.List(ctx, dns.RecordListParams{
		ZoneID: cloudflare.F(zoneID),
		Name: cloudflare.F(dns.RecordListParamsName{
			Exact: cloudflare.F(recordName),
		}),
		Type: cloudflare.F(dns.RecordListParamsTypeA),
	})
	if err != nil {
		return nil, fmt.Errorf("cloudflare: list records: %w", err)
	}

	return page.Result, nil
}
