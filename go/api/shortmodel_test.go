package api

import "testing"

// An AI review records its model as gad names models: claude-opus-5-5 is opus_5.5.
func TestShortModel(t *testing.T) {
	for name, want := range map[string]string{
		"claude-opus-5-5":   "opus_5.5",
		"claude-sonnet-5-5": "sonnet_5.5",
		"claude-fable-5-2":  "fable_5.2",
		"":                  "default",
		"opus":              "opus",
		"Some Model/2":      "some_model_2",
	} {
		if got := shortModel(name); got != want {
			t.Errorf("shortModel(%q) = %q, want %q", name, got, want)
		}
	}
}
