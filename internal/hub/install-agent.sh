#!/bin/sh
# Songololo agent installer, served by the Songololo hub at
#   <hub>/api/beszel/agent/install.sh
# It downloads the agent binary from the same hub, so the agent box needs no
# internet access, only HTTP(S) to the hub.
#
#   sh install-agent.sh -k "<public key>" -t "<token>" -url "<hub url>" [-p 45876]
#   sh install-agent.sh --uninstall
#
# Options:
#   -k KEY         hub public key (required)
#   -t TOKEN       system or universal token
#   -url URL       hub URL; the agent connects to it and downloads from it
#   -p PORT        port (or unix socket path) the agent listens on as fallback (default 45876)
#   -i             accept the hub's TLS certificate without checking it (self-signed)
#   -r             stop and disable Beszel's own agent (its service, under any name)
#   --no-net-admin don't give the agent CAP_NET_ADMIN (it then can't read SFP module data)
#   --no-ethtool   don't install ethtool when it is missing
#   --no-nmap      don't install nmap (Nodes-app scans) when it is missing
#   --no-fastfetch don't install fastfetch (System information) when it is missing
#   --no-lldpd     don't install lldpd (the host's own LLDP/CDP neighbours) when it is missing
#   --no-firewall  don't open the port of the performance test in the firewall
#   --uninstall    remove the Songololo agent
set -eu

KEY=""
TOKEN=""
HUB_URL="__HUB_URL__"
PORT="45876"
INSECURE=""
REPLACE=0
UNINSTALL=0

# the binary lives in a folder the agent's user owns, so "Update agent" in the hub can
# replace it; /usr/local/bin has a link to it
BIN_DIR=/usr/local/lib/songololo-agent
BIN=$BIN_DIR/songololo-agent
LINK=/usr/local/bin/songololo-agent
ENV_FILE=/etc/songololo-agent.env
UNIT=/etc/systemd/system/songololo-agent.service
NET_ADMIN=1
ETHTOOL=1
NMAP=1
FASTFETCH=1
LLDPD=1
SPEEDTEST=1
TUPTIME=1
FIREWALL=1
# opens the port of the performance test; root's own, as the agent's folder isn't
FW_TOOL=/usr/local/sbin/songololo-agent-firewall
DATA_DIR=/var/lib/songololo-agent
AGENT_USER=songololo-agent

say() { printf '%s\n' "$*"; }
die() { printf 'songololo: %s\n' "$*" >&2; exit 1; }

while [ $# -gt 0 ]; do
	case "$1" in
	-k | --key) KEY="${2:-}"; shift 2 ;;
	-t | --token) TOKEN="${2:-}"; shift 2 ;;
	-url | --url | -u) HUB_URL="${2:-}"; shift 2 ;;
	-p | --port) PORT="${2:-}"; shift 2 ;;
	-i | --insecure) INSECURE="-k"; shift ;;
	-r | --replace) REPLACE=1; shift ;;
	--uninstall) UNINSTALL=1; shift ;;
	--no-net-admin) NET_ADMIN=0; shift ;;
	--no-ethtool) ETHTOOL=0; shift ;;
	--no-nmap) NMAP=0; shift ;;
	--no-fastfetch) FASTFETCH=0; shift ;;
	--no-lldpd) LLDPD=0; shift ;;
	--no-speedtest) SPEEDTEST=0; shift ;;
	--no-tuptime) TUPTIME=0; shift ;;
	--no-firewall) FIREWALL=0; shift ;;
	-h | --help) sed -n '2,22p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
	*) die "unknown option $1 (try --help)" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (sudo)"
command -v systemctl >/dev/null 2>&1 || die "this installer needs systemd"

