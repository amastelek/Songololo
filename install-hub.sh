#!/bin/sh
# Songololo hub installer and updater.
#
# Run it as root, from the unpacked release folder (the one holding bin/) or on its own; then it
# downloads the latest release from GitHub:
#
#   curl -fsSL https://raw.githubusercontent.com/amastelek/Songololo/main/install-hub.sh -o /tmp/install-hub.sh && sudo sh /tmp/install-hub.sh
#
#   sh install-hub.sh                 install, or update an existing install
#   sh install-hub.sh --http 10.10.1.198:8090
#   sh install-hub.sh --replace-beszel    take over a Beszel hub, with its data and port
#   sh install-hub.sh --uninstall     remove the hub (keeps the data folder)
#
# A first run installs the hub, the agent binaries it serves, a systemd service and a
# firewall rule. Later runs back up the data folder, replace the binaries, restart the
# service and check that it answers. Settings live in /etc/songololo-hub.env and are
# kept between runs; options given on the command line change them.
#
# Options:
#   --http ADDR:PORT     listen address (default 0.0.0.0:8090)
#   --data-dir DIR       data folder (default /var/lib/songololo/data)
#   --from DIR|ZIP       release folder or zip (default: the folder this script is in, or else
#                        the latest release on GitHub)
#   --replace-beszel     take over a Beszel hub that runs as a service here (not in Docker): its
#                        data is copied, its port and settings are used, and it is stopped.
#                        If Songololo doesn't start, it is put back.
#   --beszel-data DIR    with --replace-beszel: the hub's data folder, when it isn't found
#   --no-backup          skip the data backup before an update
#   --no-firewall        don't open the ports in firewalld/ufw/SuSEfirewall2, or on an SD-WAN node,
#                        unless Songololo has opened it before
#   --no-https           no HTTPS on port 4443 (Caddy); it stays off until --https
#   --no-speedtest       don't download Ookla's speedtest for the Windows agents
#   --uninstall          stop and remove the hub, keep data and backups
set -eu

SERVICE=songololo-hub
UNIT=/etc/systemd/system/$SERVICE.service
ENV_FILE=/etc/songololo-hub.env
BIN=/usr/local/bin/songololo-hub
AGENT_DIR=/usr/local/share/songololo/agents
BACKUP_DIR=/var/backups/songololo
HUB_USER=songololo
HUB_HOME=/var/lib/songololo
KEEP_BACKUPS=5
# ports, HTTPS and firewall: a script of its own, which the hub can set off too when an admin changes the ports
NETWORK=/usr/local/lib/songololo/hub-network
NETWORK_UNIT=/etc/systemd/system/songololo-hub-network
CA_FILE=/etc/songololo-hub-ca.crt # is there when there is HTTPS
SDWAN_RULES=/etc/bonding/nftables/filter-input-91-songololo.nft
SDWAN_NAT=/etc/bonding/nftables/nat-prerouting-ipv4-91-songololo.nft
# the update button in the hub: root's own script and units, which the hub can only set off
UPDATER=/usr/local/lib/songololo/hub-update
UPDATE_UNIT=/etc/systemd/system/songololo-hub-update
UPDATE_LOG=/var/lib/songololo-update
RELEASE_URL=${SONGOLOLO_RELEASE_URL:-https://github.com/amastelek/Songololo/releases/latest/download/songololo.zip}

say() { printf '%s\n' "$*"; }
if [ -t 1 ]; then
	printf '\033[32m%s\033[0m\n\n' '      __________________________________    \  /
   __/  |  |  |  |  |  |  |  |  |  |  | \____\/_
  /  |  |  |  |  |  |  |  |  |  |  |  |  |   o  \
 <___|__|__|__|__|__|__|__|__|__|__|__|__|____u_/
     /\ /\ /\ /\ /\ /\ /\ /\ /\ /\ /\ /\ /\
                 s o n g o l o l o'
fi
step() { printf '==> %s\n' "$*"; }
die() { printf 'songololo: %s\n' "$*" >&2; exit 1; }
# asks a yes/no question when there is somebody to ask; without a terminal the answer is no
can_ask() { [ -t 1 ] && (: </dev/tty) 2>/dev/null; }
ask() {
	can_ask || return 1
	while :; do
		printf '%s [yes/no] ' "$1" >/dev/tty
		read -r answer </dev/tty || return 1
		case "$answer" in [Yy] | [Yy][Ee][Ss]) return 0 ;; [Nn] | [Nn][Oo]) return 1 ;; esac
	done
}

HTTP=""
HTTPS=""
DATA_DIR=""
FROM=""
REPLACE_BESZEL=0
BESZEL_DATA=""
BACKUP=1
FIREWALL=1
UNINSTALL=0
TUPTIME=1
SPEEDTEST=1
SPEEDTEST_URL=https://install.speedtest.net/app/cli/ookla-speedtest-1.2.0-win64.zip

while [ $# -gt 0 ]; do
	case "$1" in
	--http) HTTP="${2:?--http needs ADDR:PORT}"; shift 2 ;;
	--data-dir) DATA_DIR="${2:?--data-dir needs a folder}"; shift 2 ;;
	--from) FROM="${2:?--from needs a folder or zip}"; shift 2 ;;
	--replace-beszel) REPLACE_BESZEL=1; shift ;;
	--beszel-data) BESZEL_DATA="${2:?--beszel-data needs a folder}"; REPLACE_BESZEL=1; shift 2 ;;
	--no-backup) BACKUP=0; shift ;;
	--no-firewall) FIREWALL=0; shift ;;
	--no-https) HTTPS=off; shift ;;
	--https) HTTPS=on; shift ;;
	--no-tuptime) TUPTIME=0; shift ;;
	--no-speedtest) SPEEDTEST=0; shift ;;
	--uninstall) UNINSTALL=1; shift ;;
	-h | --help) sed -n '2,32p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
	*) die "unknown option $1 (try --help)" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (sudo sh $0)"
