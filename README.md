# Songololo

A self-hosted dashboard for SNMP devices, networks, servers and the environment around them.

This repository holds the installer and the [releases](https://github.com/amastelek/Songololo/releases). The source code isn't public.

Install the hub on a Linux machine with systemd, or update it:

```bash
curl -fsSL https://raw.githubusercontent.com/amastelek/Songololo/main/install-hub.sh -o /tmp/install-hub.sh && sudo sh /tmp/install-hub.sh
```

After that, the hub updates itself from its Settings page, and the agents from the hub. `songololo.zip` has the manual
(`README.md`), the other ways to install (`INSTALL.md`) and the licences.

Songololo is based on [Beszel](https://github.com/henrygd/beszel) by henrygd ([MIT licence](LICENSE)).
