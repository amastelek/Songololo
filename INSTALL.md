# Installing Songololo

Download `songololo.zip` from https://github.com/amastelek/Songololo/releases. Ready-built
binaries are in its `bin/linux-amd64/` and `bin/linux-arm64/`.
Use the arm64 ones on ARM boxes. Both run on any systemd distribution (Debian, openSUSE, ...).

## 1. Hub (server and web UI)

### Install or update with the script

Unpack the release on the hub server and run the installer as root:

```bash
unzip songololo.zip
cd songololo
sh install-hub.sh
```

The first run:
- creates the `songololo` user and the data folder `/var/lib/songololo/data`;
- installs `/usr/local/bin/songololo-hub`, plus the agent binaries the hub serves to new
  agents (`/usr/local/share/songololo/agents`);
- writes `/etc/songololo-hub.env` and the `songololo-hub` systemd service, and starts it;
- opens the port in firewalld, ufw or SuSEfirewall2 when one is running;
- checks that the hub answers on `/api/health`.

To **update**, unpack the new release and run `sh install-hub.sh` again. It keeps your settings,
stops the hub, backs up the data folder to `/var/backups/songololo` (the newest 5 are kept),
installs the new binaries, restarts the service and checks it. If the new hub doesn't answer,
it puts the previous binaries and the backed-up data back and starts the old version.

Options:

| Option | |
| --- | --- |
| `--http ADDR:PORT` | listen address, default `0.0.0.0:8090`; use `10.10.1.198:8090` for an IPv4-only socket |
| `--data-dir DIR` | data folder, default `/var/lib/songololo/data` |
| `--replace-beszel` | take over a Beszel hub that runs as a service here: a copy of its data, its port and its settings |
| `--beszel-data DIR` | with it: the data folder of that hub, when it isn't found |
| `--from DIR\|ZIP` | install from another release folder or straight from the zip |
| `--no-backup` | skip the backup before an update |
| `--no-firewall` | leave the firewall alone |
| `--uninstall` | remove the hub; the data and backups stay |

Options are saved in `/etc/songololo-hub.env`, so later updates keep them. Put
`DEFAULT_MONITORS=false` there if new systems should not get the Internet Probe monitors. Other variables
you add to that file (for example `APP_URL`) are kept as well; restart with
`systemctl restart songololo-hub` after editing it.

Open `http://<hub>:8090` and create the admin account. The SNMP tables are created on first
start. If you moved an existing Beszel hub with `--replace-beszel`, sign in with your existing
account: systems, history and users carry over.

### Manual install

If you'd rather not use the script:

```bash
sudo install -m 755 songololo/bin/linux-amd64/songololo-hub /usr/local/bin/songololo-hub
sudo useradd --system --home /var/lib/songololo --create-home songololo
sudo mkdir -p /usr/local/share/songololo/agents
sudo cp -r songololo/bin/* /usr/local/share/songololo/agents/
```

`/etc/systemd/system/songololo-hub.service`:

```ini
[Unit]
Description=Songololo hub
After=network-online.target

[Service]
User=songololo
ExecStart=/usr/local/bin/songololo-hub serve --http 0.0.0.0:8090 --dir /var/lib/songololo/data
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now songololo-hub
```

The hub serves the agent from `/usr/local/share/songololo/agents`, from an `agents` folder
next to `songololo-hub` or in its data folder, or from `AGENT_BIN_DIR` if you set it.

### Open the port in the firewall

The install script does this for you. By hand: openSUSE/SLES and RHEL-type systems run
firewalld, which blocks 8090 until you allow it:

```bash
sudo firewall-cmd --permanent --add-port=8090/tcp
sudo firewall-cmd --reload
```

Older openSUSE with SuSEfirewall2: add `8090` to `FW_SERVICES_EXT_TCP` in
`/etc/sysconfig/SuSEfirewall2`, then `sudo systemctl restart SuSEfirewall2`.
Debian/Ubuntu with ufw: `sudo ufw allow 8090/tcp`.