command -v systemctl >/dev/null 2>&1 || die "this installer needs systemd"

# ---------------------------------------------------------------- uninstall
if [ "$UNINSTALL" -eq 1 ]; then
	data=""
	[ -f "$ENV_FILE" ] && data=$(sed -n 's/^SONGOLOLO_DATA="\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' "$ENV_FILE")
	step "Stopping and removing $SERVICE"
	systemctl disable --now "$SERVICE" 2>/dev/null || true
	systemctl disable --now songololo-hub-update.path 2>/dev/null || true
	rm -f "$UNIT" "$BIN" "$ENV_FILE" "$UPDATER" "$UPDATE_UNIT.path" "$UPDATE_UNIT.service"
	rm -rf "$AGENT_DIR" "$UPDATE_LOG"
	systemctl disable --now songololo-hub-network.path >/dev/null 2>&1 || true
	systemctl disable --now songololo-caddy songololo-caddy-wan >/dev/null 2>&1 || true
	rm -f /etc/systemd/system/songololo-caddy-wan.service /usr/local/lib/songololo/caddy-wan.conf
	rm -f "$NETWORK" "$NETWORK_UNIT.path" "$NETWORK_UNIT.service" /etc/systemd/system/songololo-caddy.service "$CA_FILE"
	if [ -f "$SDWAN_RULES" ]; then
		rm -f "$SDWAN_RULES" "$SDWAN_NAT"
		systemctl restart bonding-nftables || true
	fi
	systemctl daemon-reload
	say "Removed. Data kept in ${data:-$HUB_HOME/data}, backups in $BACKUP_DIR."
	[ ! -e /var/lib/songololo-caddy ] || say "The CA of its HTTPS, which the agents trust, is kept in /var/lib/songololo-caddy, and Caddy stays installed."
	say "Delete them and the '$HUB_USER' user yourself if you no longer need them."
	exit 0
fi

# ---------------------------------------------------------------- release files
TMP=$(mktemp -d)
# until Songololo runs, a Beszel hub that was stopped for it is started again
OLD_NAME=""
OLD_TIMER=""
OLD_STOPPED=0
OLD_ENABLED=0
COPIED=0
finish() {
	code=$?
	if [ "$OLD_STOPPED" -eq 1 ]; then
		say ""
		say "Putting the Beszel hub back; its own data wasn't touched."
		systemctl disable --now "$SERVICE" >/dev/null 2>&1 || true
		if [ "$COPIED" -eq 1 ]; then
			mv "$DATA_DIR" "$DATA_DIR.failed-$(date +%Y%m%d-%H%M%S)" 2>/dev/null || true
			rm -f "$ENV_FILE" "$UNIT" "$BIN"
			systemctl daemon-reload || true
		fi
		[ "$OLD_ENABLED" -eq 0 ] || systemctl enable "$OLD_NAME" >/dev/null 2>&1 || true
		[ -z "$OLD_TIMER" ] || systemctl enable --now "$OLD_TIMER" >/dev/null 2>&1 || true
		systemctl start "$OLD_NAME" || true
	fi
	rm -rf "$TMP"
	exit "$code"
}
trap finish EXIT
trap 'exit 130' INT TERM HUP

DOWNLOADED=0
if [ -z "$FROM" ]; then
	FROM=$(cd "$(dirname "$0")" && pwd)
	if [ ! -d "$FROM/bin/linux-amd64" ] && [ ! -d "$FROM/bin/linux-arm64" ]; then
		step "Downloading the latest release"
		DOWNLOADED=1
		FROM="$TMP/songololo.zip"
		if command -v curl >/dev/null 2>&1; then
			curl -fL --progress-bar --connect-timeout 15 "$RELEASE_URL" -o "$FROM" || die "couldn't download $RELEASE_URL"
		elif command -v wget >/dev/null 2>&1; then
			wget -nv -T 15 -O "$FROM" "$RELEASE_URL" || die "couldn't download $RELEASE_URL"
		else
			die "curl or wget is needed to download the release"
		fi
	fi
fi
if [ -f "$FROM" ]; then
	if command -v unzip >/dev/null 2>&1; then
		unzip -q "$FROM" -d "$TMP/release" || die "$FROM isn't a whole zip file"
	elif command -v python3 >/dev/null 2>&1; then
		python3 -m zipfile -e "$FROM" "$TMP/release" || die "$FROM isn't a whole zip file"
	else
		die "unzip is needed; install it (apt install unzip, zypper install unzip) and run this again"
	fi
	FROM="$TMP/release"
	# the zip may hold one top folder
	[ -d "$FROM/bin" ] || FROM=$(find "$TMP/release" -maxdepth 2 -type d -name bin | head -n1 | xargs -r dirname)
fi
[ -n "$FROM" ] && [ -d "$FROM/bin" ] && [ -f "$FROM/hub-network.sh" ] || die "no bin/ folder and hub-network.sh found; run this from the unpacked release or use --from"

case "$(uname -m)" in
x86_64 | amd64) ARCH=amd64 ;;
aarch64 | arm64) ARCH=arm64 ;;
*) die "unsupported CPU $(uname -m)" ;;
esac
NEW_BIN="$FROM/bin/linux-$ARCH/songololo-hub"
[ -f "$NEW_BIN" ] || die "missing $NEW_BIN"
cp "$NEW_BIN" "$TMP/songololo-hub"
chmod 755 "$TMP/songololo-hub"
NEW_VERSION=$("$TMP/songololo-hub" --version 2>/dev/null | awk '{print $NF}') ||
	die "the hub binary does not run on this machine"
