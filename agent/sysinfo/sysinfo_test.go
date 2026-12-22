package sysinfo

import (
	"context"
	"testing"
)

func TestFacts(t *testing.T) {
	r := Collect(context.Background(), "0.25.0")
	keys := map[string]string{}
	for _, f := range r.Facts {
		keys[f.Key] = f.Value
	}
	for _, k := range []string{"Host name", "OS", "Kernel", "CPU", "Memory", "Songololo agent"} {
		if keys[k] == "" {
			t.Errorf("missing %s: %+v", k, r.Facts)
		}
	}
	t.Logf("%+v fastfetch=%v err=%s", r.Facts, r.Fastfetch, r.Error)
}
