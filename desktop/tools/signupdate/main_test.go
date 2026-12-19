package main

import "testing"

func TestKeyMatchesPublicListHandlesMultiKeyAndComments(t *testing.T) {
	list := []byte("# primary and rotated keys\n\nAAAkey1==\n  BBBkey2==  \n")
	if !keyMatchesPublicList("AAAkey1==", list) {
		t.Fatal("expected first key to match")
	}
	if !keyMatchesPublicList("BBBkey2==", list) {
		t.Fatal("expected second key to match")
	}
	if keyMatchesPublicList("# primary and rotated keys", list) {
		t.Fatal("comment line must not match")
	}
	if keyMatchesPublicList("CCCkey3==", list) {
		t.Fatal("unknown key must not match")
	}
}