if [ "$UNINSTALL" -eq 1 ]; then
	systemctl disable --now songololo-agent 2>/dev/null || true
	[ ! -x "$FW_TOOL" ] || "$FW_TOOL" close || true
	rm -f "$UNIT" "$BIN" "$LINK" "$ENV_FILE" "$FW_TOOL"
	rm -rf "$BIN_DIR"
	systemctl daemon-reload
	userdel "$AGENT_USER" 2>/dev/null || true
	rm -rf "$DATA_DIR"
	say "Songololo agent removed."
	exit 0
fi

[ -n "$KEY" ] || die "missing -k <public key>"
case "$HUB_URL" in
http://* | https://*) ;;
*) die "missing or invalid -url <hub url>" ;;
esac
HUB_URL="${HUB_URL%/}"

case "$(uname -s)" in
Linux) OS=linux ;;
*) die "unsupported OS $(uname -s): only Linux agents are served by this hub" ;;
esac
case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) die "unsupported CPU $(uname -m)" ;;
esac

if command -v curl >/dev/null 2>&1; then
	fetch() { curl -fsSL $INSECURE "$1" -o "$2"; }
elif command -v wget >/dev/null 2>&1; then
	fetch() {
		if [ -n "$INSECURE" ]; then wget -q --no-check-certificate -O "$2" "$1"; else wget -q -O "$2" "$1"; fi
	}
else
	die "needs curl or wget"
fi

TMP=$(mktemp -d)
trap 'rm -rf "$TMP"' EXIT

URL="$HUB_URL/api/beszel/agent/download/$OS/$ARCH"
say "Downloading agent ($OS/$ARCH) from $HUB_URL ..."
fetch "$URL" "$TMP/songololo-agent" || die "download failed: $URL
  (the hub has no agent binaries: run install-hub.sh on the hub, see INSTALL.md)"
fetch "$URL.sha256" "$TMP/sha256" || die "checksum download failed"
if command -v sha256sum >/dev/null 2>&1; then
	want=$(cut -d' ' -f1 "$TMP/sha256")
	have=$(sha256sum "$TMP/songololo-agent" | cut -d' ' -f1)
	[ "$want" = "$have" ] || die "checksum mismatch for the downloaded agent"
fi
chmod 755 "$TMP/songololo-agent"
"$TMP/songololo-agent" -v >/dev/null 2>&1 || die "the downloaded agent does not run on this machine"

# Beszel's own agent, whatever its service is called: running, or set to start with the computer
beszel_agents() {
	for dir in /etc/systemd/system /lib/systemd/system /usr/lib/systemd/system; do
		grep -lE '^ExecStart=.*beszel-agent' "$dir"/*.service 2>/dev/null
	done | sed 's|.*/||; s|\.service$||' | grep -vxE 'songololo-agent|.*-update' | sort -u | while read -r n; do
		if systemctl is-active --quiet "$n" 2>/dev/null; then
			echo "$n running"
		elif systemctl is-enabled --quiet "$n" 2>/dev/null; then
			echo "$n enabled"
		fi
	done
}
# at the end, where it is seen
beszel_agent_note() {
	beszel_agents | while read -r n state; do
		say ""
		if [ "$state" = running ]; then
			say "WARNING: the old Beszel agent is still running (service $n), so two agents report this machine."
		else
			say "WARNING: the old Beszel agent is still installed (service $n), and starts with the computer."
		fi
		say "         Switch it off:  systemctl disable --now $n   (or run this script again with -r)"
	done
	for engine in docker podman; do
		command -v $engine >/dev/null 2>&1 || continue
		$engine ps --format '{{.Names}} {{.Image}}' 2>/dev/null | grep -E 'beszel-agent[^ /]*$' | while read -r n _; do
			say ""
			say "WARNING: the old Beszel agent is still running in a container ($n), so two agents report this machine."
			say "         Switch it off:  $engine stop $n && $engine update --restart=no $n"
		done
	done
}

if [ "$REPLACE" -eq 1 ]; then
	beszel_agents | while read -r n _; do
		say "Stopping and disabling $n ..."
		# its daily update would start it again
		[ ! -f "/etc/systemd/system/$n-update.timer" ] || systemctl disable --now "$n-update.timer" 2>/dev/null || true
		systemctl disable --now "$n"
	done
