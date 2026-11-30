//go:build windows

package main

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestPanelWatchTellsOnceAndAgainWhenItIsBack(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	watch := &panelWatch{}
	run := func(found string, times int) (told []string) {
		for range times {
			now = now.Add(watchEvery)
			if notice := watch.step(now, found); notice != nil {
				told = append(told, fmt.Sprintf("%s %s", notice.kind, notice.gone))
			}
		}
		return told
	}
	expect := func(got []string, want string) {
		t.Helper()
		if fmt.Sprint(got) != want {
			t.Fatalf("%v, not %s", got, want)
		}
	}
	// A restart or an update is not worth a notice.
	expect(run(watchUp, 3), "[]")
	expect(run(watchStopped, 5), "[]")
	expect(run(watchUp, 1), "[]")
	// Told after three minutes, once, and again when it is back.
	expect(run(watchSilent, 7), "[silent 3m0s]")
	expect(run(watchSilent, 100), "[]")
	expect(run(watchUp, 2), "[back 53m30s]")
	// Reminded while it stays away.
	expect(run(watchStopped, 7+720), "[stopped 3m0s stopped 6h3m0s]")
	expect(run(watchUp, 1), "[back 6h3m30s]")
	// This computer has no network: nothing to tell, and the time without it
	// does not count.
	expect(run(watchSilent, 5), "[]")
	expect(run(watchOffline, 100), "[]")
	expect(run(watchSilent, 6), "[]")
	expect(run(watchUp, 1), "[]")
	// Nor does the time asleep.
	expect(run(watchSilent, 2), "[]")
	now = now.Add(8 * time.Hour)
	expect(run(watchSilent, 6), "[]")
	expect(run(watchSilent, 1), "[silent 3m0s]")
	// Back after a sleep is still told.
	now = now.Add(8 * time.Hour)
	if told := run(watchUp, 1); len(told) != 1 {
		t.Fatal(told)
	}
}

func TestPanelWatchSaysWhatIsWrong(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusBadGateway) }))
	defer server.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + listener.Addr().String()
	listener.Close()
	for url, want := range map[string]string{server.URL: watchError, closed: watchStopped} {
		gateway, err := startGateway(&Panel{ID: "p-watch", URL: url}, 0)
		if err != nil {
			t.Fatal(err)
		}
		check := gateway.checkPanel()
		<-check.done
		online, _ := check.result["online"].(bool)
		if got := watchFound(online, "", check.err, true); got != want {
			t.Errorf("%s: %q, not %q (%v)", url, got, want, check.err)
		}
		gateway.close()
	}
	for _, c := range []struct {
		online    bool
		code      string
		err       error
		connected bool
		want      string
	}{
		{true, "", nil, false, watchUp},
		{false, "", errors.New("x"), false, watchOffline},
		{false, "certificate", errors.New("x"), true, watchCert},
		{false, "", errors.New("timeout"), true, watchSilent},
	} {
		if got := watchFound(c.online, c.code, c.err, c.connected); got != c.want {
			t.Errorf("%+v: %q", c, got)
		}
	}
	if !networkConnected() {
		t.Log("this computer says it has no network")
	}
}
