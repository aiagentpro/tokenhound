package githook

import (
	"bytes"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/gitx/gitxtest"
)

var update = flag.Bool("update", false, "rewrite the golden files")

func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	p := filepath.Join("testdata", name)
	if *update {
		if err := os.WriteFile(p, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("missing %s; run go test ./internal/githook/ -update", p)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s mismatch\n got: %q\nwant: %q", p, got, want)
	}
}

func lines(ls []string) []byte { return []byte(strings.Join(ls, "\n") + "\n") }

// newRepo returns a fake repository layout in a temp dir (no git needed).
func newRepo(t *testing.T) Repo {
	t.Helper()
	top := t.TempDir()
	if err := os.MkdirAll(filepath.Join(top, ".git", "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	return Repo{TopLevel: top, CommonDir: filepath.Join(top, ".git")}
}

func write(t *testing.T, p, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, p string) []byte {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestScripts(t *testing.T) {
	for _, tg := range Targets {
		s := Script(tg)
		golden(t, "script-"+string(tg)+".sh.golden", s)
		if !bytes.HasPrefix(s, []byte("#!/bin/sh\n"+Marker+"\n")) || bytes.Contains(s, []byte("\r")) {
			t.Errorf("%s: bad header or CRLF", tg)
		}
		for _, c := range s {
			if c >= 0x80 {
				t.Errorf("%s: non-ASCII byte", tg)
				break
			}
		}
		if !bytes.Equal(s, Script(tg)) || !managed(s) {
			t.Errorf("%s: not deterministic or not managed", tg)
		}
	}
	if managed([]byte("#!/bin/sh\necho hi\n# tokenhound-managed v1\n")) || managed([]byte("one line")) {
		t.Error("foreign script counted as managed")
	}
}

func TestInstallOutputs(t *testing.T) {
	for _, tg := range Targets {
		t.Run(string(tg), func(t *testing.T) {
			r := newRepo(t)
			hook := filepath.Join(r.CommonDir, "hooks", string(tg))

			// Fresh install.
			res, err := Install(r, tg)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "install-fresh-"+string(tg)+".golden", lines(InstallLines(res)))
			fi, err := os.Stat(hook)
			if err != nil || !bytes.Equal(read(t, hook), Script(tg)) {
				t.Fatalf("hook not written: %v", err)
			}
			if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o755 {
				t.Errorf("mode = %v", fi.Mode())
			}

			// Reinstall: nothing written.
			before, _ := os.Stat(hook)
			res, err = Install(r, tg)
			if err != nil || !res.AlreadyInstalled || len(res.Changes) != 0 {
				t.Fatalf("reinstall = %+v %v", res, err)
			}
			golden(t, "install-already-"+string(tg)+".golden", lines(InstallLines(res)))
			if after, _ := os.Stat(hook); !after.ModTime().Equal(before.ModTime()) {
				t.Error("reinstall rewrote the hook")
			}

			// Stale managed hook: rewritten.
			write(t, hook, "#!/bin/sh\n"+Marker+"\nexec tokenhound scan\n", 0o755)
			res, err = Install(r, tg)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "install-updated-"+string(tg)+".golden", lines(InstallLines(res)))
			if !bytes.Equal(read(t, hook), Script(tg)) {
				t.Error("stale hook not rewritten")
			}

			// The fail-open hook of earlier releases (same marker): rewritten to the
			// fail-closed script.
			write(t, hook, string(read(t, filepath.Join("testdata", "fail-open-v1-"+string(tg)+".sh"))), 0o755)
			res, err = Install(r, tg)
			if err != nil || len(res.Changes) != 1 || res.Changes[0].Kind != Updated || !res.Changes[0].Outdated {
				t.Fatalf("fail-open hook: %+v %v", res, err)
			}
			if l := InstallLines(res); len(l) != 3 || !strings.HasPrefix(l[1], "The earlier hook let the "+tg.event()+" through") {
				t.Errorf("outdated install lines %q", l)
			}
			if !bytes.Equal(read(t, hook), Script(tg)) {
				t.Error("fail-open hook not rewritten")
			}

			// Uninstall, then uninstall again.
			res, err = Uninstall(r, tg)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "uninstall-"+string(tg)+".golden", lines(UninstallLines(res)))
			if _, err := os.Lstat(hook); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("hook still there: %v", err)
			}
			res, err = Uninstall(r, tg)
			if err != nil || !res.NotInstalled {
				t.Fatalf("second uninstall = %+v %v", res, err)
			}
			golden(t, "uninstall-absent-"+string(tg)+".golden", lines(UninstallLines(res)))
		})
	}
}

