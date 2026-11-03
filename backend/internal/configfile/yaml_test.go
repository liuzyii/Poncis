package configfile

import "testing"

func TestDecodeYAML(t *testing.T) {
	type settings struct {
		Prompt string `yaml:"prompt"`
	}
	var result settings
	if err := DecodeYAML([]byte("# Literal text stays literal.\nprompt: |-\n  First line\n\n  {\"content\":\"first\\nsecond\"}\n"), &result); err != nil {
		t.Fatal(err)
	}
	if result.Prompt != "First line\n\n{\"content\":\"first\\nsecond\"}" {
		t.Fatal("literal prompt text changed", result.Prompt)
	}
	for _, input := range []string{
		"prompt: [unfinished",
		"prompt: [wrong, type]",
		"prompt: valid\npromtp: unknown",
		"prompt: first\nprompt: second",
		"prompt: valid\n---\nprompt: extra",
	} {
		if err := DecodeYAML([]byte(input), &settings{}); err == nil {
			t.Fatalf("invalid configuration accepted: %s", input)
		}
	}
}