fi

systemctl stop songololo-agent 2>/dev/null || true

if ! id "$AGENT_USER" >/dev/null 2>&1; then
	useradd --system --home-dir "$DATA_DIR" --no-create-home --shell /usr/sbin/nologin "$AGENT_USER" 2>/dev/null ||
		useradd -r -d "$DATA_DIR" -s /sbin/nologin "$AGENT_USER"
fi
mkdir -p "$BIN_DIR"
install -m 755 "$TMP/songololo-agent" "$BIN"
# trippy and iperf3, for Network tools, come from the hub: few distributions have trippy, and
# the names of the iperf3 package differ
for tool in trip iperf3; do
	if fetch "$URL/$tool" "$TMP/$tool" 2>/dev/null && fetch "$URL/$tool.sha256" "$TMP/$tool.sha256" 2>/dev/null &&
		[ "$(cut -d' ' -f1 "$TMP/$tool.sha256")" = "$(sha256sum "$TMP/$tool" | cut -d' ' -f1)" ]; then
		say "Installing $tool..."
		install -m 755 "$TMP/$tool" "$BIN_DIR/$tool"
	else
		say "Couldn't get $tool from the hub; a part of Network tools won't work from this agent."
	fi
done
chown -R "$AGENT_USER" "$BIN_DIR"
chmod 755 "$BIN_DIR"
rm -f "$LINK" # an older install kept the binary itself there
ln -s "$BIN" "$LINK"
# container stats need the docker socket
if getent group docker >/dev/null 2>&1; then
	usermod -aG docker "$AGENT_USER" 2>/dev/null || true
fi
mkdir -p "$DATA_DIR"
chown "$AGENT_USER" "$DATA_DIR"
chmod 700 "$DATA_DIR"

# a setting of the performance test that was made by hand stays
PERF_PORT=$(sed -n 's/^PERF_PORT="\{0,1\}\([0-9][0-9]*\)"\{0,1\}[[:space:]]*$/\1/p' "$ENV_FILE" 2>/dev/null | tail -n 1)

umask 077
{
	printf 'KEY="%s"\n' "$KEY"
	[ -n "$TOKEN" ] && printf 'TOKEN="%s"\n' "$TOKEN"
	printf 'HUB_URL="%s"\n' "$HUB_URL"
	printf 'LISTEN="%s"\n' "$PORT"
	printf 'DATA_DIR="%s"\n' "$DATA_DIR"
	[ -n "$PERF_PORT" ] && printf 'PERF_PORT="%s"\n' "$PERF_PORT"
	printf '# SNMP_WORKERS=8\n'
} >"$ENV_FILE"
umask 022

CAPS="CAP_NET_RAW"
[ "$NET_ADMIN" -eq 1 ] && CAPS="CAP_NET_RAW CAP_NET_ADMIN"

# ethtool gives link details and SFP module readings for the Interfaces view
if [ "$ETHTOOL" -eq 1 ] && ! command -v ethtool >/dev/null 2>&1 && [ ! -x /usr/sbin/ethtool ] && [ ! -x /sbin/ethtool ]; then
	say "Installing ethtool..."
	if command -v zypper >/dev/null 2>&1; then zypper --non-interactive install --no-recommends ethtool >/dev/null 2>&1
	elif command -v apt-get >/dev/null 2>&1; then apt-get install -y ethtool >/dev/null 2>&1
	elif command -v dnf >/dev/null 2>&1; then dnf install -y ethtool >/dev/null 2>&1
	elif command -v apk >/dev/null 2>&1; then apk add --no-cache ethtool >/dev/null 2>&1
	fi || say "Couldn't install ethtool; install it to see link details and SFP readings."
fi

