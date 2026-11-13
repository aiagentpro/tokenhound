package cli

import (
	"bytes"
	"runtime/debug"
	"strings"
	"testing"
)

const wantDescription = "TokenHound finds leaked AI keys, verifies them safely and prices the exposure."

func TestRunHelpExitsZero(t *testing.T) {
	for _, args := range [][]string{{"--help"}, {"-h"}, {}} {
		var out, errOut bytes.Buffer
		if code := Run(args, &out, &errOut); code != ExitOK {
			t.Fatalf("Run(%q) = %d, want %d; stderr=%q", args, code, ExitOK, errOut.String())
		}
		if !strings.HasPrefix(out.String(), wantDescription+"\n") {
			t.Errorf("Run(%q) stdout does not start with the description: %q", args, out.String())
		}
		if !strings.Contains(out.String(), "Usage:\n  tokenhound [flags]") {
			t.Errorf("Run(%q) stdout missing usage text: %q", args, out.String())
		}
		if errOut.Len() != 0 {
			t.Errorf("Run(%q) stderr = %q, want empty", args, errOut.String())
		}
	}
}

func TestHelpShowsBuildMetadata(t *testing.T) {
	oldV, oldC, oldD := Version, Commit, Date
	t.Cleanup(func() { Version, Commit, Date = oldV, oldC, oldD })
	Version, Commit, Date = "1.2.3", "abc123", "2026-11-13T00:00:00Z"

	var out, errOut bytes.Buffer
	if code := Run([]string{"--help"}, &out, &errOut); code != ExitOK {
		t.Fatalf("Run(--help) = %d, want %d", code, ExitOK)
	}
	want := "Build: 1.2.3 (commit abc123, built 2026-11-13T00:00:00Z)"
	if !strings.Contains(out.String(), want) {
		t.Errorf("help output %q does not contain %q", out.String(), want)
	}
}

func TestResolveBuild(t *testing.T) {
	info := &debug.BuildInfo{
		Main: debug.Module{Version: "v0.1.0"},
		Settings: []debug.BuildSetting{
			{Key: "vcs.revision", Value: "deadbeef"},
			{Key: "vcs.time", Value: "2026-11-13T12:00:00Z"},
		},
	}
	tests := []struct {
		name                string
		v, c, d             string
		info                *debug.BuildInfo
		ok                  bool
		wantV, wantC, wantD string
	}{
		{"ldflags win", "1.0.0", "abc", "2026-01-01T00:00:00Z", info, true, "1.0.0", "abc", "2026-01-01T00:00:00Z"},
		{"fallback to build info", defaultVersion, defaultCommit, defaultDate, info, true, "v0.1.0", "deadbeef", "2026-11-13T12:00:00Z"},
		{"devel version kept as dev", defaultVersion, defaultCommit, defaultDate,
			&debug.BuildInfo{Main: debug.Module{Version: "(devel)"}}, true, defaultVersion, defaultCommit, defaultDate},
		{"no build info", defaultVersion, defaultCommit, defaultDate, nil, false, defaultVersion, defaultCommit, defaultDate},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v, c, d := resolveBuild(tt.v, tt.c, tt.d, tt.info, tt.ok)
			if v != tt.wantV || c != tt.wantC || d != tt.wantD {
				t.Errorf("resolveBuild = (%q, %q, %q), want (%q, %q, %q)", v, c, d, tt.wantV, tt.wantC, tt.wantD)
			}
		})
	}
}

func TestRunUnknownFlagIsUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"--no-such-flag"}, &out, &errOut); code != ExitUsage {
		t.Fatalf("Run(--no-such-flag) = %d, want %d", code, ExitUsage)
	}
	want := "Error: unknown flag: --no-such-flag\nRun 'tokenhound --help' for usage.\n"
	if errOut.String() != want {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
}

func TestRunUnexpectedArgIsUsageError(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run([]string{"bogus-verb"}, &out, &errOut); code != ExitUsage {
		t.Fatalf("Run(bogus-verb) = %d, want %d", code, ExitUsage)
	}
	want := "Error: unknown command \"bogus-verb\" for \"tokenhound\"\nRun 'tokenhound --help' for usage.\n"
	if errOut.String() != want {
		t.Errorf("stderr = %q, want %q", errOut.String(), want)
	}
	if out.Len() != 0 {
		t.Errorf("stdout = %q, want empty", out.String())
	}
}
