package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aiagentpro/tokenhound/internal/netx"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// TestNetxZeroDialsNoVerify proves NFR7: a --no-verify scan of a directory or of
// stdin makes no netx dial.
func TestNetxZeroDialsNoVerify(t *testing.T) {
	key, err := keygen.Key(embeddedRegistry(t), "openai", 3)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("OPENAI_API_KEY="+key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"dir", "stdin"} {
		t.Run(target, func(t *testing.T) {
			d := scanDeps(t)
			args := []string{"scan", dir, "--no-verify", "--format", "json", "--include-test-keys"}
			if target == "stdin" {
				d.stdin = strings.NewReader("OPENAI_API_KEY=" + key + "\n")
				args[1] = "-"
			}
			before := netx.Dials()
			r := runWith(t, d, args...)
			if r.code != ExitOK {
				t.Fatalf("code=%d stderr=%q", r.code, r.stderr)
			}
			if !strings.Contains(r.stdout, `"provider": "openai"`) && !strings.Contains(r.stdout, `"provider":"openai"`) {
				t.Fatalf("scan found no openai key:\n%s", r.stdout)
			}
			if got := netx.Dials(); got != before {
				t.Errorf("netx dialled %d times with --no-verify", got-before)
			}
		})
	}
}
