package vmlab

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestManagedGuestSSHHostKeyRemainsPinnedWhileVMIsStopped(t *testing.T) {
	repo, ctx := testRepository(t)
	request := testCreateRequest()
	request.UserID = "owner"
	request.IPv4 = "10.77.0.70"
	const instanceID = "00000000-0000-4000-8000-000000000070"
	if _, _, err := repo.ReserveInstance(ctx, testInstance(instanceID, request), request); err != nil {
		t.Fatal(err)
	}
	_, publicKey, err := newSSHHostKey()
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceHostKey(ctx, instanceID, publicKey, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if err := repo.SetInstanceState(ctx, instanceID, StateStopped, "", time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	got, found, err := ManagedGuestSSHHostKey(ctx, repo.DB, request.IPv4)
	if err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatal("stopped VM lost its managed SSH host-key pin before the start verifier could use it")
	}
	want, _, _, _, err := ssh.ParseAuthorizedKey([]byte(publicKey))
	if err != nil {
		t.Fatal(err)
	}
	if string(got.Marshal()) != string(want.Marshal()) {
		t.Fatal("resolved stopped-VM host key differs from the pinned identity")
	}
}

func TestManagedGuestSSHHostKeyDoesNotUseAnotherAddressPin(t *testing.T) {
	repo, ctx := testRepository(t)
	if _, found, err := ManagedGuestSSHHostKey(ctx, repo.DB, "10.77.0.71"); err != nil || found {
		t.Fatalf("unknown guest address pin found=%v err=%v; want no pin", found, err)
	}
	if _, _, err := ManagedGuestSSHHostKey(ctx, repo.DB, " "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("empty guest address error=%v; want invalid input", err)
	}
}
