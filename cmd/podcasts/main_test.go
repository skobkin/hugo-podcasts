package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestExitStatus(t *testing.T) {
	for name, tc := range map[string]struct {
		args   []string
		status int
		stderr string
	}{
		"no command":      {nil, 2, "Usage"},
		"help":            {[]string{"help"}, 0, "Usage"},
		"unknown command": {[]string{"upload"}, 2, `unknown command "upload"`},
		"unknown flag":    {[]string{"build", "--bucket", "x"}, 2, "bucket"},
		"extra argument":  {[]string{"build", "exampleSite"}, 2, `unexpected argument "exampleSite"`},
		"missing hugo":    {[]string{"build", "--site", t.TempDir(), "--hugo", "no-such-hugo"}, 1, "cannot find Hugo"},
		"nothing to verify": {
			[]string{"verify", "--site", t.TempDir()}, 1, "run prepare first",
		},
		"nothing to copy": {
			[]string{"copy-media", "--site", t.TempDir()}, 1, "run prepare first",
		},
	} {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if status := run(tc.args, &stdout, &stderr); status != tc.status {
				t.Errorf("status = %d, want %d\n%s", status, tc.status, &stderr)
			}
			if !strings.Contains(stderr.String(), tc.stderr) {
				t.Errorf("stderr does not mention %q:\n%s", tc.stderr, &stderr)
			}
		})
	}
}
