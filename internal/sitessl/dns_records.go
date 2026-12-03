package sitessl

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
)

// RecordClient edits the records of a provider account's zones (the DNS
// page and DDNS); dnsprovider.Client is one.
type RecordClient interface {
	Zones(ctx context.Context) ([]string, error)
	Records(ctx context.Context, zone string) ([]dnsprovider.DNSRecord, error)
	SaveRecord(ctx context.Context, zone string, record dnsprovider.DNSRecord) (string, error)
	DeleteRecord(ctx context.Context, zone, id string) error
}

// DNSRecordClient opens a stored account for record editing.
func (s *Service) DNSRecordClient(ctx context.Context, account string) (RecordClient, error) {
	client, err := s.accountClient(ctx, account)
	if err != nil {
		return nil, err
	}
	records, ok := client.(RecordClient)
	if !ok {
		return nil, ErrUnavailable
	}
	return records, nil
}
