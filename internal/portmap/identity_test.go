package portmap

import (
	"bufio"
	"context"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"net"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func TestMappingRechecksPersistedCreatorAndClosesRevokedTCP(t *testing.T) {
	var dialed []string
	s := newService(t, greetServer(t), &dialed)
	var disabled atomic.Bool
	s.ResolveUser = func(_ context.Context, id string) (hosts.User, error) {
		if disabled.Load() {
			return hosts.User{}, hosts.ErrDenied
		}
		return hosts.User{ID: id, Role: "admin"}, nil
	}
	s.accessInterval = 20 * time.Millisecond
	if err := s.Start(); err != nil {
		t.Fatal(err)
	}
	actor := hosts.User{ID: "owner", Role: "admin"}
	rule, err := s.Create(actor, Input{HostID: "host-1", TargetHost: "localhost", TargetPort: 22, AllowFrom: []string{"127.0.0.1/32"}})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Delete(actor, rule.ID)
	connection, err := net.Dial("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(rule.ListenPort)))
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	connection.SetDeadline(time.Now().Add(2 * time.Second))
	reader := bufio.NewReader(connection)
	if _, err = reader.ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	disabled.Store(true)
	if data, err := reader.ReadString('\n'); err == nil || data != "" {
		t.Fatalf("revoked flow stayed open: %q %v", data, err)
	}
	if _, err = s.mappingUser(context.Background(), actor.ID); err == nil {
		t.Fatal("revoked identity accepted")
	}
	if s.List(actor)[0].Listening {
		t.Fatal("revoked rule remains advertised as listening")
	}
}
