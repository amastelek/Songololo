# Songololo

**Version in this package: 0.57.0** (hub and agent; run `songololo-hub --version`). See [Versions](#versions).

Songololo is a fork of [Beszel](https://github.com/henrygd/beszel) (MIT licence). It turns the Beszel agent into an SNMP (and Modbus TCP) poller and the Beszel
web UI into the replacement for the NeDi GUI. The SNMP devices an agent polls show up as
**SNMP Nodes** on that agent's system page, in the same way as Docker containers and
Proxmox guests. A separate page lists all nodes and another reports energy per month.

Based on henrygd/beszel at commit `11b0824` (after 0.21.2, on the way to 0.22); this
repository keeps Beszel's full history, with Songololo on top. Beszel's own README is in
[README-BESZEL.md](README-BESZEL.md). The agent and hub still speak the Beszel protocol, and the
API paths stay under `/api/beszel/`, so upstream agents keep working with the hub.

Install: download `songololo.zip` from
[Releases](https://github.com/amastelek/Songololo/releases) and see [INSTALL.md](INSTALL.md),
which also covers building from source. `supplemental/` is Beszel's packaging (Docker,
Debian, guides) and hasn't been adapted for Songololo.

To release: set `Version` in `beszel.go`, add the version's row to [Versions](#versions),
commit, and push a tag `v<version>`. The Release workflow builds the hub and agent for
Linux amd64 and arm64 and attaches `songololo.zip` to a GitHub release; it refuses a tag
that doesn't match `beszel.go`.

The binaries are built with `-tags no_self_update`, so `update` can't replace them with
upstream Beszel releases.

## What gets polled

The agent ports the collectors from the NeDi `envi.py` module (same OIDs and scales):

| Profile | Devices | Readings |
| --- | --- | --- |
| `apc-rpdu2` | APC/Schneider rack PDUs (AP84xx/AP86xx/AP88xx, rPDU2) | power, peak, VA, PF, kWh counter per PDU, phase current/voltage/power |
| `apc-rpdu` | 1st generation APC rack PDUs | power, VA, bank loads (no kWh counter: integrated on the hub) |
| `apc-isx` | APC/Schneider InfraStruXure PDR/PDU panels, PDM modules | system power and kWh, phases, subfeeds, PDM outputs, breakers |
| `modbus` | Schneider PowerLogic meters over Modbus TCP (PM5xxx, PM8xxx, iEM) | kWh counter (register 3204 INT64 by default) |
| `liebert` | Liebert/Vertiv CRAC/CRAH/PDX (LIEBERT-GP), older units via env tables | return/supply air, humidity, setpoints, fan, compressor, alarms |
| `pcoweb` | Airedale (Carel pCOWeb card) | analog/integer/digital variables, named through labels |
| `mikrotik` | MikroTik RouterOS v6/v7 | CPU, memory, temperatures, voltage, current, power, fans, PSU, wireless clients |
| `unifi-ap` | UniFi APs (UBNT-UniFi-MIB) | radios, channels, stations per radio/VAP, CPU, memory |
| `printer` | any printer or MFP with the Printer MIB (Canon, HP, Ricoh, Kyocera, Xerox, Konica Minolta, Brother, Lexmark, Epson...) | toner/ink/drum/waste levels per colour, paper trays, status, error flags, page count, alerts, panel text |
| `cisco-env` | Cisco IOS, IOS-XE, NX-OS (CISCO-ENVMON, CISCO-ENTITY-SENSOR, CISCO-ENTITY-FRU-CONTROL) | temperatures with thresholds and state, fans, power supplies |
| (any) | everything with SNMP | system group, CPU/memory (HOST-RESOURCES, UCD, Cisco), ENTITY-SENSOR temperatures, PoE budget, IF-MIB interfaces with rates and errors |

Detection runs on the first poll and again every 24 hours.

### Printers

Every device is checked for the Printer MIB (RFC 3805) at detection, whatever its
vendor. A printer's node sheet shows **Toner and supplies** (a level bar per toner, ink,
drum and waste container, in its colour, red at 10 % and amber at 25 %) and **Paper
trays**, plus status, error flags (low toner, jammed, door open...), page count, current
alerts and the panel text. The overview lists the lowest supply. Where a printer only
says "some left" or "unknown" the bar is hatched. Printers list their RAM with nothing
used, so memory isn't shown for them.

### Neighbours

The **Neighbours** page (the waypoints icon in the top bar, 0.28.8) lists every LLDP and
CDP neighbour Songololo knows: what each polled SNMP device reports on its ports (with its
MAC tables, every 10 minutes), and what each agent host sees on its own interfaces. For the
agent hosts the agent asks lldpd (`lldpcli -f keyvalue show neighbors`) along with the
host's neighbour table, so "Agent host neighbours" must be on in Settings > Nodes. The
agent installer installs lldpd where the system packages it, enables it, turns on CDP
reception where the distribution has an options file that sets nothing yet, and adds the
agent's user to lldpd's group so it can read lldpd's socket; `--no-lldpd` skips all that.
A neighbour that is a polled device too is marked "polled"; addresses link to the
neighbour's web page.

The slider **SNMP MAC neighbours** (on by default, kept per browser) adds the polled SNMP devices that don't tell over
LLDP or CDP where they are connected, found by their MAC address on the port of a polled switch; the wires on the
Buildings page and in its PDF use the same. Nodes that aren't polled over SNMP are only on the Nodes page. *Maybe
indirect* means that more is on that port, so something that isn't polled can be in between.

### Upstream switch

The details of a device say which switch and port it is connected to: from LLDP or CDP when one of
them tells, else from the switch port that has learned its MAC address. "Maybe through another
device" means that more is behind that port, or that the hub has only just started. It is Unknown
when no polled switch has the device on a port. For a switch, router or firewall it lists the ones
it is connected to. The Buildings page draws the same connections.

### Routing table

The details of a router or firewall have a **Routes** button. The agent then reads the routing table over
SNMP: network, next hop (by name where it is known), interface, protocol and metric. Type an IP address to
see the route the device takes to it, or a part of a network, next hop, interface or protocol to filter.
Of a table with more than 2000 routes the first 2000 are read, and an address is looked up on the device
itself. Of the three SNMP tables for this it takes the first that the device has. Policy routing isn't in them.
Read-only users don't see the button.

### Device types

The SNMP table's Device column has an icon and a type for each device (0.28.1): router,
firewall, switch, access point, PDU, power distribution, UPS, power meter, cooling,
environment sensor, gateway, printer, camera, storage, server or PLC (Phoenix Contact
AXC/ILC/PLCnext, Siemens SIMATIC S7, Allen-Bradley Logix, Modicon, WAGO, Beckhoff; 0.28.6).
The agent decides it, in
this order: the profiles the device answered (a UniFi AP, an APC rack PDU or panel,
Liebert or pCOWeb cooling, a printer); what the device says it is (its model, description
and maker: Catalyst and other switch models, ISR and UniFi gateways, FortiGate and other
firewalls, EGX gateways, AKCP sensors, Windows hosts); wireless clients (an access point);
then what it can do over standard MIBs: a bridge with 4 or more ports and 8 or more
interfaces is a switch, IP forwarding without a bridge a router, and a device that only
serves the application layer a server. Its name is used last.

The model comes from the device's description where it gives one (Cisco's IOS image
"C2960X Software" is a Catalyst 2960X; UniFi, MikroTik, Schneider and RT Systems forms),
with the ENTITY-MIB model name (entPhysicalModelName, the part number of the chassis, such
as WS-C2960X-48LPS-L) added in brackets, or used on its own where the description names no
model. It is read with the profiles, so once a day. Devices on agents before
0.28.1 get a guess in the UI from the same words, without the capabilities.

### Devices that report as Net-SNMP

Many devices run the stock Net-SNMP agent and report its generic sysObjectID
(`1.3.6.1.4.1.8072.3.2.10`): UniFi switches and gateways, NAS boxes, OpenWrt routers,
appliances on embedded Linux. For these the agent works out the maker at detection time
from, in order:

1. a vendor MIB the device implements (the first enterprise subtree other than UCD and
   Net-SNMP, e.g. 6574 Synology, 24681 QNAP),
2. the SNMP configuration (UniFi switches and gateways use the VACM group `UBNT_public`),
3. the enterprise number in the SNMP engine ID,
4. the IEEE registered maker of its MAC address (bridge address, engine ID or first port).

The node sheet shows how the vendor was found ("Vendor identified by") and the MAC maker.
Makers of network chips and mainboards (Intel, Realtek, Broadcom, ASUS...) are shown as
the MAC maker but not used as the vendor, so a Linux server stays "Net-SNMP".

The MAC registry is built into the agent (`tools/gen-oui.py` regenerates it). Where the
agent's host has a newer copy it is read too: `/usr/share/hwdata/oui.txt` (openSUSE,
Fedora: `hwdata`), `/usr/share/ieee-data/oui.txt` (Debian, Ubuntu: `ieee-data`), or a file
named by `SONGOLOLO_OUI_FILE`.

UniFi switches don't give temperature, fan, PSU or PoE readings over SNMP; only the UniFi
Network controller has them.

Memory on Linux-based devices (HOST-RESOURCES or UCD) is counted the way `free` counts
it: buffers and page cache are not "used".

## Using it

1. Install `songololo-hub` (see INSTALL.md). The hub serves the agent and an installer at
   `/api/beszel/agent/install.sh`, so **Add System > Copy Linux command** installs the agent on
   any Linux box (amd64/arm64) that can reach the hub. The agent needs no extra setup; it advertises the SNMP poller to the hub.
   Upstream Beszel agents keep working but get no SNMP devices.
2. Open **SNMP Nodes** (router icon in the top bar) or a system page, and use **Add device**
   or **Discover**. Each device is polled by the agent you pick, from that agent's network.
3. **Test** in the device dialog makes the agent poll the settings once and shows what it found.

### Comments

Every node in the Nodes table and every interface of an SNMP device (in the device sheet) has a
comment icon. Grey means no comment: hover shows **Add**, a click opens a box for up to 160
characters. Green means there is one: hover shows it and who wrote it, a click edits it, and
clearing it (or **Delete**) removes it. Comments are stored in the `comments` collection, keyed
by MAC (`node|<mac>`) or by device and interface index (`if|<device>|<ifIndex>`), so a node keeps
its comment when it moves port or IP. Everyone who can see the system sees them; read-only
users can't change them.

### Feature switches

The icon with the arrow, next to the filter of **SNMP Nodes**, downloads the table as a PDF: all pages of it, with the
filter, sliders, order and columns that are on the page, and the location of each device. It begins with totals and
the devices that are down or can't be read completely.

The SNMP Nodes, Neighbours, Nodes, Energy and Cooling tables each have an **On/Off** slider by
their title. All are on by default. Switching one off stops the work behind it, for every user,
and the table collapses to a "Switched off" note:

| Switch | Off means |
| --- | --- |
| SNMP | the agents get an empty device list and stop polling; the SNMP snapshot clears |
| LLDP | LLDP/CDP neighbours from devices and agent hosts are dropped and not shown |
| Nodes | no Nodes rebuilds or database writes, no weekly scan; tables are kept in memory, so switching on catches up |
| Energy | no Modbus checks or scans, and no monthly kWh accounting from SNMP meters |
| Cooling | collapses the Cooling page |
| Modbus | no Modbus field scans or reads (power meters) |
| BACnet | no BACnet field scans or reads (cooling controllers and power meters) |
| Speed test | off by default; on means each agent runs a daily speed test and you can run one on demand |
| MQTT | off by default; on means brokers are probed and re-read, off stops all of it |
| IOT | on by default; off stops reading the cameras |

