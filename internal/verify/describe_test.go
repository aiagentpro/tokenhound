package verify

import "testing"

func TestDescribe(t *testing.T) {
	reg := embeddedReg(t)
	for id, want := range map[string][2]string{
		"openai":       {"api.openai.com", "read-only GET call to api.openai.com (models)"},
		"huggingface":  {"huggingface.co", "read-only GET call to huggingface.co (whoami v2)"},
		"azure-openai": {"*.openai.azure.com", "read-only GET call to *.openai.azure.com (models)"},
		"aws":          {"bedrock.us-east-1.amazonaws.com", "read-only GET call to bedrock.us-east-1.amazonaws.com (foundation models)"},
		"openrouter":   {"openrouter.ai", "read-only GET call to openrouter.ai (key)"},
	} {
		p, ok := reg.Provider(id)
		if !ok {
			t.Fatalf("no provider %s", id)
		}
		host, note, ok := Describe(p)
		if !ok || host != want[0] || note != want[1] {
			t.Errorf("%s: %q %q %v", id, host, note, ok)
		}
	}
	p, _ := reg.Provider("cerebras")
	if _, _, ok := Describe(p); ok {
		t.Error("detect-only provider described")
	}
	if got := lastSegmentWords("https://h.example.com"); got != "" {
		t.Errorf("no path: %q", got)
	}
	if got := lastSegmentWords("http://h.example.com/a"); got != "" {
		t.Errorf("not https: %q", got)
	}
}
