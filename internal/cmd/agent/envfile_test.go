package main

import (
	"reflect"
	"testing"
)

func TestSettings(t *testing.T) {
	old := "\ufeff# comment\r\nKEY=\"a\"\r\nTOKEN=\"old\"\r\n LHM = true \r\nbad\r\nSNMP_WORKERS=\"8\"\r\n"
	text := writeSettings(old, []setting{{"KEY", "ssh-ed25519 AAAA= x"}, {"TOKEN", ""}, {"DATA_DIR", `C:\ProgramData\Songololo Agent\data`}})
	want := []setting{{"KEY", "ssh-ed25519 AAAA= x"}, {"DATA_DIR", `C:\ProgramData\Songololo Agent\data`}, {"LHM", "true"}, {"SNMP_WORKERS", "8"}}
	if got := parseSettings(text); !reflect.DeepEqual(got, want) {
		t.Fatalf("%v\n%s", got, text)
	}
	if again := writeSettings(text, want[:2]); again != text {
		t.Fatalf("not stable:\n%s\n%s", text, again)
	}
}