if [ "$DOWNLOADED" -eq 1 ] && [ -x "$BIN" ]; then
	# never back to an older one by accident: the data has moved on
	have=$("$BIN" --version 2>/dev/null | awk '{print $NF}') || have=""
	if [ -n "$have" ] && [ "$have" != "$NEW_VERSION" ] && [ "$(printf '%s\n%s\n' "$have" "$NEW_VERSION" | sort -V | tail -n1)" = "$have" ]; then
		die "the latest release on GitHub is $NEW_VERSION, and $have is installed already; nothing was changed"
	fi
fi

# ---------------------------------------------------------------- settings
# saved settings first, then the command line
SAVED_HTTP=""
SAVED_DATA=""
if [ -f "$ENV_FILE" ]; then
	SAVED_HTTP=$(sed -n 's/^SONGOLOLO_HTTP="\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' "$ENV_FILE")
	SAVED_DATA=$(sed -n 's/^SONGOLOLO_DATA="\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' "$ENV_FILE")
	[ -n "$HTTPS" ] || HTTPS=$(sed -n 's/^SONGOLOLO_HTTPS="\(.*\)"$/\1/p' "$ENV_FILE")
	HTTPS_PORT=$(sed -n 's/^SONGOLOLO_HTTPS_PORT="\(.*\)"$/\1/p' "$ENV_FILE")
fi
HTTPS="${HTTPS:-on}"
HTTPS_PORT="${HTTPS_PORT:-4443}"

# a hub installed by hand (INSTALL.md "Manual install") has its settings in the unit
if [ ! -f "$ENV_FILE" ] && [ -f "$UNIT" ]; then
	exec_line=$(sed -n 's/^ExecStart=//p' "$UNIT" | tail -n1)
	SAVED_HTTP=$(printf '%s\n' "$exec_line" | sed -n 's/.*--http[= ]\([^ ]*\).*/\1/p')
	SAVED_DATA=$(printf '%s\n' "$exec_line" | sed -n 's/.*--dir[= ]\([^ ]*\).*/\1/p')
fi

# ---------------------------------------------------------------- a Beszel hub to take over
unquote() { sed "s/^[\"']//; s/[\"']\$//"; }
# the value of a flag in a command line, without quotes
flag_of() { printf '%s\n' "$2" | sed -n "s/.*$1[= ]\{1,\}\([\"'][^\"']*[\"']\|[^ ]*\).*/\1/p" | unquote; }

# services that run "beszel serve", the running ones first
beszel_services() {
	for dir in /etc/systemd/system /lib/systemd/system /usr/lib/systemd/system; do
		grep -lE '^ExecStart=.*beszel[^/ ]*["'"'"']? .*serve' "$dir"/*.service 2>/dev/null
	done | sed 's|.*/||; s|\.service$||' | grep -vx "$SERVICE" | sort -u | while read -r n; do
		if systemctl is-active --quiet "$n" 2>/dev/null; then echo "1 $n"; else echo "2 $n"; fi
	done | sort | cut -d' ' -f2
}

# the name of a running container of the hub (not of the agent)
beszel_container() {
	for engine in docker podman; do
		command -v $engine >/dev/null 2>&1 || continue
		$engine ps --format '{{.Names}} {{.Image}}' 2>/dev/null | grep -E ' ([^ ]*/)?beszel(:[^ ]*|@[^ ]*)?$' | head -n1 | cut -d' ' -f1
	done
}

