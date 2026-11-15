package audit

import (
	"context"
	"encoding/base64"
	"testing"
)

func TestRekeyKeepsTheChainVerifiable(t *testing.T) {
	ctx := context.Background()
	service, db := chainService(t)
	recordN(t, service, 7)
	oldKey := ChainKey(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	newKey := ChainKey(base64.StdEncoding.EncodeToString([]byte("fedcba9876543210fedcba9876543210")))
	sqlite := chainDialect{lock: nil}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	count, err := rekeyChain(ctx, tx, sqlite, oldKey, newKey)
	if err != nil || count != 7 {
		t.Fatalf("rekey: %d %v", count, err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if result := verify(t, service); result.Intact {
		t.Fatal("the old key must no longer verify")
	}
	service.SetChainKey(newKey)
	if result := verify(t, service); !result.Intact || result.Checked != 7 {
		t.Fatalf("new key: %+v", result)
	}
	recordN(t, service, 2)
	if result := verify(t, service); !result.Intact || result.Checked != 9 {
		t.Fatalf("records after the rotation: %+v", result)
	}
}

func TestRekeyRefusesABrokenChain(t *testing.T) {
	ctx := context.Background()
	service, db := chainService(t)
	recordN(t, service, 3)
	if _, err := db.Exec(`UPDATE audit_events SET message='edited' WHERE chain_seq=2`); err != nil {
		t.Fatal(err)
	}
	oldKey := ChainKey(base64.StdEncoding.EncodeToString([]byte("0123456789abcdef0123456789abcdef")))
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := rekeyChain(ctx, tx, chainDialect{}, oldKey, []byte("new")); err == nil {
		t.Fatal("a chain that does not verify must not be re-signed")
	}
	if _, err := rekeyChain(ctx, tx, chainDialect{}, nil, []byte("new")); err == nil {
		t.Fatal("keys are required")
	}
}
