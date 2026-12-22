package main

import (
	"os"
	"testing"
)

// run gives 0 for a command and for the help, and 3 for what does not parse
func TestRun(t *testing.T) {
	was := os.Args
	t.Cleanup(func() { os.Args = was })
	stdout, stderr := os.Stdout, os.Stderr
	t.Cleanup(func() { os.Stdout, os.Stderr = stdout, stderr })
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = null.Close() })
	for _, c := range []struct {
		args []string
		want int
	}{
		{[]string{"version"}, 0},
		{[]string{"version", "-v"}, 0},
		{[]string{"--help"}, 0},
		{[]string{"nosuch"}, 3},
		{[]string{"version", "--nosuch"}, 3},
	} {
		os.Args = append([]string{"sidereal-lxd"}, c.args...)
		os.Stdout, os.Stderr = null, null
		got := run()
		os.Stdout, os.Stderr = stdout, stderr
		if got != c.want {
			t.Errorf("%v: got %d, want %d", c.args, got, c.want)
		}
	}
}
