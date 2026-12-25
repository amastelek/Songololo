package camera

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/camera"
)

const (
	dahuaInfo   = "/cgi-bin/magicBox.cgi?action=getSystemInfo"
	dahuaConfig = "/cgi-bin/configManager.cgi?action=getConfig&name="
)

// values reads the "key=value" lines the CGI API answers with.
func values(ctx context.Context, c *client, path string) (map[string]string, error) {
	body, err := c.get(ctx, path)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for line := range strings.Lines(string(body)) {
		if k, v, ok := strings.Cut(line, "="); ok {
			out[strings.TrimSpace(k)] = clean(v)
		}
	}
	return out, nil
}

var (
	reEncode  = regexp.MustCompile(`^table\.Encode\[(\d+)\]\.(Main|Extra)Format\[0\]\.(VideoEnable|Video\.\w+)$`)
	reStorage = regexp.MustCompile(`^list(?:\.info)?\[(\d+)\]\.(Name|State|Detail\[(\d+)\]\.(\w+))$`)
)

func readDahua(ctx context.Context, c *client) (*ent.Info, error) {
	sys, err := values(ctx, c, dahuaInfo)
	if err != nil {
		return nil, err
	}
	if sys["serialNumber"] == "" && sys["deviceType"] == "" {
		return nil, errors.New("it doesn't answer like a Dahua camera")
	}
	in := &ent.Info{Serial: sys["serialNumber"], Hardware: sys["hardwareVersion"], Model: sys["deviceType"]}
	one := func(action, key string) string {
		v, err := values(ctx, c, "/cgi-bin/magicBox.cgi?action="+action)
		if err != nil {
			return ""
		}
		return v[key]
	}
	if m := one("getDeviceType", "type"); m != "" {
		in.Model = m
	}
	// "2.800.0000000.1.R,build:2020-06-18"
	version, build, _ := strings.Cut(one("getSoftwareVersion", "version"), ",")
	in.Firmware = strings.TrimSpace(version)
	in.FirmwareDate = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(build), "build:"))
	in.Name = one("getMachineName", "name")
	in.Type = one("getDeviceClass", "class")
	if v, err := values(ctx, c, "/cgi-bin/global.cgi?action=getCurrentTime"); err == nil {
		in.Drift = drift(v["result"], time.Now())
	}
	if v, err := values(ctx, c, dahuaConfig+"NTP"); err == nil && v["table.NTP.Enable"] != "" {
		on := v["table.NTP.Enable"] == "true"
		in.NTP = &on
		if on {
			in.NTPServer = v["table.NTP.Address"]
		}
	}
	if v, err := values(ctx, c, dahuaConfig+"Network"); err == nil {
		p := "table.Network." + v["table.Network.DefaultInterface"] + "."
		in.Mask, in.Gateway = v[p+"SubnetMask"], v[p+"DefaultGateway"]
		if s := v[p+"DhcpEnable"]; s != "" {
			dhcp := s == "true"
			in.DHCP = &dhcp
		}
	}
	if v, err := values(ctx, c, dahuaConfig+"Encode"); err == nil {
		titles, _ := values(ctx, c, dahuaConfig+"ChannelTitle")
		in.Streams = trimStreams(dahuaStreams(v, titles))
	}
	// refused by cameras without a card
	if v, err := values(ctx, c, "/cgi-bin/storageDevice.cgi?action=getDeviceAllInfo"); err == nil {
		in.Storage = dahuaStorage(v)
	}
	return in, nil
}

func dahuaStreams(v, titles map[string]string) []ent.Stream {
	streams := map[int]*ent.Stream{}
	off := map[int]bool{}
	for k, val := range v {
		m := reEncode.FindStringSubmatch(k)
		if m == nil {
			continue
		}
		ch, _ := strconv.Atoi(m[1])
		id := ch * 2
		if m[2] == "Extra" {
			id++
		}
		s := streams[id]
		if s == nil {
			s = &ent.Stream{Channel: ch + 1, Main: m[2] == "Main", Name: titles["table.ChannelTitle["+m[1]+"].Name"]}
			streams[id] = s
		}
		n, _ := strconv.ParseFloat(val, 64)
		switch m[3] {
		case "VideoEnable":
			off[id] = val == "false"
		case "Video.Compression":
			s.Codec = val
		case "Video.Width":
			s.Width = int(n)
		case "Video.Height":
			s.Height = int(n)
		case "Video.FPS":
			s.FPS = n
		case "Video.BitRate":
			s.Kbps = int(n)
		}
	}
	ids := make([]int, 0, len(streams))
	for id := range streams {
		if !off[id] && streams[id].Width > 0 {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	var out []ent.Stream
	for _, id := range ids {
		out = append(out, *streams[id])
	}
	return out
}

func dahuaStorage(v map[string]string) []ent.Storage {
	type disk struct {
		ent.Storage
		used int64
	}
	disks := map[int]*disk{}
	for k, val := range v {
		m := reStorage.FindStringSubmatch(k)
		if m == nil {
			continue
		}
		i, _ := strconv.Atoi(m[1])
		d := disks[i]
		if d == nil {
			d = &disk{}
			disks[i] = d
		}
		n, _ := strconv.ParseFloat(val, 64)
		switch {
		case m[2] == "Name":
			d.Name = val
		case m[2] == "State":
			d.Status = val
			d.Bad = d.Bad || !slices.Contains([]string{"success", "running", ""}, strings.ToLower(val))
		case m[4] == "TotalBytes":
			d.Total += int64(n)
		case m[4] == "UsedBytes":
			d.used += int64(n)
		case m[4] == "IsError":
			d.Bad = d.Bad || val == "true"
		}
	}
	ids := make([]int, 0, len(disks))
	for i := range disks {
		ids = append(ids, i)
	}
	slices.Sort(ids)
	var out []ent.Storage
	for _, i := range ids {
		d := disks[i]
		d.Free = max(d.Total-d.used, 0)
		out = append(out, d.Storage)
	}
	return out
}