# nmap (with its vulners script) scans nodes from the Nodes app
if [ "$NMAP" -eq 1 ] && ! command -v nmap >/dev/null 2>&1 && [ ! -x /usr/bin/nmap ]; then
	say "Installing nmap..."
	if command -v zypper >/dev/null 2>&1; then zypper --non-interactive install --no-recommends nmap >/dev/null 2>&1
	elif command -v apt-get >/dev/null 2>&1; then apt-get install -y nmap >/dev/null 2>&1
	elif command -v dnf >/dev/null 2>&1; then dnf install -y nmap >/dev/null 2>&1
	elif command -v apk >/dev/null 2>&1; then apk add --no-cache nmap nmap-scripts >/dev/null 2>&1
	fi || say "Couldn't install nmap; install it to scan nodes from the Nodes app."
fi

# fastfetch fills the System information view; some older releases don't package it, and
# the view then shows the agent's own summary
if [ "$FASTFETCH" -eq 1 ] && ! command -v fastfetch >/dev/null 2>&1; then
	say "Installing fastfetch..."
	if command -v zypper >/dev/null 2>&1; then zypper --non-interactive install --no-recommends fastfetch >/dev/null 2>&1
	elif command -v apt-get >/dev/null 2>&1; then apt-get install -y fastfetch >/dev/null 2>&1
	elif command -v dnf >/dev/null 2>&1; then dnf install -y fastfetch >/dev/null 2>&1
	elif command -v apk >/dev/null 2>&1; then apk add --no-cache fastfetch >/dev/null 2>&1
	fi || say "fastfetch isn't packaged for this system; System information will show the agent's own summary."
fi

# lldpd: the switch port each of the host's interfaces is on (LLDP, and CDP from Cisco
# gear), shown on the Neighbours page. The agent reads it with lldpcli.
if [ "$LLDPD" -eq 1 ]; then
	if ! command -v lldpcli >/dev/null 2>&1; then
		say "Installing lldpd..."
		if command -v zypper >/dev/null 2>&1; then zypper --non-interactive install --no-recommends lldpd >/dev/null 2>&1
		elif command -v apt-get >/dev/null 2>&1; then apt-get install -y lldpd >/dev/null 2>&1
		elif command -v dnf >/dev/null 2>&1; then dnf install -y lldpd >/dev/null 2>&1
		elif command -v apk >/dev/null 2>&1; then apk add --no-cache lldpd >/dev/null 2>&1
		fi || say "lldpd isn't packaged for this system; the host's own neighbours won't be shown."
	fi
	if command -v lldpcli >/dev/null 2>&1; then
		# receive CDP too, where the distribution has an options file and nothing is set yet
		for f in /etc/default/lldpd /etc/sysconfig/lldpd; do
			[ -f "$f" ] || continue
			for var in DAEMON_ARGS LLDPD_OPTIONS; do
				if grep -q "^#\?[[:space:]]*$var=" "$f" && ! grep -q "^$var=\"..*\"" "$f"; then
					sed -i "s|^#\?[[:space:]]*$var=.*|$var=\"-c\"|" "$f"
				fi
			done
		done
		systemctl enable lldpd >/dev/null 2>&1 || true
		systemctl restart lldpd >/dev/null 2>&1 || true
		# lldpcli talks to lldpd's socket, which its group may read
		for g in _lldpd lldpd; do
			if getent group "$g" >/dev/null 2>&1; then
				usermod -aG "$g" "$AGENT_USER" 2>/dev/null || true
			fi
		done
	fi
fi

