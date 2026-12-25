// Package camera holds the types of the IOT app (fork addition): the agent reads the
// operator's own cameras and recorders over Hikvision's ISAPI and Dahua's CGI HTTP API,
// with the logins the operator saved on the hub. It only reads; nothing is changed on them.
package camera

const (
	ISAPI = "isapi" // Hikvision
	CGI   = "dahua" // Dahua, and the makers that sell its cameras
)

// API is the HTTP API a maker's cameras have, or "" for one that isn't read.
func API(maker string) string {
	switch maker {
	case "Hikvision":
		return ISAPI
	case "Dahua", "Amcrest", "Imou", "KBVision", "CP Plus", "Lorex":
		return CGI
	}
	return ""
}

const (
	StatusOK      = "ok"
	StatusRefused = "refused" // none of the logins works
	StatusLocked  = "locked"  // the camera locked the account after wrong passwords
	StatusOffline = "offline" // no answer on HTTP or HTTPS
	StatusError   = "error"   // an answer, but not the API's
	StatusNoLogin = "nologin" // no login saved for this maker
	StatusNoAPI   = "noapi"   // a maker without a supported API (set by the hub)
)

// Login is a user name and password for cameras of one API, or of any ("").
type Login struct {
	ID       string `cbor:"0,keyasint"`
	API      string `cbor:"1,keyasint,omitempty"`
	Username string `cbor:"2,keyasint"`
	Password string `cbor:"3,keyasint"`
}

// Target is a camera to read.
type Target struct {
	Mac   string `cbor:"0,keyasint"`
	IP    string `cbor:"1,keyasint"`
	API   string `cbor:"2,keyasint"`
	Login string `cbor:"3,keyasint,omitempty"` // the login that worked before, tried first
}

// Request to an agent: "state" reads the progress, "scan" starts reading the targets,
// "results" returns a page of what the last scan read, and "check" reads one target now.
type Request struct {
	Op      string   `cbor:"0,keyasint"`
	Targets []Target `cbor:"1,keyasint,omitempty"`
	Logins  []Login  `cbor:"2,keyasint,omitempty"`
	// Partial: some of the cameras, out of turn; the hour isn't counted from it
	Partial bool `cbor:"3,keyasint,omitempty"`
	Offset  int  `cbor:"4,keyasint,omitempty"`
}

// State is a scan's progress. Results is filled for "results" and "check".
type State struct {
	Running  bool     `cbor:"0,keyasint,omitempty"`
	Finished int64    `cbor:"1,keyasint,omitempty"` // unix ms by the agent's clock
	Scanned  bool     `cbor:"2,keyasint,omitempty"` // all cameras were read since the agent started
	Age      int64    `cbor:"3,keyasint,omitempty"` // seconds since that scan began
	Total    int      `cbor:"4,keyasint,omitempty"`
	Done     int      `cbor:"5,keyasint,omitempty"`
	Results  []Result `cbor:"6,keyasint,omitempty"`
}

// Result is one camera's reading.
type Result struct {
	Mac    string `cbor:"0,keyasint"`
	Status string `cbor:"1,keyasint"`
	Login  string `cbor:"2,keyasint,omitempty"` // that worked
	Error  string `cbor:"3,keyasint,omitempty"`
	Info   *Info  `cbor:"4,keyasint,omitempty"`
	At     int64  `cbor:"5,keyasint,omitempty"` // unix ms
}

// Info is what a camera or recorder says about itself.
type Info struct {
	Name         string    `cbor:"0,keyasint,omitempty" json:"name,omitempty"`
	Model        string    `cbor:"1,keyasint,omitempty" json:"model,omitempty"`
	Type         string    `cbor:"2,keyasint,omitempty" json:"type,omitempty"` // IPCamera, NVR, ...
	Serial       string    `cbor:"3,keyasint,omitempty" json:"serial,omitempty"`
	Firmware     string    `cbor:"4,keyasint,omitempty" json:"firmware,omitempty"`
	FirmwareDate string    `cbor:"5,keyasint,omitempty" json:"firmwareDate,omitempty"`
	Hardware     string    `cbor:"6,keyasint,omitempty" json:"hardware,omitempty"`
	Uptime       int64     `cbor:"7,keyasint,omitempty" json:"uptime,omitempty"` // seconds
	Cpu          *float64  `cbor:"8,keyasint,omitempty" json:"cpu,omitempty"`    // percent
	Mem          *float64  `cbor:"9,keyasint,omitempty" json:"mem,omitempty"`    // percent
	Drift        *int64    `cbor:"10,keyasint,omitempty" json:"drift,omitempty"` // seconds the camera's clock is ahead of the agent's
	NTP          *bool     `cbor:"11,keyasint,omitempty" json:"ntp,omitempty"`   // sets its clock from a time server
	NTPServer    string    `cbor:"12,keyasint,omitempty" json:"ntpServer,omitempty"`
	Mask         string    `cbor:"13,keyasint,omitempty" json:"mask,omitempty"`
	Gateway      string    `cbor:"14,keyasint,omitempty" json:"gateway,omitempty"`
	DHCP         *bool     `cbor:"15,keyasint,omitempty" json:"dhcp,omitempty"`
	Streams      []Stream  `cbor:"16,keyasint,omitempty" json:"streams,omitempty"`
	Storage      []Storage `cbor:"17,keyasint,omitempty" json:"storage,omitempty"`
	Channels     []Channel `cbor:"18,keyasint,omitempty" json:"channels,omitempty"` // a recorder's cameras
	HTTPS        bool      `cbor:"19,keyasint,omitempty" json:"https,omitempty"`
}

// Stream is a video stream.
type Stream struct {
	Channel int     `cbor:"0,keyasint" json:"channel"`
	Name    string  `cbor:"1,keyasint,omitempty" json:"name,omitempty"`
	Main    bool    `cbor:"2,keyasint,omitempty" json:"main,omitempty"`
	Codec   string  `cbor:"3,keyasint,omitempty" json:"codec,omitempty"`
	Width   int     `cbor:"4,keyasint,omitempty" json:"width,omitempty"`
	Height  int     `cbor:"5,keyasint,omitempty" json:"height,omitempty"`
	FPS     float64 `cbor:"6,keyasint,omitempty" json:"fps,omitempty"`
	Kbps    int     `cbor:"7,keyasint,omitempty" json:"kbps,omitempty"`
}

// Storage is a memory card or disk.
type Storage struct {
	Name   string `cbor:"0,keyasint,omitempty" json:"name,omitempty"`
	Status string `cbor:"1,keyasint,omitempty" json:"status,omitempty"` // as the camera says it
	Bad    bool   `cbor:"2,keyasint,omitempty" json:"bad,omitempty"`
	Total  int64  `cbor:"3,keyasint,omitempty" json:"total,omitempty"` // bytes
	Free   int64  `cbor:"4,keyasint,omitempty" json:"free,omitempty"`
}

// Channel is a camera connected to a recorder.
type Channel struct {
	ID     int    `cbor:"0,keyasint" json:"id"`
	Name   string `cbor:"1,keyasint,omitempty" json:"name,omitempty"`
	IP     string `cbor:"2,keyasint,omitempty" json:"ip,omitempty"`
	Online bool   `cbor:"3,keyasint,omitempty" json:"online,omitempty"`
}
