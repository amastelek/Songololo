package camera

import (
	"context"
	"encoding/xml"
	"math"
	"strings"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/camera"
)

const isapiInfo = "/ISAPI/System/deviceInfo"

// more channels than this is a recorder: only the main streams are kept
const manyChannels = 4

func get[T any](ctx context.Context, c *client, path string) (*T, error) {
	body, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	var v T
	if err := xml.Unmarshal(body, &v); err != nil {
		return nil, err
	}
	return &v, nil
}

type hikDevice struct {
	XMLName      xml.Name `xml:"DeviceInfo"`
	Name         string   `xml:"deviceName"`
	Model        string   `xml:"model"`
	Serial       string   `xml:"serialNumber"`
	Firmware     string   `xml:"firmwareVersion"`
	FirmwareDate string   `xml:"firmwareReleasedDate"`
	Hardware     string   `xml:"hardwareVersion"`
	Type         string   `xml:"deviceType"`
}

type hikStatus struct {
	Uptime int64     `xml:"deviceUpTime"`
	Cpu    []float64 `xml:"CPUList>CPU>cpuUtilization"`
	Mem    []struct {
		Used float64 `xml:"memoryUsage"`
		Free float64 `xml:"memoryAvailable"`
	} `xml:"MemoryList>Memory"`
}

type hikTime struct {
	Mode  string `xml:"timeMode"`
	Local string `xml:"localTime"`
}

type hikNtp struct {
	Servers []struct {
		Host string `xml:"hostName"`
		IP   string `xml:"ipAddress"`
	} `xml:"NTPServer"`
}

type hikInterfaces struct {
	Interfaces []struct {
		Address struct {
			Type    string `xml:"addressingType"`
			Mask    string `xml:"subnetMask"`
			Gateway string `xml:"DefaultGateway>ipAddress"`
		} `xml:"IPAddress"`
	} `xml:"NetworkInterface"`
}

type hikStreams struct {
	Channels []struct {
		ID      int    `xml:"id"`
		Name    string `xml:"channelName"`
		Enabled string `xml:"enabled"`
		Video   struct {
			Codec  string `xml:"videoCodecType"`
			Width  int    `xml:"videoResolutionWidth"`
			Height int    `xml:"videoResolutionHeight"`
			Rate   int    `xml:"maxFrameRate"`
			Mode   string `xml:"videoQualityControlType"`
			Cbr    int    `xml:"constantBitRate"`
			Vbr    int    `xml:"vbrUpperCap"`
		} `xml:"Video"`
	} `xml:"StreamingChannel"`
}

type hikStorage struct {
	Disks []struct {
		Name     string `xml:"hddName"`
		Status   string `xml:"status"`
		Capacity int64  `xml:"capacity"` // MB
		Free     int64  `xml:"freeSpace"`
	} `xml:"hddList>hdd"`
}

type hikProxies struct {
	Channels []struct {
		ID   int    `xml:"id"`
		Name string `xml:"name"`
		IP   string `xml:"sourceInputPortDescriptor>ipAddress"`
	} `xml:"InputProxyChannel"`
}

type hikProxyStatus struct {
	Channels []struct {
		ID     int  `xml:"id"`
		Online bool `xml:"online"`
	} `xml:"InputProxyChannelStatus"`
}