# Ookla speedtest CLI (speed tests, off by default in the hub): installed from Ookla's
# own package repository, following their published instructions
# (https://www.speedtest.net/apps/cli). The agent calls `speedtest` when a test runs.
if [ "$SPEEDTEST" -eq 1 ] && ! command -v speedtest >/dev/null 2>&1; then
	say "Installing Ookla speedtest CLI..."
	if command -v apt-get >/dev/null 2>&1; then
		curl -s https://packagecloud.io/install/repositories/ookla/speedtest-cli/script.deb.sh | bash >/dev/null 2>&1 &&
			apt-get install -y speedtest >/dev/null 2>&1
	elif command -v dnf >/dev/null 2>&1; then
		curl -s https://packagecloud.io/install/repositories/ookla/speedtest-cli/script.rpm.sh | bash >/dev/null 2>&1 &&
			dnf install -y speedtest >/dev/null 2>&1
	elif command -v yum >/dev/null 2>&1; then
		curl -s https://packagecloud.io/install/repositories/ookla/speedtest-cli/script.rpm.sh | bash >/dev/null 2>&1 &&
			yum install -y speedtest >/dev/null 2>&1
	elif command -v zypper >/dev/null 2>&1; then
		# openSUSE / SLES: Ookla's generic rpm repo script (any=true makes it set the repo up
		# on openSUSE), then install with zypper — matches Ookla's published instructions
		curl -s "https://packagecloud.io/install/repositories/ookla/speedtest-cli/script.rpm.sh?any=true" | bash >/dev/null 2>&1
		zypper --non-interactive --gpg-auto-import-keys refresh >/dev/null 2>&1 || true
		zypper --non-interactive --gpg-auto-import-keys install --no-recommends speedtest >/dev/null 2>&1
	fi
	if command -v speedtest >/dev/null 2>&1; then
		# accept the licence once so unattended runs don't block
		speedtest --accept-license --accept-gdpr --format=json >/dev/null 2>&1 || true
	else
		say "Couldn't install the Ookla speedtest CLI; install it from https://www.speedtest.net/apps/cli to use speed tests."
	fi
fi

# tuptime (detailed system uptime/downtime history, shown in System information)
if [ "$TUPTIME" -eq 1 ] && ! command -v tuptime >/dev/null 2>&1; then
	say "Installing tuptime..."
	curl -Ls https://git.io/tuptime-install.sh | bash >/dev/null 2>&1 || true
	command -v tuptime >/dev/null 2>&1 || say "Couldn't install tuptime; see https://github.com/rfrail3/tuptime"
fi

# the performance test (Network tools): browsers connect to this port, which the agent only
# listens on during a test. Without it the test goes by way of the hub.
[ ! -x "$FW_TOOL" ] || "$FW_TOOL" close || true # of an earlier install, maybe for another port
FW_BOOT=""
if [ "$FIREWALL" -eq 1 ] && [ "${PERF_PORT:=45877}" -gt 0 ]; then
	cat >"$FW_TOOL" <<'FWEOF'
#!/bin/sh
# Lets browsers connect to the Songololo agent for a performance test: made by its installer,
# and run as root by it and by songololo-agent.service.
#
#   songololo-agent-firewall open PORT    add the rule, in the firewall that is in use
#   songololo-agent-firewall boot PORT    the same, only for nftables and iptables
#   songololo-agent-firewall close        remove what this added
set -u
PATH=/usr/sbin:/sbin:/usr/bin:/bin:$PATH
export LC_ALL=C
NOTE="Songololo performance test"
STATE=/var/lib/songololo-agent-firewall # what was added to firewalld or ufw

say() { [ "$ACTION" = boot ] || printf '%s\n' "$*"; }