func TestChainAndRestore(t *testing.T) {
	for _, tg := range Targets {
		t.Run(string(tg), func(t *testing.T) {
			r := newRepo(t)
			hook := filepath.Join(r.CommonDir, "hooks", string(tg))
			chained := hook + ChainedSuffix
			original := "#!/bin/sh\r\n# my own hook\r\nexit 0\r\n\x00tail"
			write(t, hook, original, 0o750)
			res, err := Install(r, tg)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "install-chained-"+string(tg)+".golden", lines(InstallLines(res)))
			if string(read(t, chained)) != original || !bytes.Equal(read(t, hook), Script(tg)) {
				t.Fatal("hook not chained")
			}
			// Updating a chained install says the hook still runs first.
			write(t, hook, "#!/bin/sh\n"+Marker+"\n", 0o755)
			if res, err = Install(r, tg); err != nil || len(res.Changes) != 1 || !res.Changes[0].Chained {
				t.Errorf("update with chained = %+v %v", res, err)
			}
			// A foreign hook in the uninstall slot is not touched.
			res, err = Uninstall(r, tg)
			if err != nil {
				t.Fatal(err)
			}
			golden(t, "uninstall-restore-"+string(tg)+".golden", lines(UninstallLines(res)))
			if string(read(t, hook)) != original {
				t.Error("original not restored byte for byte")
			}
			if fi, _ := os.Stat(hook); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o750 {
				t.Errorf("restored mode = %v", fi.Mode())
			}
			if _, err := os.Lstat(chained); !errors.Is(err, os.ErrNotExist) {
				t.Error("chained file left behind")
			}
			// Uninstall with a foreign hook: Not installed, untouched.
			if res, err = Uninstall(r, tg); err != nil || !res.NotInstalled || string(read(t, hook)) != original {
				t.Errorf("foreign uninstall = %+v %v", res, err)
			}
		})
	}
}

func TestChainedSlotTaken(t *testing.T) {
	r := newRepo(t)
	hook := filepath.Join(r.CommonDir, "hooks", "pre-commit")
	write(t, hook, "#!/bin/sh\nexit 0\n", 0o755)
	write(t, hook+ChainedSuffix, "#!/bin/sh\nexit 1\n", 0o755)
	_, err := Install(r, PreCommit)
	var taken *ChainedTakenError
	if !errors.As(err, &taken) {
		t.Fatalf("err = %v", err)
	}
	golden(t, "install-chained-taken.golden", []byte(ChainedTakenLine(taken)+"\n"))
	if string(read(t, hook)) != "#!/bin/sh\nexit 0\n" || string(read(t, hook+ChainedSuffix)) != "#!/bin/sh\nexit 1\n" {
		t.Error("files changed")
	}
}

