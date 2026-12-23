package mqtt

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/mqtt"
)

// mqttPorts are the TCP ports a probe tries, plain first then TLS.
var mqttPorts = []struct {
	port uint16
	tls  bool
}{
	{1883, false},
	{8883, true},
}

// defaultLogins are well-known factory/quickstart MQTT credentials, tried only after an
// anonymous connect is refused, to inventory brokers on the operator's own network (the
// same idea as the SNMP "public" community). A broker that refuses all of these is
// reported as needing the operator's own credentials rather than being hammered further.
var defaultLogins = []login{
	{"admin", "admin"},
	{"admin", "public"},
	{"admin", "password"},
	{"mqtt", "mqtt"},
	{"mqtt", "public"},
	{"guest", "guest"},
	{"user", "user"},
}

const (
	dialTimeout    = 3 * time.Second
	collectWindow  = 3 * time.Second
	maxTopicSample = 40
	maxPayloadLen  = 160
	maxMessages    = 2000
)

// Probe connects to a broker at ip and returns a broad overview, or a device marked
// offline/auth. supplied is an optional operator credential tried before the defaults.
func Probe(ctx context.Context, ip string, supplied *login) ent.Device {
	dev := ent.Device{IP: ip, Status: ent.StatusOffline}
	for _, p := range mqttPorts {
		if ctx.Err() != nil {
			return dev
		}
		c, code, used, err := connectAny(ip, p.port, p.tls, supplied)
		if err != nil {
			if err == errNeedsAuth {
				// a broker is there but wants credentials we don't have
				dev.Status, dev.NeedsAuth, dev.Port, dev.TLS, dev.Proto = ent.StatusAuth, true, p.port, p.tls, "3.1.1"
			}
			continue
		}
		// connected
		dev.Status = ent.StatusOpen
		dev.Port, dev.TLS, dev.Proto = p.port, p.tls, "3.1.1"
		dev.NeedsAuth = false
		dev.AuthUsed = used.user
		dev.Anonymous = used.user == ""
		gather(c, &dev)
		_ = c.writePacket(pktDisconnect, 0, nil)
		c.close()
		_ = code
		return dev
	}
	return dev
}

// connectAny tries an anonymous connect, then a supplied credential, then the documented
// defaults, returning the live connection and which login worked.
func connectAny(ip string, port uint16, useTLS bool, supplied *login) (*conn, byte, login, error) {
	attempts := []login{{}}
	if supplied != nil && supplied.user != "" {
		attempts = append(attempts, *supplied)
	}
	attempts = append(attempts, defaultLogins...)

	broker := false // we saw a broker but it refused a login
	for i, l := range attempts {
		c, code, err := tryConnect(ip, port, useTLS, l, dialTimeout)
		if err != nil {
			if i == 0 {
				return nil, 0, login{}, err // port not open / not a broker
			}
			continue
		}
		switch code {
		case connAccepted:
			return c, code, l, nil
		case connBadCredentials, connNotAuthorized:
			broker = true
			c.close()
		case connIDRejected:
			c.close() // unusual; move on
		default:
			c.close()
		}
	}
	if broker {
		return nil, 0, login{}, errNeedsAuth
	}
	return nil, 0, login{}, errNeedsAuth
}

// gather subscribes to $SYS/# and # for a short window and fills in the overview.
func gather(c *conn, dev *ent.Device) {
	if err := c.subscribe([]string{"$SYS/#", "#"}, dialTimeout); err != nil {
		return
	}
	sys := map[string]string{}
	seen := map[string]bool{}
	var sample []ent.Topic
	deadline := time.Now().Add(collectWindow)
	msgs := 0
	for time.Now().Before(deadline) && msgs < maxMessages {
		c.deadline(time.Until(deadline) + 200*time.Millisecond)
		typ, flags, body, err := c.readPacket()
		if err != nil {
			break
		}
		if typ == pktPingresp {
			continue
		}
		if typ != pktPublish {
			continue
		}
		topic, payload, retained, ok := parsePublish(flags, body)
		if !ok {
			continue
		}
		msgs++
		if strings.HasPrefix(topic, "$SYS/") {
			dev.SysAccess = true
			if _, dup := sys[topic]; !dup {
				sys[topic] = clip(payload)
			}
			continue
		}
		if !seen[topic] {
			seen[topic] = true
			if len(sample) < maxTopicSample {
				sample = append(sample, ent.Topic{Name: topic, Payload: clip(payload), Retained: retained})
			}
		}
	}
	dev.TopicCount = len(seen)
	sort.Slice(sample, func(i, j int) bool { return sample[i].Name < sample[j].Name })
	dev.Topics = sample
	applySys(dev, sys)
}

// applySys reads the common $SYS/broker/... values into the overview.
func applySys(dev *ent.Device, sys map[string]string) {
	get := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := sys[k]; ok {
				return v
			}
		}
		return ""
	}
	dev.Version = get("$SYS/broker/version")
	dev.Broker = brokerName(dev.Version)
	dev.Uptime = get("$SYS/broker/uptime")
	dev.Clients = atoi(get("$SYS/broker/clients/connected", "$SYS/broker/clients/active", "$SYS/broker/clients/total"))
	dev.Subs = atoi(get("$SYS/broker/subscriptions/count"))
	dev.Retained = atoi(get("$SYS/broker/retained messages/count", "$SYS/broker/retained_messages/count"))
	dev.Messages = atoi64(get("$SYS/broker/messages/received", "$SYS/broker/publish/messages/received"))
}

// brokerName guesses the broker software from its version banner.
func brokerName(version string) string {
	v := strings.ToLower(version)
	switch {
	case v == "":
		return ""
	case strings.Contains(v, "mosquitto"):
		return "Mosquitto"
	case strings.Contains(v, "emqx"):
		return "EMQX"
	case strings.Contains(v, "hivemq"):
		return "HiveMQ"
	case strings.Contains(v, "vernemq"):
		return "VerneMQ"
	case strings.Contains(v, "rabbitmq"):
		return "RabbitMQ"
	case strings.Contains(v, "aedes"):
		return "Aedes"
	case strings.Contains(v, "nanomq"):
		return "NanoMQ"
	default:
		return strings.SplitN(version, " ", 2)[0]
	}
}

func clip(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > maxPayloadLen {
		return s[:maxPayloadLen] + "…"
	}
	return s
}

func atoi(s string) int {
	// $SYS numbers can carry a unit or decimals ("1234 seconds", "12.5")
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	n, err := strconv.Atoi(f[0])
	if err != nil {
		if fl, e2 := strconv.ParseFloat(f[0], 64); e2 == nil {
			return int(fl)
		}
		return 0
	}
	return n
}

func atoi64(s string) int64 {
	f := strings.Fields(s)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseInt(f[0], 10, 64)
	return n
}
