package camera

import (
	"crypto/md5"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// fakeCamera answers like a camera: it checks the digest, and locks after five wrong logins.
type fakeCamera struct {
	Kind       string // "hik", "nvr" or "dahua"
	User, Pass string
	SHA        bool
	OneTime    bool // each nonce works once
	Behind     time.Duration

	mu     sync.Mutex
	Wrong  int
	Seen   int
	nonce  int
	used   map[string]bool
	Bodies map[string]string
}

var reFake = regexp.MustCompile(`(\w+)="?([^",]+)"?`)

func (f *fakeCamera) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Seen++
	hik := f.Kind != "dahua"
	if hik != strings.HasPrefix(r.URL.Path, "/ISAPI/") {
		http.NotFound(w, r)
		return
	}
	alg, newH := "MD5", func() hash.Hash { return md5.New() }
	if f.SHA {
		alg, newH = "SHA-256", sha256.New
	}
	h := func(s string) string { x := newH(); x.Write([]byte(s)); return hex.EncodeToString(x.Sum(nil)) }
	refuse := func(stale bool) {
		f.nonce++
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Digest realm="cam", qop="auth", nonce="n%d", algorithm=%s, stale="%v"`, f.nonce, alg, stale))
		w.WriteHeader(http.StatusUnauthorized)
	}
	if f.Wrong >= 5 {
		refuse(false)
		if hik {
			fmt.Fprint(w, `<userCheck><statusValue>401</statusValue><lockStatus>lock</lockStatus><unlockTime>1700</unlockTime></userCheck>`)
		}
		return
	}
	p := map[string]string{}
	for _, m := range reFake.FindAllStringSubmatch(strings.TrimPrefix(r.Header.Get("Authorization"), "Digest "), -1) {
		p[m[1]] = m[2]
	}
	if p["nonce"] == "" {
		refuse(false)
		return
	}
	want := h(strings.Join([]string{h(f.User + ":cam:" + f.Pass), p["nonce"], p["nc"], p["cnonce"], "auth", h("GET:" + r.URL.RequestURI())}, ":"))
	uri := regexp.MustCompile(`uri="([^"]*)"`).FindStringSubmatch(r.Header.Get("Authorization"))
	if p["username"] != f.User || p["response"] != want || uri == nil || uri[1] != r.URL.RequestURI() {
		f.Wrong++
		refuse(false)
		return
	}
	if f.used == nil {
		f.used = map[string]bool{}
	}
	if f.OneTime && f.used[p["nonce"]] {
		refuse(false)
		return
	}
	f.used[p["nonce"]] = true
	now := time.Now().Add(-f.Behind)
	body := map[string]string{
		"/ISAPI/System/deviceInfo": `<?xml version="1.0" encoding="UTF-8"?>
<DeviceInfo version="2.0" xmlns="http://www.hikvision.com/ver20/XMLSchema"><deviceName>` + map[bool]string{true: "NVR Office", false: "Front gate"}[f.Kind == "nvr"] + `</deviceName><model>DS-2CD2143G2-I</model>
<serialNumber>DS-2CD2143G2-I20220101AAWRG12345678</serialNumber><firmwareVersion>V5.7.12</firmwareVersion><firmwareReleasedDate>build 230324</firmwareReleasedDate><hardwareVersion>0x0</hardwareVersion><deviceType>` + map[bool]string{true: "NVR", false: "IPCamera"}[f.Kind == "nvr"] + `</deviceType></DeviceInfo>`,
		"/ISAPI/System/status":                                          `<DeviceStatus xmlns="x"><deviceUpTime>86461</deviceUpTime><CPUList><CPU><cpuUtilization>23</cpuUtilization></CPU></CPUList><MemoryList><Memory><memoryUsage>75.0</memoryUsage><memoryAvailable>25.0</memoryAvailable></Memory></MemoryList></DeviceStatus>`,
		"/ISAPI/System/time":                                            `<Time><timeMode>NTP</timeMode><localTime>` + now.Format("2006-01-02T15:04:05-07:00") + `</localTime></Time>`,
		"/ISAPI/System/time/ntpServers":                                 `<NTPServerList><NTPServer><id>1</id><addressingFormatType>ipaddress</addressingFormatType><ipAddress>10.10.1.1</ipAddress></NTPServer></NTPServerList>`,
		"/ISAPI/System/Network/interfaces":                              `<NetworkInterfaceList><NetworkInterface><id>1</id><IPAddress><ipVersion>dual</ipVersion><addressingType>static</addressingType><ipAddress>1.2.3.4</ipAddress><subnetMask>255.255.255.0</subnetMask><DefaultGateway><ipAddress>10.10.1.254</ipAddress></DefaultGateway></IPAddress></NetworkInterface></NetworkInterfaceList>`,
		"/ISAPI/Streaming/channels":                                     `<StreamingChannelList><StreamingChannel><id>101</id><channelName>Camera 01</channelName><enabled>true</enabled><Video><videoCodecType>H.265</videoCodecType><videoResolutionWidth>2688</videoResolutionWidth><videoResolutionHeight>1520</videoResolutionHeight><videoQualityControlType>VBR</videoQualityControlType><constantBitRate>4096</constantBitRate><vbrUpperCap>3072</vbrUpperCap><maxFrameRate>2500</maxFrameRate></Video></StreamingChannel><StreamingChannel><id>102</id><enabled>true</enabled><Video><videoCodecType>H.264</videoCodecType><videoResolutionWidth>640</videoResolutionWidth><videoResolutionHeight>360</videoResolutionHeight><videoQualityControlType>CBR</videoQualityControlType><constantBitRate>512</constantBitRate><maxFrameRate>1250</maxFrameRate></Video></StreamingChannel></StreamingChannelList>`,
		"/ISAPI/ContentMgmt/Storage":                                    `<storage><hddList><hdd><id>1</id><hddName>hdd1</hddName><status>` + map[bool]string{true: "error", false: "ok"}[f.Kind == "nvr"] + `</status><capacity>121942</capacity><freeSpace>1024</freeSpace></hdd><hdd><id>2</id><hddName>hdd2</hddName><status>notexist</status></hdd></hddList></storage>`,
		"/ISAPI/ContentMgmt/InputProxy/channels":                        `<InputProxyChannelList><InputProxyChannel><id>1</id><name>Lobby</name><sourceInputPortDescriptor><ipAddress>10.10.2.1</ipAddress><userName>admin</userName></sourceInputPortDescriptor></InputProxyChannel><InputProxyChannel><id>2</id><name>Dock</name><sourceInputPortDescriptor><ipAddress>10.10.2.2</ipAddress></sourceInputPortDescriptor></InputProxyChannel></InputProxyChannelList>`,
		"/ISAPI/ContentMgmt/InputProxy/channels/status":                 `<InputProxyChannelStatusList><InputProxyChannelStatus><id>1</id><online>true</online></InputProxyChannelStatus><InputProxyChannelStatus><id>2</id><online>false</online></InputProxyChannelStatus></InputProxyChannelStatusList>`,
		"/cgi-bin/magicBox.cgi?action=getSystemInfo":                    "deviceType=31\r\nhardwareVersion=1.00\r\nprocessor=S3LM\r\nserialNumber=5G0ABCDPAG12345\r\n",
		"/cgi-bin/magicBox.cgi?action=getDeviceType":                    "type=IPC-HFW2431S-S2\r\n",
		"/cgi-bin/magicBox.cgi?action=getSoftwareVersion":               "version=2.800.0000000.16.R,build:2021-05-20\r\n",
		"/cgi-bin/magicBox.cgi?action=getMachineName":                   "name=Generator room\r\n",
		"/cgi-bin/magicBox.cgi?action=getDeviceClass":                   "class=IPC\r\n",
		"/cgi-bin/global.cgi?action=getCurrentTime":                     "result=" + now.Format("2006-1-2 15:04:05") + "\r\n",
		"/cgi-bin/configManager.cgi?action=getConfig&name=NTP":          "table.NTP.Address=clock.isc.org\r\ntable.NTP.Enable=false\r\n",
		"/cgi-bin/configManager.cgi?action=getConfig&name=Network":      "table.Network.DefaultInterface=eth0\r\ntable.Network.eth0.DhcpEnable=true\r\ntable.Network.eth0.DefaultGateway=10.10.1.254\r\ntable.Network.eth0.SubnetMask=255.255.0.0\r\n",
		"/cgi-bin/configManager.cgi?action=getConfig&name=ChannelTitle": "table.ChannelTitle[0].Name=GEN\r\n",
		"/cgi-bin/configManager.cgi?action=getConfig&name=Encode": "table.Encode[0].MainFormat[0].VideoEnable=true\r\ntable.Encode[0].MainFormat[0].Video.Compression=H.265\r\ntable.Encode[0].MainFormat[0].Video.Width=2560\r\ntable.Encode[0].MainFormat[0].Video.Height=1440\r\ntable.Encode[0].MainFormat[0].Video.FPS=20\r\ntable.Encode[0].MainFormat[0].Video.BitRate=4096\r\n" +
			"table.Encode[0].MainFormat[1].Video.Width=999\r\ntable.Encode[0].ExtraFormat[0].VideoEnable=true\r\ntable.Encode[0].ExtraFormat[0].Video.Width=704\r\ntable.Encode[0].ExtraFormat[0].Video.Height=576\r\ntable.Encode[0].ExtraFormat[1].VideoEnable=false\r\n",
		"/cgi-bin/storageDevice.cgi?action=getDeviceAllInfo": "list.info[0].Detail[0].IsError=false\r\nlist.info[0].Detail[0].TotalBytes=64000000000.0\r\nlist.info[0].Detail[0].UsedBytes=60000000000.0\r\nlist.info[0].Name=/dev/mmc0\r\nlist.info[0].State=Success\r\n",
	}[r.URL.RequestURI()]
	if body == "" {
		http.Error(w, "Error\r\nBad Request!", http.StatusBadRequest)
		return
	}
	fmt.Fprint(w, body)
}