# removes a Beszel hub that is switched off, after asking; or prints the commands that do it
beszel_removal() {
	n=$1
	unit=""
	for dir in /etc/systemd/system /lib/systemd/system /usr/lib/systemd/system; do
		[ -n "$unit" ] || [ ! -f "$dir/$n.service" ] || unit="$dir/$n.service"
	done
	[ -n "$unit" ] || return 0
	line=$(sed -n 's/^ExecStart=//p' "$unit" | tail -n1)
	dir=$(sed -n 's/^WorkingDirectory=//p' "$unit" | tail -n1 | sed 's/^-//' | unquote)
	bin=$(printf '%s\n' "$line" | awk '{print $1}' | tr -d "\"'")
	data=$(flag_of --dir "$line")
	case "$data" in '') data="${dir:-$(dirname "$bin")}/beszel_data" ;; /*) ;; *) data="${dir:-/}/$data" ;; esac
	case "${bin##*/}" in beszel*) [ -f "$bin" ] || bin="" ;; *) bin="" ;; esac
	timer=""
	for t in "$n-update" beszel-hub-update; do
		[ -n "$timer" ] || [ ! -f "/etc/systemd/system/$t.timer" ] || timer=$t
	done
	# only a folder of its own: with a database, not at the top, and without Songololo's data in it
	if [ -f "$data/data.db" ]; then
		data=$(cd "$data" && pwd -P)
		case "$(cd "$DATA_DIR" 2>/dev/null && pwd -P)/" in "$data"/*) data="" ;; esac
		case "$data" in /*/*) ;; *) data="" ;; esac
	else
		data=""
	fi
	case "$unit" in
	/etc/*) ;;
	*)
		say "         It came with a package ($unit): remove it with the package manager."
		return 0
		;;
	esac
	if can_ask; then
		if ask "Remove the old Beszel hub (its service${bin:+ and $bin})?"; then
			systemctl disable --now "$n" >/dev/null 2>&1 </dev/null || true
			rm -f "$unit"
			if [ -n "$timer" ]; then
				systemctl disable --now "$timer.timer" >/dev/null 2>&1 </dev/null || true
				rm -f "/etc/systemd/system/$timer.timer" "/etc/systemd/system/$timer.service"
			fi
			systemctl daemon-reload </dev/null || true
			[ -z "$bin" ] || rm -f "$bin"
			say "The old Beszel hub is removed."
			if [ -n "$data" ]; then
				if ask "Also delete its old data in $data? Songololo doesn't use that folder. This can't be undone."; then
					rm -rf "$data"
					say "Its data is deleted."
				else
					say "Its data stays in $data."
				fi
			fi
			[ -z "$bin" ] || rmdir "$(dirname "$bin")" 2>/dev/null || true
			return 0
		fi
		say "It stays as it is, switched off."
	fi
	say "         To remove it later:"
	say "           systemctl disable --now $n"
	say "           rm $unit"
	if [ -n "$timer" ]; then
		say "           systemctl disable --now $timer.timer"
		say "           rm /etc/systemd/system/$timer.timer$([ ! -f "/etc/systemd/system/$timer.service" ] || echo " /etc/systemd/system/$timer.service")"
	fi
	say "           systemctl daemon-reload"
	[ -z "$bin" ] || say "           rm $bin"
	[ -z "$data" ] || {
		say "         Its systems, users and history are in a folder of their own, which Songololo doesn't use."
		say "         Only when you are sure that you never need them again:"
		say "           rm -r $data"
	}
}

# says at the end of a run that there is still a Beszel hub, and what to do about it
beszel_note() {
	beszel_services | while read -r n; do
		if systemctl is-active --quiet "$n" 2>/dev/null; then
			state="is still running"
		elif systemctl is-enabled --quiet "$n" 2>/dev/null; then
			state="is still installed, and starts with the computer"
		else
			say ""
			say "Note: the old Beszel hub (service $n) is still installed, but switched off."
			beszel_removal "$n"
			continue
		fi
		say ""
		say "WARNING: the old Beszel hub $state (service $n)."
		if [ "$HAD_DATA" -eq 1 ] || [ "$UPDATE" -eq 1 ]; then
			say "         If you no longer need it, switch it off:  systemctl disable --now $n"
			say "         The next run of this script then offers to remove it."
		else
			say "         To take over its systems, history and users, uninstall this empty hub, move"
			say "         $DATA_DIR away, and run:  sh install-hub.sh --replace-beszel"
			say "         If you no longer need it:  systemctl disable --now $n"
		fi
	done
	[ -z "$CONTAINER" ] || { say ""; say "WARNING: the old Beszel hub is still running in a container ($CONTAINER)."; }
}

# something listens on the port
port_taken() { grep -qiE "^ *[0-9]+: [0-9A-F]+:$(printf '%04X' "$1") [0-9A-F]+:0000 0A" /proc/net/tcp /proc/net/tcp6 2>/dev/null; }

CONTAINER=$(beszel_container | head -n1)
if [ -n "$CONTAINER" ]; then
	say "Warning: a Beszel hub runs in a container here ($CONTAINER). This script doesn't take over containers."
	say "         Move it to Beszel's binary first (https://beszel.dev/guide/hub-installation), with the same data"
	say "         folder, and then run this again with --replace-beszel."
	[ "$REPLACE_BESZEL" -eq 0 ] || die "nothing was changed"
fi

if [ "$REPLACE_BESZEL" -eq 1 ] && [ -x "$BIN" ] && [ -f "${DATA_DIR:-${SAVED_DATA:-$HUB_HOME/data}}/data.db" ]; then
	if [ -n "$(beszel_services | while read -r n; do systemctl is-active --quiet "$n" && echo "$n"; done)" ] || [ -n "$BESZEL_DATA" ]; then
		die "Songololo has data of its own already, in ${DATA_DIR:-${SAVED_DATA:-$HUB_HOME/data}}. The two can't be
  merged. To start over with Beszel's: uninstall Songololo, move that folder away, and run this again."
	fi
	say "Songololo is installed already; this is an ordinary update."
	REPLACE_BESZEL=0
fi

# a first install beside a Beszel hub: take it over?
if [ "$REPLACE_BESZEL" -eq 0 ] && [ ! -x "$BIN" ] && [ ! -e "${DATA_DIR:-${SAVED_DATA:-$HUB_HOME/data}}/data.db" ] && can_ask; then
	old=$(beszel_services | head -n1)
	if [ -n "$old" ]; then
		say "There is a Beszel hub on this computer (service $old)."
		if ask "Replace it with Songololo, with its data, users, port and settings?"; then
			REPLACE_BESZEL=1
		fi
	fi
fi

if [ "$REPLACE_BESZEL" -eq 1 ]; then
	OLD_NAME=$(beszel_services | head -n1)
	: >"$TMP/beszel.env"
	bhttp=""
	if [ -n "$OLD_NAME" ]; then
		systemctl cat "$OLD_NAME" >"$TMP/unit" 2>/dev/null
		exec_line=$(sed -n 's/^ExecStart=//p' "$TMP/unit" | tail -n1)
		workdir=$(sed -n 's/^WorkingDirectory=//p' "$TMP/unit" | tail -n1 | sed 's/^-//' | unquote)
		# its settings: Environment= lines and EnvironmentFile=
		sed -n 's/^EnvironmentFile=-\{0,1\}//p' "$TMP/unit" | unquote | while read -r f; do
			[ ! -r "$f" ] || grep -E '^[A-Za-z_][A-Za-z0-9_]*=' "$f" || true
		done >>"$TMP/beszel.env"
		sed -n 's/^Environment=//p' "$TMP/unit" | xargs -n1 printf '%s\n' 2>/dev/null | grep -E '^[A-Za-z_][A-Za-z0-9_]*=' >>"$TMP/beszel.env" || true
		# variables in the command line
		while read -r line; do
			k=${line%%=*}
			v=$(printf '%s' "${line#*=}" | unquote | sed 's/[\\|&]/\\&/g')
			exec_line=$(printf '%s\n' "$exec_line" | sed "s|\${$k}|$v|g; s|\$$k\([^A-Za-z0-9_]\|\$\)|$v\1|g")
		done <"$TMP/beszel.env"
		bhttp=$(flag_of --http "$exec_line")
		bdir=$(flag_of --dir "$exec_line")
		case "$bdir" in '' | /*) ;; *) bdir="${workdir:-/}/$bdir" ;; esac
		if [ -z "$bdir" ]; then
			# the default is beszel_data in the working directory
			bbin=$(printf '%s\n' "$exec_line" | unquote | awk '{print $1}' | tr -d "\"'")
			for d in "$workdir/beszel_data" "$(dirname "$bbin")/beszel_data" /opt/beszel/beszel_data; do
				[ -f "$d/data.db" ] && bdir="$d" && break
			done
		fi
		case "$exec_line" in *--https*) say "Note: the Beszel hub serves HTTPS itself (--https). Songololo will be on HTTP; put a proxy before it." ;; esac
		! systemctl is-enabled --quiet "$OLD_NAME" 2>/dev/null || OLD_ENABLED=1
		for t in "$OLD_NAME-update.timer" beszel-hub-update.timer; do
			[ ! -f "/etc/systemd/system/$t" ] || OLD_TIMER=$t
		done
	fi
	[ -z "$BESZEL_DATA" ] || bdir=$BESZEL_DATA
	[ -n "$OLD_NAME$BESZEL_DATA" ] || die "no Beszel hub found on this computer: no service runs \"beszel serve\".
  With its data folder at hand: --beszel-data DIR. For a new hub leave out --replace-beszel."
	[ -n "${bdir:-}" ] && [ -f "$bdir/data.db" ] || die "found the Beszel hub (${OLD_NAME:-$BESZEL_DATA}) but not its data (data.db); pass --beszel-data DIR"
	bdir=$(cd "$bdir" && pwd -P)
	[ -n "$HTTP" ] || HTTP="$bhttp"
fi

HTTP="${HTTP:-${SAVED_HTTP:-0.0.0.0:8090}}"
DATA_DIR="${DATA_DIR:-${SAVED_DATA:-$HUB_HOME/data}}"
PORT="${HTTP##*:}"
case "$PORT" in '' | *[!0-9]*) die "bad --http $HTTP (expected ADDR:PORT)" ;; esac

if [ "$REPLACE_BESZEL" -eq 1 ]; then
	# all is checked before the hub is stopped
	[ "$(cd "$DATA_DIR" 2>/dev/null && pwd -P)" != "$bdir" ] || die "Songololo works on a copy of Beszel's data; pass another --data-dir"
	[ ! -e "$DATA_DIR/data.db" ] || die "$DATA_DIR has data of a hub already; move it away or pass another --data-dir"
	need=$(du -sk "$bdir" | cut -f1)
	mkdir -p "$DATA_DIR"
	free=$(df -Pk "$DATA_DIR" | awk 'NR == 2 { print $4 }')
	[ "$free" -gt $((need + need / 2 + 102400)) ] || die "not enough room in $DATA_DIR for a copy of the data ($((need / 1024 + 1)) MB)"
	if [ -n "$OLD_NAME" ]; then
		step "Stopping the Beszel hub ($OLD_NAME)"
		OLD_STOPPED=1
		[ -z "$OLD_TIMER" ] || systemctl disable --now "$OLD_TIMER" >/dev/null 2>&1 || true
		systemctl disable "$OLD_NAME" >/dev/null 2>&1 || true
		systemctl stop "$OLD_NAME"
	fi
	step "Copying its data from $bdir ($((need / 1024 + 1)) MB)"
	COPIED=1
	cp -a "$bdir/." "$DATA_DIR/"
fi

UPDATE=0
OLD_VERSION=""
if [ -x "$BIN" ]; then
	UPDATE=1
	OLD_VERSION=$("$BIN" --version 2>/dev/null | awk '{print $NF}') || true
fi

if [ "$UPDATE" -eq 0 ] && [ "$REPLACE_BESZEL" -eq 0 ]; then
	OLD=$(beszel_services | head -n1)
	[ -z "$OLD" ] || {
		say "WARNING: there is a Beszel hub on this computer (service $OLD). It is left as it is."
		say "         To take over its data, port and settings:  sh install-hub.sh --replace-beszel"
	}
	! port_taken "$PORT" || die "port $PORT is in use${OLD:+, probably by that Beszel hub}, so nothing was installed.
  $([ -z "$OLD" ] && echo Pick || echo "Use --replace-beszel, or pick") another port: --http 0.0.0.0:$((PORT + 1))"
fi

if [ "$UPDATE" -eq 1 ]; then
	step "Updating Songololo hub ${OLD_VERSION:-?} -> $NEW_VERSION"
else
	step "Installing Songololo hub $NEW_VERSION"
fi
say "    listen: $HTTP   data: $DATA_DIR"

HAD_DATA=0
[ -f "$DATA_DIR/data.db" ] && HAD_DATA=1

# ---------------------------------------------------------------- user and folders
if ! id "$HUB_USER" >/dev/null 2>&1; then
	useradd --system --home-dir "$HUB_HOME" --create-home --shell /usr/sbin/nologin "$HUB_USER" 2>/dev/null ||
		useradd -r -m -d "$HUB_HOME" -s /sbin/nologin "$HUB_USER"
fi
mkdir -p "$DATA_DIR"
chown -R "$HUB_USER:" "$DATA_DIR"
chmod 750 "$DATA_DIR"

# ---------------------------------------------------------------- stop and back up
WAS_RUNNING=0
if systemctl is-active --quiet "$SERVICE" 2>/dev/null; then
	WAS_RUNNING=1
	step "Stopping $SERVICE"
	systemctl stop "$SERVICE"
fi

if [ "$BACKUP" -eq 1 ] && [ "$COPIED" -eq 0 ] && [ -f "$DATA_DIR/data.db" ]; then
	mkdir -p "$BACKUP_DIR"
	chmod 700 "$BACKUP_DIR"
	umask 077
	stamp=$(date +%Y%m%d-%H%M%S)
	archive="$BACKUP_DIR/songololo-data-$stamp${OLD_VERSION:+-v$OLD_VERSION}.tar.gz"
	step "Backing up $DATA_DIR to $archive"
	tar -C "$DATA_DIR" -czf "$archive" --exclude=./backups --exclude=./storage/thumbs . ||
		die "backup failed; nothing was changed (use --no-backup to skip it)"
	# keep the newest few
	umask 022
	ls -1t "$BACKUP_DIR"/songololo-data-*.tar.gz 2>/dev/null | tail -n +$((KEEP_BACKUPS + 1)) | while read -r old; do
		rm -f "$old"
	done
fi

# ---------------------------------------------------------------- binaries
step "Installing binaries"
[ -f "$BIN" ] && cp -p "$BIN" "$TMP/songololo-hub.previous"
[ -d "$AGENT_DIR" ] && cp -a "$AGENT_DIR" "$TMP/agents.previous"
install -m 755 "$TMP/songololo-hub" "$BIN"
mkdir -p "$AGENT_DIR"
for a in amd64 arm64; do
	if [ -f "$FROM/bin/linux-$a/songololo-agent" ]; then
		mkdir -p "$AGENT_DIR/linux-$a"
		install -m 755 "$FROM/bin/linux-$a/songololo-agent" "$AGENT_DIR/linux-$a/songololo-agent"
		rm -f "$AGENT_DIR/linux-$a/hadeda" # of 0.70.6
		# trippy and iperf3 go along to the agents, for Network tools, songololo-vnc for remote access, and fastfetch for systems that don't package it
		for t in trip iperf3 fastfetch songololo-vnc; do
			[ ! -f "$FROM/bin/linux-$a/$t" ] || install -m 755 "$FROM/bin/linux-$a/$t" "$AGENT_DIR/linux-$a/$t"
		done
	fi
done

if [ -f "$FROM/bin/windows-amd64/songololo-agent.exe" ]; then
	mkdir -p "$AGENT_DIR/windows-amd64"
	install -m 644 "$FROM/bin/windows-amd64/songololo-agent.exe" "$AGENT_DIR/windows-amd64/songololo-agent.exe"
	# goes along to the Windows agents, for System information
	[ ! -f "$FROM/bin/windows-amd64/fastfetch.exe" ] ||
		install -m 644 "$FROM/bin/windows-amd64/fastfetch.exe" "$AGENT_DIR/windows-amd64/fastfetch.exe"
	for t in trip.exe iperf3.exe cygwin1.dll songololo-vnc.exe songololo-tray.exe songololo-extcap.exe; do
		[ ! -f "$FROM/bin/windows-amd64/$t" ] || install -m 644 "$FROM/bin/windows-amd64/$t" "$AGENT_DIR/windows-amd64/$t"
	done
	# Ookla's speedtest isn't ours to pass on in the release: the hub gets it from Ookla, once.
	# Without internet, put speedtest.exe in that folder by hand.
	if [ "$SPEEDTEST" -eq 1 ] && [ ! -f "$AGENT_DIR/windows-amd64/speedtest.exe" ]; then
		say "    Ookla speedtest for Windows agents"
		if command -v unzip >/dev/null 2>&1 &&
			curl -fsSL --connect-timeout 10 -m 90 "$SPEEDTEST_URL" -o "$TMP/speedtest.zip" 2>/dev/null &&
			unzip -qo "$TMP/speedtest.zip" speedtest.exe -d "$TMP" 2>/dev/null; then
			install -m 644 "$TMP/speedtest.exe" "$AGENT_DIR/windows-amd64/speedtest.exe"
		else
			say "    Couldn't get it from Ookla; Windows agents go without speed tests (see INSTALL.md)"
		fi
	fi
fi

# every file of the release has to be there, and be the same
bad=""
for f in "$FROM"/bin/*/*; do
	name=${f#"$FROM"/bin/}
	case "$name" in
	linux-$ARCH/songololo-hub) to=$BIN ;;
	*/songololo-hub) continue ;; # of the other CPU
	*) to=$AGENT_DIR/$name ;;
	esac
	cmp -s "$f" "$to" || bad="$bad $name"