On the **agent** hosts: the Energy and Cooling scans reach devices on TCP 502 (Modbus) and
UDP 47808 (BACnet). BACnet controllers often answer a broadcast with a broadcast, so allow
incoming UDP 47808 where a firewall runs: `sudo firewall-cmd --permanent --add-port=47808/udp
&& sudo firewall-cmd --reload`, or `sudo ufw allow 47808/udp`.

Check the hub from itself, then from another machine:

```bash
curl -4 http://127.0.0.1:8090/api/health
curl -4 http://<hub-ip>:8090/api/health
```

`lsof` shows the hub as `IPv6 *:8090`. That is one dual-stack socket and it accepts IPv4 too.
If you want a plain IPv4 socket, or `sysctl net.ipv6.bindv6only` is 1, use
`--http <hub-ip>:8090` in `ExecStart` instead of `0.0.0.0:8090`.

Open `http://<hub>:8090` and create the admin account. The SNMP tables are created on first start.

### Coming from Beszel

On the computer with the Beszel hub:

```bash
sudo sh install-hub.sh --replace-beszel
```

It finds the service that runs `beszel serve`, whatever its name, stops it with its daily update, copies its data to
`/var/lib/songololo/data`, and uses its port and settings (`APP_URL` and other variables). Systems, history,
alerts, users and the key of the hub carry over, so its agents keep working. Tried with hubs from 0.5.3 to
0.21.2.

* Beszel's own folder isn't touched, so there has to be room for the copy. As long as the old hub is there, the script ends
  with the commands that remove it from this computer: its service, its daily update, its program, and separately its data.