# the last rule of a chain, on stdin as nft lists it, refuses everything that came that far
refuses() {
	awk '/^[ \t]*(table|chain|type|}|policy)/ { next } NF { last = $0 }
		END {
			sub(/^[ \t]+/, "", last)
			while (sub(/^(counter( packets [0-9]+ bytes [0-9]+)?|log( prefix "[^"]*")?( level [a-z]+)?( flags [a-z]+)?)[ \t]*/, "", last)) { }
			exit !(last ~ /^(drop|reject)([ \t]|$)/)
		}'
}

# family, table, chain and policy of every filter chain for incoming traffic
nft_chains() {
	nft list ruleset 2>/dev/null | awk '
		$1 == "table" { family = $2; table = $3 }
		$1 == "chain" { chain = $2 }
		/type filter hook input/ { policy = /policy drop/ ? "drop" : "accept"; print family, table, chain, policy }'
}

# iptables and ip6tables, the older kind or the one that keeps its rules in nftables
in_iptables() {
	for ipt in iptables ip6tables; do
		command -v $ipt >/dev/null 2>&1 || continue
		case "$($ipt -V 2>/dev/null)" in
		*nf_tables*)
			family=ip
			[ $ipt = iptables ] || family=ip6
			nft_chains | grep -q "^$family filter INPUT " || continue
			;;
		*) grep -qx filter "/proc/net/${ipt%tables}_tables_names" 2>/dev/null || continue ;; # looking would load it
		esac
		"$@" $ipt
	done
}

ipt_open() {
	rules=$($1 -S INPUT 2>/dev/null) || return 0
	case "$rules" in
	*"-P INPUT DROP"*) ;;
	*) printf '%s\n' "$rules" | tail -n 1 | grep -Eq '^-A INPUT -j (DROP|REJECT)' || return 0 ;;
	esac
	if ! $1 -C INPUT -p tcp --dport "$PORT" -m comment --comment "$NOTE" -j ACCEPT 2>/dev/null; then
		$1 -I INPUT -p tcp --dport "$PORT" -m comment --comment "$NOTE" -j ACCEPT || { FAILED=1; return 0; }
		say "Opened TCP port $PORT with $1 for performance tests"
	fi
	FOUND=1
}

ipt_close() {
	$1 -S INPUT 2>/dev/null | grep -F -- "--comment \"$NOTE\"" | sed 's/^-A/-D/' | while read -r rule; do
		eval "$1 $rule" # the quotes in it are those of the note
	done
}

nft_open() {
	command -v nft >/dev/null 2>&1 || return 0
	while read -r family table chain policy; do
		[ -n "$family" ] || continue
		case "$family $table $chain" in "ip filter INPUT" | "ip6 filter INPUT") continue ;; esac # iptables'
		[ "$table" != firewalld ] || continue
		list=$(nft list chain "$family" "$table" "$chain" 2>/dev/null)
		# a chain that lets everything in, like fail2ban's, needs no rule
		[ "$policy" = drop ] || printf '%s\n' "$list" | refuses || continue
		FOUND=1
		case "$list" in *"dport $PORT "*"comment \"$NOTE\""*) continue ;; esac
		if nft insert rule "$family" "$table" "$chain" tcp dport "$PORT" accept comment "\"$NOTE\""; then
			say "Opened TCP port $PORT in nftables ($family $table $chain) for performance tests"
		else
			FAILED=1
		fi
	done <<EOF
$(nft_chains)
EOF
}

nft_close() {
	command -v nft >/dev/null 2>&1 || return 0
	nft_chains | while read -r family table chain policy; do
		case "$family $table $chain" in "ip filter INPUT" | "ip6 filter INPUT") continue ;; esac
		nft -a list chain "$family" "$table" "$chain" 2>/dev/null | grep -F "comment \"$NOTE\"" | sed -n 's/.*# handle \([0-9]*\)$/\1/p' |
			while read -r handle; do nft delete rule "$family" "$table" "$chain" handle "$handle"; done
	done
}