done
for f in linux-amd64/songololo-agent linux-amd64/songololo-vnc linux-amd64/trip linux-amd64/iperf3 linux-amd64/fastfetch \
	linux-arm64/songololo-agent linux-arm64/songololo-vnc linux-arm64/trip linux-arm64/iperf3 linux-arm64/fastfetch \
	windows-amd64/songololo-agent.exe windows-amd64/songololo-vnc.exe windows-amd64/songololo-tray.exe windows-amd64/fastfetch.exe windows-amd64/trip.exe windows-amd64/iperf3.exe windows-amd64/cygwin1.dll; do
	[ -s "$AGENT_DIR/$f" ] || case " $bad " in *" $f "*) ;; *) bad="$bad $f" ;; esac
done
if [ -z "$bad" ]; then
	say "    Checked: the hub, and the agent, trippy, iperf3 and fastfetch for Linux (x86-64, ARM64) and Windows"
else
	say "    WARNING: not installed properly:$bad"
fi
if [ -s "$AGENT_DIR/windows-amd64/speedtest.exe" ]; then
	say "    Ookla speedtest for Windows is there too"
fi

# ---------------------------------------------------------------- tuptime
# detailed system uptime/downtime history, shown next to the logo and in System information
if [ "$TUPTIME" -eq 1 ] && ! command -v tuptime >/dev/null 2>&1; then
	say "Installing tuptime..."
	curl -Ls https://git.io/tuptime-install.sh | bash >/dev/null 2>&1 || true
	command -v tuptime >/dev/null 2>&1 || say "Couldn't install tuptime; see https://github.com/rfrail3/tuptime"
