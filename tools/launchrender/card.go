package main

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/aiagentpro/tokenhound/internal/registry"
	"github.com/aiagentpro/tokenhound/tools/testkeys/keygen"
)

// The demo fixture of the share card: the README demo sandbox (scripts/demo-env.sh)
// seeded with generated test keys (AD-16, seed demoSeed) instead of real ones, and
// a ground truth that answers OpenAI and Groq live and Anthropic dead. The card is
// rendered by a benchmark build of tokenhound (verification answered from the ground
// truth, never the network) with --format card and the CardLabel caption: totals
// only, no repository name.
const demoSeed = 1

// demoKeys are the demo keys: the demo-env.sh variable, the detector and the ground
// truth answer.
var demoKeys = []struct{ env, detector, provider, status string }{
	{"DEMO_OPENAI_KEY", "openai.project-key", "openai", "live"},
	{"DEMO_ANTHROPIC_KEY", "anthropic.api-key", "anthropic", "dead"},
	{"DEMO_GROQ_KEY", "groq.api-key", "groq", "live"},
}

// CardLabel is drawn on the card under the wordmark, so the image itself says it is
// a demo.
const CardLabel = "Demo scan, generated test keys"

// CardFunc renders the share card under the repository root: the PNG and its alt
// text, or a message.
type CardFunc func(root string) (png []byte, alt string, msg string)

// demoCard runs the demo fixture scan and returns the card. Keys are generated in
// memory and written only to a temporary sandbox outside the repository, which is
// removed afterwards; no message carries a key or error text (AD-3).
func demoCard(root string) ([]byte, string, string) {
	reg, _, err := registry.Default()
	if err != nil {
		return nil, "", "the embedded registry is invalid; run make registry-test"
	}
	tmp, err := os.MkdirTemp("", "th-launch-card-")
	if err != nil {
		return nil, "", "card: cannot create a temporary directory"
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	env := os.Environ()
	type cred struct {
		SHA256   string `json:"credential_sha256"`
		Provider string `json:"provider"`
		Status   string `json:"status"`
	}
	truth := struct {
		SchemaVersion int    `json:"schema_version"`
		Credentials   []cred `json:"credentials"`
	}{SchemaVersion: 1}
	for _, k := range demoKeys {
		key, err := keygen.Key(reg, k.detector, demoSeed)
		if err != nil {
			return nil, "", "card: cannot generate the " + k.detector + " test key"
		}
		sum := sha256.Sum256([]byte(key))
		truth.Credentials = append(truth.Credentials, cred{hex.EncodeToString(sum[:]), k.provider, k.status})
		env = append(env, k.env+"="+key)
	}
	box := filepath.Join(tmp, "box")
	cmd := exec.Command("sh", filepath.Join(root, "scripts", "demo-env.sh"), box)
	cmd.Env = env
	if cmd.Run() != nil {
		return nil, "", "card: scripts/demo-env.sh could not build the demo sandbox"
	}
	truthPath := filepath.Join(tmp, "truth.json")
	data, _ := json.Marshal(truth)
	if os.WriteFile(truthPath, data, 0o600) != nil {
		return nil, "", "card: cannot write the ground truth"
	}
	goBin := os.Getenv("GO")
	if goBin == "" {
		goBin = "go"
	}
	bin := filepath.Join(tmp, "tokenhound")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	build := exec.Command(goBin, "build", "-tags", "benchmark", "-o", bin, "./cmd/tokenhound")
	build.Dir = root
	if build.Run() != nil {
		return nil, "", "card: go build -tags benchmark ./cmd/tokenhound failed"
	}
	home := filepath.Join(box, "home")
	out := filepath.Join(tmp, "card.png")
	env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + home,
		"USERPROFILE=" + home,
		"APPDATA=" + filepath.Join(home, "AppData", "Roaming"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"GIT_CONFIG_NOSYSTEM=1",
		"TOKENHOUND_BENCH_TRUTH=" + truthPath,
	}
	// The bare command scans the sandbox HOME's agent files and the project; report
	// then renders the saved Report as the card with its label. Exit 1 is the
	// fail_on result of the live keys.
	saved := filepath.Join(tmp, "report.json")
	var stderr bytes.Buffer
	for _, args := range [][]string{
		{"--include-test-keys", "--no-color", "--format", "json", "-o", saved},
		{"report", "--from", saved, "--no-color", "--format", "card", "-o", out, "--card-label", CardLabel},
	} {
		stderr.Reset()
		c := exec.Command(bin, args...)
		c.Dir = filepath.Join(box, "project")
		c.Env = env
		c.Stderr = &stderr
		err := c.Run()
		if ee, ok := err.(*exec.ExitError); err != nil && (!ok || ee.ExitCode() != 1) {
			return nil, "", "card: the demo scan failed"
		}
	}
	png, err := os.ReadFile(out)
	if err != nil {
		return nil, "", "card: the demo scan wrote no card"
	}
	alt := ""
	sc := bufio.NewScanner(&stderr)
	for sc.Scan() {
		if a, ok := strings.CutPrefix(sc.Text(), "Alt text: "); ok {
			alt = a
		}
	}
	if desc := pngDescription(png); alt == "" || desc != alt {
		return nil, "", "card: the card's alt text and its PNG description differ"
	}
	return png, alt, ""
}

// committedCard reads the committed card and its alt text from the PNG's tEXt
// Description chunk, without running the demo scan.
func committedCard(root string) ([]byte, string, string) {
	png, err := os.ReadFile(filepath.Join(root, cardFile))
	if err != nil {
		return nil, "", "cannot read " + cardFile + "; run make launch-render"
	}
	alt := pngDescription(png)
	if alt == "" {
		return nil, "", cardFile + ": no Description text chunk; run make launch-render"
	}
	return png, alt, ""
}

// pngDescription returns the text of the tEXt chunk with keyword Description, or "".
func pngDescription(b []byte) string {
	if !bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")) {
		return ""
	}
	for rest := b[8:]; len(rest) >= 12; {
		n := binary.BigEndian.Uint32(rest)
		if uint64(len(rest)) < 12+uint64(n) {
			return ""
		}
		if string(rest[4:8]) == "tEXt" {
			if text, ok := bytes.CutPrefix(rest[8:8+n], []byte("Description\x00")); ok {
				return string(text)
			}
		}
		rest = rest[12+n:]
	}
	return ""
}