func TestManagers(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T, top string)
		hooksPath string
	}{
		{"husky-dir", func(t *testing.T, top string) { write(t, filepath.Join(top, ".husky", "x"), "", 0o644) }, ""},
		{"husky-path", func(*testing.T, string) {}, ".husky/_"},
		{"husky-path-v4", func(*testing.T, string) {}, ".husky"},
		{"lefthook", func(t *testing.T, top string) { write(t, filepath.Join(top, "lefthook.yml"), "", 0o644) }, ""},
		{"lefthook-dot", func(t *testing.T, top string) { write(t, filepath.Join(top, ".lefthook.yml"), "", 0o644) }, ""},
		{"lefthook-yaml", func(t *testing.T, top string) { write(t, filepath.Join(top, "lefthook.yaml"), "", 0o644) }, ""},
		{"lefthook-dot-yaml", func(t *testing.T, top string) { write(t, filepath.Join(top, ".lefthook.yaml"), "", 0o644) }, ""},
		{"lefthook-toml", func(t *testing.T, top string) { write(t, filepath.Join(top, "lefthook.toml"), "", 0o644) }, ""},
		{"lefthook-config-json", func(t *testing.T, top string) {
			write(t, filepath.Join(top, ".config", "lefthook.json"), "", 0o644)
		}, ""},
		{"lefthook-config-yml", func(t *testing.T, top string) {
			write(t, filepath.Join(top, ".config", "lefthook.yml"), "", 0o644)
		}, ""},
		{"pre-commit", func(t *testing.T, top string) { write(t, filepath.Join(top, ".pre-commit-config.yaml"), "", 0o644) }, ""},
		{"hooks-path", func(*testing.T, string) {}, "/opt/hooks/"},
		{"hooks-path-unprintable", func(*testing.T, string) {}, "/opt/h\tooks"},
		// Husky wins over lefthook, lefthook over pre-commit, both over hooksPath.
		{"order", func(t *testing.T, top string) {
			write(t, filepath.Join(top, "lefthook.yml"), "", 0o644)
			write(t, filepath.Join(top, ".pre-commit-config.yaml"), "", 0o644)
		}, "/opt/hooks"},
	}
	for _, tt := range tests {
		for _, tg := range Targets {
			t.Run(tt.name+"/"+string(tg), func(t *testing.T) {
				r := newRepo(t)
				r.HooksPath = tt.hooksPath
				tt.setup(t, r.TopLevel)
				res, err := Install(r, tg)
				if err != nil || res.Manager == nil {
					t.Fatalf("install = %+v %v", res, err)
				}
				golden(t, "manager-"+tt.name+"-"+string(tg)+".golden", lines(InstallLines(res)))
				entries, _ := os.ReadDir(filepath.Join(r.CommonDir, "hooks"))
				if len(entries) != 0 {
					t.Errorf("hooks dir written: %v", entries)
				}
			})
		}
	}
	// Every config name lefthook accepts is detected.
	for _, f := range lefthookFiles {
		r := newRepo(t)
		write(t, filepath.Join(r.TopLevel, filepath.FromSlash(f)), "", 0o644)
		if m := Detect(r.TopLevel, "", PreCommit); m == nil || m.Name != NameLefthook {
			t.Errorf("%s: not detected as lefthook: %+v", f, m)
		}
	}
	if huskyPath("") || huskyPath("hooks/husky") || !huskyPath("a/.husky/_") {
		t.Error("huskyPath")
	}
}

func TestLinkedWorktreeDisplay(t *testing.T) {
	common := filepath.Join(t.TempDir(), "main", ".git")
	r := Repo{TopLevel: t.TempDir(), CommonDir: common}
	res, err := Install(r, PrePush)
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.ToSlash(filepath.Join(common, "hooks", "pre-push"))
	if res.Hook != want || !bytes.Equal(read(t, filepath.Join(common, "hooks", "pre-push")), Script(PrePush)) {
		t.Errorf("hook = %q, want %q", res.Hook, want)
	}
}