func readISAPI(ctx context.Context, c *client) (*ent.Info, error) {
	d, err := get[hikDevice](ctx, c, isapiInfo)
	if err != nil {
		return nil, err
	}
	in := &ent.Info{
		Name: clean(d.Name), Model: clean(d.Model), Type: clean(d.Type), Serial: clean(d.Serial),
		Firmware: clean(d.Firmware), FirmwareDate: buildDate(clean(d.FirmwareDate)), Hardware: clean(d.Hardware),
	}
	// not every model has every one of these
	if s, err := get[hikStatus](ctx, c, "/ISAPI/System/status"); err == nil {
		in.Uptime = s.Uptime
		if len(s.Cpu) > 0 {
			in.Cpu = &s.Cpu[0]
		}
		if len(s.Mem) > 0 && s.Mem[0].Used+s.Mem[0].Free > 0 {
			m := math.Round(s.Mem[0].Used/(s.Mem[0].Used+s.Mem[0].Free)*1000) / 10
			in.Mem = &m
		}
	}
	if s, err := get[hikTime](ctx, c, "/ISAPI/System/time"); err == nil {
		in.Drift = drift(clean(s.Local), time.Now())
		if s.Mode != "" {
			ntp := strings.EqualFold(clean(s.Mode), "NTP")
			in.NTP = &ntp
			if ntp {
				if n, err := get[hikNtp](ctx, c, "/ISAPI/System/time/ntpServers"); err == nil && len(n.Servers) > 0 {
					in.NTPServer = clean(n.Servers[0].Host + n.Servers[0].IP)
				}
			}
		}
	}
	if s, err := get[hikInterfaces](ctx, c, "/ISAPI/System/Network/interfaces"); err == nil && len(s.Interfaces) > 0 {
		a := s.Interfaces[0].Address
		in.Mask, in.Gateway = clean(a.Mask), clean(a.Gateway)
		if a.Type != "" {
			dhcp := !strings.EqualFold(clean(a.Type), "static")
			in.DHCP = &dhcp
		}
	}
	if s, err := get[hikStreams](ctx, c, "/ISAPI/Streaming/channels"); err == nil {
		for _, ch := range s.Channels {
			// 101 is channel 1, stream 1
			if strings.EqualFold(ch.Enabled, "false") || ch.Video.Width == 0 {
				continue
			}
			st := ent.Stream{
				Channel: ch.ID / 100, Main: ch.ID%100 == 1, Name: clean(ch.Name), Codec: clean(ch.Video.Codec),
				Width: ch.Video.Width, Height: ch.Video.Height, FPS: float64(ch.Video.Rate) / 100, Kbps: ch.Video.Vbr,
			}
			if strings.EqualFold(ch.Video.Mode, "CBR") || st.Kbps == 0 {
				st.Kbps = ch.Video.Cbr
			}
			if ch.ID < 100 {
				st.Channel, st.Main = ch.ID, true
			}
			in.Streams = append(in.Streams, st)
		}
		in.Streams = trimStreams(in.Streams)
	}
	if s, err := get[hikStorage](ctx, c, "/ISAPI/ContentMgmt/Storage"); err == nil {
		for _, h := range s.Disks {
			status := clean(h.Status)
			if strings.EqualFold(status, "notexist") {
				continue
			}
			bad := false
			switch strings.ToLower(status) {
			case "error", "smartfailed", "offline", "mismatch", "unformatted", "exception":
				bad = true
			}
			in.Storage = append(in.Storage, ent.Storage{Name: clean(h.Name), Status: status, Bad: bad, Total: h.Capacity << 20, Free: h.Free << 20})
		}
	}
	if t := strings.ToUpper(in.Type); strings.Contains(t, "VR") {
		if s, err := get[hikProxies](ctx, c, "/ISAPI/ContentMgmt/InputProxy/channels"); err == nil {
			online := map[int]bool{}
			if st, err := get[hikProxyStatus](ctx, c, "/ISAPI/ContentMgmt/InputProxy/channels/status"); err == nil {
				for _, ch := range st.Channels {
					online[ch.ID] = ch.Online
				}
				for _, ch := range s.Channels {
					in.Channels = append(in.Channels, ent.Channel{ID: ch.ID, Name: clean(ch.Name), IP: clean(ch.IP), Online: online[ch.ID]})
				}
			}
		}
	}
	return in, nil
}

// buildDate writes "build 230324" as 2023-03-24.
func buildDate(s string) string {
	s = strings.TrimSpace(strings.TrimPrefix(s, "build"))
	if t, err := time.Parse("060102", s); err == nil {
		return t.Format(time.DateOnly)
	}
	return s
}

func trimStreams(all []ent.Stream) []ent.Stream {
	seen := map[int]bool{}
	for _, s := range all {
		seen[s.Channel] = true
	}
	if len(seen) <= manyChannels {
		return all
	}
	out := all[:0]
	for _, s := range all {
		if s.Main {
			out = append(out, s)
		}
	}
	return out
}

// clean trims a value and keeps it to a sane length.
func clean(s string) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if r := []rune(s); len(r) > 200 {
		return string(r[:200])
	}
	return s
}

// drift is how many seconds the camera's clock is ahead of ours. Without a zone the
// camera's time is taken to be in the agent's; on an agent set to UTC the difference in
// zones, whole half hours, is left out.
func drift(s string, now time.Time) *int64 {
	for _, layout := range []string{time.RFC3339, "2006-01-02T15:04:05Z0700"} {
		if t, err := time.Parse(layout, s); err == nil {
			d := int64(math.Round(t.Sub(now).Seconds()))
			return &d
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-1-2 15:04:05"} {
		t, err := time.ParseInLocation(layout, s, now.Location())
		if err != nil {
			continue
		}
		d := t.Sub(now)
		if _, offset := now.Zone(); offset == 0 && d.Abs() < 15*time.Hour {
			d -= d.Round(30 * time.Minute)
		}
		n := int64(math.Round(d.Seconds()))
		return &n
	}
	return nil
}
