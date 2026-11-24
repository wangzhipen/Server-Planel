package web

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/hostcompare"
)

type groupCheckList []hostcompare.GroupCheck

func (l groupCheckList) Get(context.Context, string) (hostcompare.GroupCheck, error) {
	return hostcompare.GroupCheck{}, nil
}
func (l groupCheckList) List(context.Context) ([]hostcompare.GroupCheck, error) { return l, nil }
func (l groupCheckList) SetEnabled(context.Context, string, bool) (hostcompare.GroupCheck, error) {
	return hostcompare.GroupCheck{}, nil
}
func (l groupCheckList) SaveResult(context.Context, hostcompare.GroupCheck) error { return nil }

func TestGroupDriftItemsListOddHostsOfEnabledGroups(t *testing.T) {
	at := time.Now()
	outliers := []hostcompare.Outlier{{HostID: "h3", Name: "web03", Count: 2}}
	items, err := groupDriftItems(context.Background(), groupCheckList{
		{GroupID: "g1", Enabled: true, CheckedAt: &at, Outliers: outliers},
		{GroupID: "g2", Enabled: false, CheckedAt: &at, Outliers: outliers},
		{GroupID: "g3", Enabled: true, Outliers: outliers},
		{GroupID: "gone", Enabled: true, CheckedAt: &at, Outliers: outliers},
	}, func(_ context.Context, id string) string {
		if id == "gone" {
			return ""
		}
		return "web-" + id
	})
	if err != nil || len(items) != 1 {
		t.Fatalf("items = %+v %v", items, err)
	}
	item := items[0]
	if item.Group != duty.GroupWatching || item.Kind != duty.KindGroupDrift || item.Ref.HostID != "h3" || item.Params["group"] != "web-g1" || item.Params["count"] != "2" {
		t.Fatalf("item = %+v", item)
	}
	if item.Title != "web03 与分组 web-g1 的其他主机有 2 项不同 / web03 differs from the rest of group web-g1 in 2 entries" {
		t.Fatalf("title = %q", item.Title)
	}
}