ACTION=${1:-}
PORT=${2:-}
FOUND=0
FAILED=0
case "$ACTION" in
open | boot)
	case "$PORT" in '' | *[!0-9]*) echo "songololo-agent-firewall: which port?" >&2; exit 2 ;; esac
	if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
		[ "$ACTION" = open ] || exit 0 # it keeps its rules
		# the zone of the interface to the network, else the default one
		dev=$(ip -4 route show default 2>/dev/null | sed -n 's/.* dev \([^ ]*\).*/\1/p' | head -n 1)
		zone=""
		[ -z "$dev" ] || zone=$(firewall-cmd --get-zone-of-interface="$dev" 2>/dev/null) || zone=""
		[ -n "$zone" ] || zone=$(firewall-cmd --get-default-zone)
		if firewall-cmd --zone="$zone" --query-port="$PORT/tcp" >/dev/null 2>&1; then
			say "TCP port $PORT is open in firewalld already (zone $zone)"
			exit 0
		fi
		# both, as a reload would drop what others have added for the moment
		firewall-cmd --permanent --zone="$zone" --add-port="$PORT/tcp" >/dev/null &&
			firewall-cmd --zone="$zone" --add-port="$PORT/tcp" >/dev/null || exit 1
		echo "firewalld $zone $PORT" >"$STATE"
		say "Opened TCP port $PORT in firewalld (zone $zone) for performance tests"
		exit 0
	fi
	if command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "^Status: active"; then
		[ "$ACTION" = open ] || exit 0
		if ufw status | grep -Eq "^$PORT/tcp +ALLOW"; then
			say "TCP port $PORT is open in ufw already"
			exit 0
		fi
		ufw allow "$PORT/tcp" comment "$NOTE" >/dev/null || exit 1
		echo "ufw - $PORT" >"$STATE"
		say "Opened TCP port $PORT in ufw for performance tests"
		exit 0
	fi
	in_iptables ipt_open
	nft_open
	[ "$FOUND" -eq 1 ] || [ "$FAILED" -eq 1 ] || say "No firewall that blocks TCP port $PORT was found"
	exit "$FAILED"
	;;
close)
	if [ -f "$STATE" ]; then
		read -r kind zone PORT <"$STATE"
		case "$kind" in
		firewalld)
			firewall-cmd --permanent --zone="$zone" --remove-port="$PORT/tcp" >/dev/null 2>&1
			firewall-cmd --zone="$zone" --remove-port="$PORT/tcp" >/dev/null 2>&1
			;;
		ufw) ufw delete allow "$PORT/tcp" >/dev/null 2>&1 ;;
		esac
		rm -f "$STATE"
	fi
	in_iptables ipt_close
	nft_close
	exit 0
	;;
*)
	sed -n '2,8p' "$0" | sed 's/^# \{0,1\}//'
	exit 2
	;;
esac
FWEOF
	chown root:root "$FW_TOOL"
	chmod 755 "$FW_TOOL"
	"$FW_TOOL" open "$PERF_PORT" || say "Couldn't open TCP port $PERF_PORT in the firewall; performance tests will go by way of the hub."
	# rules in nftables or iptables are gone after a reboot
	FW_BOOT="ExecStartPre=-+$FW_TOOL boot $PERF_PORT"
else
	rm -f "$FW_TOOL"
fi

cat >"$UNIT" <<EOF
[Unit]
Description=Songololo agent
Wants=network-online.target
After=network-online.target nftables.service firewalld.service ufw.service

[Service]
User=$AGENT_USER
EnvironmentFile=$ENV_FILE
$FW_BOOT
ExecStart=$BIN
Restart=on-failure
RestartSec=5
# exit status 75: the agent replaced its binary ("Update agent" in the hub); start the new one
RestartForceExitStatus=75
# CAP_NET_RAW: raw ICMP sockets for network monitors (pings fall back to unprivileged sockets
# or ping without it). CAP_NET_ADMIN: reading SFP/QSFP module EEPROMs (ethtool -m) for the
# Interfaces view; install with --no-net-admin to leave it out.
AmbientCapabilities=$CAPS

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now songololo-agent
sleep 2
if systemctl is-active --quiet songololo-agent; then
	say "Songololo agent $("$BIN" -v 2>/dev/null | awk '{print $2}') is running and connecting to $HUB_URL"
	say "Settings: $ENV_FILE   Logs: journalctl -u songololo-agent -f"
	beszel_agent_note
else
	journalctl -u songololo-agent -n 20 --no-pager || true
	die "the agent did not start"
fi