Read-only users see the sliders but can't move them. The states are stored in
`songololo_settings` (key `features`); the API is `GET`/`PUT /api/beszel/features` with a body
such as `{"energy": false}`.

### Radio

**Settings > Radio** plays Hot 102.7FM, Radio 702, Lekker FM, Country Vibes or a station of your own (by the address of its stream) while a page of the hub is open, with a volume. It is off by
default, and set per browser, so a screen on the wall can stay silent. The speaker in the menu bar pauses it. The
browser gets the stream from the station itself, so the computer you look from needs internet, not the hub. After a
page is loaded, browsers only play sound after a first click or key. With several tabs open, the one that started last plays.
The stations can move their streams; the addresses are in `internal/site/src/lib/radio.ts`.

### Outage notices

The hub reads your internet provider's news feed (RSS or Atom) once an hour, and shows what is new in the RAG
INFRA line of the landing page: amber, or green when the title says that it is resolved. Hover to stop it and read the
notice. It stays for two hours, counted from when the hub first saw it; a notice that is changed shows again.
When the hub starts, when an agent comes back after it was down, and with **Read it now** in the settings, those
of the last 24 hours show again.

SNMP devices are in the same line: red while one is down, amber when it restarted and green when it is back, for the same
number of hours. Hover for the times. With more than six down at once they are one notice. The Nodes ticker has the
events themselves.

**Settings > Outage notices** has a switch for each, the address of the feed, the hours, and what the last reading found.

**Webhook.** On the same page is a webhook for a monitoring service, off by default. The service posts JSON:

```json
{"event": "down", "title": "Site is down", "text": "No answer", "monitor_id": 17, "link": "https://..."}
```

`event` is `down` (red), `degraded` (amber), `up` (green) or `test`; other usual names for these fields are understood
too. What is down stays in the line until the same monitor is up again, a day at most; a test stays for 10 minutes. The hub answers 200.

* The address works on the hub's own port, over HTTP or whatever the hub is on.
* **HTTPS port** opens a second port that has the webhook and nothing else of the hub. For a service on the internet, point a
  host name at your public address, forward port 443 there to this port, and fill in the name: the hub then gets
  a certificate from Let's Encrypt at the first connection. Without a name the certificate is self-signed. Open the port in the
  hub's firewall too, for example `sudo firewall-cmd --permanent --add-port=8443/tcp && sudo firewall-cmd --reload`.
* The random part of the address is the password. **New address** makes another.

### Connectivity SLA and speed tests

Two widgets sit above the systems list on the landing page.

**Connectivity SLA** turns the packet loss of the network monitors in the **Internet Probe**
group into an uptime figure (0% loss is 100% uptime) for the last hour, 24 hours and 30
days. It runs one probe interval (10 minutes by default) behind, so it only shows time that
has been measured. A probe's result holds until the next one; when no probe arrives for more
than two intervals, the time counts as down, also when it was the agent or hub that was off.
Put the internet links you want measured in a monitor group named
"Internet Probe" (or "Internet Probes"). Every system has its own SLA, because agents can be at
different sites with an internet line each; a paused system is left out. The speed test beside it
is per system too. With more than one system the two widgets show one at a time and move on together
every 20 seconds. They wait while the pointer is on them. The dots go to a system; under the SLA they
have the colour of its last hour, so trouble at another site shows right away.

**Locations.** Set the SNMP location (`sysLocation`) of a device to `Building.Area.Placement`,
such as `RandviewDC.CarrierHotel.JanitorRack`. The pin by the device's name in the SNMP table shows
it on hover; it is faint, and all three are "Not defined", when the location isn't set or has no dot. The pin in the filter box lists
what was found, with counts. Tick more than one to see them all; the areas follow the buildings
ticked, and the placements the areas. Capitals don't matter, a placement can be left out, and
further dots belong to the placement. A device that is down keeps its last location.

**Buildings.** The first icon in the menu. It is drawn from the devices' locations: placements are
racks, with a device per unit showing its status colour, category and maker. Hover for the details,
click to open the device. The wires
of that device light up, with the traffic at the last poll on them: down is to the device, up is
from it. It is what the interface counts, so it includes gear behind the port that isn't polled. It is
Unknown when neither end says which interface it is, and when several devices share a port. With many wires close together, a label moves
along its wire, or is left out when there is no room. Devices without a usable location are at the bottom, under Not defined.
**Arrange** lets you add, rename and remove places and move devices: drag one, or click several
(or find them and choose Select) and then "Put here" on the placement. A place with devices in it
can't be removed. **PDF** downloads the whole diagram, whatever is typed in the search box, followed by
a table of all devices.

**Wires.** The Buildings page draws how the devices are connected; the Wires button hides them. Hover
a device to bring its wires to the front and to see each port. Blue is what a device reports over
LLDP or CDP. Amber is worked out from the MAC tables: a device is connected to the switch port that
has learned its MAC address, unless another polled switch is in between. An uplink has learned the
addresses of everything behind it, so it gets no wires to those devices: a device that is only seen on
uplinks has no wire. Green and thicker is from
switch to switch, and violet goes to a device under Not defined, whichever way they are known.
Dotted goes to an access point. Dashed means the port has
more devices behind it, so something that isn't polled can be in between. A device stays without a
wire when no polled switch has its MAC address on a port. The tables are read every 10 minutes, so
after a hub start it takes that long before every wire is there.

**Overriding the location.** Moving a device on the Buildings page is the same as switching on
"Override the location" when editing it: Songololo uses that location everywhere instead of the
SNMP one. Renaming a place does this for all devices in it. Nothing is written to the device, and
switching it off brings back what the device reports. The switch works per address: for a device
polled at several, moving it on the Buildings page sets them all.

**Sensor alarms.** The hub records what devices report as wrong (`sensor_alarms`, kept for 30
days) and shows it in the Sensors ticker until it is over, and in green for an hour after. Alike
alarms of one device are one line. They come first and again between the readings. An alarm is over after 5 minutes without it. Covered:

| Device | Alarms |
|---|---|
| AKCP | the sensor's own status (temperature, humidity, fire, flood, contacts); unknown states of fire, smoke and water contacts count as critical |
| Liebert | the unit's active alarms (`lgpConditionsTable`) and its system status |
| UPS | on battery, bypass, battery low or due for replacement, overload, and the UPS-MIB alarm list |
| Cisco, MikroTik | power supplies, fans and temperatures |
| APC rack PDU, InfraStruXure | near overload (warning), overload (critical); breakers at 90% and 100% |
| pCOWeb (Airedale) | digital variables you labelled as an alarm, fault, failure, trip, leak, smoke or fire |
| Any | AKCP, Cisco, ENTITY-SENSOR and UPS sensors that haven't reported for 15 minutes (warning) |

Critical alarms are sent to the email addresses and webhooks of everyone with access to the
system, one message per device. Fire, water, power supply and UPS alarms go out at once; others at
most every 15 minutes per device, and the same one at most once an hour. Another message follows
when they are over. Quiet hours apply. The switch is under Settings, Notifications.

**Nodes ticker.** The hub compares each SNMP poll and each MAC table with the one before and
keeps what changed for 7 days; the ticker shows the last 24 hours (spikes: 2 hours).

- A reboot is an uptime lower than at the previous poll. The 497-day restart of the SNMP
  uptime counter isn't one.
- A poll round is complete when the agent has polled every device again, or after 5 minutes.
  Each agent has one poll event with a running number, updated in place.
- A spike is a port with more than twice its traffic of the previous poll and at least
  10 Mbps, reported at most once per port every 10 minutes. Set `NODE_SPIKE_MIN_MBPS` in the
  hub's environment to change the minimum.
- Ports: only links to other polled devices or LLDP/CDP neighbours, else every PC switched off
  at night is an event. `NODE_PORT_EVENTS=all` in the hub's environment reports every port. A
  link that changes more than three times in ten minutes is reported once as unstable.
- Errors: at least 100 on a port in 10 minutes, spread over three polls or more, reported at
  most once per port every 6 hours.
- An IP conflict is an address that goes from one MAC address to another and back within two
  hours in the same ARP table. These tables are read every 10 minutes, so it takes a while to show.
- A moved node went from one access port to another; Wi-Fi clients and nodes only seen on
  uplinks are left out.
- The daily summary comes at 07:00 in the hub's time zone.
- A node (MAC address) is gone when it has been missing from every table for 15 minutes, as
  switches forget quiet hosts after 5. More than five changes on one switch show as one event.

**Device pings and status.** The hub gives every SNMP device a ping monitor, every minute, in
a group for its type (Switches, Access points, ...), once its first poll shows the type. A
device you ping already keeps its own monitor. Delete a device's monitor and it stays away;
delete the device and its monitor goes too. `DEVICE_PINGS=false` in the hub's environment stops
adding them. The status below the tickers is worked out from the SNMP poll and the ping:

- Red: no answer to either.
- Amber: only one of the two is answered, 5% or more of the last hour's pings are lost, the
  device restarted in the last hour, or it reports a critical alarm.
- Green: all is well. A device that never answers pings is judged on SNMP alone.
- Grey: no poll in the last 15 minutes.

**Camera pings (RAG IOT).** Nodes of a camera maker get a ping monitor every 5 minutes in
the group Cameras, from the agent whose switches see them. The monitor has the name of your comment
on the node, or else the maker and address, and follows the camera to another address. Delete a
monitor and that camera stays away. `DEVICE_PINGS=false` stops these too.

The maker comes from the MAC address: Hikvision, Dahua, Axis, Uniview, Hanwha (Samsung Techwin),
Bosch Security, Avigilon, Pelco, Vivotek, Mobotix, i-PRO, Ezviz, Imou, Reolink, Amcrest, Milesight,
Tiandy, TVT, Provision-ISR, Verkada, Ava, GeoVision, ACTi, Arecont Vision, FLIR, March Networks, Lorex,
Swann, CP Plus, KBVision, Raysharp, Sunell, Jovision, Digital Watchdog, Speco, LILIN, Dallmeier, Infinova
and INSTAR (`internal/oui/cameras.go`). Not included: makers whose cameras can't be told from their
other products that way (TP-Link, Ubiquiti, Sony, Panasonic, Honeywell, Wyze), and Ring and Arlo,
whose battery cameras sleep. A recorder, gateway or alarm panel of a listed maker is pinged as well.

- Red: the last two pings weren't answered.
- Amber: the last ping wasn't answered, or a quarter of the last hour's.
- Grey: no recent ping, or it has never answered one.

The hover has a camera icon: green when the IOT app can read the camera, and then a link to it there, else grey.

To keep the Nodes ticker quiet, a camera is only reported after two lost pings and when it has
answered before, and more than three at once are one event.

**Vulnerability report.** The **Report** button on the Nodes page makes a PDF of the top five
vulnerabilities per node with a short description and mitigation. The hub looks the CVE
numbers up at `cveawg.mitre.org` (allow outbound HTTPS to it; `CVE_API_URL` sets a mirror) and
keeps the answers for 60 days.