fi

# ---------------------------------------------------------------- service
umask 022
{
	say "# Songololo hub settings, read by $UNIT and by install-hub.sh"
	say "SONGOLOLO_HTTP=\"$HTTP\""
	say "SONGOLOLO_DATA=\"$DATA_DIR\""
	say "SONGOLOLO_HTTPS=\"$HTTPS\""
	say "SONGOLOLO_HTTPS_PORT=\"$HTTPS_PORT\""
	[ ! -f /etc/bonding/bonding.conf ] || say "SONGOLOLO_SDWAN=\"yes\"" # listens on its private addresses only, without the WANs
	# keep extra variables that were added by hand (APP_URL, AGENT_BIN_DIR, ...)
	if [ -f "$ENV_FILE" ]; then
		grep -v -e '^SONGOLOLO_HTTP=' -e '^SONGOLOLO_DATA=' -e '^SONGOLOLO_HTTPS=' -e '^SONGOLOLO_HTTPS_PORT=' -e '^SONGOLOLO_SDWAN=' -e '^# Songololo hub settings' "$ENV_FILE" || true
	elif [ "$REPLACE_BESZEL" -eq 1 ]; then
		cat "$TMP/beszel.env" # the Beszel hub's
	fi
} >"$TMP/env"
install -m 640 -g "$(id -gn "$HUB_USER")" "$TMP/env" "$ENV_FILE" 2>/dev/null || install -m 640 "$TMP/env" "$ENV_FILE"