// TestChainRollback: when the managed hook cannot be written after the move, the
// user's hook goes back under its own name.
func TestChainRollback(t *testing.T) {
	r := newRepo(t)
	hook := filepath.Join(r.CommonDir, "hooks", "pre-commit")
	write(t, hook, "#!/bin/sh\nexit 0\n", 0o755)
	failWrite = func() error { return ErrWrite }
	t.Cleanup(func() { failWrite = nil })
	res, err := Install(r, PreCommit)
	if !errors.Is(err, ErrWrite) || len(res.Changes) != 0 {
		t.Fatalf("install = %+v %v", res, err)
	}
	if string(read(t, hook)) != "#!/bin/sh\nexit 0\n" {
		t.Error("the user's hook was not moved back")
	}
	if _, err := os.Lstat(hook + ChainedSuffix); !errors.Is(err, os.ErrNotExist) {
		t.Error("the chained file was left behind")
	}
}

// TestUninstallRestoresNonRegular: a directory or symlink Install chained is moved
// back on uninstall.
func TestUninstallRestoresNonRegular(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	for _, kind := range []string{"dir", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			r := newRepo(t)
			hook := filepath.Join(r.CommonDir, "hooks", "pre-commit")
			target := filepath.Join(r.TopLevel, "real-hook")
			write(t, target, "#!/bin/sh\nexit 0\n", 0o755)
			if kind == "dir" {
				write(t, filepath.Join(hook, "inside"), "x", 0o644)
			} else if err := os.Symlink(target, hook); err != nil {
				t.Fatal(err)
			}
			if _, err := Install(r, PreCommit); err != nil {
				t.Fatal(err)
			}
			res, err := Uninstall(r, PreCommit)
			if err != nil || len(res.Changes) != 2 || res.Changes[1].Kind != Restored {
				t.Fatalf("uninstall = %+v %v", res, err)
			}
			fi, err := os.Lstat(hook)
			switch {
			case err != nil:
				t.Fatal(err)
			case kind == "dir" && !fi.IsDir():
				t.Error("directory not restored")
			case kind == "symlink" && fi.Mode()&os.ModeSymlink == 0:
				t.Error("symlink not restored")
			}
			if _, err := os.Lstat(hook + ChainedSuffix); !errors.Is(err, os.ErrNotExist) {
				t.Error("chained path left behind")
			}
		})
	}
}

func TestWriteFailures(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs POSIX permissions and a non-root user")
	}
	r := newRepo(t)
	hooks := filepath.Join(r.CommonDir, "hooks")
	if err := os.Chmod(hooks, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hooks, 0o755) })
	if _, err := Install(r, PreCommit); !errors.Is(err, ErrWrite) {
		t.Errorf("read-only hooks dir: %v", err)
	}
}

// TestSnippetsInDocs: every snippet the installer prints appears verbatim in its
// docs/hooks page, so the docs and the binary never drift.
func TestSnippetsInDocs(t *testing.T) {
	docs := map[string]func(Target) string{
		"husky.md":      HuskySnippet,
		"lefthook.md":   LefthookSnippet,
		"pre-commit.md": PreCommitSnippet,
		"git.md":        HooksPathSnippet,
	}
	for file, snippet := range docs {
		page := strings.ReplaceAll(string(read(t, filepath.Join("..", "..", "docs", "hooks", file))), "\r\n", "\n")
		for _, tg := range Targets {
			if !strings.Contains(page, "\n"+snippet(tg)) {
				t.Errorf("docs/hooks/%s lacks the %s snippet:\n%s", file, tg, snippet(tg))
			}
		}
	}
}

// TestManifest: .pre-commit-hooks.yaml offers exactly the two hooks, with fixed
// arguments only.
func TestManifest(t *testing.T) {
	got := string(read(t, filepath.Join("..", "..", ".pre-commit-hooks.yaml")))
	for _, want := range []string{
		"- id: tokenhound\n", "entry: tokenhound scan --staged\n", "stages: [pre-commit]\n",
		"- id: tokenhound-pre-push\n", "entry: tokenhound scan --pre-push\n", "stages: [pre-push]\n",
		"always_run: true\n", "pass_filenames: false\n", "language: golang\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf(".pre-commit-hooks.yaml lacks %q", want)
		}
	}
	if strings.Count(got, "- id: ") != 2 {
		t.Error(".pre-commit-hooks.yaml must offer exactly two hooks")
	}
}

