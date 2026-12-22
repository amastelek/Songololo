// Package field holds the types of the field-device scans (fork addition): Modbus TCP
// power meters for the Energy page and BACnet/IP controllers for the Cooling page.
package field

const (
	Modbus = "modbus"
	BACnet = "bacnet"

	StatusReading = "reading" // answers and gave readings
	StatusOnline  = "online"  // answers, no readings
	StatusOffline = "offline" // stopped answering
)

// Request to an agent: "scan" starts a scan of the given addresses (and the agent's
// local subnets), "state" reads it, "check" reads the given devices now, "registers"
// reads raw Modbus registers, "identify" asks a unit what it is (functions 43 and 17).
type Request struct {
	Op           string   `cbor:"0,keyasint" json:"op"`
	Protocol     string   `cbor:"1,keyasint" json:"protocol"`
	IPs          []string `cbor:"2,keyasint,omitempty" json:"ips,omitempty"`
	LocalSubnets bool     `cbor:"3,keyasint,omitempty" json:"localSubnets,omitempty"`
	Devices      []Device `cbor:"4,keyasint,omitempty" json:"devices,omitempty"`
	// "registers" (Modbus): read Count registers from Register (1-based) of Devices[0]
	// with Function 3 (holding) or 4 (input)
	Register uint16 `cbor:"5,keyasint,omitempty" json:"register,omitempty"`
	Count    uint16 `cbor:"6,keyasint,omitempty" json:"count,omitempty"`
	Function uint8  `cbor:"7,keyasint,omitempty" json:"function,omitempty"`
}

type Reading struct {
	Name  string  `cbor:"0,keyasint" json:"name"`
	Value float64 `cbor:"1,keyasint" json:"value"`
	Unit  string  `cbor:"2,keyasint,omitempty" json:"unit,omitempty"`
}

// Object is a BACnet object read for readings.
type Object struct {
	Type     uint16 `cbor:"0,keyasint" json:"t"`
	Instance uint32 `cbor:"1,keyasint" json:"i"`
}

type Device struct {
	Protocol string    `cbor:"0,keyasint" json:"protocol"`
	IP       string    `cbor:"1,keyasint" json:"ip"`
	Port     uint16    `cbor:"2,keyasint,omitempty" json:"port,omitempty"`
	Unit     uint8     `cbor:"3,keyasint,omitempty" json:"unit,omitempty"`     // Modbus unit id
	Instance uint32    `cbor:"4,keyasint,omitempty" json:"instance,omitempty"` // BACnet device instance
	Vendor   string    `cbor:"5,keyasint,omitempty" json:"vendor,omitempty"`
	Model    string    `cbor:"6,keyasint,omitempty" json:"model,omitempty"`
	Name     string    `cbor:"7,keyasint,omitempty" json:"name,omitempty"`
	Firmware string    `cbor:"8,keyasint,omitempty" json:"firmware,omitempty"`
	Status   string    `cbor:"9,keyasint,omitempty" json:"status,omitempty"`
	Readings []Reading `cbor:"10,keyasint,omitempty" json:"readings,omitempty"`
	Objects  []Object  `cbor:"11,keyasint,omitempty" json:"objects,omitempty"` // BACnet: what to read
	Error    string    `cbor:"12,keyasint,omitempty" json:"error,omitempty"`
	VendorID uint16    `cbor:"13,keyasint,omitempty" json:"vendorId,omitempty"` // BACnet vendor identifier
}

type State struct {
	Protocol string   `cbor:"0,keyasint" json:"protocol"`
	Running  bool     `cbor:"1,keyasint,omitempty" json:"running"`
	Started  int64    `cbor:"2,keyasint,omitempty" json:"started,omitempty"`
	Finished int64    `cbor:"3,keyasint,omitempty" json:"finished,omitempty"`
	Total    int      `cbor:"4,keyasint,omitempty" json:"total"`
	Scanned  int      `cbor:"5,keyasint,omitempty" json:"scanned"`
	Found    []Device `cbor:"6,keyasint,omitempty" json:"found"`
	Error    string   `cbor:"7,keyasint,omitempty" json:"error,omitempty"`
	// Registers: the values a "registers" request read
	Registers []uint16 `cbor:"8,keyasint,omitempty" json:"registers,omitempty"`
	// Identity: what an "identify" request got back, one line per field or answer
	Identity []string `cbor:"9,keyasint,omitempty" json:"identity,omitempty"`
}
