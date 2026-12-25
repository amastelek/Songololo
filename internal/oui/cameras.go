package oui

// Makers of cameras and little else, for the camera pings (Songololo). Matched like
// orgAliases, and before them: Samsung Techwin (now Hanwha) made the cameras, not the phones.
//
// Left out: makers whose cameras can't be told from their other products by the MAC address
// (TP-Link, Ubiquiti, Sony, Panasonic, Honeywell, Wyze), and Ring and Arlo, whose battery
// cameras sleep and don't answer pings.
var cameraMakers = []struct{ match, name string }{
	{"hikvision", "Hikvision"}, {"dahua", "Dahua"}, {"axis communications", "Axis"},
	{"zhejiang uniview", "Uniview"}, {"hanwha techwin", "Hanwha"}, {"samsung techwin", "Hanwha"},
	{"bosch security", "Bosch Security"}, {"vivotek", "Vivotek"}, {"mobotix", "Mobotix"},
	{"i-pro co", "i-PRO"}, {"hangzhou ezviz", "Ezviz"}, {"hangzhou huacheng", "Imou"},
	{"reolink", "Reolink"}, {"amcrest", "Amcrest"}, {"milesight", "Milesight"},
	{"xiamen milesight", "Milesight"}, {"tiandy", "Tiandy"}, {"tvt co", "TVT"},
	{"provision-isr", "Provision-ISR"}, {"verkada", "Verkada"}, {"ava security", "Ava"},
	{"geovision", "GeoVision"}, {"acti corp", "ACTi"}, {"arecont vision", "Arecont Vision"},
	{"flir systems", "FLIR"}, {"march networks", "March Networks"}, {"lorex", "Lorex"},
	{"swann comm", "Swann"}, {"aditya infotech", "CP Plus"}, {"cp plus", "CP Plus"},
	{"kbvision", "KBVision"}, {"zhuhai raysharp", "Raysharp"}, {"sunell", "Sunell"},
	{"jovision", "Jovision"}, {"digital watchdog", "Digital Watchdog"}, {"speco tech", "Speco"},
	{"merit li-lin", "LILIN"}, {"dallmeier", "Dallmeier"}, {"infinova", "Infinova"},
	{"instar deutschland", "INSTAR"},
}

// Registered to Motorola Solutions, which bought these makers.
var cameraPrefixes = map[string]string{
	"00047D": "Pelco",
	"001885": "Avigilon",
	"001F92": "Avigilon", // VideoIQ
}

// CameraMakers returns the names that Lookup gives to makers of cameras.
func CameraMakers() []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for _, m := range cameraMakers {
		add(m.name)
	}
	for _, name := range cameraPrefixes {
		add(name)
	}
	return out
}
