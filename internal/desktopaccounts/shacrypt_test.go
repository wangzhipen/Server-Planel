package desktopaccounts

import "testing"

// Vectors from the SHA-crypt specification, cross-checked with openssl passwd.
func TestShaCryptVectors(t *testing.T) {
	cases := []struct {
		variant        shaVariant
		password, salt string
		rounds         int
		explicit       bool
		want           string
	}{
		{sha512Variant, "Hello world!", "saltstring", 5000, false, "$6$saltstring$svn8UoSVapNtMuq1ukKS4tPQd8iKwSMHWjl/O817G3uBnIFNjnQJuesI68u4OTLiBFdcbYEdFCoEOfaS35inz1"},
		{sha512Variant, "Hello world!", "saltstringsaltstring", 10000, true, "$6$rounds=10000$saltstringsaltst$OW1/O6BYHV6BcXZu8QVeXbDWra3Oeqh0sbHbbMCVNSnCM/UrjmM0Dp8vOuZeHBy/YTBmSK6H9qs/y3RnOaw5v."},
		{sha256Variant, "Hello world!", "saltstring", 5000, false, "$5$saltstring$5B8vYYiY.CVt1RlTTf8KbXBH3hsxY/GNooZaBBGWEc5"},
		{sha256Variant, "Hello world!", "saltstringsaltstring", 10000, true, "$5$rounds=10000$saltstringsaltst$3xv.VbSHBb41AL9AvLeujZkZRBAwqFMz2.opqey6IcA"},
	}
	for _, c := range cases {
		if got := shaCrypt(c.variant, []byte(c.password), []byte(c.salt), c.rounds, c.explicit); got != c.want {
			t.Errorf("got %s\nwant %s", got, c.want)
		}
		if match, ok := VerifyPassword(c.password, c.want); !match || !ok {
			t.Errorf("verify %s", c.want)
		}
		if match, _ := VerifyPassword("wrong", c.want); match {
			t.Errorf("wrong password accepted for %s", c.want)
		}
	}
	hash := HashPassword("s3cret-Pass")
	if match, ok := VerifyPassword("s3cret-Pass", hash); !match || !ok || len(hash) < 90 {
		t.Fatalf("round trip %s", hash)
	}
	if _, ok := VerifyPassword("x", "$y$j9T$abc$def"); ok {
		t.Fatal("yescrypt is not supported here")
	}
}