CAPS=""
[ "$PORT" -ge 1024 ] || CAPS="AmbientCapabilities=CAP_NET_BIND_SERVICE"
cat >"$UNIT" <<EOF
[Unit]
Description=Songololo hub
Wants=network-online.target
After=network-online.target

[Service]
User=$HUB_USER
EnvironmentFile=$ENV_FILE
ExecStart=$BIN serve --http \${SONGOLOLO_HTTP} --dir \${SONGOLOLO_DATA}
Restart=on-failure
RestartSec=5
LimitNOFILE=65536
# /run/songololo-hub: where the hub asks for an update
RuntimeDirectory=songololo-hub
RuntimeDirectoryMode=0750
RuntimeDirectoryPreserve=yes
$CAPS

[Install]
WantedBy=multi-user.target
EOF

# ---------------------------------------------------------------- update button
# The hub doesn't run as root, and can't change its own program. All it can do is make a file;
# systemd then starts this script, which only ever installs the latest release.
mkdir -p "$(dirname "$UPDATER")" "$UPDATE_LOG"
chmod 755 "$(dirname "$UPDATER")" "$UPDATE_LOG"
cat >"$TMP/hub-update" <<'EOF'
#!/bin/sh
# Updates the Songololo hub to the latest release on GitHub: made by install-hub.sh, and run as
# root by songololo-hub-update.service when somebody clicks Update in the hub. It takes no
# input: that the request exists is all that counts.
set -u
PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
export PATH LC_ALL=C
umask 022

REQUEST=/run/songololo-hub/update
OUT=/var/lib/songololo-update # root's own; the hub reads it
BIN=/usr/local/bin/songololo-hub
URL=${SONGOLOLO_RELEASE_URL:-https://github.com/amastelek/Songololo/releases/latest/download/songololo.zip}

mkdir -p "$OUT"
FROM=$("$BIN" --version 2>/dev/null | awk '{print $NF}')
TO=""
START=$(date +%s)
state() {
	printf 'state=%s\nfrom=%s\nto=%s\nstarted=%s\nat=%s\n' "$1" "$FROM" "$TO" "$START" "$(date +%s)" >"$OUT/state.new"
	mv -f "$OUT/state.new" "$OUT/state"
}
TMP=$(mktemp -d) || exit 1
trap 'rm -rf "$TMP"' EXIT
# the request goes when the hub can see that it is on
: >"$OUT/log"
state running
rm -f "$REQUEST"
exec >>"$OUT/log" 2>&1

fail() { echo "songololo: $*"; state failed; exit 1; }
get() {
	if command -v curl >/dev/null 2>&1; then curl -fsSL --connect-timeout 15 --retry 2 -o "$2" "$1"; else wget -q -T 15 -O "$2" "$1"; fi
}

echo "==> Downloading the latest release"
get "$URL.sha256" "$TMP/sum" || fail "couldn't download $URL.sha256"
get "$URL" "$TMP/songololo.zip" || fail "couldn't download $URL"
[ "$(awk '{print $1}' "$TMP/sum")" = "$(sha256sum "$TMP/songololo.zip" | awk '{print $1}')" ] || fail "the download isn't what the release says it is (SHA-256); nothing was changed"
mkdir "$TMP/release"
if command -v unzip >/dev/null 2>&1; then
	unzip -q "$TMP/songololo.zip" -d "$TMP/release" || fail "the release isn't a whole zip file"
else
	python3 -m zipfile -e "$TMP/songololo.zip" "$TMP/release" || fail "unzip is needed"
fi
case "$(uname -m)" in x86_64 | amd64) arch=amd64 ;; aarch64 | arm64) arch=arm64 ;; *) fail "unsupported CPU" ;; esac
chmod 755 "$TMP/release/songololo/bin/linux-$arch/songololo-hub"
TO=$("$TMP/release/songololo/bin/linux-$arch/songololo-hub" --version 2>/dev/null | awk '{print $NF}')
[ -n "$TO" ] || fail "the new hub doesn't run on this machine"
if [ "$TO" = "$FROM" ] || [ "$(printf '%s\n%s\n' "$FROM" "$TO" | sort -V | tail -n1)" != "$TO" ]; then
	fail "the latest release is $TO, and $FROM is installed already; nothing was changed"
