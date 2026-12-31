#!/usr/bin/env bash
# This server used to ask for keys here. It no longer takes any.
cat >&2 <<'E'
Worlo's server does not hold keys. Connect systems from your own computer:
open the dashboard, choose Connect, then Your computer.
E
exit 1
