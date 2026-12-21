#!/usr/bin/env python3
"""Build internal/oui/oui.tsv.gz, the MAC prefix -> organisation table the agent
uses to name devices that only report a generic Net-SNMP identity.

usage: tools/gen-oui.py /path/to/oui.txt [more oui.txt ...]

Input is the IEEE MA-L registry in its oui.txt form, as shipped by netaddr
(netaddr/eui/oui.txt), hwdata (/usr/share/hwdata/oui.txt) or ieee-data
(/usr/share/ieee-data/oui.txt). Later files win. EXTRA below adds prefixes newer
than the copies available at build time.
"""
import gzip
import re
import sys
from pathlib import Path

# Prefixes registered after the bundled registry copy (checked against the IEEE registry).
EXTRA = {
    "Ubiquiti Inc": [
        "00156D", "002722", "0418D6", "0CEA14", "18E829", "1C0B8B", "1C6A1B", "245A4C", "24A43C", "28704E",
        "2CE5BD", "44D9E7", "58D61F", "602232", "682E3C", "687251", "68D79A", "6C63F8", "70A741", "7483C2",
        "74ACB9", "74F92C", "74FA29", "784558", "788A20", "802AA8", "847848", "8C3066", "8CEDE1", "9041B2",
        "942A6F", "9C05D6", "A4F8FF", "A89C6C", "AC8BA9", "B4FBE4", "CC35D9", "D021F9", "D489C1", "D8B370",
        "D8C262", "DC9FDB", "E063DA", "E43883", "F09FC2", "F492BF", "F4E2C6", "FCECDA",
    ],
}

line = re.compile(r"^([0-9A-Fa-f]{2})-([0-9A-Fa-f]{2})-([0-9A-Fa-f]{2})\s+\(hex\)\s+(.+?)\s*$")


def main(paths):
    table = {}
    for p in paths:
        for raw in Path(p).read_text(encoding="utf-8", errors="replace").splitlines():
            m = line.match(raw)
            if m:
                table["".join(m.group(1, 2, 3)).upper()] = m.group(4).strip()
    for org, prefixes in EXTRA.items():
        for px in prefixes:
            table[px] = org
    out = Path(__file__).resolve().parent.parent / "internal" / "oui" / "oui.tsv.gz"
    body = "".join(f"{k}\t{table[k]}\n" for k in sorted(table))
    with gzip.open(out, "wt", encoding="utf-8", compresslevel=9) as f:
        f.write(body)
    print(f"{out}: {len(table)} prefixes, {out.stat().st_size} bytes")


if __name__ == "__main__":
    if len(sys.argv) < 2:
        sys.exit(__doc__)
    main(sys.argv[1:])