fi
state running
# what the first install did for the firewall and such stays as it is
if sh "$TMP/release/songololo/install-hub.sh" --from "$TMP/release/songololo" --no-firewall --no-tuptime --no-speedtest </dev/null; then
	state done
else
	state failed
	exit 1
fi
EOF
install -m 755 "$TMP/hub-update" "$UPDATER"
cat >"$UPDATE_UNIT.service" <<EOF
[Unit]
Description=Songololo hub update from GitHub, asked for in the hub

[Service]
Type=oneshot
ExecStart=$UPDATER
TimeoutStartSec=1800
EOF
cat >"$UPDATE_UNIT.path" <<EOF
[Unit]
Description=Waits for the update button of the Songololo hub

[Path]
PathExists=/run/songololo-hub/update

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable --now songololo-hub-update.path >/dev/null 2>&1 || say "    WARNING: the update button of the hub won't work here"
systemctl enable "$SERVICE" >/dev/null 2>&1
install -m 755 "$FROM/hub-network.sh" "$NETWORK" # tells the hub on an SD-WAN node where to listen
step "Starting $SERVICE"
systemctl restart "$SERVICE"

# ---------------------------------------------------------------- ports, https and firewall
cat >"$NETWORK_UNIT.service" <<EOF
[Unit]
Description=Songololo hub: change of its ports, asked for in the hub

[Service]
Type=oneshot
ExecStart=$NETWORK request
TimeoutStartSec=900
EOF
cat >"$NETWORK_UNIT.path" <<EOF
[Unit]
Description=Waits for a change of the ports of the Songololo hub

[Path]
PathExists=/run/songololo-hub/network

[Install]
WantedBy=multi-user.target
EOF
systemctl daemon-reload
systemctl enable --now songololo-hub-network.path >/dev/null 2>&1 || say "    WARNING: the ports can't be changed in the hub here"
if [ "$FIREWALL" -eq 1 ]; then "$NETWORK" apply; else "$NETWORK" apply no-firewall; fi || true

# ---------------------------------------------------------------- health check
host="${HTTP%:*}"
case "$host" in '' | 0.0.0.0 | '[::]' | '::') host=127.0.0.1 ;; esac
url="http://$host:$PORT/api/health"
ok=0
i=0
while [ $i -lt 30 ]; do
	if command -v curl >/dev/null 2>&1; then
		curl -fsS --noproxy '*' -m 3 "$url" >/dev/null 2>&1 && ok=1 && break
	elif command -v wget >/dev/null 2>&1; then
		wget -q --no-proxy -T 3 -O /dev/null "$url" 2>/dev/null && ok=1 && break
	else
		systemctl is-active --quiet "$SERVICE" && ok=1 && break
	fi
	i=$((i + 1))
	sleep 1
done

sleep 1
systemctl is-active --quiet "$SERVICE" || ok=0 # something else has the port
if [ "$ok" -eq 1 ]; then
	OLD_STOPPED=0 # for good
	say ""
	if [ "$UPDATE" -eq 1 ]; then
		say "Songololo hub updated to $NEW_VERSION and running on $HTTP."
		say "Re-run the agent install command on each agent to update the agents."
	else
		say "Songololo hub $NEW_VERSION is running on $HTTP."
		if [ "$HAD_DATA" -eq 1 ]; then
			say "Open http://<this-server>:$PORT and sign in with your existing account."
			if [ "$REPLACE_BESZEL" -eq 1 ]; then
				say "The Beszel hub is stopped, and doesn't start with the computer any more. Nothing of it was deleted."
				say "Its agents keep working. Install Songololo's agent on them for SNMP and the rest."
			fi
		else
			say "Open http://<this-server>:$PORT and create the admin account."
		fi
	fi
	if [ -f "$CA_FILE" ]; then
		say "HTTPS: https://<this-server>:$HTTPS_PORT on its private addresses. An agent goes that way after its install or update"
		say "command. For a browser, import $CA_FILE as a trusted authority."
	fi
	say "Settings: $ENV_FILE   Logs: journalctl -u $SERVICE -f"
	beszel_note
	exit 0
fi

# ---------------------------------------------------------------- roll back
journalctl -u "$SERVICE" -n 25 --no-pager 2>/dev/null || true
if [ -f "$TMP/songololo-hub.previous" ]; then
	say ""
	say "The new hub did not answer on $url; going back to ${OLD_VERSION:-the previous version}."
	systemctl stop "$SERVICE" 2>/dev/null || true
	install -m 755 "$TMP/songololo-hub.previous" "$BIN"
	if [ -d "$TMP/agents.previous" ]; then
		rm -rf "$AGENT_DIR"
		cp -a "$TMP/agents.previous" "$AGENT_DIR"
	fi
	if [ "$BACKUP" -eq 1 ] && [ -n "${archive:-}" ] && [ -f "$archive" ]; then
		say "Restoring the data backup taken before the update."
		find "$DATA_DIR" -mindepth 1 -maxdepth 1 ! -name backups -exec rm -rf {} +
		tar -C "$DATA_DIR" -xzf "$archive"
		chown -R "$HUB_USER:" "$DATA_DIR"
	fi
	[ "$WAS_RUNNING" -eq 1 ] && systemctl start "$SERVICE"
	die "update failed and was rolled back; see the log above"
fi
die "the hub did not start; see the log above"
