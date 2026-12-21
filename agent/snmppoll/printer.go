package snmppoll

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// Printers of every make implement the Printer MIB (RFC 3805) next to HOST-RESOURCES:
// Canon, HP, Ricoh, Kyocera, Xerox, Konica Minolta, Brother, Lexmark, Epson, Sharp...
//
// Supplies (toner, drums, waste toner...) go in category "supplies" and paper trays in
// "paper", one metric each: Value is the percentage left (nil when the printer only
// says "some left" or nothing), Text is "colour|kind|level|max|unit" for the node sheet.

const (
	prt          = "1.3.6.1.2.1.43"
	prtSupplies  = prt + ".11.1.1"
	prtColorant  = prt + ".12.1.1.4"
	prtInput     = prt + ".8.2.1"
	prtLife      = prt + ".10.2.1.4"
	prtAlertDesc = prt + ".18.1.1.8"
	prtDisplay   = prt + ".16.5.1.2"
	prtSerial    = prt + ".5.1.1.17"
	hrPrinter    = "1.3.6.1.2.1.25.3.5.1"
	hrDevType    = "1.3.6.1.2.1.25.3.2.1.2"
	hrDevDescr   = "1.3.6.1.2.1.25.3.2.1.3"
)

// CatSupplies and CatPaper hold printer consumables and input trays.
const (
	CatSupplies = "supplies"
	CatPaper    = "paper"
	CatPrinter  = "printer"
)

func probePrinter(s *session) bool {
	name, ok := s.next(prtSupplies)
	return ok && strings.HasPrefix(name, prtSupplies+".")
}

var supplyKinds = map[int]string{
	3: "toner", 4: "waste toner", 5: "ink", 6: "ink cartridge", 7: "ink ribbon", 8: "waste ink", 9: "drum",
	10: "developer", 11: "fuser oil", 12: "solid wax", 13: "ribbon wax", 14: "waste wax", 15: "fuser",
	16: "corona wire", 17: "fuser oil wick", 18: "cleaner unit", 19: "fuser cleaning pad", 20: "transfer unit",
	21: "toner cartridge", 22: "fuser oiler", 23: "water", 24: "waste water", 26: "waste paper",
	27: "binding supply", 28: "banding supply", 29: "stitching wire", 30: "shrink wrap", 31: "paper wrap",
	32: "staples", 33: "inserts", 34: "covers",
}

var supplyUnits = map[int]string{
	7: "impressions", 8: "sheets", 11: "hours", 13: "tenths of grams", 15: "tenths of ml", 18: "items", 19: "%",
}

var printerStates = map[int]string{1: "other", 2: "unknown", 3: "idle", 4: "printing", 5: "warming up"}

// hrPrinterDetectedErrorState bits, first octet high bit first
var printerErrors = []string{
	"low paper", "no paper", "low toner", "no toner", "door open", "jammed", "offline", "service requested",
	"input tray missing", "output tray missing", "supply missing", "output nearly full", "output full",
	"input tray empty", "maintenance overdue",
}

