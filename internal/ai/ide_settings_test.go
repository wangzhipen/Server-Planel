package ai

import "testing"

func TestCleanIDESettings(t *testing.T) {
	clean, err := CleanIDESettings(IDESettings{
		Runs: []IDERun{{Name: " dev ", Command: " npm run dev ", Cwd: "./web/"}, {Name: "build", Command: "make\nmake test", Cwd: "."}},
		Env:  []IDEEnv{{Name: "PORT", Value: "3000"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if clean.Runs[0].Name != "dev" || clean.Runs[0].Command != "npm run dev" || clean.Runs[0].Cwd != "./web" && clean.Runs[0].Cwd != "web" {
		t.Fatalf("run not trimmed: %+v", clean.Runs[0])
	}
	if clean.Runs[1].Cwd != "" {
		t.Fatalf("root cwd = %q", clean.Runs[1].Cwd)
	}
	bad := []IDESettings{
		{Runs: []IDERun{{Name: "a", Command: "x"}, {Name: "A", Command: "y"}}},
		{Runs: []IDERun{{Name: "a", Command: ""}}},
		{Runs: []IDERun{{Name: "a", Command: "ls\x1b[2J"}}},
		{Runs: []IDERun{{Name: "a", Command: "ls", Cwd: "../etc"}}},
		{Runs: []IDERun{{Name: "a", Command: "ls", Cwd: "~/x"}}},
		{Env: []IDEEnv{{Name: "1X", Value: "v"}}},
		{Env: []IDEEnv{{Name: "X", Value: "a\nb"}}},
		{Env: []IDEEnv{{Name: "X"}, {Name: "X"}}},
	}
	for index, input := range bad {
		if _, err := CleanIDESettings(input); err == nil {
			t.Errorf("case %d accepted: %+v", index, input)
		}
	}
}