The report starts with what [Shodan](https://www.shodan.io) knows about the public addresses of your agents: open
ports, with those that are better not reachable from the internet first, software, and the ten worst known
vulnerabilities of each address, those that attackers are known to use on top. The hub asks
`internetdb.shodan.io` and `cvedb.shodan.io`, without a key, when a report is made, and keeps the answers for 12
hours. For this the public addresses of the agents, and CVE numbers, are sent to Shodan; nothing else about your
network is. An agent finds its address like it does for **BGP info**. Shodan renews this data weekly, matches by
version only, and its InternetDB is free for non-commercial use: a company may use it, but not in a product it sells.

**Speed test** (off by default; the antenna-dial icon in the top bar) has each agent run an
[Ookla speedtest CLI](https://www.speedtest.net/apps/cli) test once a day at a random time
between midnight and 8am, kept for 30 days. The agent installer adds the CLI. The **Speed
test** page shows each agent's download, upload, ping and jitter with a 30-day chart, an
on/off slider, and a **Test now** button for an on-demand test; the landing page shows the
latest result with a 30-day sparkline. The CLI must be installed on the agent (the
installer does this unless you pass `--no-speedtest`).

### IOT: the cameras

The **IOT** page (the camera icon in the top bar) shows what the cameras and recorders among the
nodes say about themselves: name, model, serial number, firmware and its date, uptime, resolution,
codec and frame rate, network settings, whether the clock is right and set by NTP, the memory card
or disks, and for a Hikvision recorder which of its cameras are offline. Click on a camera for all of it.

* **Which cameras.** The nodes of a camera maker (see Camera pings). Hikvision is read over ISAPI;
  Dahua, and the makers that sell its cameras (Amcrest, Imou, KBVision, CP Plus, Lorex), over the CGI
  HTTP API. Other makers are listed as Not supported.
* **When.** The agent that sees the cameras reads them all when it starts (within two minutes) and
  then once an hour, four at a time. **Read now** in a camera's details reads just that one.
* **Logins.** Admins add them in **Settings > Cameras**, for all cameras, Hikvision or Dahua. Each
  camera remembers the one that works. After a login is saved, the cameras that couldn't be read
  are tried again straight away. A user on the cameras that may only view is enough and safer than admin
  (a few readings may be missing then).
* **No lockouts.** Cameras lock an account after a few wrong passwords. So a login that a camera refuses
  isn't sent to it again for 50 minutes, and at most three are tried per hour.
* **Security.** The password is only sent to a camera as a digest; cameras that offer nothing but Basic
  authentication are not read. The agent only reads, and changes nothing on a camera. The logins are in the hub's
  database (`iot_logins`), readable for whoever has that file or its backups, and never leave it
  through the API.
* **Attention** means: the clock is more than a minute off, a card or disk has a fault, or a recorder
  has cameras offline. A Dahua camera doesn't say its time zone, so the agent's is assumed.

Not readable? For Dahua, switch on the CGI service on the camera (System > Safety on recent models); for both, set HTTP
authentication to Digest. Only ports 80 and 443 are tried.

### MQTT

The **MQTT** page (the antenna icon in the top bar) inventories the MQTT brokers on your
network. It is **off by default**; switch it on with the slider by the title. **Discover**
has each agent probe the MQTT ports (1883, and 8883 for TLS) of every address the Nodes
list knows on its system. Each probe tries an anonymous connection first and then a short
list of well-known broker defaults (admin/admin, mqtt/mqtt and the like) — the same idea
as SNMP discovery trying the `public` community, to inventory what is reachable on your own
network. A broker that refuses them all is marked **Needs auth**.

For each broker that answers, the page shows a broad overview, most of it read from
`$SYS/#`: the broker software and version, protocol, uptime, connected clients,
subscriptions and retained-message counts, how many topics it carries, and a sample of
those topics with a short payload preview. Click a broker for the full overview and its
topic sample.

For a broker that needs credentials, open it and add the username and password under
**Credentials**; they are stored for that broker only (hidden from the API, like SNMP
credentials) and used on every re-read. Saved brokers are re-read every 15 minutes to keep
the overview fresh. The probe speaks MQTT 3.1.1, which nearly every broker accepts.

### Network tools

The spanner in the menu. **Traceroute** shows the way from an agent to one, two or three targets
(addresses or host names, separated by commas) with [trippy](https://trippy.rs) 0.13.0, over ICMP,
UDP or TCP. The traces are drawn as one tree: hops that they share are one circle. Under it is a
table, hop by hop, with a column per target.

* Admins set the targets that the box starts with in **Settings > Network tools**. They are kept in the
  hub's database.
* It sends a round of probes a second and adds them up until you press **Stop**, leave the page
  or 15 minutes have passed. In a hidden browser tab it waits.
* Green: no loss. Amber: some, red: 10% or more. Many routers answer only some of the probes but
  pass everything on; loss that doesn't show further on isn't counted. A hop that never answers
  gets a ghost and is called Ghosting.
* Hops that are SNMP devices or nodes with a comment are shown by name. Hover for the details,
  among them the AS number, name and prefix of a public address. For those the hub asks
  [Team Cymru](https://www.team-cymru.com/ip-asn-mapping) over DNS, once a day per address; private
  addresses are never sent. They show a few seconds after the first round.
* A thin wire goes from the agent straight to each target (to one that doesn't answer, with the time to the last hop that does), with how long the whole way takes there and
  back.
* The table has the logo and the AS number of the network of each public address. The hub looks a network up on
  [PeeringDB](https://www.peeringdb.com) (its number is sent, and only for a public address that nobody announces the address itself, to see whether
  it is a port on an internet exchange) and takes its logo there, or else the icon of the
  website it names; so for this the hub visits those websites. It keeps them for 60 days in `<data dir>/asn-icons`. A
  network without one has a 🔍. Your own go in the vendor icons folder, as `as37100.png` or `seacom.png`.
* When the target doesn't answer, the trace ends in a red cross behind the last router that did.
* Read-only users can't start a trace.

**Ping** pings one target every second from an agent, until **Stop**, 1000 pings, or two and a half
minutes after the page is closed or out of reach (closing the page normally stops it at once). **Pause** stops the agent as well, and
**Resume** goes on with the same dots, figures and average; nothing is sent in between. Each
answer is a dot; hover for its time. The first five are grey and set the average. After that an
answer at or below the average is green, up to 4% above it a lighter green, up to 16% amber, and
slower than that red, darker the slower. Both levels come down by 1% for every full 100 ms of
average: 3% and 15% from 100 ms, 2% and 14% from 200 ms, to no less than 1% and 2%. Admins change all
three in **Settings > Network tools**. A bomb is a ping without an answer within two seconds. If
none of the first five is answered, the next five set the average. *Max* is the 95th percentile:
95 of 100 answers were that fast or faster. The time is measured on the agent. On a LAN, where an
answer takes a fraction of a millisecond, 16% is very little and many dots can be red.

**Performance** measures the throughput between your browser and an agent, down and then up. For the
time of the test the agent runs an [iperf3](https://github.com/esnet/iperf) 3.22.2 server, which only
listens on the host itself. A browser can't open plain TCP connections, so the page has an iperf3
client of its own, and the agent joins each of its WebSockets to a TCP connection to the server.

* The browser first tries to connect straight to the agent, on TCP port 45877 (`PERF_PORT` in the
  agent's settings; 0 turns this off). The port is only open during a test, and needs the random
  token of that test. When a firewall is in the way, or the hub is on HTTPS, the test goes by way of
  the hub, over the port the page came from. Then it measures both parts of the way, and the line
  above the result says so.
* The agent installers open TCP 45877 in the host's firewall: Windows Defender Firewall (a rule named
  *Songololo performance test*, for the agent's program only), firewalld, ufw, nftables or iptables.
  `--no-firewall` (Windows: `-NoFirewall`) leaves the firewall alone. On Windows an agent that was
  updated with **Update agent** adds the rule at its first test. On Linux only root can, so run the
  installer again. In nftables and iptables the rule isn't written to your own files: the agent's service
  adds it at every start. After you load your rules again, restart the agent. A firewall elsewhere in the
  network is yours to open; **System information** tells about the one on the host.
* iperf3 ends with the test, 20 seconds after the page is gone or out of reach, and after two minutes in any case. If
  the agent itself is killed, the operating system ends iperf3 with it.
* The table below has the earlier tests of all agents: the date, the address of the browser with its name if the hub
  knows it, the way, and both speeds. A test that was stopped isn't kept. The hub keeps the last 5000 and shows 500.
  Behind a proxy the address is the proxy's, unless its header is set as trusted in PocketBase's settings.
* One test at a time per agent. It uses all the bandwidth it can get for its duration.
* The browser is part of what is measured: beyond a few Gbps it is the limit, more so on a slow
  computer. For such links use iperf3 itself at both ends.

The agent installer puts trippy and iperf3 next to the agent. An agent that was updated with **Update agent**
gets it from the hub on its first trace, and again when the hub has another build. On Linux it needs `CAP_NET_RAW`, which the installer gives
the agent. On Windows it needs the *Songololo traceroute* rules in the firewall, which are added
with it: they let in the ICMP replies of routers. trippy is the work of its authors, under the
Apache License 2.0. iperf3 is by ESnet, under a BSD license; the Linux programs are built from its
source, the Windows one is by [userdocs](https://github.com/userdocs/iperf3-static).

**Subnets** is a subnet calculator. The arithmetic is done in the browser, for IPv4 and IPv6.

* Type an address with a prefix or a mask (`10.10.1.40/22`, `10.10.1.40 255.255.252.0`, a wildcard
  mask, `10.20/16`), a range (`10.0.0.10-50`) or a list of networks. A range or a list gives the fewest
  networks that make it up, and the smallest one that holds them all.
* The slider, - and +, the up and down arrow keys, or a click on a bit change the prefix. A double
  click on a bit of an IPv4 address turns it. Click a result to copy it.
* **Seen by the agents** lists the networks that the agents' hosts have an address in, with the number
  of addresses that are known. A dashed one is a /24 in which no agent has an address, but some
  addresses are known; its real mask can be another one. Networks inside a host, such as Docker's,
  come last. Click on one to look at it.
* **Seen by the hub** draws the addresses of an IPv4 network of /16 or smaller: purple is an agent, blue is polled over
  SNMP, green was in an ARP table that the hub collected. Hover for the name, vendor, MAC address and
  when it was last seen. An address that was never seen can still be in use, for instance by a host
  that is behind a router the hub doesn't poll. Users only see addresses from their own systems.
* **Plan** splits the network evenly, by hand (split and join in the table), or by hosts: *Cameras 200,
  Office 120, WAN link 2* places the largest first and shows what is left. Parts take a name, and
  *Known* counts the addresses the hub has seen in each. Copy it, or save it as CSV. Plans stay in
  this browser, one per network, the last 30.

**BGP info** shows who announces the public address of an agent, and replays the past day of the
routes to it, after RIPE's BGPlay. The data comes from [RIPEstat](https://stat.ripe.net), a service of
the RIPE NCC, whose route collectors hear from some hundreds of routers around the world.

* The agent (0.51.0 or later) finds its public address, IPv4 and IPv6, by asking stat.ripe.net over
  HTTPS, or OpenDNS over DNS when that fails. For an older agent the hub takes the address from its
  last speed test, or the address of the agent itself when that is public, and says so.
* The hub looks up the AS, its name, the prefix, whether RPKI has it as valid, and the other prefixes
  of that AS, which you can choose as well. So the hub needs to reach stat.ripe.net over HTTPS; the
  public address and the prefix are sent there. Answers are kept for an hour, and a replay for 15
  minutes.
* **Routes to** an address puts all prefixes with it in them together. A router uses the narrowest one that
  it hears, so when a /23 only goes to peers and its /22 to everyone, peers show with the /23 and the rest of
  the internet with the /22. **Only** a prefix shows that one by itself.
* *Transit (IPT)* are the neighbours that carry at least 5% of all routes that RIPE sees through the
  neighbours of the AS; the others are peers. That is an estimate: a backup transit that is hardly used shows as
  another neighbour. A square is an internet exchange where the AS and those peers are both present according to
  [PeeringDB](https://www.peeringdb.com). BGP itself doesn't say where two networks meet, so a peer can also be
  met by a private link. The hub asks PeeringDB once a day, with the numbers of the AS and its neighbours.
* Each dot is a network (AS), and each line a stretch of a route to the prefix. The colour is that of the
  transit or the exchange it comes in through. When a router gets another route, the new one lights up green and the old
  one red; a red circle has lost its route. Hover over a network for its name and only its routes.
* Play, pause, the speed, and one change forwards or back are below it. Click or drag on the time
  line; the bars are the changes per ten minutes. When a lot happens at once the clock slows down.
* Read-only users can't use it. RIPE asks those who use RIPEstat commercially, or for more than 1000
  requests a day, to contact them.

**Status pages** shows public status pages of [EishUp](https://eishup.africa): the state, the last 90 days
and the uptime of everything on them, and the recent incidents. What isn't operational comes first.

* Admins add a page by its address (`https://eishup.africa/s/...`), up to six. They are kept on the hub, and all
  users see them.
* While someone looks, the hub reads a page once a minute, for all users together. So the hub needs to reach
  eishup.africa over HTTPS. When a page can't be read, the last one stays, with its time.
* EishUp has no API for this, so the hub reads the web page itself. When they change its form, this can stop
  working until it is adapted.

### Several agents

An SNMP device is polled by one agent. If more than one system has it in its list, the system
that was added first polls it, and the others are its backup: **SNMP devices** shows
*backup for ...* by those. Agents can be at different sites with the same private addresses,
so an address alone doesn't count. A device that is added on a second system is polled there
until it has answered once, and is then compared by serial number, MAC address or, if it has
neither, by its description and the time it started. A backup that never got an answer is only
matched by address when the two agents are known to share another device.

When a system is down for a little over three minutes, another agent stands in for it. It needs
no device list of its own: it gets the devices of the one that is down, and its monitors in the
groups for device categories (Switches, Cameras and so on). What it finds is saved under the
same devices and monitors, so graphs, energy, the status display and alarms go on. Agents known
to be on the same network are tried first, then the oldest. An agent that doesn't find any of
the devices within four minutes, because it is at another site, is passed over; nothing it saw
is saved. When the first agent is back it takes over again. Both moments are in the Nodes
ticker, and the agent icon in the SNMP table turns amber and names the stand-in.

* A device the stand-in can't reach isn't reported as down; it goes grey after 15 minutes.
* Monitors in **Internet Probe** and in groups of your own stay with their agent. Monitors you
  add to a category group yourself are only shared between agents that are known to be on one
  network, or when they have a public address.
* The hourly camera readings of the IOT app, node scans, Modbus and BACnet aren't taken over.
* A stand-in is sent the credentials of the devices, and only agents that no other user can see
  are used. Pause a system to leave it out altogether.
* It needs 0.45.0 on the agent that is replaced: from that version it stops polling when it
  can't reach the hub, so a device isn't polled twice.

### Discovery

**Discover** asks an agent to scan IPs, CIDRs (`10.0.0.0/24`) and ranges (`10.0.1.10-50`,
`10.0.1.10-10.0.2.20`) with a list of v2c communities and optionally one SNMPv3 user, tried
in order. With *Follow LLDP/CDP neighbors* on, management addresses from the LLDP-MIB and
CISCO-CDP-MIB tables of every device found are probed too, so one seed switch can map a
network. The scan runs in the background on the agent (64 parallel probes, 256 for more than
4096 addresses; up to 65536 addresses, a /16, which takes about 4 to 5 minutes per
community); the dialog shows progress and the devices found with
their vendor, model and detected profile. Hosts already configured are marked, and the
selected ones are added with the credential that answered.

A device discovered this way is named after its SNMP hostname (`sysName`). If that
hostname later changes on the device, the name follows it on the next poll, in the table
and the node sheet. A name you type yourself is treated as yours and is never overwritten.

**Addresses: Nodes table** (the default once the Nodes app knows addresses for the agent's
system) scans those instead of ranges: the agent host's neighbours first, then everything
the polled switches and routers have seen, without the hosts already polled. Each run adds
switches whose MAC and ARP tables bring in more nodes, so running it again reaches further,
one hop of switches at a time.

Hosts where none of the credentials work are asked an SNMPv3 engine discovery at the same
time (RFC 3414; it needs no credentials, and every SNMPv3-capable agent answers it, Net-SNMP
included). Those that answer run SNMP with another community or user: the dialog lists them,
and so does **SNMP runs, but the community didn't work** under the SNMP table (0.28.1; before, under the Nodes table), with the maker
from the engine ID, the node and its switch port. A host comes off that list when a later
discovery gets in, or once it's added as a device. Agents that only run SNMPv1/v2c without v3
can't be told apart from no SNMP.

API: `POST /api/beszel/snmp/discover` with `{"system": id, "op": "start"|"status"|"cancel",
"ranges": [...], "credentials": [{"version":"2c","community":"public"}, ...], "neighbors": true,
"maxHosts": 65536, "port": 161, "timeout": 1}`; `"fromNodes": true` in place of `ranges` for the
Nodes table.

### Energy

The hub keeps one `snmp_energy` row per device, meter and month (hub local time):

* meters with a kWh counter: the counter's delta per interval, so a gap loses nothing; a
  counter reset falls back to integrating power for that interval;
* power-only meters: trapezoidal integration of watts, skipping gaps longer than an hour;
* peak and average watts per month.

The **Energy** page shows the selected month, a projection for the current month, the 11
months before it, a chart and a CSV export. A device's total uses its `Total` meter when it
has one, so subfeeds and outputs of a panel aren't counted twice; expand a device to see
its meters.

### Modbus and BACnet devices

**Scan now** on the Energy page finds Modbus TCP devices; the **Cooling** page (snowflake)
does the same for BACnet/IP. Each connected agent (0.26.0 and later) probes the IPv4
addresses the Nodes app knows on its system, its SNMP devices' hosts, and its own subnets
(/22 or smaller, up to 1024 addresses each). What answers is saved and read again regularly:

| | |
| --- | --- |
| green | answers, with readings |
| orange | answers, but gives no readings over that protocol |
| grey | stopped answering (the last readings stay, dimmed, with the reason under them) |

**Modbus** (TCP 502): units 255, 1 and 0 are tried. Each is identified with function 43
(vendor, product, firmware) and read with the PowerLogic PM5000/PM8000 map: energy (3204,
kWh), power (3060, kW), current (3010), voltage L-L and L-N (3026, 3036) and frequency
(3110). Meters that use that map show green. PDR/PDM branch-circuit meters, older serial
meters, and APC PDUs keep other maps, so they show orange: found, but no readings over
Modbus; APC PDUs report their power over SNMP, which Songololo already reads.

**Behind gateways** (0.27.2): every Modbus device found may be a TCP-to-serial gateway
(EGX100/EGX300, Link150, Com'X and others) with meters on RS-485 behind it. Each is first
asked for unit 248, which serial Modbus reserves: a device that answers ignores unit ids
and is a single device; one that answers "nothing there" (exception 10 or 11), or names
itself a gateway, has serial addresses 1 to 247 scanned through it, and every device that
answers is listed and read on its own (same IP, its own unit). A device that stays silent
is scanned too, but given up on if the first 16 addresses stay silent. A unit with the
same identity and energy count as the device itself (a PM5560 answers on 255 and on its
own serial address) is that device again and isn't listed twice. Each serial address may
take up to 5 seconds, as the gateway waits its own serial timeout before saying nothing
answered, so scanning one gateway can take a few minutes. After a scan, units listed at an
address the scan covered but no longer found are removed.

**Device sheet** (0.27.4): the IP opens the device's web page (http, in a new tab). Click
a device for its details and last answer, **Delete** (a scan that finds it answering adds it
back), **Read now**,
**Scan this address** (for a gateway, every serial address behind it; the progress shows
on the page) and, for Modbus, **Read registers**: any unit, register (numbered from 1, as
Schneider's register lists print them), count and function 3 or 4, shown as hex, 16-bit,
32-bit and float values. Through a gateway, a unit that gets "no answer from that serial
address" has nothing there or a meter that is switched off, or the bus's baud rate, parity or
wiring doesn't match (the sheet reminds you to check that the 2-wire meters are on); an
"illegal data address" means the meter answers but has no register there; "the gateway got
its own request back" means its serial port is set to 4-wire on a 2-wire bus (or the 4-wire
pairs are joined), so it hears itself. **Identify**
asks the unit in the Unit box what it is: device identification at the basic, regular and
extended levels (function 43; vendor, product code, revision, product and model name) and
Report Slave ID (function 17), which many older meters answer instead, shown as text where
it is text and as hex beside it. Checks read
the units behind one gateway one after another over a single connection, each with the
gateway's 5 seconds, and the agent closes its Modbus connections with a reset: an EGX100
has only a few connection slots and can hold one for minutes after an ordinary close.

**Moved devices.** A device that stops answering follows its MAC: when the Nodes app sees
that MAC at another address (DHCP gave the meter a new one), the device moves there with
its history, or, if a scan already listed it at the new address, the old entry is
removed. A device that still answers where it is never moves.
The list shows Schneider Electric, Square D and APC devices (by the Modbus vendor or the MAC
address's maker); **Other makers** shows the rest. Read every **5 minutes**: meters are made
to be polled every minute or so, and a check is one short connection and six registers.

**BACnet** (UDP 47808): a Who-Is broadcast on each local subnet and to every address, and a
read of the "wildcard" device (instance 4194303), which finds controllers on other subnets
that don't answer broadcasts. Each device's name, vendor, model and firmware are read, and
up to 16 of its analog inputs, outputs and values with their names and units (°C, %RH, %,
kW…). Devices behind BACnet routers (MS/TP) aren't reached. Read every **15 minutes**: a
check is about 16 requests per controller, which a BMS often polls already, and room
temperatures change slowly.

**Read now** reads every saved device straight away. The agent's host needs to reach the
devices on TCP 502 and UDP 47808; for BACnet broadcasts it listens on UDP 47808 when that is
free (else any port), so allow incoming UDP 47808 on the agent host if a firewall runs there.

### Airedale labels

pCOWeb variables have no names in SNMP. Labels given to a device in versions before 0.43.0 keep
working; there is no field for them any more.

## Network monitor groups

Network monitors on one system can be put in a group (**Add Group** on the Network Monitors
page or a system page, or **Edit** on a group row). A group gets its own row and chart, which
report it like one monitor:

* response, 1h average: the average of the members that answered;
* 1h min / max: the lowest and highest of the members;
* loss: the average loss of the members;
* history: per point, the average of the members' average response, the lowest minimum, the
  highest maximum and the average loss, with each member charted below.

The table lists groups and the monitors that aren't in one. A group's monitors are tucked
under it: click the arrow by its name to show them (a search finds them too, with their
group). With **Group by name** on, on the all-systems page, everything is listed flat.

Pausing or resuming a group row pauses or resumes its monitors. Deleting a group keeps its
monitors. A monitor belongs to at most one group.

Every system gets an **Internet Probe** group with three ICMP monitors probed every 10 minutes:
Google 8.8.8.8, Cloudflare 1.1.1.1 and Quad 9 9.9.9.9. Existing systems get it once, when the
hub first starts with this version; new systems when they are added. A monitor for one of those
targets that already exists is moved into the group instead of duplicated. Set
`DEFAULT_MONITORS=false` in `/etc/songololo-hub.env` to stop adding it. The first probe of each
monitor can take up to 10 minutes, because the agent spreads them over the interval.

## Nodes app

**Nodes** (Ethernet port icon, next to Containers) lists every MAC address the polled
switches and routers know about, grouped by vendor with its icon, with IP addresses,
switch/router, port, VLAN, how many MACs share the port, and first/last seen. Click a MAC
for all its IPs (and which ARP table had each) and every port that sees it.

Every 10 minutes each SNMP device that is a switch (has a bridge) or router (forwards IP,
or MikroTik/Cisco) is asked for:

* its MAC address table: Q-BRIDGE-MIB with VLANs where the switch has it, else
  BRIDGE-MIB; Cisco IOS keeps one BRIDGE-MIB per VLAN, read with `community@vlan`
  (SNMPv3: context `vlan-N`) for every operational VLAN in CISCO-VTP-MIB;
* its ARP table (IP-MIB ipNetToMedia) and IPv6 neighbours (ipNetToPhysical);
* its LLDP and CDP neighbours, and its own MAC addresses.

Servers, printers, PDUs and the like aren't asked; wireless access points give only their ARP table. The agent sends the tables once with its
next report; the hub merges all agents' tables and places each MAC:

1. A port is an **uplink** for a MAC if it has an LLDP/CDP neighbour or sees another
   polled device, other than the device the MAC belongs to.
2. The MAC goes on the non-uplink port that sees it with the fewest MACs.
3. If only uplinks see it (wireless clients behind an AP, hosts behind an unmanaged switch),
   it goes on the uplink with the fewest MACs, marked with a warning sign and the neighbour
   it is behind.
4. A MAC only in ARP tables goes on a wireless access point that has it ("wireless"),
   else on the router interface that has it ("ARP"). An access point is any polled device
   that reports wireless clients (UniFi, MikroTik wireless or CAPsMAN); its standard IP-MIB
   ARP table is read because switches often don't report wireless clients on the AP's
   port (0.27.1). Other polled gear in an AP's ARP table, such as the gateway, is never
   marked as a wireless client.
5. A MAC only an agent host knows goes on that host's interface, as
   "‹system› (agent host)" (below).

**Agent hosts' neighbour tables.** Every 10 minutes the hub also asks each agent (0.25.0 and
later, Linux) for its own host's neighbour table, `ip -j neigh` (ARP and IPv6 neighbours;
`/proc/net/arp` where `ip` is missing or too old), plus the host's own interfaces and
addresses. These count like a router's ARP table, after every SNMP device's: they add nodes
and IP addresses that no switch or router reports, which is all there is on a network
without SNMP switches, and never move a MAC a switch has on a port. Link-local IPv6, multicast
and incomplete entries are left out. It's on by default; **Settings > Nodes** switches it off
(admins). Nodes it found stay listed, ageing out like any other, when it's off.

Polled switches, routers and APs themselves are marked "polled device". A MAC that hasn't
been seen for `NODES_RETENTION_DAYS` (hub, default 90) is removed. Vendors come from the
IEEE registry built into Songololo, updated from the host's `hwdata`/`ieee-data` copy;
locally administered MACs (phones' random addresses, VMs) show as "Private (random)".

### On an SNMP device

Open a switch or router under **SNMP Nodes**: the Interfaces table has a **Nodes** column with
the number of MACs each port has learned. Click it for the list: vendor and icon, MAC, IP,
VLAN, and whether the MAC is on this port or behind it (with the switch and port the Nodes
app places it on). A port's LLDP/CDP neighbour is shown next to its name, and **Neighbours
(LLDP / CDP)** lists them all with their port, management address and platform; neighbours
that are polled devices too are marked. The tables are those of the device's last report
(every 10 minutes); after a hub restart they appear with the next one.

### When a switch shows no MACs

Each switch and router shows **MAC / ARP tables** in its node sheet (Health), e.g.
"340 MACs on 29 ports (Q-BRIDGE-MIB), 3 ARP, 1 neighbours", from its last read. Then:

* nothing shown: the agent is older than 0.22.1, or the device hasn't been read yet (first
  poll, then every 10 minutes);
* "MAC table empty": the switch answers but its SNMP view leaves the bridge tables out, or it
  has none. Check with
  `snmpwalk -v2c -c <community> -On <switch> 1.3.6.1.2.1.17.7.1.2.2.1.2` (Q-BRIDGE) and
  `1.3.6.1.2.1.17.4.3.1.2` (BRIDGE); UniFi and MikroTik switches need SNMP enabled for the
  whole tree, which is their default;
* MACs only on the uplink: the reading should say "Q-BRIDGE-MIB + BRIDGE-MIB". Some switches
  (UniFi) list only part of their table in Q-BRIDGE; Songololo 0.22.3 and later fill in the
  rest from BRIDGE-MIB. Compare the two on the switch with
  `snmpwalk … 1.3.6.1.2.1.17.4.3.1.2 | awk '{print $NF}' | sort -n | uniq -c` (MACs per port);
* "no interface for port …": the switch reports MACs on bridge ports that match none of its
  interfaces, so the Nodes column stays empty. Send `snmpwalk -v2c -c <community> -On <switch>
  1.3.6.1.2.1.17.1.4.1.2` and the first lines of the Q-BRIDGE walk above to get it mapped;
* MACs listed but the Nodes app is empty: set `NODES_DEBUG=1` in `/etc/songololo-hub.env`,
  restart the hub, and `journalctl -u songololo-hub | grep "Nodes tables"` shows what each
  agent sent.

Agents before 0.22.1 could lose a table read while someone had a system page open; update them.

### Security scan

A node's sheet has **Scan**. It scans the node's IP address (pick one when it has several)
from the agent that polls the node's switch, so the scan starts inside that network:

* **Response time**: four ICMP echoes (average, min-max, replies). A node that doesn't answer
  pings is timed by TCP connects to its open ports instead, and the sheet says so.
* **Open ports**: nmap's 1000 most common TCP ports with service and version detection
  (`nmap -Pn -sV -T4 --top-ports 1000 --open --script vulners`), each with its connect time.
* **Vulnerabilities**: the `vulners` script that ships with nmap looks the detected versions up
  on vulners.com. The sheet shows how many it found and the top 5 by CVSS (critical, high,
  medium, low), each linked to its vulners.com page, with known exploits marked.

Before nmap runs, the agent checks the node is there: an ICMP reply, or any TCP answer
(even a refusal) on common ports. A node that gives neither is recorded as not replying
in a few seconds instead of being port-scanned for minutes.

A scan takes one to three minutes. The hub follows it and saves the result per node in
`node_scans` (one record per MAC, the latest scan), so it's there whenever anyone opens the
node; close the sheet and come back. Read-only users see results but can't start scans.
An agent runs at most two scans at once.

Needs agent 0.23.0 or later with `nmap` on its host (the agent installer installs it; add
`--no-nmap` to leave it out), and outbound HTTPS from the agent's host to vulners.com, which
gets the product names and versions found (no addresses). Without it the ports are still
scanned and the sheet says the vulnerability lookup was skipped. vulners matches by version
number, so a vendor's backported fix can show as vulnerable: treat the list as leads to check.
Only scan networks you look after; nmap scans can trip intrusion detection.

### Port reports

**Top errors** and **Top traffic** above the Nodes table rank the switch ports nodes are
connected to (uplinks left out) over the last hour, 6 hours or 24 hours:

* **Top errors**: the 40 ports with the most input and output errors, then discards, with
  their traffic for context;
* **Top traffic**: the 40 ports with the most bytes in and out, with the average and current
  rates and the busier direction as a share of the port speed (amber from 50%, red from 80%).

Each row shows the switch, port, speed and state, and the nodes on that port (click one to
open it). The hub adds up every SNMP poll of every interface in hourly buckets, so the
totals start empty when the hub starts and build up to 24 hours; the window says how much
time they cover so far.

### Scanning all nodes

The **Scan** column of the Nodes table shows each node's last scan:

* red exclamation: known vulnerabilities (hover for how many, the highest CVSS and when);
* green dot: scanned, no known vulnerabilities (hover for open ports, and whether vulners ran);
* grey ring: no result last time, because the node didn't reply or the scan failed;
* spinner: being scanned now;
* empty: never scanned.

The line above the table counts the nodes with known vulnerabilities.

**Scan all now** scans every node with an IP address seen in the last 7 days, once per
address. Each agent takes the nodes behind the switches it polls, two at a time, so it
takes a while: about a minute per live node per agent, divided by two. The button shows
progress and stops the run when clicked (scans already going finish). Nodes whose agent
is down or older than 0.23.0 are skipped and listed.

**Settings > Node scans** runs the same scan weekly. It's on by default, every Tuesday at
09:00 in the hub's time zone (shown on the page). Admins can switch it off or move it. A run
the hub missed by less than an hour, say during a restart, still happens; changing the
schedule never starts a run straight away.

### Vendor icons

The icons are NeDi's `img/oui` set, built into the hub, chosen with NeDi's vendor rules
(`internal/oui/icon_rules.go`, made to match at the start of a word, so that names like
NEC or ZTE don't match inside other words). Vendors without one get a badge with their
initials. Songololo adds Hikvision, Dahua, iPulse Systems and Vertiv logos (by maker name,
and for the prefixes a4:14:37, c0:56:e3, 08:ed:ed, bc:32:5f, 00:11:2d and 00:02:99, Apex
being Vertiv's), and shows APC's for Square D 00:80:67 (both Schneider Electric); the
prefixes are in `prefixIcons` in `internal/oui/icons.go`. To add or replace icons, put files in `<data dir>/vendor-icons` on the hub (or the
folder `VENDOR_ICON_DIR` names), named after the vendor as the Nodes app shows it, lower
case with dashes (`hikvision.png`, `square-d.svg`), or after a NeDi code (`ubi.png`). PNG,
SVG, WebP, JPEG and GIF up to 512 KB are served; logos about 16 px high look best.

## System information

**System information** in a system's menu (the three dots) shows the host the agent runs on:
[fastfetch](https://github.com/fastfetch-cli/fastfetch)'s output with its logo and colours,
as it looks in a terminal, and the agent's own summary (host name, OS, host model, kernel,
uptime, CPU, memory, swap, root disk, local IPs, architecture, agent version). **Tools** at the top
says whether fastfetch, Ookla's speedtest and nmap are installed, and which version (agent 0.45.0).
**Copy as text** copies it without the colours. fastfetch runs with its defaults (`--config none`), so every
host shows the same details.

On Windows the hub supplies fastfetch 2.72.0. On Linux the agent installer installs it where the
system's package manager has it (newer releases do, some older ones don't; add `--no-fastfetch` to skip). Without it the view shows
the agent's summary. Needs agent 0.25.0 or later.

**Firewall** names the one on the host and says whether it blocks, and whether the port of the performance
test is open: on Windows with the state of the three profiles, on Linux firewalld, ufw, nftables or iptables. On
Linux the agent needs `CAP_NET_ADMIN` to read the rules, which the installer gives it.

## Windows services and updates

For a Windows agent (0.45.0), **Services** counts the services that run and those that start with
Windows. One that starts with Windows but stopped with an error counts as failed. Services that
start on demand, or on an event, and aren't running are left out. The list is read every ten
minutes. Memory and CPU are shown for services with a process of their own.

**Updates** asks the Windows Update Agent for software updates that aren't installed, so it goes
by Windows Update or your WSUS server, whichever the computer is set to. It asks online every 12
hours and uses what Windows has cached for the hourly checks in between. Defender definitions are
left out, as they install themselves. Nothing is downloaded or installed.
`PACKAGE_UPDATES_INTERVAL=0` in the agent's settings turns it off.

## Host interfaces

**Interfaces** in a system's menu (the three dots) lists the network interfaces of the host
the agent runs on, read live: link state (up, no link, admin down), speed and duplex, port
type, addresses and MAC, driver and firmware, traffic and error counters, and bridge/bond
membership. Virtual interfaces (veth, docker, tunnels) are hidden until **Show virtual
interfaces**.

Ports with an SFP, SFP+, SFP28 or QSFP module show it: type and transceiver, connector,
vendor, part and serial number, wavelength and length, and its digital diagnostics: RX and
TX optical power in dBm, laser bias, temperature and voltage, per lane for QSFP, against the
module's own alarm and warning thresholds (green, amber, red). **All module data** shows
everything `ethtool -m` printed.

This needs `ethtool` on the host (the agent installer installs it) and, for the module
data, `CAP_NET_ADMIN` for the agent: Linux only lets privileged processes read module
EEPROMs. The installer grants it; install with `--no-net-admin` to leave it out, and the
rest still works. Linux agents only.

## Agent settings

| Variable | Default | |
| --- | --- | --- |
| `SNMP_WORKERS` | 8 | devices polled at the same time |
| `SNMP_TABLES_INTERVAL` | `10m` | how often switches and routers are asked for their MAC, ARP and neighbour tables (`0` turns it off) |

Hub: `NODES_RETENTION_DAYS` (90) keeps MACs not seen for that long; `VENDOR_ICON_DIR` names
the folder for your own vendor icons; `NODES_DEBUG=1` logs the table sizes each agent sends.

Per device: interval (default 60 s, minimum 10 s), timeout (3 s), port, skip interfaces.

## Data model

| Collection | |
| --- | --- |
| `snmp_devices` | poll targets: agent, host, protocol, credentials (passwords hidden from the API), interval, labels |
| `snmp_nodes` | latest poll per device, replaced on each agent update |
| `snmp_stats` | history (CPU, memory, temperature, power, kWh, traffic), rolled up like system stats |
| `snmp_energy` | kWh per device, meter and month |
| `iot_devices`, `iot_logins` | what each camera said about itself; the camera logins (only reached through `/api/beszel/iot`) |
| `mqtt_devices` | MQTT brokers found on the network, with the overview read from each (the operator credential, if any, is hidden from the API) |
| `speedtest_results` | internet speed-test results from the agents (Ookla CLI), kept 30 days |
| `comments` | comments on nodes (`node|<mac>`) and interfaces (`if|<device>|<ifIndex>`), up to 160 characters |
| `network_nodes` | Nodes app: one record per MAC with vendor, icon, IPs, place, sightings, first/last seen |

Wire format additions (CBOR keys from 100 up, so upstream keys stay free): `Info.SnmpCapable`
100, `Info.Snmp` 101, `CombinedData.Snmp` 100, `CombinedData.SnmpUpdated` 101; WebSocket
actions 200 (sync targets), 201 (test), 202 (discovery), 203 (host interfaces), 204 (node
scan), 205 (host neighbours), 206 (system information), 207 (Modbus/BACnet), 209 (MQTT), 211 (cameras). The agent handles
those off its message loop (up to 8 at once), so they never delay stats or pings. Migrations `1799000000_snmp.go`, `1799000001_songololo_name.go` (sets the app name),
`1799000002_network_monitor_groups.go` (`network_monitor_groups` collection, `group` field on
`network_monitors`), `1799000003_network_nodes.go` (`network_nodes`). The tables travel on
`snmp.Node` key 31, sent once per read rather than with every report.

## Versions

Hub and agent carry the same version, shown in the footer, by `songololo-hub --version` and
`songololo-agent -v`; the systems list shows an agent's version in green when it matches the
hub's. Songololo is numbered on from the Beszel code it is based on (the hub decides which
agent features to use by version), so updates go 0.22.0, 0.22.1...

| Version | |
| --- | --- |
| 0.27.0 | SNMP discovery from the Nodes table (grows with each run); hosts that run SNMP but take none of the credentials (SNMPv3 engine discovery) are listed in the dialog and under the Nodes table |
| 0.57.0 | **Neighbours**: LLDP and CDP go first, and MAC addresses only fill in where there is neither. The tables of switches are kept (`nodes-tables.json` in the data folder), so neighbours and wires are there at once after a restart of the hub. **Traceroute**: the network and logo of addresses that nobody announces, from PeeringDB (ports on internet exchanges) or the domain they share with others in the trace; 🔍 for a network without a logo; the wire to a target that does not answer has the time to the last hop that does; hops that part and meet again no longer cover each other. **Status pages**: recent incidents in a table below. |
| 0.56.1 | `install-hub.sh` prints the commands that remove an old Beszel hub. Nothing else changed. |
| 0.56.0 | **Traceroute**: a wire from the agent straight to each target with the total response time, and the logo and AS number of the network of each address in the table. **Ping** can be paused. Only the hub changed. |
| 0.55.0 | **Neighbours** has a slider for SNMP devices that are known from the MAC tables of the switches: the connections that Buildings already had. More neighbours are marked as polled. In **Settings > Outage notices** the switch for SNMP devices goes first. Only the hub changed. |
| 0.54.0 | The **vulnerability report** starts with what Shodan knows about the public addresses of the agents: open ports, software and the worst vulnerabilities. The RAG INFRA line moves at 80% of the speed of the Nodes ticker. The **SNMP devices** widget looks out for devices that aren't up (hover for their names), and has a songololo when all are. Only the hub changed. |
| 0.53.1 | **SNMP Nodes**: the temperature is before the CPU, also in the PDF. Only the hub changed. |
| 0.53.0 | **Status pages** in Network tools: public status pages of EishUp, with the uptime per day and the recent incidents, read every minute. Only the hub changed. |
| 0.52.1 | **Radio**: Country Vibes. Only the hub changed. |
| 0.52.0 | **BGP info** puts all prefixes with the address in them together, so that transit and peering both show, and draws the internet exchange where the peers are met (from PeeringDB). **SNMP Nodes** has an icon that downloads the table as a PDF. **Radio**: Lekker FM, and a station of your own by the address of its stream. Only the hub changed. |
| 0.51.0 | **BGP info** in Network tools: which AS announces the public address of an agent, and a replay of how the routes to it changed in the past day, with data from RIPE. **Subnets** lists the networks that the agents are in, to click on, and shows the agents themselves. The lines of the traceroute also move when Windows or the browser asks for less motion. Update the hub first, then the agents. |
| 0.50.0 | **Subnets** in Network tools: a subnet calculator for IPv4 and IPv6 that also shows which addresses of a network the hub knows, and plans a network by splitting it or by numbers of hosts. The songololo also moves when Windows or the browser asks for less motion. Only the hub changed. |
| 0.49.8 | The songololo takes real steps, waves its antennae and now and then arches its back. Only the hub changed. |
| 0.49.7 | The installers say at the end that an old **Beszel hub or agent** is still there, running or set to start with the computer, and how to switch it off. `install-hub.sh` doesn't install when its port is in use. The agent's `-r` stops Beszel's update timer too. |
| 0.49.6 | A **songololo** crawls along the line of a network tool while it runs. Only the hub changed. |
| 0.49.5 | `install-hub.sh --replace-beszel` takes over a Beszel hub again: it stopped at the service of Beszel's own installer, with that hub switched off. It now works on a copy of the data, keeps the settings, and puts the old hub back when something fails. |
| 0.49.4 | **Traceroute on Windows** works without Microsoft's Visual C++ runtime ("exit status 0xc0000135"): the trippy for Windows is another build of the same version, and agents replace the copy they got from the hub when the hub has a different one. **Ping**: red begins at 16% above the average unless set otherwise. Update the agents too. |
| 0.49.3 | The RAG INFRA line also says which **SNMP devices** went down, came back or restarted (a switch in **Settings > Outage notices**). **Performance** keeps its results: a table of all earlier tests, with the address they were made from; the two gauges are side by side. The measuring runs off the page's own thread. Only the hub changed. |
| 0.49.2 | Hover over the status of an SNMP device to see how long ago it was polled; the hovers of the RAG INFRA line and the Buildings page say it too. The Nodes ticker repeats what happened in the last 15 minutes between the older events, as a full round takes minutes. **Outage notices**: those of the last 24 hours show after a restart, not just of today; the settings list what is in the feed; items that share an address are no longer taken for one. Only the hub changed. |
| 0.49.1 | **Radio** in the background: Hot 102.7FM or Radio 702 (**Settings > Radio**, off by default). The hub no longer crashes when it is stopped while it reads the outage feed. Only the hub changed. |
| 0.49.0 | The **performance test** ends iperf3 in every case, a crash of the agent included, and the installers open its port, TCP 45877, in the firewall: Windows Defender Firewall, firewalld, ufw, nftables or iptables. **System information** names the firewall. **Outage notices** of your internet provider run through the RAG INFRA line, and so do alerts that a monitoring service posts to a **webhook**, over HTTP or HTTPS (**Settings > Outage notices**). Routers and firewalls have a **Routes** button in their details, to see and search the routing table. The hover of a camera has a clear link to the IOT app. Update the agents too; on Linux run the agent installer once more for the firewall. |
| 0.48.1 | **Ping**: amber now begins at 4% above the average and red at 8%, 1% less for every 100 ms of average, and both are settings (**Settings > Network tools**). The address in the hover of a device (Buildings, RAG lines) opens its web page. Only the hub changed. |
| 0.48.0 | **Performance** in Network tools: the throughput between your browser and an agent, both ways, with [iperf3](https://github.com/esnet/iperf). The hub hands iperf3 to Linux and Windows agents. **Buildings**: just after a restart, devices are no longer drawn to the uplink of the first switch that answers. Update the agents too. |
| 0.47.0 | **Ping** in Network tools: a continuous ping from any agent, a coloured dot per answer and a bomb per loss, with count, minimum, average and 95th percentile. Traceroute shows the **AS number** of a hop on hover, and its jitter is right when probes are lost. **Buildings**: the wires of the device under the mouse show their traffic. Update the agents too. |
| 0.46.2 | Traceroute: a hop that never answers is a ghost, "Ghosting". When the hub can't be reached it says so and goes on once it is back, in place of "Something went wrong". The Network tools icon is now beside the theme switch. |
| 0.46.1 | A device's details name the **upstream switch** and port; those of a switch or router name the ones it is connected to. The default targets of the traceroute are now a setting on the hub (**Settings > Network tools**). |
| 0.46.0 | **Network tools**, a new app (the spanner in the menu). Its first tool is a live visual traceroute from any agent to up to three targets, with [trippy](https://trippy.rs). The hub hands trippy to Linux and Windows agents. **System information** says whether trippy is installed. The Connectivity SLA and speed test widgets show one site at a time, 20 seconds each. |
| 0.45.0 | **One agent per device.** An SNMP device that several agents have is polled by the system added first; the others are its backup. When that agent is down for about three minutes, a connected one takes over its SNMP devices and the monitors in the category groups, with the history, status and alarms going on under the same devices ([more](#several-agents)). **Connectivity SLA and speed tests per site**: each system has its own. **Windows agents** report services and pending Windows updates. **System information** says whether fastfetch, speedtest and nmap are installed; fixed: on Linux its fastfetch window was squashed to a few lines. Update the agents too. |
| 0.44.1 | Fixed: after adding a system, the Connectivity SLA counted the hours before its probes were there as downtime. The right figures are back after the update. Windows agents get [fastfetch](https://github.com/fastfetch-cli/fastfetch) (System information) and Ookla's speedtest from the hub, and use nmap when it is installed. On a Windows computer that has the agent, run the install command again. |
| 0.44.0 | **Windows agents.** Add System has **Copy Windows command**: the agent comes from the hub and runs as a Windows service. **Update agent** works for them too. Update the hub with `install-hub.sh`, which now also puts the Windows agent in place. |
| 0.43.1 | RAG IOT: the hover of a camera has a camera icon: green, and a link to the camera in the IOT app, when that can read it, else grey. Only the hub changed. |
| 0.43.0 | **IOT** app (camera icon): name, model, serial number, firmware, video, clock, storage and more of every Hikvision (ISAPI) and Dahua (CGI) camera and recorder, read when the agent starts and then once an hour. Camera logins are managed in Settings, Cameras. The Airedale (pCOWeb) labels are gone from the SNMP device dialog. Update the hub and the agents. |
| 0.42.3 | Fixed: the 24-hour traffic graph and the History graphs of SNMP devices were always empty. The history was collected and shows after the update. RAG IOT and the camera pings now cover 39 camera makers, not only Hikvision and Dahua. |
| 0.42.2 | After an update or an agent restart, SNMP devices keep their last status, category and readings until they are polled again. A device that is down keeps its category and maker. Only the hub changed. |
| 0.42.1 | The Node inventory widget shows nine vendors. Only the hub changed. |
| 0.42.0 | **RAG IOT**: every Hikvision and Dahua camera among the nodes gets a ping every 5 minutes, in the network monitor group Cameras, and a red, amber or green in a line of its own. The existing line is now called RAG INFRA. On the Buildings page, wires from switch to switch are green, to devices that are not defined violet, and to access points dotted. Only the hub changed. |
| 0.41.0 | **Wires** on the Buildings page: how the SNMP devices are connected, from LLDP, CDP and the switches' MAC tables, with the ports on hover and a table in the PDF. Square D and APC are one vendor, APC. "Other" in the Node inventory widget looks like the logos beside it. Only the hub changed. |
| 0.40.1 | The Buildings page has a PDF button: the diagram on A4, then every device in a table with address, model, serial number and status. Only the hub changed. |
| 0.40.0 | **Buildings** page: the SNMP devices drawn in their buildings, areas and placements, with category, maker and status. Add places and drag devices into them. The location of a device can be **overridden** in its settings. All Containers moved to after Network Monitors. Only the hub changed. |
| 0.39.3 | The Node inventory widget shows seven vendors, and the rest together as Other (with random and unknown MAC addresses). Only the hub changed. |
| 0.39.2 | The Node inventory widget shows the logos of the five vendors with the most nodes, with their counts (random and unknown MAC addresses are left out). In the SNMP devices widget the number of devices up turns amber when some are not. The speed test widget has a line for the ping. Only the hub changed. |
| 0.39.1 | The SNMP devices widget shows the same categories and icons as the red, amber, green status, without names (hover for them). Only the hub changed. |
| 0.39.0 | **Locations** in the SNMP table: set a device's SNMP location to `Building.Area.Placement` and a pin by its name shows it on hover. The pin in the filter box lists the buildings, areas and placements found, to filter by. A device that is down keeps its last known location. Sensor alarms now move along in the Sensors ticker, coming back between the readings; the fixed box in front and its pop-up are gone. Speed tests show download in blue and upload in green, numbers and lines alike. Only the hub changed. |
| 0.38.0 | **Sensor alarms**: critical and warning states of SNMP devices show grouped in the Sensors ticker, and critical ones are sent as **notifications**. New: active Liebert alarms, UPS battery state (UPS-MIB and APC), rack PDU and breaker overload, Cisco and MikroTik power supply, fan and temperature states, and a warning for sensors that stop reporting. The ticker shows contacts as OK or their status, adds Modbus and BACnet readings, leaves out set points and thresholds, and colours arrows by whether the change is good or bad. A critical alarm turns the device amber in the status display. **Update the agents too.** |
| 0.37.0 | A compact **red, amber, green status** of every SNMP device per category below the tickers, with name, uptime and pings on hover. Every SNMP device gets a **ping monitor** (every minute) in a network monitor group for its type. Speed tests are numbered. The SNMP devices widget shows every category, biggest first, so none are left out. In the SNMP table, CPU, memory, temperature, power and PoE come after the ports. |
| 0.36.0 | The Nodes ticker also reports: links to other network gear going down, coming up or changing speed; scans finishing, with how many nodes are newly vulnerable; nodes that move to another port; IP addresses used by two devices; ports that collect errors; firmware changes; internet probes failing and recovering; and a daily summary. |
| 0.35.4 | The Nodes table shows nodes that only have an IPv6 address in amber. A node with many IPv6 addresses no longer loses its IPv4 address, and a 169.254.x.x address is only shown when there is no better one. |
| 0.35.3 | The Nodes ticker shows each completed SNMP poll round with its number, how many devices are up and the slowest one, and the result of each speed test. |
| 0.35.2 | The SNMP table has a display slider per device category (switches, access points, printers, ...), so you can show only the ones you want. They are remembered per browser and hidden devices are still polled; the switch by the title, now labelled Polling, is the one that stops it. |
| 0.35.1 | The Speed test page shows the last three results of each agent above the graph instead of only the latest. |
| 0.35.0 | A **Nodes ticker** below the sensor ticker, at 80% of its speed: reboots, SNMP devices going down, up, added or removed, nodes that are new, gone or back, traffic spikes and started scans. A **vulnerability report** (PDF) from the Nodes page. A scan of all nodes takes the ones never scanned first, then those scanned longest ago. The Nodes table shows how long a node has been seen instead of the date. The SNMP table always opens sorted by most traffic. |
| 0.34.6 | **Connectivity SLA reworked.** Hour, day and month are now the last hour, 24 hours and 30 days, ending one probe interval (10 minutes) ago, so an unfinished period no longer reads as down. Uptime follows when each probe ran instead of counting probes per time slot, so staggered or late probes and agent restarts no longer cost uptime. The bars now cover the same period as the percentage. Raw probe results are kept for 26 hours. |
| 0.34.5 | Sensor ticker: device names are coloured by reading (green environmental, blue cooling, orange power), arrows now update (it reloads every minute; before, changes never arrived), and uptime/CPU/memory are left out. Node names follow the hostname on each poll, including discovered names such as "Uninitialized-10.10.248.126" and after a failed poll; names you typed are kept. Speed test and node traffic charts and the speed test sparkline have their colours back. Duplicate switches: the row shown no longer alternates between IPs, the filter finds the other IPs and serials, filler serials are ignored, and MikroTik serials are read. |
| 0.34.4 | The SNMP Nodes table no longer shows the same physical switch or router twice when it is polled at more than one IP: rows are folded together by chassis serial number (ENTITY-MIB) or base/bridge MAC (BRIDGE-MIB), keeping the freshest and listing the other IPs on hover. The serial and base MAC are also shown in the node documentation PDF. |
| 0.34.3 | Node documentation PDF: fixed the uplink arrow showing as stray characters, un-squished the speed/duplex labels in the port diagram (own lines), added Traffic and Errors columns to the active-port table, and nodes with no IP are now always listed (even behind an uplink or AP port). Nodes app: a "without an IP" count you can click to show just those MACs. The landing speed-test widget now draws a download/upload line sparkline instead of the LED bars. |
| 0.34.2 | The Connectivity SLA equaliser now shows each slot's uptime level directly (full column = up, empty = down, proportional between), so it reads cleanly instead of mottled. The sensor ticker scrolls continuously (it needed a content-width track to animate). |
| 0.34.1 | Documentation PDF: a port facing a recognised neighbour (LLDP/CDP or another polled device) is now marked as an uplink even when the hub didn't flag it, and firmware reads "Unknown" rather than a dash when a device doesn't expose it. |
| 0.34.0 | The node documentation PDF lists nodes with no IP address in their own table at the bottom (the per-port table keeps only addressed nodes). |
| 0.33.2 | SLA day/month fix: judge each slot by its total_count against a robust 90th-percentile "full slot" (the rolled-up tiers keep one record per monitor, so counting records read almost everything as down). The sensor ticker now scrolls left-to-right. |
| 0.33.1 | SLA fixes: the day/month are judged by deterministic probe coverage (records present ÷ expected), so staggered probes no longer read as a false gap. The documentation PDF now finds the per-port nodes/IPs/MACs and uplinks (it keyed on the wrong id before), with stronger green for active ports. The sensor ticker now always shows current readings with a circle, flipping to an arrow when a value changes. |
| 0.33.0 | The agent now collects **duplex** (dot3StatsDuplexStatus) and **firmware/software version** (ENTITY-MIB, MikroTik/Ubiquiti vendor MIBs, or sysDescr) for every device. Duplex shows in the interfaces view and the documentation PDF's port diagram and port table; firmware is a dedicated field in the node documentation. Needs agents on 0.33.0+ |
| 0.32.0 | New **documentation PDF** per SNMP node (file icon by the name): identity, a guessed physical-port diagram (active ports green with link speed, uplinks blue), a per-port table of the nodes/IPs/MACs with vendor icons, uplinks summarised, neighbours, and type-specific detail (wireless for APs, supplies for printers, readings otherwise) |
| 0.31.2 | System information now shows the host's **tuptime** uptime/downtime history in a tidy label/value panel (when tuptime is installed) |
| 0.31.1 | A continuously-scrolling **sensor-change ticker** below the landing widgets reports power/cooling/environmental readings that changed between polls, with up/down arrows |
| 0.31.0 | Host uptime and hub running time shown next to the logo; the SNMP table drops the Agent column for an agent icon (hover shows the agent); the hub and agent installers install **tuptime**; and the hour SLA no longer shows a false gap (it now computes at probe-cycle resolution) |
| 0.30.9 | The per-node 24-hour traffic graph now draws whatever history exists: on a freshly started system it falls back from the 20-minute rollups to the finer 10-/1-minute tiers instead of saying "not enough history yet" |
| 0.30.8 | **Connectivity SLA fix (part 2):** an outage shorter than a wide rollup slot (e.g. a few hours inside the month's 8-hour slots) now counts. Each slot is judged against the full-complement probing of a healthy slot (fewer probes ran while the agent was off), so partial downtime inside a slot is counted, not read as 100% |
| 0.30.7 | **Connectivity SLA fix:** downtime while the monitoring agent itself was off is now counted as 100% loss. The SLA is time-weighted over the whole period — a slot with no probe data (and no recent data to bridge a normal cadence gap) counts as downtime, instead of being skipped (which used to leave the SLA near 100% during an outage) |
| 0.30.6 | Each SNMP node row has a small graph icon in the Traffic column that opens a 24-hour in/out traffic chart for that node (from the 20-minute rollups) |
| 0.30.5 | New **SNMP devices** landing widget (total, how many are up, and counts of APs, routers, switches, power and cooling/environmental); larger, more readable System-information (fastfetch) window; SNMP discovery no longer fails to add IP-only devices with a "Failed to create record" error (it gave them colliding names) and now shows the real reason when an add is rejected |
| 0.30.4 | New **Node inventory** landing widget (MAC addresses, vendors, hosts with an IP, hosts with known vulnerabilities); rounder equaliser bars |
| 0.30.3 | openSUSE/zypper agents install the Ookla CLI from Ookla's generic rpm repo script; the Connectivity SLA and speed-test widgets use a segmented LED-style equaliser (red→green); the "Test now" spinner clears as soon as the result lands |
| 0.30.2 | Liebert/Vertiv units show a consistent model (falls back to sysDescr when the MIB has no model point) and the Device column lays every unit out the same way |
| 0.30.1 | The SLA widget is now **Connectivity SLA**: compact (half the height), with a Winamp-style equaliser bar chart per period (hour/day/month) and the speed-test widget beside it |
| 0.30.0 | **Internet SLA** widget (uptime from the Internet Probe monitors' packet loss, by hour/day/month) and a **Speed test** feature: each agent runs an Ookla speed test daily at a random time between midnight and 8am (plus on demand), shown on a Speed test page and as a landing-page widget with a 30-day sparkline; the agent installer adds the Ookla CLI |
| 0.29.4 | Liebert/Vertiv cooling units read over SNMP (LGP MIB) now report just the main cooling metrics — return/supply air temperature, humidity, set points, fan and compressor/dehumidifier/reheat utilization, cold-aisle sensors and system state — instead of every point; they appear with AKCP sensors in a "Cooling & environment (SNMP)" section on the Cooling page |
| 0.29.3 | AKCP sensors show their status (Normal, High critical, ...) next to each reading, as the AKCP web UI does; field devices that are power meters (including Schneider meters that answer BACnet) are shown on the Energy page, cooling devices on the Cooling page; each page has a slider to turn its protocol (Modbus / BACnet) on or off, separate from the Energy / Cooling page slider |
| 0.29.2 | AKCP environment monitors report their temperature and humidity sensors: the readings show in a Cooling section on the device's node sheet, and all SNMP environment sensors are listed on the Cooling page under "Environment sensors" |
| 0.29.1 | AKCP environment monitors (SPX+, sensorProbe, securityProbe; enterprise 3854) are identified as AKCP sensors with their model from the description, instead of showing as servers |
| 0.29.0 | **MQTT** page (antenna icon, off by default): discover MQTT brokers from the Nodes list, trying an anonymous connect then well-known defaults, with a broad overview per broker ($SYS version, uptime, clients, subscriptions, topic sample) and a place to add credentials for brokers that need them; a device name now follows its SNMP hostname (sysName) when it changes, unless you named the device yourself |
| 0.28.9 | Comments of up to 160 characters on any node and SNMP interface (grey icon to add, green with the comment on hover); On/Off sliders on the SNMP, Neighbours, Nodes, Energy and Cooling tables that stop the work behind them |
| 0.28.8 | **Neighbours** page (icon in the top bar): every LLDP/CDP neighbour of the polled devices and of the agent hosts; the agent installer installs lldpd (`--no-lldpd` to skip) and the agent reads the host's neighbours with lldpcli |
| 0.28.7 | Devices that report a stuck 100 % CPU with 0 % idle (older UniFi switches) show their real load, from the raw CPU counters (UCD-SNMP-MIB), between polls |
| 0.28.6 | New device type PLC (Phoenix Contact AXC/ILC/PLCnext, Siemens S7, Allen-Bradley Logix, Modicon, WAGO, Beckhoff), with a chip icon; Phoenix Contact controllers named from their description (AXC F 2152) |
| 0.28.5 | Cisco devices are named from their IOS image (C2960X Software → Catalyst 2960X); the ENTITY-MIB model name (a part number such as WS-C2960X-48LPS-L) is read with the profiles and added to the model, or stands in where none is known |
| 0.28.4 | Top errors and Top traffic port reports list 40 ports each; RT Systems TM2/TM3 units show as RT Systems environment sensors with their model |
| 0.28.3 | UniFi gateways that describe themselves as "Ubiquiti UniFi UDM-Pro 6.0.19 ..." show their model (UniFi UDM-Pro) |
| 0.28.2 | SNMP devices of Square D's enterprise (3833, such as EGX gateways) show as APC/Schneider Electric (as do APC's, 318), and a description like "Schneider Electric - EGX100MG" gives the model |
| 0.28.1 | SNMP table: each device gets a type (router, firewall, switch, access point, PDU, power distribution, UPS, power meter, cooling, environment sensor, gateway, printer, camera, storage, server) with an icon, from its profiles, model and description, then sysServices, IP forwarding and bridge ports; "SNMP runs, but the community didn't work" moved under the SNMP table; LLDP/CDP neighbours on an interface are an icon with the details on hover; AKCP vendor icon |
| 0.28.0 | The Modbus device sheet says, when there are no readings, to check that the 2-wire meters on the serial bus are switched on; "no answer from that serial address" names a switched-off meter as a cause |
| 0.27.9 | A gateway that gets its own request back (serial port set to 4-wire on a 2-wire bus) is reported as such, instead of its echo being read as a meter's answer |
| 0.27.8 | **Identify** in the Modbus device sheet asks any unit what it is: device identification at all levels (function 43) and Report Slave ID (function 17), shown field by field and as hex with text |
| 0.27.7 | The register reader shows what a meter sent when it sends fewer registers than asked for, and says how many came back |
| 0.27.6 | Delete a Modbus or BACnet device from its sheet; device addresses link to the device's web page (Modbus/BACnet list and sheet, SNMP device table, Devices polled, SNMP device sheet) |
| 0.27.5 | Modbus checks use one connection per address for all the units behind it, and the agent closes Modbus connections with a reset, so gateways such as the EGX100 don't run out of connection slots |
| 0.27.4 | Click a Modbus or BACnet device for its sheet: Read now, Scan this address (a gateway with its serial bus), and a Modbus register reader for any unit through that address; checks give units behind a gateway the gateway's 5 s and read one unit at a time per gateway |
| 0.27.3 | **Update agent** in a system's menu updates the agent from the hub (sha256-checked, restarts by itself; agents installed from 0.27.3 on); Modbus checks read known meters without re-identifying them, retry once, and say on the row why a meter isn't answering; meters that DHCP moved follow their MAC to the new address; a meter answering on 255 and its own serial address is listed once |
| 0.27.2 | Modbus scan finds the meters behind TCP-to-serial gateways (EGX100 and the like): serial addresses 1 to 247 are scanned through any device that acts as a gateway, and each meter found is read on its own |
| 0.27.1 | Wireless access points: the ARP table of any polled device that reports wireless clients is read, and a client no switch has on a port shows on its AP ("wireless") instead of on the router |
| 0.26.1 | Discovery covers a whole /16 (65536 addresses by default, 256 parallel probes for big ranges); the agent answers slow requests (scans, checks, ethtool, fastfetch) off its message loop, which fixes discovery timing out while a Modbus/BACnet check ran |
| 0.26.0 | Modbus device scan on the Energy page and a new Cooling page with a BACnet scan: green with readings, orange online without, grey gone; read every 5 (Modbus) and 15 (BACnet) minutes |
| 0.25.0 | System information in the system menu (fastfetch, and the agent's summary of the host); agent hosts' neighbour tables (`ip neigh`) feed the Nodes app, switched in Settings > Nodes; the agent installer installs fastfetch (`--no-fastfetch` to skip) |
| 0.24.0 | Top errors and Top traffic port reports in the Nodes app; MAC/ARP tables every 10 minutes (was 5); the Network Monitors table lists groups and ungrouped monitors, a group opens to show its monitors; Hikvision, Dahua, iPulse Systems and Vertiv (Apex) logos, APC's for Square D |
| 0.23.1 | Scan column in the Nodes table, Scan all now, weekly scan schedule in Settings (on, Tuesday 09:00); nodes that don't reply are skipped in seconds |
| 0.23.0 | Security scan in the Nodes app: open ports, top 5 vulnerabilities (nmap + vulners), ICMP or TCP response time, saved per node. The agent installer installs nmap (`--no-nmap` to skip) |
| 0.22.3 | Reads BRIDGE-MIB as well as Q-BRIDGE-MIB and combines them: UniFi switches list only the uplink in Q-BRIDGE, so their access ports had no MACs |
| 0.22.2 | MACs land on the right port on switches whose bridge-port table is missing or doesn't match their interfaces (some UniFi switches); the "MAC / ARP tables" reading says how many ports the MACs are on |
| 0.22.1 | Interfaces in the system menu (ethtool, SFP/QSFP module diagnostics); the agent no longer loses MAC tables while a system page is open; "MAC / ARP tables" reading on switches and routers |
| 0.22.0 | Nodes app (MAC/ARP tables, vendor icons), MACs per port and LLDP/CDP neighbours on SNMP devices, printer supplies, Cisco temperature/fan/PSU, vendor recognition for Net-SNMP devices, network monitor groups and Internet Probe, hub-served agent installer. Turns on the monitor IP-version setting for agents. |
| 0.21.2 | First Songololo build (SNMP poller, energy, discovery) |

The upstream update check (`CHECK_UPDATES`) is off in Songololo, as it would point at Beszel releases.

## Moving from NeDi

`tools/nedi-import.py` creates Songololo `snmp_devices` from the NeDi `devices` table (SQLite or MySQL):

    BESZEL_PASSWORD=... tools/nedi-import.py --hub https://beszel.example --email you@example.com \
        --agent edge-01 --sqlite /var/nedi/nedi.db --dry-run

SNMPv3 passwords live in nedi.conf, so v3 devices are created with their user name and
need their passwords set in the UI.

## Testing done

Against snmpsim with recorded data for each profile above, a fake PowerLogic Modbus
server, and an SNMPv3 (SHA/AES) agent: hub and agent ran end to end, all devices came up
with readings, interface rates matched the simulated counters, counter and integrated
kWh matched, and discovery scanned a range, skipped a wrong community and found a device
only reachable through an LLDP neighbor entry. Not yet tried against real hardware; MIB
variations across firmware are the likely place for surprises.
