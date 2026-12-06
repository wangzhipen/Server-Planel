package ai

import "testing"

func TestCleanCompletion(t *testing.T) {
	cases := []struct{ text, before, want string }{
		{"intln(x)\n", "\tfmt.Pr", "intln(x)"},
		{"fmt.Println(x)", "\tfmt.Pr", "intln(x)"},
		{"```go\nreturn x\n```", "func f() int {\n\t", "return x"},
		{"\treturn nil", "if err != nil {\n", "\treturn nil"},
	}
	for _, item := range cases {
		if got := cleanCompletion(item.text, item.before); got != item.want {
			t.Errorf("%q after %q: got %q want %q", item.text, item.before, got, item.want)
		}
	}
}
