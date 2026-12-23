package agent

import "testing"

func TestParseOokla(t *testing.T) {
	out := []byte(`{"type":"result","ping":{"jitter":1.2,"latency":8.4},"download":{"bandwidth":117500000},"upload":{"bandwidth":23750000},"packetLoss":0,"isp":"NexAxis","interface":{"externalIp":"102.68.10.5"},"server":{"id":4321,"name":"NexAxis JHB","location":"Johannesburg"},"result":{"url":"https://speedtest.net/result/c/x"}}`)
	r, err := parseOokla(out)
	if err != nil {
		t.Fatal(err)
	}
	if r.Download != 940 || r.Upload != 190 {
		t.Fatalf("down %v up %v (want 940/190 Mbps)", r.Download, r.Upload)
	}
	if r.Ping != 8.4 || r.Jitter != 1.2 {
		t.Fatalf("ping %v jitter %v", r.Ping, r.Jitter)
	}
	if r.Server != "NexAxis JHB (Johannesburg)" || r.ISP != "NexAxis" || r.ServerID != 4321 {
		t.Fatalf("server %q isp %q id %d", r.Server, r.ISP, r.ServerID)
	}
	if r.ExternalIP != "102.68.10.5" || r.ResultURL == "" {
		t.Fatalf("ip %q url %q", r.ExternalIP, r.ResultURL)
	}
}

func TestParseSpeedtestError(t *testing.T) {
	out := []byte(`{"type":"log","level":"error","message":"No servers could be found"}`)
	// not a result; the message should surface
	var errOut = parseSpeedtestError(out, nil)
	if errOut == nil || errOut.Error() != "No servers could be found" {
		t.Fatalf("got %v", errOut)
	}
}