// TestScriptBehavior runs the generated scripts under sh (also with a recorded
// program): the chained hook runs
// first with the same arguments and stdin, its failure fails the hook, and a missing
// tokenhound blocks with two lines (exit 1) unless TOKENHOUND_HOOK_MISSING=allow,
// which warns and exits 0.
func TestScriptBehavior(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not installed")
	}
	for _, tg := range Targets {
		t.Run(string(tg), func(t *testing.T) {
			dir := t.TempDir()
			hook := filepath.Join(dir, string(tg))
			write(t, hook, string(Script(tg)), 0o755)
			bin := filepath.Join(dir, "bin")
			log := filepath.Join(dir, "log")
			// A fake tokenhound records its arguments and stdin.
			write(t, filepath.Join(bin, "tokenhound"), "#!/bin/sh\necho \"tokenhound $*\" >>\""+log+"\"\ncat >>\""+log+"\"\nexit 3\n", 0o755)
			env := []string{"PATH=" + bin + string(os.PathListSeparator) + filepath.Dir(sh)}
			input := "" // git gives a pre-commit hook no input
			if tg == PrePush {
				input = "refs/heads/a 1 refs/heads/a 2\n"
			}

			r := gitxtest.Exec(t, dir, env, input, sh, hook, "origin", "url")
			if r.Code != 3 {
				t.Errorf("exit = %d, want tokenhound's 3", r.Code)
			}
			wantLog := "tokenhound " + strings.TrimPrefix(tg.Command(), "tokenhound ") + "\n"
			wantLog += input
			if got := string(read(t, log)); got != wantLog {
				t.Errorf("log = %q, want %q", got, wantLog)
			}

			// A chained hook runs first with the same args (and stdin); its failure stops.
			_ = os.Remove(log)
			write(t, hook+ChainedSuffix, "#!/bin/sh\necho \"chained $*\" >>\""+log+"\"\ncat >>\""+log+"\"\nexit 5\n", 0o755)
			r = gitxtest.Exec(t, dir, env, input, sh, hook, "origin", "url")
			chainLog := "chained origin url\n" + input
			if r.Code != 5 || string(read(t, log)) != chainLog {
				t.Errorf("chained fail: exit %d log %q", r.Code, read(t, log))
			}
			_ = os.Remove(log)
			write(t, hook+ChainedSuffix, "#!/bin/sh\necho \"chained $*\" >>\""+log+"\"\ncat >>\""+log+"\"\nexit 0\n", 0o755)
			r = gitxtest.Exec(t, dir, env, input, sh, hook, "origin", "url")
			if r.Code != 3 || string(read(t, log)) != chainLog+wantLog {
				t.Errorf("chained ok: exit %d log %q", r.Code, read(t, log))
			}

			// No tokenhound on PATH: blocked (exit 1) with two lines naming the fix.
			empty := filepath.Join(dir, "empty")
			if err := os.MkdirAll(empty, 0o755); err != nil {
				t.Fatal(err)
			}
			_ = os.Remove(hook + ChainedSuffix)
			noBin := []string{"PATH=" + empty + string(os.PathListSeparator) + filepath.Dir(sh)}
			r = gitxtest.Exec(t, dir, noBin, input, sh, hook)
			want := "tokenhound not found on PATH: " + tg.event() + " blocked, no " + string(tg) + " scan ran.\n" +
				"Install TokenHound (https://github.com/aiagentpro/tokenhound#install), or skip the hook once with git " +
				tg.event() + " --no-verify.\n"
			if r.Code != 1 || r.Stderr != want || r.Stdout != "" {
				t.Errorf("missing binary: exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
			}
			// Any other TOKENHOUND_HOOK_MISSING value still blocks.
			r = gitxtest.Exec(t, dir, append(noBin, "TOKENHOUND_HOOK_MISSING=yes"), input, sh, hook)
			if r.Code != 1 || r.Stderr != want {
				t.Errorf("missing binary, other opt-out value: exit %d stderr %q", r.Code, r.Stderr)
			}
			// TOKENHOUND_HOOK_MISSING=allow: one warning line, exit 0.
			r = gitxtest.Exec(t, dir, append(noBin, "TOKENHOUND_HOOK_MISSING=allow"), input, sh, hook)
			want = "Warning: tokenhound not found on PATH: " + string(tg) + " scan skipped (TOKENHOUND_HOOK_MISSING=allow).\n"
			if r.Code != 0 || r.Stderr != want || r.Stdout != "" {
				t.Errorf("missing binary: exit %d stdout %q stderr %q", r.Code, r.Stdout, r.Stderr)
			}

			// A recorded program (the tokenhound that ran hook install) runs when PATH
			// lacks tokenhound, as from a GUI git client.
			recorded := filepath.Join(dir, "installed dir", "it's", "tokenhound")
			write(t, recorded, "#!/bin/sh\necho \"recorded $*\" >>\""+log+"\"\ncat >>\""+log+"\"\nexit 4\n", 0o755)
			write(t, hook, string(ScriptFor(tg, recorded)), 0o755)
			_ = os.Remove(log)
			r = gitxtest.Exec(t, dir, noBin, input, sh, hook)
			wantRecorded := "recorded " + strings.TrimPrefix(tg.Command(), "tokenhound ") + "\n" + input
			if r.Code != 4 || string(read(t, log)) != wantRecorded {
				t.Errorf("recorded program: exit %d log %q stderr %q", r.Code, read(t, log), r.Stderr)
			}
			// tokenhound on PATH still wins over the recorded program.
			_ = os.Remove(log)
			r = gitxtest.Exec(t, dir, env, input, sh, hook)
			if r.Code != 3 || string(read(t, log)) != wantLog {
				t.Errorf("PATH over recorded: exit %d log %q", r.Code, read(t, log))
			}
			// Neither on PATH nor at the recorded path: blocked.
			if err := os.Remove(recorded); err != nil {
				t.Fatal(err)
			}
			r = gitxtest.Exec(t, dir, noBin, input, sh, hook)
			blockedWant := "tokenhound not found on PATH: " + tg.event() + " blocked, no " + string(tg) + " scan ran.\n" +
				"Install TokenHound (https://github.com/aiagentpro/tokenhound#install), or skip the hook once with git " +
				tg.event() + " --no-verify.\n"
			if r.Code != 1 || r.Stderr != blockedWant {
				t.Errorf("recorded program gone: exit %d stderr %q", r.Code, r.Stderr)
			}
		})
	}
}

// TestLegacyHook: a v1 hook of an earlier release is TokenHound's (uninstall removes
// it) but outdated; the current script carries the v2 marker and records Program.
func TestLegacyHook(t *testing.T) {
	r := newRepo(t)
	hook := filepath.Join(r.CommonDir, "hooks", "pre-commit")
	write(t, hook, string(read(t, filepath.Join("testdata", "fail-open-v1-pre-commit.sh"))), 0o755)
	res, err := Uninstall(r, PreCommit)
	if err != nil || len(res.Changes) != 1 || res.Changes[0].Kind != Removed {
		t.Fatalf("uninstall v1: %+v %v", res, err)
	}
	if !strings.Contains(string(Script(PreCommit)), "\n# tokenhound-managed v2\n") {
		t.Error("the script is not v2")
	}
	r.Program = "/opt/homebrew/bin/tokenhound"
	if _, err := Install(r, PreCommit); err != nil {
		t.Fatal(err)
	}
	if got := string(read(t, hook)); !strings.Contains(got, "\ttokenhound='/opt/homebrew/bin/tokenhound'\n") {
		t.Errorf("program not recorded:\n%s", got)
	}
}