// collectPrinter reads printer status, consumables, trays, page counts and alerts.
func collectPrinter(s *session, r *result) {
	n := r.node
	// the printer's hrDevice entry gives the model; its status and error bits
	types, descrs := s.walk(hrDevType), s.walk(hrDevDescr)
	for _, i := range types.keys() {
		if str(types[i]) == "1.3.6.1.2.1.25.3.1.5" { // hrDevicePrinter
			if d := descrs.str(i); d != "" && n.Model == "" {
				n.Model = d
			}
			break
		}
	}
	if n.Model == "" {
		n.Model = n.SysDescr
	}
	st, errs := s.walk(hrPrinter+".1"), s.walk(hrPrinter+".2")
	for _, i := range st.keys() {
		if v := st.num(i, 1); v != nil {
			r.m(CatPrinter, "pr.status", "Printer status", v, "", printerStates[int(*v)])
		}
		break
	}
	for _, i := range errs.keys() {
		b, _ := errs[i].Value.([]byte)
		var list []string
		for bit, name := range printerErrors {
			if bit/8 < len(b) && b[bit/8]&(0x80>>(bit%8)) != 0 {
				list = append(list, name)
			}
		}
		txt := "none"
		if len(list) > 0 {
			txt = strings.Join(list, ", ")
		}
		r.m(CatPrinter, "pr.errors", "Errors", nil, "", txt)
		break
	}
	v, _ := s.get(prtSerial + ".1")
	r.m(CatPrinter, "pr.serial", "Serial number", nil, "", scalarStr(v, prtSerial+".1"))
	life := s.walk(prtLife)
	for k, i := range life.keys() {
		label := "Page count"
		if k > 0 {
			label = "Page count " + i
		}
		r.m(CatPrinter, "pr.pages."+i, label, life.num(i, 1), "", "")
	}
	alerts := s.walk(prtAlertDesc)
	shown := 0
	for _, i := range alerts.keys() {
		if a := strings.TrimSpace(alerts.str(i)); a != "" && shown < 6 {
			shown++
			r.m(CatPrinter, fmt.Sprintf("pr.alert%d", shown), "Alert", nil, "", a)
		}
	}
	disp := []string{}
	for _, p := range s.walk(prtDisplay) {
		if t := strings.TrimSpace(str(p)); t != "" {
			disp = append(disp, t)
		}
	}
	if len(disp) > 0 {
		r.m(CatPrinter, "pr.display", "Display", nil, "", strings.Join(disp, " · "))
	}

	// supplies
	colorants := s.walk(prtColorant)
	desc, typ, class, unit, maxc, lvl, col := s.walk(prtSupplies+".6"), s.walk(prtSupplies+".5"), s.walk(prtSupplies+".4"),
		s.walk(prtSupplies+".7"), s.walk(prtSupplies+".8"), s.walk(prtSupplies+".9"), s.walk(prtSupplies+".3")
	lowest := math.Inf(1)
	for _, i := range union(desc, lvl) {
		dev, _, _ := strings.Cut(i, ".")
		kind := ""
		if t := typ.num(i, 1); t != nil {
			kind = supplyKinds[int(*t)]
		}
		receptacle := false
		if c := class.num(i, 1); c != nil && *c == 4 {
			receptacle = true
		}
		colour := ""
		if ci := col.num(i, 1); ci != nil && *ci > 0 {
			colour = strings.ToLower(colorants.str(dev + "." + strconv.Itoa(int(*ci))))
		}
		label := or(desc.str(i), or(strings.TrimSpace(colour+" "+kind), "supply "+i))
		pct, text := supplyLevel(lvl.num(i, 1), maxc.num(i, 1), unit.num(i, 1))
		if receptacle {
			kind += " (space left)"
		}
		if pct != nil && !receptacle && *pct < lowest {
			lowest = *pct
		}
		r.m(CatSupplies, "pr.s."+i, label, pct, "%", strings.Join([]string{colour, kind, text}, "|"))
	}
	if !math.IsInf(lowest, 1) {
		r.m(CatPrinter, "pr.lowest", "Lowest supply", snmp.F(lowest), "%", "")
	}

	// paper trays
	iname, idesc, imedia, imax, ilvl := s.walk(prtInput+".13"), s.walk(prtInput+".18"), s.walk(prtInput+".12"), s.walk(prtInput+".9"), s.walk(prtInput+".10")
	for _, i := range union(iname, ilvl) {
		label := or(iname.str(i), or(idesc.str(i), "Tray "+i))
		pct, text := supplyLevel(ilvl.num(i, 1), imax.num(i, 1), snmp.F(8))
		r.m(CatPaper, "pr.in."+i, label, pct, "%", strings.Join([]string{"", imedia.str(i), text}, "|"))
	}
}

// supplyLevel turns a Printer-MIB level and capacity into a percentage and a description.
// Levels below zero are -1 "not reported", -2 "unknown", -3 "some left".
func supplyLevel(level, maxCap, unit *float64) (*float64, string) {
	if level == nil {
		return nil, "not reported"
	}
	switch {
	case *level == -3:
		return nil, "some left"
	case *level == -2:
		return nil, "unknown"
	case *level < 0:
		return nil, "not reported"
	}
	u := ""
	if unit != nil {
		u = supplyUnits[int(*unit)]
	}
	if u == "%" {
		return snmp.F(math.Min(100, *level)), fmt.Sprintf("%g %%", *level)
	}
	if maxCap != nil && *maxCap > 0 {
		p := math.Round(math.Min(100, 100**level / *maxCap))
		return &p, strings.TrimSpace(fmt.Sprintf("%g of %g %s", *level, *maxCap, u))
	}
	return nil, strings.TrimSpace(fmt.Sprintf("%g %s", *level, u))
}
