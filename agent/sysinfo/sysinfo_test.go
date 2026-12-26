package sysinfo

import (
	"context"
	"testing"
)

func TestFacts(t *testing.T) {
	r := Collect(context.Background(), "0.25.0", 45877)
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

func TestToolVersion(t *testing.T) {
	for _, c := range [][4]string{
		{"fastfetch", "fastfetch 2.72.0 (x86_64)\n", "2.72.0", ""},
		{"nmap", "Nmap version 7.95 ( https://nmap.org )\nPlatform: i686-pc-windows-windows", "7.95", ""},
		{"speedtest", "Speedtest by Ookla 1.2.0.84 (ea6b6773cf) Linux/x86_64-linux-musl", "1.2.0.84", ""},
		{"speedtest", "speedtest-cli 2.1.3\nPython 3.11.2", "2.1.3", "not Ookla's speedtest, which the speed tests need"},
	} {
		if v, p := toolVersion(c[0], c[1]); v != c[2] || p != c[3] {
			t.Errorf("%s: %q %q", c[1], v, p)
		}
	}
}
