#!/bin/sh
# Songololo hub installer and updater.
#
# Run it as root from the unpacked release folder (the one holding bin/):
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
#   --from DIR|ZIP       release folder or zip (default: the folder this script is in)
#   --replace-beszel     take over a Beszel hub that runs as a service here (not in Docker): its
#                        data is copied, its port and settings are used, and it is stopped.
#                        If Songololo doesn't start, it is put back.
#   --beszel-data DIR    with --replace-beszel: the hub's data folder, when it isn't found
#   --no-backup          skip the data backup before an update
#   --no-firewall        don't open the port in firewalld/ufw/SuSEfirewall2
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

say() { printf '%s\n' "$*"; }
step() { printf '==> %s\n' "$*"; }
die() { printf 'songololo: %s\n' "$*" >&2; exit 1; }

HTTP=""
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
	--no-tuptime) TUPTIME=0; shift ;;
	--no-speedtest) SPEEDTEST=0; shift ;;
	--uninstall) UNINSTALL=1; shift ;;
	-h | --help) sed -n '2,27p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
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
	rm -f "$UNIT" "$BIN" "$ENV_FILE"
	rm -rf "$AGENT_DIR"
	systemctl daemon-reload
	say "Removed. Data kept in ${data:-$HUB_HOME/data}, backups in $BACKUP_DIR."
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

[ -n "$FROM" ] || FROM=$(cd "$(dirname "$0")" && pwd)
if [ -f "$FROM" ]; then
	command -v unzip >/dev/null 2>&1 || die "unzip is needed to read $FROM"
	unzip -q "$FROM" -d "$TMP/release"
	FROM="$TMP/release"
	# the zip may hold one top folder
	[ -d "$FROM/bin" ] || FROM=$(find "$TMP/release" -maxdepth 2 -type d -name bin | head -n1 | xargs -r dirname)
fi
[ -n "$FROM" ] && [ -d "$FROM/bin" ] || die "no bin/ folder found; run this from the unpacked release or use --from"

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

# ---------------------------------------------------------------- settings
# saved settings first, then the command line
SAVED_HTTP=""
SAVED_DATA=""
if [ -f "$ENV_FILE" ]; then
	SAVED_HTTP=$(sed -n 's/^SONGOLOLO_HTTP="\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' "$ENV_FILE")
	SAVED_DATA=$(sed -n 's/^SONGOLOLO_DATA="\{0,1\}\([^"]*\)"\{0,1\}$/\1/p' "$ENV_FILE")
fi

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

# prints the commands that remove a Beszel hub; they are for the user to run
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
	say "         To remove it:"
	case "$unit" in
	/etc/*)
		say "           systemctl disable --now $n"
		say "           rm $unit"
		for t in "$n-update" beszel-hub-update; do
			[ -f "/etc/systemd/system/$t.timer" ] || continue
			say "           systemctl disable --now $t.timer"
			say "           rm /etc/systemd/system/$t.timer$([ ! -f "/etc/systemd/system/$t.service" ] || echo " /etc/systemd/system/$t.service")"
			break
		done
		say "           systemctl daemon-reload"
		case "${bin##*/}" in beszel*) [ ! -f "$bin" ] || say "           rm $bin" ;; esac
		;;
	*) say "           it came with a package ($unit): remove that with the package manager" ;;
	esac
	[ ! -f "$data/data.db" ] || [ "$(cd "$data" && pwd -P)" = "$(cd "$DATA_DIR" 2>/dev/null && pwd -P)" ] || {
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
			beszel_removal "$n"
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
		# trippy and iperf3 go along to the agents, for Network tools
		for t in trip iperf3; do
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
	for t in trip.exe iperf3.exe cygwin1.dll; do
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
	# keep extra variables that were added by hand (APP_URL, AGENT_BIN_DIR, ...)
	if [ -f "$ENV_FILE" ]; then
		grep -v -e '^SONGOLOLO_HTTP=' -e '^SONGOLOLO_DATA=' -e '^# Songololo hub settings' "$ENV_FILE" || true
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
$CAPS

[Install]
WantedBy=multi-user.target
EOF

systemctl daemon-reload
systemctl enable "$SERVICE" >/dev/null 2>&1
step "Starting $SERVICE"
systemctl restart "$SERVICE"

# ---------------------------------------------------------------- firewall
if [ "$FIREWALL" -eq 1 ]; then
	if command -v firewall-cmd >/dev/null 2>&1 && firewall-cmd --state >/dev/null 2>&1; then
		if ! firewall-cmd --query-port="$PORT/tcp" >/dev/null 2>&1; then
			step "Opening $PORT/tcp in firewalld"
			firewall-cmd --permanent --add-port="$PORT/tcp" >/dev/null && firewall-cmd --reload >/dev/null
		fi
	elif command -v ufw >/dev/null 2>&1 && ufw status 2>/dev/null | grep -q "Status: active"; then
		step "Opening $PORT/tcp in ufw"
		ufw allow "$PORT/tcp" >/dev/null
	elif [ -f /etc/sysconfig/SuSEfirewall2 ] && systemctl is-active --quiet SuSEfirewall2 2>/dev/null; then
		if ! grep -Eq "^FW_SERVICES_EXT_TCP=\"([^\"]* )?$PORT( [^\"]*)?\"" /etc/sysconfig/SuSEfirewall2; then
			step "Opening $PORT/tcp in SuSEfirewall2"
			sed -i "s/^FW_SERVICES_EXT_TCP=\"\(.*\)\"/FW_SERVICES_EXT_TCP=\"\1 $PORT\"/; s/=\" /=\"/" /etc/sysconfig/SuSEfirewall2
			systemctl restart SuSEfirewall2
		fi
	fi
fi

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
