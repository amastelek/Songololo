package hostfw

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestAccepts(t *testing.T) {
	for rule, want := range map[string]bool{
		`tcp dport 45877 accept comment "Songololo performance test"`: true,
		`tcp dport 45877 counter packets 0 bytes 0 accept`:            true,
		`iifname "eth0" tcp dport { 22, 45000-46000 } accept`:         true,
		`tcp dport { 22, 80 } accept`:                                 false,
		`tcp dport 45877 drop`:                                        false,
		`tcp dport 4587 accept`:                                       false,
		`udp dport 45877 accept`:                                      false,
		`tcp dport ssh accept comment "tcp dport 45877 accept"`:       false,
	} {
		require.Equal(t, want, accepts("table inet filter {\n\tchain input {\n\t\t"+rule+"\n\t}\n}\n", 45877), rule)
	}
}

func TestBlocks(t *testing.T) {
	chain := func(hook, policy, last string) string {
		return "table inet filter {\n\tchain x {\n\t\ttype filter hook " + hook + " priority filter; policy " + policy + ";\n\t\ttcp dport 22 accept\n\t\t" + last + "\n\t}\n}\n"
	}
	require.True(t, blocks(chain("input", "drop", "iif lo accept")))
	require.True(t, blocks(chain("input", "accept", `counter packets 5 bytes 7 log prefix "a b" reject with icmpx admin-prohibited`)))
	require.False(t, blocks(chain("input", "accept", "ct state invalid drop")))
	require.False(t, blocks(chain("forward", "drop", "drop")))
	require.False(t, blocks(""))
}

func TestIsRule(t *testing.T) {
	const rule = `v2.31|Action=Allow|Active=TRUE|Dir=In|Protocol=6|LPort=45877|App=C:\Program Files\Songololo Agent\songololo-agent.exe|Name=Songololo performance test|`
	const exe = `c:\program files\songololo agent\songololo-agent.exe`
	require.True(t, isRule(rule, 45877, exe))
	require.False(t, isRule(rule, 45878, exe))
	require.False(t, isRule(rule, 45877, `c:\other.exe`))
	require.False(t, isRule("", 45877, exe))
}
