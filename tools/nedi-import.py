#!/usr/bin/env python3
"""Import NeDi devices into Songololo as snmp_devices.

Reads the NeDi `devices` table (SQLite file or MySQL/MariaDB) and creates one
snmp_devices record per device, polled by the Songololo agent (system) you name.
Devices whose host already exists for that agent are skipped, so it is safe to
run again.

  nedi-import.py --hub https://songololo.example.com --email you@example.com \
      --agent edge-01 --sqlite /var/nedi/nedi.db
  nedi-import.py --hub ... --agent edge-01 --mysql-host db --mysql-user nedi \
      --mysql-db nedi            # needs: pip install pymysql
  add --dry-run to only print what would be created.

The password is read from SONGOLOLO_PASSWORD or asked for. NeDi keeps SNMPv3 auth
and privacy passwords in nedi.conf, not in the database: v3 devices are created
with the user name and must have their passwords set in the Songololo UI.
"""
import argparse
import getpass
import ipaddress
import json
import os
import sys
import urllib.error
import urllib.parse
import urllib.request


def api(hub, method, path, body=None, token=None):
    data = json.dumps(body).encode() if body is not None else None
    req = urllib.request.Request(hub.rstrip("/") + path, data=data, method=method)
    req.add_header("Content-Type", "application/json")
    if token:
        req.add_header("Authorization", token)
    try:
        with urllib.request.urlopen(req, timeout=30) as r:
            txt = r.read().decode()
            return json.loads(txt) if txt else None
    except urllib.error.HTTPError as e:
        raise SystemExit(f"{method} {path}: HTTP {e.code} {e.read().decode()[:300]}")


def nedi_rows(args):
    sql = "SELECT device, devip, snmpversion, readcomm FROM devices"
    if args.sqlite:
        import sqlite3

        con = sqlite3.connect(args.sqlite)
    else:
        try:
            import pymysql
        except ImportError:
            raise SystemExit("MySQL needs pymysql: pip install pymysql")
        con = pymysql.connect(host=args.mysql_host, user=args.mysql_user,
                              password=os.environ.get("NEDI_DB_PASSWORD") or getpass.getpass("NeDi DB password: "),
                              database=args.mysql_db)
    cur = con.cursor()
    cur.execute(sql)
    for name, devip, ver, comm in cur.fetchall():
        try:
            ip = str(ipaddress.IPv4Address(int(devip or 0)))
        except ValueError:
            continue
        if ip == "0.0.0.0":
            continue
        yield name, ip, int(ver or 0) & 3, comm or ""


def main():
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--hub", required=True, help="Songololo hub URL")
    ap.add_argument("--email", required=True, help="Songololo user (admin or user role)")
    ap.add_argument("--agent", required=True, help="name of the Songololo system whose agent polls the devices")
    src = ap.add_mutually_exclusive_group(required=True)
    src.add_argument("--sqlite", help="NeDi SQLite database file")
    src.add_argument("--mysql-host")
    ap.add_argument("--mysql-user", default="nedi")
    ap.add_argument("--mysql-db", default="nedi")
    ap.add_argument("--interval", type=int, default=60, help="poll interval in seconds (default 60)")
    ap.add_argument("--port", type=int, default=0, help="SNMP port when not 161")
    ap.add_argument("--filter", default="", help="only devices whose name contains this")
    ap.add_argument("--dry-run", action="store_true")
    args = ap.parse_args()

    pw = os.environ.get("SONGOLOLO_PASSWORD") or getpass.getpass("Songololo password: ")
    auth = api(args.hub, "POST", "/api/collections/users/auth-with-password", {"identity": args.email, "password": pw})
    token = auth["token"]
    q = urllib.parse.urlencode({"filter": f'name="{args.agent}"', "fields": "id,name"})
    systems = api(args.hub, "GET", f"/api/collections/systems/records?{q}", token=token)["items"]
    if not systems:
        raise SystemExit(f"no Songololo system named {args.agent!r}")
    sid = systems[0]["id"]
    q = urllib.parse.urlencode({"filter": f'system="{sid}"', "fields": "host,name", "perPage": 1000})
    existing = api(args.hub, "GET", f"/api/collections/snmp_devices/records?{q}", token=token)["items"]
    hosts = {d["host"] for d in existing}
    names = {d["name"] for d in existing}

    added = skipped = 0
    for name, ip, ver, comm in nedi_rows(args):
        if args.filter and args.filter not in name:
            continue
        if ip in hosts:
            skipped += 1
            continue
        if name in names:
            name = f"{name}-{ip}"
        body = {"system": sid, "name": name, "host": ip, "port": args.port, "interval": args.interval,
                "enabled": True, "notes": "Imported from NeDi"}
        if ver == 3:
            body.update(version="3", user=comm, notes="Imported from NeDi: set the v3 passwords")
        else:
            body.update(version="1" if ver == 1 else "2c", community=comm or "public")
        print(("would add " if args.dry_run else "add ") + f"{name} {ip} v{body['version']}")
        if not args.dry_run:
            api(args.hub, "POST", "/api/collections/snmp_devices/records", body, token=token)
        hosts.add(ip)
        names.add(name)
        added += 1
    print(f"{added} {'to add' if args.dry_run else 'added'}, {skipped} already present")


if __name__ == "__main__":
    sys.exit(main())
