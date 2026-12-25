#!/bin/sh
# Songololo hub installer and updater.
#
# Run it as root from the unpacked release folder (the one holding bin/):
#
#   sh install-hub.sh                 install, or update an existing install
#   sh install-hub.sh --http 10.10.1.198:8090
#   sh install-hub.sh --replace-beszel    take over an upstream beszel-hub service and its data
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
#   --replace-beszel     stop and disable beszel-hub and use its data folder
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
	--no-backup) BACKUP=0; shift ;;
	--no-firewall) FIREWALL=0; shift ;;
	--no-tuptime) TUPTIME=0; shift ;;
	--no-speedtest) SPEEDTEST=0; shift ;;
	--uninstall) UNINSTALL=1; shift ;;
	-h | --help) sed -n '2,24p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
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
trap 'rm -rf "$TMP"' EXIT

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

if [ "$REPLACE_BESZEL" -eq 1 ]; then
	if systemctl cat beszel-hub >/dev/null 2>&1; then
		exec_line=$(systemctl cat beszel-hub 2>/dev/null | sed -n 's/^ExecStart=//p' | tail -n1)
		workdir=$(systemctl cat beszel-hub 2>/dev/null | sed -n 's/^WorkingDirectory=//p' | tail -n1)
		bdir=$(printf '%s\n' "$exec_line" | sed -n 's/.*--dir[= ]\([^ ]*\).*/\1/p')
		bhttp=$(printf '%s\n' "$exec_line" | sed -n 's/.*--http[= ]\([^ ]*\).*/\1/p')
		if [ -z "$bdir" ]; then
			# upstream default: beszel_data next to the binary or in the working directory
			bbin=$(printf '%s\n' "$exec_line" | awk '{print $1}')
			for d in "$workdir/beszel_data" "$(dirname "$bbin")/beszel_data" /opt/beszel/beszel_data; do
				[ -f "$d/data.db" ] && bdir="$d" && break
			done
		fi
		[ -n "$bdir" ] && [ -f "$bdir/data.db" ] || die "found beszel-hub but not its data folder; pass --data-dir"
		[ -n "$DATA_DIR" ] || DATA_DIR="$bdir"
		[ -n "$HTTP" ] || HTTP="${bhttp:-}"
		step "Stopping and disabling beszel-hub (data: $bdir)"
		systemctl disable --now beszel-hub
	else
		say "No beszel-hub service found; continuing with a normal install."
	fi
fi

HTTP="${HTTP:-${SAVED_HTTP:-0.0.0.0:8090}}"
DATA_DIR="${DATA_DIR:-${SAVED_DATA:-$HUB_HOME/data}}"
PORT="${HTTP##*:}"
case "$PORT" in '' | *[!0-9]*) die "bad --http $HTTP (expected ADDR:PORT)" ;; esac

UPDATE=0
OLD_VERSION=""
if [ -x "$BIN" ]; then
	UPDATE=1
	OLD_VERSION=$("$BIN" --version 2>/dev/null | awk '{print $NF}') || true
fi

if [ "$UPDATE" -eq 0 ] && systemctl is-active --quiet beszel-hub 2>/dev/null && [ "$REPLACE_BESZEL" -eq 0 ]; then
	say "Warning: an upstream beszel-hub service is running. Run again with --replace-beszel"
	say "         to move its data and port to Songololo, or pick another --http port."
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

if [ "$BACKUP" -eq 1 ] && [ -f "$DATA_DIR/data.db" ]; then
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
	fi
} >"$TMP/env"
install -m 640 -g "$(id -gn "$HUB_USER")" "$TMP/env" "$ENV_FILE" 2>/dev/null || install -m 640 "$TMP/env" "$ENV_FILE"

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

if [ "$ok" -eq 1 ]; then
	say ""
	if [ "$UPDATE" -eq 1 ]; then
		say "Songololo hub updated to $NEW_VERSION and running on $HTTP."
		say "Re-run the agent install command on each agent to update the agents."
	else
		say "Songololo hub $NEW_VERSION is running on $HTTP."
		if [ "$HAD_DATA" -eq 1 ]; then
			say "Open http://<this-server>:$PORT and sign in with your existing account."
		else
			say "Open http://<this-server>:$PORT and create the admin account."
		fi
	fi
	say "Settings: $ENV_FILE   Logs: journalctl -u $SERVICE -f"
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
