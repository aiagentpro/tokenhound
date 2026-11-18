package config_test

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/aiagentpro/tokenhound/pkg/config"
	tokenhound "github.com/aiagentpro/tokenhound/pkg/tokenhound"
)

// ExampleLoad resolves the configuration of a project into tokenhound.Options. The
// project tokenhound.yaml may tighten fail_on but cannot set the network: that value
// is dropped with an untrusted_config_key warning. The example passes an empty
// environment and no user config directory, so nothing outside the project is read.
func ExampleLoad() {
	root, err := os.MkdirTemp("", "tokenhound-config-example-*")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer func() { _ = os.RemoveAll(root) }()
	project := "fail_on:\n  status: [live, unknown]\nnetwork:\n  https_proxy: https://proxy.example:8443\n"
	if err := os.WriteFile(filepath.Join(root, config.ProjectFile), []byte(project), 0o600); err != nil {
		fmt.Println(err)
		return
	}

	opts, err := config.Load(config.Input{
		Root:          root,
		LookupEnv:     func(string) (string, bool) { return "", false },
		UserConfigDir: func() (string, error) { return "", os.ErrNotExist },
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	// Sources and run settings are left for the caller.
	opts.Sources = []tokenhound.Source{tokenhound.Path(root)}

	fmt.Println("fail on:", opts.FailOn.Statuses)
	fmt.Println("verify concurrency:", opts.Verify.MaxConcurrency, "timeout:", opts.Verify.Timeout)
	fmt.Println("proxy set:", opts.Network.HTTPSProxy != "")
	for _, w := range opts.Warnings {
		fmt.Println("warning:", w.Code)
	}
	// Output:
	// fail on: [live unknown]
	// verify concurrency: 8 timeout: 10s
	// proxy set: false
	// warning: untrusted_config_key
}