* If Songololo doesn't start, the Beszel hub is started again as it was.
* A hub in **Docker or Podman** isn't taken over: the script warns and changes nothing. Move it to
  [Beszel's binary](https://beszel.dev/guide/hub-installation) first, with the same data folder.
* From another computer: copy its data folder (with `data.db` in it) here, and pass it with `--beszel-data DIR`. The systems
  need the new address of the hub.
* `--data-dir` picks another folder for the copy.

## 2. Agent (SNMP poller)

Run it on a box that reaches your devices on UDP 161 (and TCP 502 for PowerLogic meters).
One agent polls many devices.

1. In the UI, click **Add System**, enter a name and the agent's address, and click
   **Copy Linux command**. Then click **Add System** to save it.
2. Paste the command into a root shell (or a user with sudo) on the agent box. It looks like:

```bash
curl -fsSL "http://<hub>:8090/api/beszel/agent/install.sh" -o /tmp/songololo-install-agent.sh && \
  $(command -v sudo) sh /tmp/songololo-install-agent.sh -p "45876" -k "ssh-ed25519 ..." -t "..." -url "http://<hub>:8090"
```

The script downloads the agent from the hub (checking its sha256), creates the
`songololo-agent` user, writes `/etc/songololo-agent.env` and the `songololo-agent`
systemd service, and starts it. The agent box only needs to reach the hub on port 8090; it
needs no internet access. The system shows as up in the UI within a minute.

The arrow next to **Copy Linux command** has two more options:
- **Command that replaces beszel-agent** adds `-r`, which stops and disables an upstream
  `beszel-agent` service on that box first.
- **Copy agent settings (env file)** gives the `KEY`, `TOKEN`, `HUB_URL` and `LISTEN` lines for
  a manual install.

Other installer options: `-i` accepts a self-signed hub certificate (use `curl -k` to fetch
the script too), `--uninstall` removes the agent. Logs: `journalctl -u songololo-agent -f`.
Settings such as `SNMP_WORKERS=16` go in `/etc/songololo-agent.env`, followed by
`systemctl restart songololo-agent`.

A **universal token** (Settings > Tokens & Fingerprints) gives one command that registers
any number of machines without adding each system first.

### Windows

Windows 10, Windows Server 2016 or later, 64-bit. In **Add System**, click **Copy Windows command**
and then **Add System**. On the computer, right-click PowerShell, choose **Run as administrator** and
paste the command. It downloads the installer and the agent from the hub, checks the agent's sha256
and sets it up as the Windows service `songololo-agent`, which starts with Windows. Nothing else is
installed, and the computer only needs to reach the hub.

| | |
| --- | --- |
| Program | `C:\Program Files\Songololo Agent\songololo-agent.exe` |
| Settings | `C:\ProgramData\Songololo Agent\agent.env` (administrators only; lines you add stay when you run the installer again) |
| Log | `C:\ProgramData\Songololo Agent\agent.log` |
| Restart | `Restart-Service songololo-agent` |

The arrow next to the button has the command that also stops and disables an upstream `beszel-agent`
service (`-Replace`). To remove the agent, in PowerShell as administrator:

```powershell
powershell -ExecutionPolicy Bypass -File "$env:TEMP\songololo-install-agent.ps1" -Uninstall
```

If that file is gone, download it from `http://<hub>:8090/api/beszel/agent/install.ps1`.

- The service runs as Local System, which reading the disks' SMART data needs.
- The program isn't signed. If an antivirus or application control stops it, allow the program folder.
- With a self-signed certificate on the hub, make Windows trust it first; there is no `-i` here.
- Not in this build: LibreHardwareMonitor (`LHM=true`), so many computers show no temperatures.
- fastfetch, for **System information**, comes from the hub as well, and goes in the program folder
  (`-NoFastfetch` leaves it out). An agent installed with 0.44.0 gets it when you run the install command again.
- trippy (`trip.exe`), for the traceroutes of **Network tools**, comes from the hub and goes in the program folder.
  The installer adds inbound rules named *Songololo traceroute* to the Windows firewall, for the ICMP replies of
  routers (echo reply, unreachable, time exceeded) only. Uninstalling removes them.
- iperf3 (`iperf3.exe` and `cygwin1.dll`), for the performance test of **Network tools**, comes from the hub too.
  The installer adds an inbound rule named *Songololo performance test* for TCP 45877, for the agent only. `-NoFirewall`
  leaves out this rule and those for traceroutes. Uninstalling removes them.
- Ookla's **speedtest** comes from the hub too (`-NoSpeedtest` leaves it out). `install-hub.sh` downloads it from
  Ookla (`--no-speedtest` doesn't); Ookla's licence applies. For a hub without internet, take `speedtest.exe` from
  `https://install.speedtest.net/app/cli/ookla-speedtest-1.2.0-win64.zip` and put it in
  `/usr/local/share/songololo/agents/windows-amd64/`.
- It polls and discovers SNMP devices like a Linux agent. What only Linux agents do: read their own ARP table and LLDP
  neighbours for the Nodes and Neighbours pages, and show their network interfaces' SFP data.
- **nmap** isn't installed: only an agent that polls switches scans nodes. For one that does, run the installer from
  https://nmap.org/download on it; the agent finds nmap in its usual folder.

By hand, without the installer: put `fastfetch.exe` or `speedtest.exe` in `C:\Program Files\Songololo Agent\`. They are
used without a restart.

### Updating an agent

**Update agent** in a system's menu (the ⋯ button) updates the agent from the hub: the
agent downloads the hub's agent binary for its platform, checks its sha256 (which the hub
sends over the agent's authenticated connection), checks that it runs and reports the
hub's version, replaces itself and restarts. The menu shows **Agent is up to date** when
the versions match. It needs:

* an agent installed by the install command of 0.27.3 or later, which keeps the binary in
  `/usr/local/lib/songololo-agent/` (owned by the agent's user, linked from
  `/usr/local/bin`) and has systemd restart it after an update
  (`RestartForceExitStatus=75`). For an agent installed earlier, run the install command
  on its host once more; after that the button does it;
* on Windows, an agent installed as above; Windows starts the service again after some seconds;
* the agent binaries in the hub's agents folder (the release zip puts them there), from
  the same release as the hub;
* the agent host able to reach the hub's web address, as it did to install.

Read-only users don't see the item.

### Firewall

The agent connects out to the hub, so it needs no inbound ports for that, nor for SNMP
polling or discovery: replies to its own requests are allowed by the firewall's connection
tracking. Only if you want the hub to connect to the agent (SSH mode) open the agent port:

```bash
sudo firewall-cmd --permanent --add-port=45876/tcp   # firewalld
sudo firewall-cmd --reload
sudo ufw allow 45876/tcp                             # or ufw
```

The installer opens one port, TCP 45877, for the performance test of **Network tools**: in firewalld, ufw,
nftables or iptables, whichever is in use. The agent only listens on it during a test. Without it the test goes by
way of the hub. `--no-firewall` leaves the firewall alone, and `--uninstall` closes the port.

### Manual install

If you prefer not to run the script:

```bash
sudo useradd --system --no-create-home songololo-agent
sudo install -d -o songololo-agent -m 755 /usr/local/lib/songololo-agent
sudo install -m 755 -o songololo-agent songololo/bin/linux-amd64/songololo-agent /usr/local/lib/songololo-agent/
sudo ln -sf /usr/local/lib/songololo-agent/songololo-agent /usr/local/bin/songololo-agent
```

Put the lines from **Copy agent settings (env file)** in `/etc/songololo-agent.env`
(`chmod 600`), then create `/etc/systemd/system/songololo-agent.service`:

```ini
[Unit]
Description=Songololo agent
After=network-online.target

[Service]
User=songololo-agent
EnvironmentFile=/etc/songololo-agent.env
ExecStart=/usr/local/lib/songololo-agent/songololo-agent
Restart=on-failure
RestartForceExitStatus=75

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now songololo-agent
```

## 3. Add devices

Once the system shows as up, open **SNMP Nodes** (router icon in the top bar) or the system's
page. Use **Add device** (with **Test**) or **Discover** to scan subnets and add what it finds.

To bring over the NeDi device list:

```bash
SONGOLOLO_PASSWORD='...' python3 tools/nedi-import.py \
  --hub http://<hub>:8090 --email you@example.com --agent <system name> \
  --sqlite /var/nedi/nedi.db --dry-run
```

Drop `--dry-run` when the list looks right. For MySQL use `--mysql-host` (needs `pip install pymysql`).

The agent installer also installs `ethtool`, `nmap`, `fastfetch`, `lldpd` and Ookla's
`speedtest` CLI, and gives the agent `CAP_NET_ADMIN`: the system menu's **Interfaces** uses
ethtool and CAP_NET_ADMIN for SFP module readings, the Nodes app's **Scan** uses nmap,
**System information** uses fastfetch where the system packages it, the **Neighbours** page
shows the host's own LLDP/CDP neighbours from lldpd (enabled, with CDP reception where the
distribution's options file allows, and the agent's user in lldpd's group), and the **Speed
test** page uses the Ookla CLI (installed from Ookla's own package repository per their
instructions at https://www.speedtest.net/apps/cli). Add `--no-net-admin`, `--no-ethtool`,
`--no-nmap`, `--no-fastfetch`, `--no-lldpd` or `--no-speedtest` to the install command to leave any of them out. Scans look up vulnerabilities on vulners.com, so
the agent's host needs outbound HTTPS to it.

The **Nodes** page (Ethernet port icon next to Containers) fills in by itself from the
switches and routers you add here, within about 10 minutes. The agents need this version, so
update them too (rerun the install command). For Cisco switches the community must also work
as `community@vlan`, which IOS allows by default.

## Building from source

From a clone of https://github.com/amastelek/Songololo. Needs Go 1.27.5 or later and
[Bun](https://bun.sh) for the web UI, which the hub embeds. Build the UI first:

```bash
cd internal/site && bun install && bun run build && cd ../..
go build -tags no_self_update -o songololo-hub ./internal/cmd/hub
go build -tags no_self_update -o songololo-agent ./internal/cmd/agent
```

For other machines, set `GOOS`/`GOARCH` (e.g. `CGO_ENABLED=0 GOOS=linux GOARCH=arm64`).
The agent doesn't embed the UI, so it builds without the first step.

The Windows agent has smartctl in it. Get that first: `agent/smartmontools/smartctl.exe` is
`bin/smartctl-nc.exe` from the smartmontools 7.5 Windows package
(https://github.com/smartmontools/smartmontools/releases), or run `go generate -run fetchsmartctl ./agent`.
Then:

```bash
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -tags no_self_update,no_lhm -trimpath -ldflags "-s -w" \
  -o songololo-agent.exe ./internal/cmd/agent
```
